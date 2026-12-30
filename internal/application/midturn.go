package application

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/goals"
	"github.com/sxh-io/sxh/internal/procs"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/scheduler"
)

// Mid-turn delivery of queued prompts (COMP-31, docs/protocol/turns.md
// "Mid-turn delivery"; Claude Code 2.1.335, composer-keys.md §9). Claude
// Code drains its prompt queue after every tool batch, before the next
// model call, and sends the queued prompts to the model inside the running
// turn. The daemon does the same: at each tool-round boundary after the
// first model call, the running agent turn takes every QUEUED turn of its
// session that is a plain user prompt. Each one ends CANCELLED (error
// "delivered_mid_turn") and becomes a user_message item of the running
// turn {text, delivered: "mid_turn", queued_turn_id}, with message.created,
// turn.cancelled and turn.queued_delivered in one transaction. The model
// sees the text wrapped by agent.MidTurnText.
//
// Task notifications (BG-05, BG-10, AGENT-05; Claude Code 2.1.336 queues
// a finished background shell, a monitor event and a finished background
// agent as mode "task-notification" with priority "next", which the same
// drain takes): a process exit (source system, trigger process_exit), a
// monitor event or end (source monitor) and a subagent completion notice
// (source subagent, trigger task_notification) are taken too. They reach
// the model as their own text (they already say they are automatic
// notices), not wrapped as a message from the user, and their item
// carries "source". A queue drain that starts a task notification takes
// every other queued task notification into the same turn (Claude Code's
// queue processor runs the queued commands of the head's mode together:
// several completions at once are one turn).
//
// The first turn of a goal set while a turn runs (/goal <condition>,
// source system, trigger goal_start) is taken too (Claude Code 2.1.336,
// observed: /goal typed mid-turn queues its "Goal set: <condition>"
// prompt, which the running turn takes at its next tool round; the goal
// is then checked when that turn stops). It reaches the model as its own
// text.
//
// When a queued user prompt starts a turn (the running turn ended, or
// was interrupted), every other queued user prompt joins it (Claude
// Code's queue processor runs the queued prompts together: after Esc two
// queued messages are answered by one turn). They become user_message
// items of the starting turn, after its own prompt, with "delivered":
// "turn_start", and reach the model as plain prompts.
//
// Not taken (they wait for the turn to end, as in Claude Code):
//   - other inputs the daemon queued itself (source message, schedule,
//     system inputs such as a goal continuation);
//   - turns of another kind (compaction, ...);
//   - prompts submitted with delivery "turn_end" (a client marks the
//     prompts its slash commands produce: Claude Code never sends a queued
//     slash command to the model mid-turn);
//   - anything when the turn is being cancelled or the daemon shuts down.
//
// `!` shell input never enters the turn queue (shell.run).

// Turn metadata of mid-turn delivery.
const (
	// MetaDelivery is the turn metadata key set from turn.submit
	// {delivery}. DeliveryTurnEnd keeps a queued prompt out of mid-turn
	// delivery.
	MetaDelivery = "delivery"
	// MetaSubmittedBy is the turn metadata key of the client that sent
	// the prompt (turn.submit sets it to the connection's client id).
	// The prompt's user_message carries it as "client", so that every
	// other client attached to the session can mark the prompt as not
	// its own (several clients on one session is sxh's design; Claude
	// Code has one client per session and no such mark).
	MetaSubmittedBy = "submitted_by"
	DeliveryMidTurn = agent.DeliveredMidTurn
	DeliveryTurnEnd = "turn_end"
	// DeliveryTurnStart marks a queued prompt taken by a turn that
	// started from another queued prompt (the prompts run together).
	DeliveryTurnStart = "turn_start"
	// ErrDeliveredMidTurn is the error of a queued turn whose input a
	// running turn took.
	ErrDeliveredMidTurn = "delivered_mid_turn"
)

// ValidDelivery reports whether v is an accepted turn.submit delivery.
func ValidDelivery(v string) bool { return v == "" || v == DeliveryMidTurn || v == DeliveryTurnEnd }

// RegisterMidTurnPromptHook adds a hook run on the session actor for each
// queued prompt about to be delivered mid-turn (TurnStart.TurnID is the
// queued turn). It plays the part of the turn-start hooks a queued turn
// would have run (Claude Code: UserPromptSubmit): Block ends the queued
// turn CANCELLED ("blocked: <reason>") instead of delivering it;
// AdditionalContext is stored as a context item after the prompt.
func (s *Services) RegisterMidTurnPromptHook(h TurnStartHook) {
	if h == nil {
		return
	}
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.midTurn = append(s.ext.midTurn, h)
}

func (s *Services) runMidTurnPromptHooks(ctx context.Context, t TurnStart) (TurnStartDecision, error) {
	s.ext.mu.RLock()
	hooks := append([]TurnStartHook(nil), s.ext.midTurn...)
	s.ext.mu.RUnlock()
	var out TurnStartDecision
	if len(hooks) == 0 {
		return out, nil
	}
	ctx, cancel := context.WithTimeout(ctx, TurnStartHookTimeout)
	defer cancel()
	var extra []string
	for _, h := range hooks {
		d, err := h(ctx, t)
		if err != nil {
			return TurnStartDecision{}, err
		}
		if d.AdditionalContext != "" {
			extra = append(extra, d.AdditionalContext)
		}
		if d.Block {
			return TurnStartDecision{Block: true, Reason: d.Reason, Hook: d.Hook}, nil
		}
	}
	out.AdditionalContext = strings.Join(extra, "\n\n")
	return out, nil
}

// midTurnEligible reports whether a queued turn is a user's prompt that
// may be delivered to the running turn of its session (also what send
// now raises).
func midTurnEligible(t *turn.Turn) bool {
	if t.Status != turn.Queued || t.Kind() != turn.KindAgent || isCommandTurn(t) {
		return false // a queued command runs alone, after the turn (command_turn.go)
	}
	if src := t.Metadata[turn.MetaSource]; src != SourceUser && src != "" {
		return false
	}
	return t.Metadata[MetaDelivery] != DeliveryTurnEnd
}

// isTaskNotice reports whether a turn's input is a task notification the
// daemon queued itself: a background process exit, a monitor event or
// end, a background subagent's completion notice, or the end of an MCP
// call moved to the background (Claude Code 2.1.358 frames it like the
// others: live, parity run oddend/mcp; a server's result must not read
// as the user's words).
func isTaskNotice(t *turn.Turn) bool {
	if t.Kind() != turn.KindAgent {
		return false
	}
	switch t.Metadata[turn.MetaSource] {
	case SourceMonitor:
		k := t.Metadata[procs.MetaKind]
		return k == procs.KindMonitorEvent || k == procs.KindMonitorEnded
	case SourceSystem:
		return t.Metadata[procs.MetaKind] == procs.KindProcessExit || t.Metadata[procs.MetaKind] == TriggerModsHotReload ||
			t.Metadata[MetaTrigger] == TriggerMCPTask
	case SourceSubagent:
		return t.Metadata[MetaTrigger] == TriggerTaskNotification
	}
	return false
}

// isScheduledRun reports whether a turn is the run of a scheduled job
// (a cron job or a /loop; not a ScheduleWakeup wake-up). The runs that
// wait together start as one turn (Claude Code 2.1.358, live: jobs due
// in the same minute are one request with one text per job).
func isScheduledRun(t *turn.Turn) bool {
	return t.Kind() == turn.KindAgent && t.Metadata[turn.MetaSource] == SourceSchedule &&
		t.Metadata[scheduler.MetaKind] == scheduler.KindScheduled
}

// isGoalStart reports whether a turn is the first turn of a goal
// (/goal <condition>; internal/goals).
func isGoalStart(t *turn.Turn) bool {
	return t.Kind() == turn.KindAgent && t.Metadata[turn.MetaSource] == SourceSystem &&
		t.Metadata[MetaTrigger] == goalStartTrigger
}

// goalStartTrigger is goals.KindGoalStart (the goal's first turn).
const goalStartTrigger = "goal_start"

// midTurnFoldable reports whether a queued turn is taken by the running
// turn at a tool-round boundary: a user's prompt, a command sent now, a
// task notification or a goal's first turn.
func midTurnFoldable(t *turn.Turn) bool {
	return midTurnEligible(t) || sendNowCommand(t) || t.Status == turn.Queued && (isTaskNotice(t) || isGoalStart(t))
}

// sendNowCommand reports a queued command turn (a custom command or a
// skill) submitted with delivery "mid_turn": the user sent it now
// (Ctrl+X Ctrl+S), and Claude Code 2.1.341 delivers it into the running
// turn at its next tool round (live, 2026-12-11). It never joins a turn
// that starts from another queued prompt.
func sendNowCommand(t *turn.Turn) bool {
	if t.Status != turn.Queued || t.Kind() != turn.KindAgent || !isCommandTurn(t) {
		return false
	}
	if src := t.Metadata[turn.MetaSource]; src != SourceUser && src != "" {
		return false
	}
	return t.Metadata[MetaDelivery] == DeliveryMidTurn
}

// sendNowRaisable reports a queued turn send now raises: a user's prompt
// or a command sent now.
func sendNowRaisable(t *turn.Turn) bool { return midTurnEligible(t) || sendNowCommand(t) }

// foldedCommand builds the items and the model message of a command turn
// taken mid-turn into turnID: the command line (user_message {text,
// slash_command, delivered: "mid_turn", queued_turn_id}), its prompt and
// any stacked commands (context items), and one user message of the
// command tags and the prompts, as at the start of a command turn and as
// Claude Code sends it (no "sent while you were working" frame).
func foldedCommand(sessionID, turnID string, q *turn.Turn) ([]*conversation.Item, providers.Message, error) {
	c := *q
	c.Metadata = copyMeta(q.Metadata)
	extra := map[string]any{"delivered": DeliveryMidTurn, "queued_turn_id": q.ID}
	user, prompt, more, err := commandItemsIn(&c, turnID, extra)
	if err != nil {
		return nil, providers.Message{}, err
	}
	name, args, _ := q.Command()
	items := []*conversation.Item{user}
	blocks := []providers.ContentBlock{providers.TextBlock{Text: agent.CommandText(name, args)}}
	add := func(it *conversation.Item) {
		var v struct {
			Text   string `json:"text"`
			Source string `json:"source"`
		}
		if it == nil || it.Decode(&v) != nil || v.Text == "" {
			return
		}
		items = append(items, it)
		if v.Source == agent.ContextSourceCommand {
			// The tags and the prompt are joined with a newline, as in
			// agent.History.
			if n := len(blocks) - 1; n >= 0 {
				if tb, ok := blocks[n].(providers.TextBlock); ok && !strings.HasSuffix(tb.Text, "\n") {
					tb.Text += "\n"
					blocks[n] = tb
				}
			}
		}
		blocks = append(blocks, providers.TextBlock{Text: v.Text})
	}
	add(prompt)
	for _, it := range more {
		add(it)
	}
	return items, providers.Message{Role: providers.RoleUser, Blocks: blocks}, nil
}

// foldedItem builds the user_message item and the model message of a
// queued input taken into turn turnID (delivered: DeliveryMidTurn at a
// tool round, DeliveryTurnStart when it joins a starting turn). A user's
// prompt taken mid-turn is wrapped as a message sent while the model was
// working; one joining a starting turn goes as it is; a task
// notification or a goal's first turn goes as its own text (a background
// task's <task-notification> in Claude Code's system notification frame)
// and its item records its source.
func foldedItem(sessionID, turnID string, q *turn.Turn, delivered string, att *mentionRead) (*conversation.Item, providers.Message, error) {
	content := map[string]any{"text": q.Input, "delivered": delivered, "queued_turn_id": q.ID}
	if by := q.Metadata[MetaSubmittedBy]; by != "" {
		content["client"] = by
	}
	images := takeInputImages(q)
	// What the prompt's "@" mentions name (mentions.go), before its text,
	// all in the one user message (agent.History reads it back alike).
	att.store(content)
	pre := att.foldedBlocks()
	if len(images) > 0 {
		content["images"] = images
	}
	if cond := q.Metadata[goals.MetaCondition]; isGoalStart(q) && delivered == DeliveryMidTurn && cond != "" {
		// A goal set while a turn ran: the running turn takes its
		// "Goal set: <condition>" as a message the user sent meanwhile
		// (Claude Code 2.1.351, captures cc-2.1.351/r3-tui 21). The item
		// keeps source and trigger for the transcript's row.
		text := goals.GoalSetText(cond)
		content["text"], content["source"], content["trigger"] = text, q.Metadata[turn.MetaSource], goalStartTrigger
		raw, _ := json.Marshal(content)
		item, err := conversation.New(sessionID, turnID, conversation.UserMessage, raw)
		if err != nil {
			return nil, providers.Message{}, err
		}
		msg := agent.MidTurnMessage(text)
		msg.Blocks = append(pre, msg.Blocks...)
		return item, msg, nil
	}
	notice := isTaskNotice(q) || isGoalStart(q)
	if notice {
		content["source"] = q.Metadata[turn.MetaSource]
		if isGoalStart(q) {
			content["trigger"] = goalStartTrigger
		}
	}
	if isScheduledRun(q) {
		// A job that starts with another: its prompt as it is, and what
		// started it for the transcript's row.
		content["source"], content["kind"] = SourceSchedule, scheduler.KindScheduled
		if id := q.Metadata[scheduler.MetaScheduleID]; id != "" {
			content["schedule_id"] = id
		}
	}
	raw, _ := json.Marshal(content)
	item, err := conversation.New(sessionID, turnID, conversation.UserMessage, raw)
	if err != nil {
		return nil, providers.Message{}, err
	}
	if notice || delivered != DeliveryMidTurn {
		text := q.Input
		if isTaskNotice(q) && agent.IsTaskNotification(text) {
			text = agent.TaskNotificationText(text)
		}
		blocks := append(pre, providers.TextBlock{Text: text})
		if bs := q.InputBlocks(); len(bs) > 1 {
			// A goal's first turn joining a starting turn: its blocks.
			content["blocks"] = bs
			blocks = pre
			for _, b := range bs {
				blocks = append(blocks, providers.TextBlock{Text: b})
			}
		}
		blocks = append(blocks, imageBlocks(images)...)
		if !notice {
			for _, im := range images {
				if im.Path != "" {
					blocks = append(blocks, providers.TextBlock{Text: agent.InputImageSource(im.Path, im.Error)})
				}
			}
		}
		return item, providers.Message{Role: providers.RoleUser, Blocks: blocks}, nil
	}
	msg := agent.MidTurnMessage(q.Input)
	msg.Blocks = append(append(pre, msg.Blocks...), imageBlocks(images)...)
	return item, msg, nil
}

// joinedAsLine marks a folded user_message item whose text continues
// the prompt before it on a new line (agent.JoinedLine).
func joinedAsLine(content json.RawMessage) json.RawMessage {
	var m map[string]any
	if json.Unmarshal(content, &m) != nil {
		return content
	}
	m["joined"] = agent.JoinedLine
	out, err := json.Marshal(m)
	if err != nil {
		return content
	}
	return out
}

// imageBlocks are the provider blocks of an input's images.
func imageBlocks(images []turn.InputImage) []providers.ContentBlock {
	var out []providers.ContentBlock
	for _, im := range images {
		out = append(out, agent.InputImageBlock(im.MediaType, im.Data, im.Error))
	}
	return out
}

// foldDelivered marks a queued turn taken into turnID and returns the
// events of its delivery (after its message.created).
func foldDelivered(sessionID, turnID string, q *turn.Turn, item *conversation.Item, iteration int, delivered string) []Event {
	q.Error = ErrDeliveredMidTurn
	q.Metadata["delivered_to"] = turnID
	payload := map[string]any{
		"session_id": sessionID, "turn_id": turnID, "queued_turn_id": q.ID, "item_id": item.ID,
		"input": q.Input, "iteration": iteration, "delivered": delivered,
	}
	if src := q.Metadata[turn.MetaSource]; src != "" {
		payload["source"] = src
	}
	return []Event{turnFinishedEvent(q), evm(event.TurnQueuedDelivered, payload)}
}

// midTurnAskTimeout bounds the boundary's ask to the session actor
// beyond the prompt hooks: a busy actor only delays delivery to a later
// boundary (or the turn's end), it never stalls the turn for long.
const midTurnAskTimeout = 5 * time.Second

// midTurnBoundary is the core AtToolRoundBoundary hook (after steering):
// it hands the session's eligible queued prompts to the running turn.
func (s *Services) midTurnBoundary(ctx context.Context, cs *agent.CallState) ([]providers.Message, error) {
	if cs.Iteration < 2 || ctx.Err() != nil || s.ShuttingDown() {
		return nil, nil // iteration 1: the turn's own prompt was just sent
	}
	queued, err := s.repos.Turns.QueuedBySessionTx(ctx, s.db.SQL(), cs.SessionID)
	if err != nil {
		s.log.Warn("midturn: list queued", "session", cs.SessionID, "err", err)
		return nil, nil
	}
	var foldable []*turn.Turn
	for _, q := range queued {
		if midTurnFoldable(q) {
			foldable = append(foldable, q)
		}
	}
	if len(foldable) == 0 {
		return nil, nil
	}
	if deliver := s.messagesBefore.Load(); deliver != nil {
		// Queued input and the messages of agents are read in the order
		// they came (2.1.354: an agent's message before the notice that
		// it finished).
		var out []providers.Message
		for _, q := range foldable {
			msgs, err := (*deliver)(ctx, cs.SessionID, cs.TurnID, cs.Iteration, q.CreatedAt)
			if err != nil {
				return out, err
			}
			out = append(out, msgs...)
			msgs, err = s.takeMidTurn(ctx, cs, q.ID)
			if err != nil {
				return out, nil
			}
			out = append(out, msgs...)
		}
		return out, nil
	}
	out, err := s.takeMidTurn(ctx, cs, "")
	if err != nil {
		return nil, nil // they stay queued: a later boundary or the turn's end
	}
	return out, nil
}

// takeMidTurn hands the queued prompts, or only the prompt only, to the
// running turn; a failure is logged.
func (s *Services) takeMidTurn(ctx context.Context, cs *agent.CallState, only string) ([]providers.Message, error) {
	s.ext.mu.RLock()
	hooked := len(s.ext.midTurn) > 0
	s.ext.mu.RUnlock()
	timeout := midTurnAskTimeout
	if hooked {
		timeout += TurnStartHookTimeout
	}
	res, err := s.askActorWithin(ctx, cs.SessionID, cmdMidTurn{turnID: cs.TurnID, iteration: cs.Iteration, workspace: cs.WorkspacePath, only: only}, timeout)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("midturn: deliver queued prompts", "session", cs.SessionID, "turn", cs.TurnID, "err", err)
		}
		return nil, err
	}
	out, _ := res.([]providers.Message)
	if len(out) > 0 {
		s.slow.drop(cs.SessionID)
	}
	return out, nil
}

// cmdMidTurn takes the eligible queued prompts into a running turn, on
// the session actor (serialized with submits, turn.queue.remove and the
// queue drain).
type cmdMidTurn struct {
	turnID    string
	iteration int
	workspace string
	only      string // take just this queued turn
}

func (cmdMidTurn) Type() string { return "session/mid-turn" }

func (c cmdMidTurn) run(ctx context.Context, a *sessionActor) (any, error) {
	s := a.svc
	if s.ShuttingDown() {
		return nil, nil
	}
	tr, err := s.repos.Turns.GetTx(ctx, s.db.SQL(), c.turnID)
	if err != nil || tr.SessionID != a.sessID || tr.Status != turn.Running || tr.Kind() != turn.KindAgent {
		return nil, nil
	}
	sess, err := a.loadSession(ctx)
	if err != nil || sess.CurrentTurnID != tr.ID || sess.Status == session.Paused || sess.Status.Terminal() {
		return nil, nil
	}
	queued, err := s.repos.Turns.QueuedBySessionTx(ctx, s.db.SQL(), a.sessID)
	if err != nil {
		return nil, err
	}
	var (
		msgs        []providers.Message
		items       []*conversation.Item
		ended       []*turn.Turn
		evs         []Event
		reject      []msgFinishTurn
		runningMeta bool // the running turn took a command's allowedTools rules
	)
	for _, q := range queued {
		if !midTurnFoldable(q) || c.only != "" && q.ID != c.only {
			continue
		}
		dec, herr := s.runMidTurnPromptHooks(ctx, TurnStart{
			SessionID: a.sessID, TurnID: q.ID, WorkspacePath: c.workspace,
			Input: q.Input, Source: q.Metadata[turn.MetaSource], Meta: q.Metadata,
		})
		switch {
		case herr != nil:
			reject = append(reject, msgFinishTurn{TurnID: q.ID, Status: turn.Failed, Err: "turn start hook: " + herr.Error(), Code: ErrCodeHook})
			continue
		case dec.Block:
			reason := dec.Reason
			if reason == "" {
				reason = "blocked by a turn-start hook"
			}
			if err := a.leavePromptHook(ctx, q, dec, nil); err != nil {
				s.log.Warn("prompt hook: notice", "turn", q.ID, "err", err)
			}
			reject = append(reject, msgFinishTurn{TurnID: q.ID, Status: turn.Cancelled, Err: "blocked: " + reason, PromptHook: dec.hookKind()})
			continue
		}
		command := sendNowCommand(q)
		if err := q.Transition(turn.Cancelled); err != nil {
			continue
		}
		var (
			item  *conversation.Item
			msg   providers.Message
			saved string // the files of its images (D347-24)
		)
		if command {
			// A command sent now: its line, prompt and allowedTools
			// rules join the running turn.
			cmdItems, m, err := foldedCommand(a.sessID, tr.ID, q)
			if err != nil {
				return nil, err
			}
			item, msg = cmdItems[0], m
			for _, it := range cmdItems {
				items = append(items, it)
				evs = append(evs, evm(event.MessageCreated, map[string]any{"item_id": it.ID, "turn_id": tr.ID, "type": string(it.Type)}))
			}
			if rules := q.CommandAllowedTools(); len(rules) > 0 {
				if tr.Metadata == nil {
					tr.Metadata = map[string]string{}
				}
				tr.Metadata[turn.MetaCommandAllowedTools] = strings.Join(append(tr.CommandAllowedTools(), rules...), "\n")
				// The rules that hold under
				// allowManagedPermissionRulesOnly stay the trusted ones
				// of each command.
				if trusted := append(tr.CommandTrustedTools(), q.CommandTrustedTools()...); len(trusted) > 0 {
					tr.Metadata[turn.MetaCommandTrustedTools] = strings.Join(trusted, "\n")
				}
				runningMeta = true
			}
		} else {
			var err error
			s.saveInputImages(ctx, sess, q, true)
			saved = agent.ImagesSavedNote(inputImagePaths(q))
			item, msg, err = foldedItem(a.sessID, tr.ID, q, DeliveryMidTurn, s.mentionAttachments(ctx, sess, q))
			if err != nil {
				return nil, err
			}
			items = append(items, item)
			evs = append(evs, evm(event.MessageCreated, map[string]any{"item_id": item.ID, "turn_id": tr.ID, "type": string(item.Type)}))
		}
		if dec.AdditionalContext != "" {
			ci, err := contextItemFor(a.sessID, tr.ID, dec.AdditionalContext)
			if err != nil {
				return nil, err
			}
			items = append(items, ci)
			evs = append(evs, evm(event.MessageCreated, map[string]any{"item_id": ci.ID, "turn_id": tr.ID, "type": string(ci.Type)}))
			msg.Blocks = append(msg.Blocks, providers.TextBlock{Text: dec.AdditionalContext})
		}
		ended = append(ended, q)
		evs = append(evs, foldDelivered(a.sessID, tr.ID, q, item, c.iteration, DeliveryMidTurn)...)
		msgs = append(msgs, msg)
		if saved != "" {
			msgs = append(msgs, providers.Message{Role: providers.RoleSystem, Blocks: []providers.ContentBlock{providers.TextBlock{Text: saved}}})
		}
	}
	if len(ended) > 0 {
		if _, err := s.events.Commit(ctx, a.sessID, func(tx *sqlTx) error {
			for _, q := range ended {
				if err := s.repos.Turns.UpdateTx(ctx, tx, q); err != nil {
					return err
				}
			}
			if runningMeta {
				if err := s.repos.Turns.UpdateTx(ctx, tx, tr); err != nil {
					return err
				}
			}
			for _, it := range items {
				if err := s.repos.Items.AppendTx(ctx, tx, it); err != nil {
					return err
				}
			}
			return nil
		}, evs...); err != nil {
			return nil, err
		}
		s.setPhase(agent.TurnInfo{SessionID: a.sessID, TurnID: tr.ID}, func(p *livePhase) {
			for _, q := range ended {
				p.took = append(p.took, q.ID)
			}
		})
	}
	for _, m := range reject {
		if err := a.finish(ctx, m); err != nil {
			s.log.Warn("midturn: end blocked prompt", "session", a.sessID, "turn", m.TurnID, "err", err)
		}
	}
	return msgs, nil
}

// inputImagePaths are the files the images of t's input were saved to.
func inputImagePaths(t *turn.Turn) []string {
	var out []string
	for _, im := range t.InputImages() {
		if im.Path != "" && im.Error == "" {
			out = append(out, im.Path)
		}
	}
	return out
}
