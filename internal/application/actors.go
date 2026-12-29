package application

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"

	"github.com/sxh-io/sxh/internal/actor/message"
	actorruntime "github.com/sxh-io/sxh/internal/actor/runtime"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// sqlTx aliases the storage transaction for handler signatures.
type sqlTx = sqlite.Tx

// Actor message types for the session coordinator. Actors own session
// command ordering; every durable transition for a session flows through
// its actor so commands are strictly serialized.
//
// New commands implement sessionCommand (see below) instead of adding a
// case to handleRequest.

type msgStartTurn struct {
	TurnID      string
	ExecutionID string
}

func (msgStartTurn) Type() string { return "session/start-turn" }

type msgFinishTurn struct {
	TurnID string
	Status turn.Status
	Result string
	Err    string
	// Code and Retryable classify a FAILED turn (HUB-07); an empty
	// Code is recorded as ErrCodeInternal.
	Code      string
	Retryable bool
	// APIError is Claude Code's message for a provider failure.
	APIError *providers.APIErrorMessage
	// PromptHook: a hook ended the turn before the model saw its prompt
	// (MetaPromptHook).
	PromptHook string
}

func (msgFinishTurn) Type() string { return "session/finish-turn" }

type msgCancelTurn struct {
	TurnID string
	// Cause is the running execution's cancel cause (nil: none), e.g.
	// agent.ErrUserInterrupt for the user's stop.
	Cause error
}

func (msgCancelTurn) Type() string { return "session/cancel-turn" }

type msgAttach struct {
	ClientID string
	Role     string
}

func (msgAttach) Type() string { return "session/attach" }

type msgDetach struct {
	ClientID string
}

func (msgDetach) Type() string { return "session/detach" }

type msgUpdateSession struct {
	Metadata map[string]string
	SetName  bool
	Name     string
	// AutoName: Name is a generated name (session_title.go): it is set
	// with name_source "auto", and only while the session has no real
	// name (the user may have renamed it meanwhile).
	AutoName bool
	// Replace: an AutoName replaces an earlier generated name (not a
	// user's): the name from an approved plan over the session's title.
	Replace bool
	// Merge sets single metadata keys and keeps the others.
	Merge map[string]string
}

func (msgUpdateSession) Type() string { return "session/update" }

type msgPauseSession struct{ Resume bool }

func (msgPauseSession) Type() string { return "session/pause" }

type msgTurnApprovalState struct {
	TurnID string
	To     turn.Status
}

func (msgTurnApprovalState) Type() string { return "session/turn-approval-state" }

// sessionCommand is the extension seam of the session actor: any message
// implementing it is executed serialized with every other command of the
// session, and its result travels back to the asker. Add new session
// commands as types implementing run (in their own file) instead of
// editing handleRequest. Code outside this package uses
// Services.RunInSession.
type sessionCommand interface {
	message.Message
	run(ctx context.Context, a *sessionActor) (any, error)
}

// funcCommand adapts a closure to sessionCommand (Services.RunInSession).
type funcCommand struct {
	fn func(ctx context.Context) (any, error)
}

func (funcCommand) Type() string { return "session/func" }

func (c funcCommand) run(ctx context.Context, _ *sessionActor) (any, error) { return c.fn(ctx) }

// sessionActor owns the serialized command handling of one session.
// Handlers perform only fast, local operations: database transitions and
// non-blocking worker submissions. Long-running work lives in worker
// goroutines, never here.
type sessionActor struct {
	svc    *Services
	sessID string
}

func (a *sessionActor) Receive(ctx context.Context, msg message.Message) error {
	if req, ok := msg.(*message.Request); ok {
		return a.handleRequest(ctx, req)
	}
	return nil
}

func (a *sessionActor) handleRequest(ctx context.Context, req *message.Request) error {
	// Reply discipline: handler errors MUST travel as message.Error so Ask
	// surfaces them; OK carries only success values.
	var (
		handlerErr error
		result     any
	)
	switch m := req.Payload.(type) {
	case msgStartTurn:
		handlerErr = a.startPendingTurn(ctx, m)
	case msgFinishTurn:
		handlerErr = a.finishTurn(ctx, m)
	case msgCancelTurn:
		handlerErr = a.cancelTurn(ctx, m)
	case msgAttach:
		result, handlerErr = a.attach(ctx, m)
	case msgDetach:
		handlerErr = a.detach(ctx, m)
	case msgUpdateSession:
		handlerErr = a.update(ctx, m)
	case msgPauseSession:
		handlerErr = a.pause(ctx, m)
	case msgTurnApprovalState:
		handlerErr = a.turnApprovalState(ctx, m)
	case sessionCommand:
		result, handlerErr = m.run(ctx, a)
	default:
		handlerErr = message.ErrNotHandled
	}
	if handlerErr != nil {
		req.Respond(message.Error(handlerErr))
	} else {
		req.Respond(message.OK(result))
	}
	return nil
}

func (a *sessionActor) loadSession(ctx context.Context) (*session.Session, error) {
	sess, err := a.svc.repos.Sessions.GetTx(ctx, a.svc.db.SQL(), a.sessID)
	if err != nil {
		return nil, fmt.Errorf("%w: session %s", ErrNotFound, a.sessID)
	}
	return sess, nil
}

// activeTurn returns the session's current turn when it occupies the
// execution slot (PENDING, RUNNING or WAITING_FOR_APPROVAL).
func (a *sessionActor) activeTurn(ctx context.Context, sess *session.Session) *turn.Turn {
	if sess.CurrentTurnID == "" {
		return nil
	}
	cur, err := a.svc.repos.Turns.GetTx(ctx, a.svc.db.SQL(), sess.CurrentTurnID)
	if err != nil || !cur.Status.Active() {
		return nil
	}
	return cur
}

// startPendingTurn starts an already-persisted PENDING or QUEUED turn.
func (a *sessionActor) startPendingTurn(ctx context.Context, m msgStartTurn) error {
	tr, err := a.svc.repos.Turns.GetTx(ctx, a.svc.db.SQL(), m.TurnID)
	if err != nil {
		return err
	}
	if tr.Status != turn.Pending && tr.Status != turn.Queued {
		return fmt.Errorf("%w: turn %s is %s, cannot start", ErrConflict, tr.ID, tr.Status)
	}
	return a.startTurn(ctx, tr, false)
}

// startTurn moves a PENDING or QUEUED turn to RUNNING, appends its user
// message, binds it to the session and submits the execution. When
// insert is set the turn row is created in the same transaction.
//
// B5: the user_message item is appended here, when the turn starts, for
// every turn — never at submission — so rejected submissions leave no
// trace in the conversation and queued inputs enter history in execution
// order.
//
// Any failure after the session accepted the turn marks the turn FAILED
// (durably) before returning the error.
func (a *sessionActor) startTurn(ctx context.Context, tr *turn.Turn, insert bool) error {
	return a.startTurnWith(ctx, tr, insert, nil)
}

// startTurnWith is startTurn that also takes the queued turns in fold
// into the starting turn, in the same transaction (task notifications
// started together, midturn.go): each ends CANCELLED "delivered_mid_turn"
// and its input becomes a user_message of the starting turn, after the
// turn's own prompt, so the first model call sees all of them.
func (a *sessionActor) startTurnWith(ctx context.Context, tr *turn.Turn, insert bool, fold []*turn.Turn) error {
	sess, err := a.loadSession(ctx)
	if err != nil {
		return err
	}
	if cur := a.activeTurn(ctx, sess); cur != nil && cur.ID != tr.ID {
		return fmt.Errorf("%w: session %s already has an active turn %s", ErrConflict, sess.ID, cur.ID)
	}
	prev := sess.Status
	switch sess.Status {
	case session.Created, session.Idle, session.Interrupted:
		if err := sess.Transition(session.Active); err != nil {
			return err
		}
	case session.Active:
		sess.Touch() // B2: every session update bumps the version
	case session.Paused:
		return fmt.Errorf("%w: session %s is PAUSED; resume it to submit turns", ErrConflict, sess.ID)
	default:
		return fmt.Errorf("%w: session %s is %s, cannot start turns", ErrConflict, sess.ID, sess.Status)
	}

	// Turn-start hooks run before anything of the turn is persisted. A
	// block or a hook error ends the turn (which also drains the queue).
	// Turns of another kind (compaction, ...) carry no user prompt: they
	// run no prompt hooks and write no user_message.
	agentTurn := tr.Kind() == turn.KindAgent
	// The turn answering a user "!" command (shell_reply.go) has no prompt
	// of its own: no prompt hooks, no user_message; its command's item,
	// held while another turn ran, is appended first.
	shellReply := isShellReply(tr)
	if shellReply {
		a.svc.flushShellItems(ctx, tr.SessionID)
	}
	var (
		decision TurnStartDecision
		herr     error
	)
	if agentTurn && !shellReply {
		decision, herr = a.svc.runTurnStartHooks(ctx, TurnStart{
			SessionID: tr.SessionID, TurnID: tr.ID, WorkspacePath: sess.WorkspacePath,
			Input: tr.Input, Source: tr.Metadata["source"], Meta: tr.Metadata,
		})
	}
	switch {
	case herr != nil:
		return a.finishTurn(ctx, msgFinishTurn{TurnID: tr.ID, Status: turn.Failed, Err: "turn start hook: " + herr.Error(), Code: ErrCodeHook})
	case decision.Block:
		reason := decision.Reason
		if reason == "" {
			reason = "blocked by a turn-start hook"
		}
		var kept *conversation.Item
		if decision.hookKind() == PromptHookStopped && !isCommandTurn(tr) && !a.svc.wakeHasMessages(ctx, tr) {
			a.svc.saveInputImages(ctx, sess, tr, false)
			if kept, err = userItemWith(tr, a.svc.mentionAttachments(ctx, sess, tr)); err != nil {
				return err
			}
		}
		if err := a.leavePromptHook(ctx, tr, decision, kept); err != nil {
			return err
		}
		return a.finishTurn(ctx, msgFinishTurn{TurnID: tr.ID, Status: turn.Cancelled, Err: "blocked: " + reason, PromptHook: decision.hookKind()})
	}

	from := tr.Status
	if err := tr.Transition(turn.Running); err != nil {
		return fmt.Errorf("%w: %v", ErrConflict, err)
	}
	tr.ExecutionID = tr.ID
	sess.CurrentTurnID = tr.ID
	// The mode the prompt runs in, as Claude Code keeps it with the
	// message: /rewind goes back to it (session.checkpoints).
	mode, _ := a.svc.perms.ModeOf(ctx, a.svc.db.SQL(), sess)
	tr.Metadata[turn.MetaPermissionMode] = string(mode)

	// A command turn (command_turn.go) writes the command line and, as a
	// context item after it, the command's prompt.
	var item, cmdItem *conversation.Item
	var cmdMore []*conversation.Item // stacked commands
	switch {
	case !agentTurn || shellReply:
	case isCommandTurn(tr):
		if item, cmdItem, cmdMore, err = commandItemsIn(tr, tr.ID, a.svc.commandMentionReads(ctx, sess, tr)); err != nil {
			return err
		}
	case a.svc.wakeHasMessages(ctx, tr):
		// A message wake reads its messages as its input, as Claude Code
		// starts a turn with the message itself: no input item.
	default:
		// What the prompt's "@" mentions name is read into it (mentions.go).
		a.svc.saveInputImages(ctx, sess, tr, false)
		if item, err = userItemWith(tr, a.svc.mentionAttachments(ctx, sess, tr)); err != nil {
			return err
		}
	}
	var ctxItem *conversation.Item
	if decision.AdditionalContext != "" {
		if ctxItem, err = contextItemFor(tr.SessionID, tr.ID, decision.AdditionalContext); err != nil {
			return err
		}
	}
	var (
		foldItems []*conversation.Item
		foldTurns []*turn.Turn
		foldEvs   []Event
		joined    []string
	)
	if agentTurn && !isCommandTurn(tr) {
		for _, orig := range fold {
			together := isScheduledRun(tr) && orig.Status == turn.Queued && isScheduledRun(orig)
			if orig.ID == tr.ID || !(midTurnFoldable(orig) || together) {
				continue
			}
			q := *orig // the caller's copy stays as it was if the start fails
			q.Metadata = copyMeta(orig.Metadata)
			if d, herr := a.svc.runMidTurnPromptHooks(ctx, TurnStart{
				SessionID: tr.SessionID, TurnID: q.ID, WorkspacePath: sess.WorkspacePath,
				Input: q.Input, Source: q.Metadata[turn.MetaSource], Meta: q.Metadata,
			}); herr != nil || d.Block || d.AdditionalContext != "" {
				continue // it runs as its own turn, where its hooks decide
			}
			if err := q.Transition(turn.Cancelled); err != nil {
				continue
			}
			delivered := DeliveryMidTurn // a task notification, as taken at a tool round
			if midTurnEligible(orig) || together {
				delivered = DeliveryTurnStart
			}
			a.svc.saveInputImages(ctx, sess, &q, delivered == DeliveryMidTurn)
			it, _, err := foldedItem(tr.SessionID, tr.ID, &q, delivered, a.svc.mentionAttachments(ctx, sess, &q))
			if err != nil {
				return err
			}
			if delivered == DeliveryTurnStart && !together && sess.Config[ConfigNonInteractive] == "true" {
				// Claude Code's print mode starts a turn with its queued
				// prompts as one text, a line each (2.1.351, captures
				// cc-2.1.351/sdkctl sdk3-join); its terminal UI sends
				// them as consecutive messages.
				it.Content = joinedAsLine(it.Content)
			}
			foldItems, foldTurns = append(foldItems, it), append(foldTurns, &q)
			if delivered == DeliveryTurnStart && !together {
				joined = append(joined, q.ID)
			}
			foldEvs = append(foldEvs, evm(event.MessageCreated, map[string]any{"item_id": it.ID, "turn_id": tr.ID, "type": string(it.Type)}))
			foldEvs = append(foldEvs, foldDelivered(tr.SessionID, tr.ID, &q, it, 0, delivered)...)
		}
	}
	// A turn that starts after the user's stop of the one before it says
	// so to the model, after its last prompt (stop_reminder.go, D353-21).
	if agentTurn && !shellReply && cmdItem == nil {
		last := item
		if n := len(foldItems); n > 0 {
			last = foldItems[n-1]
		}
		withStopReminder(last, a.svc.stopReminderFor(ctx, sess, tr))
	}
	startEvt := event.SessionUpdated
	if prev == session.Paused {
		startEvt = event.SessionResumed
	}
	started := map[string]any{"turn_id": tr.ID, "session_id": tr.SessionID, "from": from.String()}
	if src := tr.Metadata["source"]; src != "" {
		started["source"] = src
	}
	if len(joined) > 0 {
		// The queued prompts that start the turn with it (feature
		// queue_batch_start): a client knows the turn's prompts from
		// its first event.
		started["joined"] = joined
	}
	kindStartedFields(tr, started)
	if _, err = a.svc.events.Commit(ctx, sess.ID, func(tx *sqlTx) error {
		if insert {
			if err := a.svc.repos.Turns.InsertTx(ctx, tx, tr); err != nil {
				return err
			}
		} else if err := a.svc.repos.Turns.UpdateTx(ctx, tx, tr); err != nil {
			return err
		}
		if item != nil {
			if err := a.svc.repos.Items.AppendTx(ctx, tx, item); err != nil {
				return err
			}
		}
		if cmdItem != nil {
			if err := a.svc.repos.Items.AppendTx(ctx, tx, cmdItem); err != nil {
				return err
			}
		}
		for _, it := range cmdMore {
			if err := a.svc.repos.Items.AppendTx(ctx, tx, it); err != nil {
				return err
			}
		}
		if ctxItem != nil {
			if err := a.svc.repos.Items.AppendTx(ctx, tx, ctxItem); err != nil {
				return err
			}
		}
		for i, q := range foldTurns {
			if err := a.svc.repos.Turns.UpdateTx(ctx, tx, q); err != nil {
				return err
			}
			if err := a.svc.repos.Items.AppendTx(ctx, tx, foldItems[i]); err != nil {
				return err
			}
		}
		return a.svc.repos.Sessions.UpdateTx(ctx, tx, sess)
	}, append(startEvents(tr, append(append([]*conversation.Item{item, cmdItem}, cmdMore...), ctxItem), started, sessionStatusEvent(sess, startEvt)), foldEvs...)...); err != nil {
		return err
	}
	if err := a.svc.startExecution(ctx, sess, tr); err != nil {
		_ = a.finish(ctx, msgFinishTurn{TurnID: tr.ID, Status: turn.Failed, Err: err.Error()})
		return err
	}
	return nil
}

// startEvents lists the durable events of a turn start, in order.
func startEvents(tr *turn.Turn, items []*conversation.Item, started map[string]any, status Event) []Event {
	evs := []Event{evm(event.TurnStarted, started).WithRecord(turnRecord(tr))}
	for _, item := range items {
		if item != nil {
			evs = append(evs, evm(event.MessageCreated, map[string]any{"item_id": item.ID, "turn_id": tr.ID, "type": string(item.Type)}).
				WithRecord(func() any { return *item }))
		}
	}
	return append(evs, status)
}

// takeInputImages returns the images of a turn's input and takes them
// out of its metadata: from here on they live in the user_message item.
func takeInputImages(tr *turn.Turn) []turn.InputImage {
	images := tr.InputImages()
	if tr.Metadata != nil {
		delete(tr.Metadata, turn.MetaInputImages)
	}
	return images
}

// userItemFor builds the conversation item a starting turn contributes.
// The item records the turn's source so history shows where the input
// came from (user, monitor, message, schedule, system).
//
// A background task's <task-notification> records its source so that
// the model input frames it as Claude Code does (agent.noticeText).
func userItemFor(tr *turn.Turn) (*conversation.Item, error) { return userItemWith(tr, nil) }

// userItemWith is userItemFor with the attachments of the prompt's "@"
// mentions.
func userItemWith(tr *turn.Turn, att *mentionRead) (*conversation.Item, error) {
	if isTaskNotice(tr) && agent.IsTaskNotification(tr.Input) {
		raw, _ := json.Marshal(map[string]string{"text": tr.Input, "source": tr.Metadata[turn.MetaSource]})
		return conversation.New(tr.SessionID, tr.ID, conversation.UserMessage, raw)
	}
	if isPermissionRetry(tr) {
		return retryUserItem(tr)
	}
	blocks, images := tr.InputBlocks(), takeInputImages(tr)
	by := tr.Metadata[MetaSubmittedBy]
	if len(blocks) > 1 || len(images) > 0 || att != nil || by != "" {
		content := map[string]any{"text": tr.Input}
		if by != "" {
			content["client"] = by
		}
		att.store(content)
		if len(blocks) > 1 {
			content["blocks"] = blocks
		}
		if len(images) > 0 {
			content["images"] = images
		}
		raw, _ := json.Marshal(content)
		return conversation.New(tr.SessionID, tr.ID, conversation.UserMessage, raw)
	}
	return conversation.NewUserMessage(tr.SessionID, tr.ID, tr.Input)
}

// finishTurn applies a terminal turn status, then starts the next queued
// turn, if any.
func (a *sessionActor) finishTurn(ctx context.Context, m msgFinishTurn) error {
	if err := a.finish(ctx, m); err != nil {
		return err
	}
	a.drainQueue(ctx)
	return nil
}

// finish applies a terminal (or INTERRUPTED) status to a turn and frees
// the session's execution slot. Late or racing completions are
// deterministic no-ops.
func (a *sessionActor) finish(ctx context.Context, m msgFinishTurn) error {
	tr, err := a.svc.repos.Turns.GetTx(ctx, a.svc.db.SQL(), m.TurnID)
	if err != nil {
		return err
	}
	if tr.Status.Terminal() {
		return nil // late completion after cancel: deterministic no-op
	}
	if err := tr.Transition(m.Status); err != nil {
		return nil // racy with an in-flight cancel: serialized no-op
	}
	tr.Result = m.Result
	tr.Error = m.Err
	if a.svc.takeSendNowCut(tr.ID) && tr.Status == turn.Cancelled {
		if tr.Metadata == nil {
			tr.Metadata = map[string]string{}
		}
		tr.Metadata[MetaInterruptedBy] = InterruptedBySendNow
	}
	if m.PromptHook != "" {
		if tr.Metadata == nil {
			tr.Metadata = map[string]string{}
		}
		tr.Metadata[MetaPromptHook] = m.PromptHook
	}
	if tr.Status == turn.Failed {
		setTurnErrorCode(tr, m.Code, m.Retryable)
		setTurnAPIError(tr, m.APIError)
	}
	sess, err := a.loadSession(ctx)
	if err != nil {
		return err
	}
	evs := []Event{turnFinishedEvent(tr)}
	// A user's turn cancelled before any output, by a client that puts
	// its prompt back, leaves the conversation (cancel_restore.go).
	drop := a.planCancelRestore(ctx, tr, m.Status)
	// A prompt the turn took mid-turn goes back to the queue when the
	// cancelling client asked for it (cancel_putback.go).
	back := a.planPutBack(ctx, tr, m.Status)
	sessChanged := false
	if sess.CurrentTurnID == tr.ID {
		sess.CurrentTurnID = ""
		sessChanged = true
		if sess.Status == session.Active {
			_ = sess.Transition(session.Idle)
		} else {
			sess.Touch() // B2
		}
		evs = append(evs, sessionStatusEvent(sess, sessionEventForStatus(sess.Status)))
	}
	if drop != nil {
		evs = append(evs, drop.event(sess.ID, tr.ID))
	}
	if back != nil {
		// Before turn.cancelled: a client that follows the turn knows
		// of the prompt put back when it sees the turn end.
		evs = append(back.events(sess.ID, tr.ID), evs...)
	}
	if _, err = a.svc.events.Commit(ctx, sess.ID, func(tx *sqlTx) error {
		if err := a.svc.repos.Turns.UpdateTx(ctx, tx, tr); err != nil {
			return err
		}
		if drop != nil {
			if err := drop.applyTx(ctx, tx, sess.ID); err != nil {
				return err
			}
		}
		if back != nil {
			if err := back.applyTx(ctx, a, tx); err != nil {
				return err
			}
		}
		if sessChanged {
			return a.svc.repos.Sessions.UpdateTx(ctx, tx, sess)
		}
		return nil
	}, evs...); err != nil {
		return err
	}
	// Steering input the turn never consumed becomes a queued turn
	// (started by the caller's queue drain).
	if err := a.queueLeftoverInputs(ctx, tr); err != nil {
		a.svc.log.Warn("steer: queue leftovers", "session", a.sessID, "turn", tr.ID, "err", err)
	}
	return nil
}

// drainQueue starts the oldest QUEUED turn when the session is free. A
// queued turn that fails to start is marked FAILED and the next one is
// tried.
func (a *sessionActor) drainQueue(ctx context.Context) {
	if a.svc.ShuttingDown() {
		return // queued turns stay QUEUED and are drained after restart
	}
	queued, err := a.svc.repos.Turns.QueuedBySessionTx(ctx, a.svc.db.SQL(), a.sessID)
	if err != nil || len(queued) == 0 {
		return
	}
	for _, next := range queued {
		sess, err := a.loadSession(ctx)
		if err != nil || sess.Status == session.Paused || sess.Status.Terminal() || sess.Closed() || a.activeTurn(ctx, sess) != nil {
			return
		}
		var fold []*turn.Turn
		switch {
		case isTaskNotice(next):
			// Every other queued task notification joins it (Claude
			// Code runs the queued commands of the head's mode together).
			for _, q := range queued {
				if q.ID != next.ID && q.Status == turn.Queued && isTaskNotice(q) {
					fold = append(fold, q)
				}
			}
		case isScheduledRun(next):
			// The scheduled jobs that wait together run as one turn,
			// one text each (Claude Code 2.1.358, live).
			for _, q := range queued {
				if q.ID != next.ID && q.Status == turn.Queued && isScheduledRun(q) {
					fold = append(fold, q)
				}
			}
		case wasPutBack(next):
			// A prompt put back runs in a turn of its own
			// (cancel_putback.go).
		case midTurnEligible(next):
			// So does every other queued user prompt (midturn.go).
			for _, q := range queued {
				if q.ID != next.ID && midTurnEligible(q) {
					fold = append(fold, q)
				}
			}
		}
		err = a.startTurnWith(ctx, next, false, fold)
		if err == nil {
			return
		}
		a.svc.log.Warn("queue: start failed", "session", a.sessID, "turn", next.ID, "err", err)
		if cur, gerr := a.svc.repos.Turns.GetTx(ctx, a.svc.db.SQL(), next.ID); gerr == nil && cur.Status == turn.Queued {
			_ = a.finish(ctx, msgFinishTurn{TurnID: next.ID, Status: turn.Failed, Err: err.Error()})
		}
	}
}

func (a *sessionActor) cancelTurn(ctx context.Context, m msgCancelTurn) error {
	tr, err := a.svc.repos.Turns.GetTx(ctx, a.svc.db.SQL(), m.TurnID)
	if err != nil {
		return nil // unknown turn: defensive no-op (service validated)
	}
	switch tr.Status {
	case turn.Pending, turn.Queued, turn.Interrupted:
		// Nothing executes: cancel directly.
		return a.finishTurn(ctx, msgFinishTurn{TurnID: tr.ID, Status: turn.Cancelled, Err: "cancelled"})
	case turn.Running, turn.WaitingForApproval:
		// Ask the worker layer to stop the execution (non-blocking). The
		// agent goroutine observes cancellation and reports
		// msgFinishTurn(CANCELLED); the terminal transition happens
		// exactly once, through this serialization point. When no
		// execution exists any more (inconsistent state), finish now.
		// The commands "Send now" moved to the background during this
		// turn end with it (Claude Code 2.1.345).
		a.svc.stopSendNowMoved(ctx, tr.ID)
		if !a.svc.workers.CancelCause(tr.ID, m.Cause) {
			return a.finishTurn(ctx, msgFinishTurn{TurnID: tr.ID, Status: turn.Cancelled, Err: "cancelled"})
		}
	}
	return nil
}

func (a *sessionActor) attach(ctx context.Context, m msgAttach) (*attachment.Attachment, error) {
	return a.svc.attachClient(ctx, a.sessID, m.ClientID, m.Role)
}

func (a *sessionActor) detach(ctx context.Context, m msgDetach) error {
	_, err := a.svc.repos.Attachments.DetachClientTx(ctx, a.svc.db.SQL(), a.sessID, m.ClientID)
	return err
}

func (a *sessionActor) update(ctx context.Context, m msgUpdateSession) error {
	sess, err := a.loadSession(ctx)
	if err != nil {
		return err
	}
	if m.AutoName {
		if sess.Metadata[session.MetaNameSource] == session.NameSourceUser || (!m.Replace && session.Named(sess.Metadata)) {
			return nil
		}
		merge := map[string]string{session.MetaNameSource: session.NameSourceAuto}
		for k, v := range m.Merge {
			merge[k] = v
		}
		m.SetName, m.Merge = true, merge
	}
	if m.SetName {
		sess.Name = m.Name
	}
	if m.Metadata != nil {
		prev, holder, job := sess.Metadata[session.MetaNameSource], sess.Metadata[session.MetaHubHolder], sess.Metadata[session.MetaShellJob]
		sess.Metadata = m.Metadata
		if _, ok := m.Metadata[session.MetaShellJob]; !ok && job != "" {
			// A shell job session stays one.
			sess.Metadata[session.MetaShellJob] = job
		}
		if _, ok := m.Metadata[session.MetaNameSource]; !ok && prev != "" {
			// name_source is kept by the daemon: a metadata update that
			// does not mention it (a client's stale copy) keeps it.
			sess.Metadata[session.MetaNameSource] = prev
		}
		if _, ok := m.Metadata[session.MetaHubHolder]; !ok && holder != "" {
			// So is hub_holder: only an update that names it changes it.
			sess.Metadata[session.MetaHubHolder] = holder
		}
	}
	if len(m.Merge) > 0 {
		if sess.Metadata == nil {
			sess.Metadata = map[string]string{}
		}
		for k, v := range m.Merge {
			sess.Metadata[k] = v
		}
	}
	if m.SetName {
		// A name set by session.update is the user's (a rename), unlike
		// the one given at creation: clients prefill their rename field
		// only with such a name (feature session_name_source).
		if sess.Metadata == nil {
			sess.Metadata = map[string]string{}
		}
		if _, ok := m.Metadata[session.MetaNameSource]; !ok && !m.AutoName {
			sess.Metadata[session.MetaNameSource] = session.NameSourceUser
		}
	}
	sess.Touch()
	// D12: session.updated carries the name and metadata, so every client
	// sees a rename without re-reading the session.
	metadata := sess.Metadata
	if metadata == nil {
		metadata = map[string]string{}
	}
	_, err = a.svc.events.Commit(ctx, sess.ID, func(tx *sqlTx) error {
		return a.svc.repos.Sessions.UpdateTx(ctx, tx, sess)
	}, evm(event.SessionUpdated, map[string]any{
		"session_id": sess.ID, "status": sess.Status.String(), "name": sess.Name, "metadata": metadata,
	}))
	return err
}

// turnApprovalState moves a RUNNING turn into (or out of) the approval
// window. The transition is a serialized no-op when a cancel raced ahead.
// B1: it emits turn.status_changed (previously it emitted
// turn.completed for a turn that was still running).
func (a *sessionActor) turnApprovalState(ctx context.Context, m msgTurnApprovalState) error {
	tr, err := a.svc.repos.Turns.GetTx(ctx, a.svc.db.SQL(), m.TurnID)
	if err != nil {
		return nil // unknown turn: defensive no-op (hook callers ignore)
	}
	from := tr.Status
	if err := tr.Transition(m.To); err != nil {
		return nil // raced with cancel/finish; serialized no-op
	}
	_, err = a.svc.events.Commit(ctx, tr.SessionID, func(tx *sqlTx) error {
		return a.svc.repos.Turns.UpdateTx(ctx, tx, tr)
	}, turnStatusChangedEvent(tr, from, "approval"))
	return err
}

// pause pauses or resumes the session. B2: resuming goes back to ACTIVE
// only when a turn still occupies the session, IDLE otherwise; resuming
// also starts queued turns.
func (a *sessionActor) pause(ctx context.Context, m msgPauseSession) error {
	sess, err := a.loadSession(ctx)
	if err != nil {
		return err
	}
	evtName := event.SessionPaused
	if m.Resume {
		if sess.Status != session.Paused {
			return fmt.Errorf("%w: session %s is %s, not PAUSED", ErrConflict, sess.ID, sess.Status)
		}
		to := session.Idle
		if a.activeTurn(ctx, sess) != nil {
			to = session.Active
		}
		if err := sess.Transition(to); err != nil {
			return err
		}
		evtName = event.SessionResumed
	} else {
		if err := sess.Transition(session.Paused); err != nil {
			return fmt.Errorf("%w: %v", ErrConflict, err)
		}
	}
	if _, err = a.svc.events.Commit(ctx, sess.ID, func(tx *sqlTx) error {
		return a.svc.repos.Sessions.UpdateTx(ctx, tx, sess)
	}, sessionStatusEvent(sess, evtName)); err != nil {
		return err
	}
	if m.Resume {
		a.drainQueue(ctx)
	}
	return nil
}

// ---- event helpers ----

func turnFinishedEvent(tr *turn.Turn) Event {
	typ := event.TurnCompleted
	switch tr.Status {
	case turn.Failed:
		typ = event.TurnFailed
	case turn.Cancelled:
		typ = event.TurnCancelled
	case turn.Interrupted:
		typ = event.TurnInterrupted
	}
	payload := map[string]any{"turn_id": tr.ID, "session_id": tr.SessionID, "status": tr.Status.String()}
	if tr.Error != "" {
		payload["error"] = tr.Error
	}
	if code, retryable, ok := TurnErrorCode(tr); ok {
		payload["error_code"], payload["retryable"] = code, retryable
	}
	if msg := TurnErrorMessage(tr); msg != "" {
		payload["error_message"] = msg
		// What a print-mode result reports beside the text: Claude
		// Code's apiError, the HTTP status and the body's error.type.
		// error_class is Claude Code's error class (the TUI's
		// placeholder reads it; feature turn_error_class);
		// error_request_id is the failed response's request id
		// (feature turn_error_request_id: print mode's request_id).
		for _, k := range []string{MetaErrorClass, MetaErrorAPI, MetaErrorStatus, MetaErrorType, MetaErrorRequestID, MetaErrorRefusal} {
			if v := tr.Metadata[k]; v != "" {
				payload[k] = v
			}
		}
	}
	if by := tr.Metadata[MetaInterruptedBy]; by != "" {
		payload[MetaInterruptedBy] = by
	}
	if by := tr.Metadata[MetaPromptHook]; by != "" {
		payload[MetaPromptHook] = by
	}
	return evm(typ, payload).WithRecord(turnRecord(tr))
}

func turnStatusChangedEvent(tr *turn.Turn, from turn.Status, reason string) Event {
	payload := map[string]any{
		"turn_id": tr.ID, "session_id": tr.SessionID,
		"from": from.String(), "to": tr.Status.String(),
	}
	if reason != "" {
		payload["reason"] = reason
	}
	return evm(event.TurnStatusChanged, payload).WithRecord(turnRecord(tr))
}

// turnRecord hands a turn event's turn over from memory (PERF-WIRE-11):
// every commit that announces a turn writes it in the same transaction,
// so the turn as held right after the commit is the row turn.get reads.
// It is copied when the commit ends (Commit calls the function then).
func turnRecord(tr *turn.Turn) func() any {
	return func() any {
		cp := *tr
		cp.Metadata = maps.Clone(tr.Metadata)
		return cp
	}
}

func sessionStatusEvent(s *session.Session, typ string) Event {
	// The name rides along so a client never shows a stale one (D12).
	return evm(typ, map[string]any{"session_id": s.ID, "status": s.Status.String(), "name": s.Name})
}

func sessionEventForStatus(st session.Status) string {
	switch st {
	case session.Completed:
		return event.SessionCompleted
	case session.Failed:
		return event.SessionFailed
	case session.Archived:
		return event.SessionArchived
	default:
		return event.SessionUpdated
	}
}

// Ensure the actor kind is referenced (spawn uses this prefix).
var _ = actorruntime.DefaultSupervision
