package application

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/sxh-io/sxh/internal/providers"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
)

// Input sources recorded in turn metadata ("source").
const (
	SourceUser     = "user"
	SourceMonitor  = "monitor"
	SourceMessage  = "message"
	SourceSchedule = "schedule"
	SourceSystem   = "system"
	// SourceSubagent marks a child-agent completion notice entering its
	// parent session.
	SourceSubagent = "subagent"
)

var validSources = map[string]bool{
	SourceUser: true, SourceMonitor: true, SourceMessage: true, SourceSchedule: true, SourceSystem: true,
	SourceSubagent: true, SourceShell: true,
}

// SubmitOptions configures one turn submission.
type SubmitOptions struct {
	SessionID      string
	Input          string
	IdempotencyKey string
	// Queue accepts the input behind the session's active turn (status
	// QUEUED, durable turn.queued) instead of rejecting it with a
	// conflict. Queued turns start in FIFO order when the session frees.
	Queue bool
	// Hold (with Queue) leaves the input QUEUED even when the session is
	// free: the caller queues several inputs and then drains the queue
	// (drainSession), so that they start as one turn (the scheduler's
	// jobs due at the same time).
	Hold bool
	// Source is user (default), monitor, message, schedule or system.
	Source string
	// Meta is copied into the turn metadata (the "source" key is
	// reserved).
	Meta map[string]string
	// Command makes this a command turn (command_turn.go): Input is the
	// line the user typed, "/name args"; the command's prompt reaches
	// the model after the command tags and stays out of the transcript.
	Command *CommandInvocation
	// Blocks, when set, is the input as several text blocks: the model
	// gets one text block each, in one user message (Claude Code's
	// multi-block user messages). Input defaults to the blocks joined by
	// a blank line.
	Blocks []string
	// Images are the images sent with the input (feature image_input):
	// the model gets them as image blocks after the text, in the same
	// user message.
	Images []turn.InputImage
}

// TurnSubmit creates and starts a turn; a busy session rejects it with a
// conflict. Idempotent by key.
func (s *Services) TurnSubmit(ctx context.Context, sessionID, input, idemKey string) (*turn.Turn, error) {
	return s.TurnSubmitWith(ctx, SubmitOptions{SessionID: sessionID, Input: input, IdempotencyKey: idemKey})
}

// EnqueueInput is the internal entry point for inputs that do not come
// from a protocol client (monitors, inter-agent messages, schedules,
// system notices): the turn starts at once when the session is idle and
// is queued otherwise.
func (s *Services) EnqueueInput(ctx context.Context, sessionID, input string, source string, meta map[string]string) (*turn.Turn, error) {
	opts := SubmitOptions{SessionID: sessionID, Input: input, Queue: true, Source: source, Meta: meta}
	var err error
	if opts.Input, err = s.modsReceive(ctx, opts); err != nil { // mods: session.receive
		return nil, err
	}
	return s.TurnSubmitWith(ctx, opts)
}

// TurnSubmitWith submits a turn. The decision between starting, queueing
// and rejecting is made inside the session actor, so concurrent submits
// are serialized and a rejected submission leaves no trace (B5).
func (s *Services) TurnSubmitWith(ctx context.Context, opts SubmitOptions) (*turn.Turn, error) {
	if len(opts.Blocks) > 0 {
		if opts.Command != nil {
			return nil, invalidParams("a command turn takes a single input")
		}
		var keep []string
		for _, b := range opts.Blocks {
			if strings.TrimSpace(b) != "" {
				keep = append(keep, b)
			}
		}
		if opts.Input == "" {
			opts.Input = strings.Join(keep, "\n\n")
		}
		if len(keep) > 1 {
			raw, _ := json.Marshal(keep)
			meta := make(map[string]string, len(opts.Meta)+1)
			for k, v := range opts.Meta {
				meta[k] = v
			}
			meta[turn.MetaInputBlocks] = string(raw)
			opts.Meta = meta
		}
	}
	if len(opts.Images) > 0 {
		raw, _ := json.Marshal(opts.Images)
		meta := make(map[string]string, len(opts.Meta)+1)
		for k, v := range opts.Meta {
			meta[k] = v
		}
		meta[turn.MetaInputImages] = string(raw)
		opts.Meta = meta
		if strings.TrimSpace(opts.Input) == "" {
			// Images alone: the chips are the prompt's text.
			var chips []string
			for i := range opts.Images {
				chips = append(chips, fmt.Sprintf("[Image #%d]", i+1))
			}
			opts.Input = strings.Join(chips, " ")
		}
	}
	if strings.TrimSpace(opts.Input) == "" {
		return nil, fmt.Errorf("turn: input is required")
	}
	if opts.Source == "" {
		opts.Source = SourceUser
	}
	if !validSources[opts.Source] {
		return nil, fmt.Errorf("turn: unknown source %q", opts.Source)
	}
	if opts.Command != nil {
		cm, err := commandMeta(opts.Command)
		if err != nil {
			return nil, err
		}
		meta := make(map[string]string, len(opts.Meta)+len(cm))
		for k, v := range opts.Meta {
			meta[k] = v
		}
		for k, v := range cm {
			meta[k] = v
		}
		// Which of the command's rules hold under
		// allowManagedPermissionRulesOnly is the daemon's own finding,
		// never a caller's.
		delete(meta, turn.MetaCommandTrustedTools)
		// The person's own commands bring no rules under
		// CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG (SetCommandHeld).
		if left := s.withoutHeldTools(ctx, opts.SessionID, opts.Command, cm[turn.MetaCommandAllowedTools]); left != cm[turn.MetaCommandAllowedTools] {
			if left == "" {
				delete(meta, turn.MetaCommandAllowedTools)
				delete(cm, turn.MetaCommandAllowedTools)
			} else {
				meta[turn.MetaCommandAllowedTools], cm[turn.MetaCommandAllowedTools] = left, left
			}
		}
		if trusted := s.trustedCommandTools(ctx, opts.SessionID, opts.Command, cm[turn.MetaCommandAllowedTools]); len(trusted) > 0 {
			meta[turn.MetaCommandTrustedTools] = strings.Join(trusted, "\n")
		}
		opts.Meta = meta
	} else if _, set := opts.Meta[turn.MetaCommandTrustedTools]; set {
		meta := make(map[string]string, len(opts.Meta))
		for k, v := range opts.Meta {
			if k != turn.MetaCommandTrustedTools {
				meta[k] = v
			}
		}
		opts.Meta = meta
	}
	sess, err := s.SessionGet(ctx, opts.SessionID)
	if err != nil {
		return nil, err
	}
	if sess.Status.Terminal() || sess.Status == session.Paused || sess.Closed() {
		return nil, fmt.Errorf("%w: session %s is %s", ErrConflict, sess.ID, sess.Status)
	}
	// No model provider configured (first run): reject before a turn
	// exists instead of starting one that can only fail.
	if ms, err := s.modelSettings(sess); err == nil {
		if u, ok := ms.Provider.(*providers.Unconfigured); ok {
			return nil, fmt.Errorf("%w: %s", ErrConflict, u.Message())
		}
	}
	// Mods: session.start is awaited before the first prompt, and the
	// prompt.submit hooks may rewrite, attach to or drop the prompt.
	if tr, err, done := s.modsPromptSubmit(ctx, sess, opts); done {
		return tr, err
	}
	return s.turnSubmitEnter(ctx, sess, opts)
}

// turnSubmitEnter enters a submission into the session (prompt.submit's
// core): it starts its turn or queues it.
func (s *Services) turnSubmitEnter(ctx context.Context, sess *session.Session, opts SubmitOptions) (*turn.Turn, error) {
	opts.Input = s.withInitialPrompt(ctx, sess, opts)
	res, err := s.askActorWithin(ctx, opts.SessionID, cmdSubmit{opts: opts}, s.turnStartAskTimeout())
	if err != nil {
		return nil, err
	}
	id, _ := res.(string)
	tr, err := s.repos.Turns.GetTx(ctx, s.db.SQL(), id)
	if err == nil && tr.Status == turn.Queued {
		s.watchMessageMove(opts.SessionID) // sendnow.go
	}
	return tr, err
}

// cmdSubmit is the serialized submit decision.
type cmdSubmit struct{ opts SubmitOptions }

func (cmdSubmit) Type() string { return "session/submit" }

func (c cmdSubmit) run(ctx context.Context, a *sessionActor) (any, error) {
	s, opts := a.svc, c.opts
	idemScope := "turn.submit:" + opts.SessionID
	if opts.IdempotencyKey != "" {
		if raw, ok, err := s.repos.Idempotency.GetResultTx(ctx, s.db.SQL(), idemScope, opts.IdempotencyKey); err == nil && ok {
			if tr, err := s.repos.Turns.GetTx(ctx, s.db.SQL(), raw); err == nil {
				return tr.ID, nil
			}
		}
	}
	sess, err := a.loadSession(ctx)
	if err != nil {
		return nil, err
	}
	if sess.Status.Terminal() || sess.Status == session.Paused || sess.Closed() {
		return nil, fmt.Errorf("%w: session %s is %s", ErrConflict, sess.ID, sess.Status)
	}
	queued, err := s.repos.Turns.QueuedBySessionTx(ctx, s.db.SQL(), sess.ID)
	if err != nil {
		return nil, err
	}
	busy := a.activeTurn(ctx, sess)

	tr := turn.New(sess.ID, opts.Input)
	for k, v := range opts.Meta {
		tr.Metadata[k] = v
	}
	tr.Metadata["source"] = opts.Source
	if err := tr.Validate(); err != nil {
		return nil, err
	}
	putIdem := func(tx *sqlTx) error {
		if opts.IdempotencyKey == "" {
			return nil
		}
		return s.repos.Idempotency.PutTx(ctx, tx, idemScope, opts.IdempotencyKey, tr.ID, 24*time.Hour)
	}

	if busy != nil || len(queued) > 0 || (opts.Hold && opts.Queue) {
		if !opts.Queue {
			cur := "queued turns"
			if busy != nil {
				cur = "turn " + busy.ID
			}
			return nil, fmt.Errorf("%w: session %s is busy with %s; submit with queue=true to queue the input", ErrConflict, sess.ID, cur)
		}
		if err := tr.Transition(turn.Queued); err != nil {
			return nil, err
		}
		position := len(queued) + 1
		if _, err := s.events.Commit(ctx, sess.ID, func(tx *sqlTx) error {
			if err := s.repos.Turns.InsertTx(ctx, tx, tr); err != nil {
				return err
			}
			return putIdem(tx)
		}, evm(event.TurnQueued, map[string]any{
			"turn_id": tr.ID, "session_id": sess.ID, "position": position, "source": opts.Source,
		}).WithRecord(turnRecord(tr))); err != nil {
			return nil, err
		}
		if busy == nil && !opts.Hold {
			// Leftover queue on an idle session (e.g. after a restart):
			// start the oldest entry now.
			a.drainQueue(ctx)
		}
		return tr.ID, nil
	}

	// The first turn records the fingerprint of the API key the session
	// began with (keyfp.go).
	fp := s.keyFingerprintToRecord(ctx, sess)
	if err := s.db.WithTx(ctx, func(tx *sqlTx) error {
		if err := s.repos.Turns.InsertTx(ctx, tx, tr); err != nil {
			return err
		}
		if fp != "" {
			// Read the row again (the session may have changed since it
			// was loaded) and bump its version: UpdateTx matches the
			// version the caller moved from.
			cur, err := s.repos.Sessions.GetTx(ctx, tx, sess.ID)
			if err != nil {
				return err
			}
			if cur.Config == nil {
				cur.Config = map[string]string{}
			}
			cur.Config[ConfigAPIKeyFingerprint] = fp
			cur.Touch()
			if err := s.repos.Sessions.UpdateTx(ctx, tx, cur); err != nil {
				return err
			}
		}
		return putIdem(tx)
	}); err != nil {
		return nil, err
	}
	if err := a.startTurn(ctx, tr, false); err != nil {
		return nil, err
	}
	return tr.ID, nil
}

// TurnCancel cancels a turn. PENDING, QUEUED and INTERRUPTED turns are
// cancelled directly; running ones are stopped through the worker layer
// and report CANCELLED shortly after.
func (s *Services) TurnCancel(ctx context.Context, sessionID, turnID string) (*turn.Turn, error) {
	return s.turnCancel(ctx, sessionID, turnID, nil)
}

// turnCancel is TurnCancel with the cancel cause of a running turn.
func (s *Services) turnCancel(ctx context.Context, sessionID, turnID string, cause error) (*turn.Turn, error) {
	tr, err := s.repos.Turns.GetTx(ctx, s.db.SQL(), turnID)
	if err != nil || tr.SessionID != sessionID {
		return nil, ErrNotFound
	}
	if tr.Status.Terminal() {
		return tr, nil
	}
	if _, err := s.askActor(ctx, sessionID, msgCancelTurn{TurnID: turnID, Cause: cause}); err != nil {
		return nil, err
	}
	return s.repos.Turns.GetTx(ctx, s.db.SQL(), turnID)
}

// TurnQueueList lists a session's QUEUED turns, oldest first.
func (s *Services) TurnQueueList(ctx context.Context, sessionID string) ([]*turn.Turn, error) {
	if _, err := s.SessionGet(ctx, sessionID); err != nil {
		return nil, err
	}
	return s.repos.Turns.QueuedBySessionTx(ctx, s.db.SQL(), sessionID)
}

// TurnQueueRemove removes a QUEUED turn from its session's queue (status
// CANCELLED, durable turn.cancelled with reason "dequeued").
func (s *Services) TurnQueueRemove(ctx context.Context, turnID string) (*turn.Turn, error) {
	tr, err := s.repos.Turns.GetTx(ctx, s.db.SQL(), turnID)
	if err != nil {
		return nil, ErrNotFound
	}
	if _, err := s.askActor(ctx, tr.SessionID, cmdDequeue{turnID: turnID}); err != nil {
		return nil, err
	}
	return s.repos.Turns.GetTx(ctx, s.db.SQL(), turnID)
}

type cmdDequeue struct{ turnID string }

func (cmdDequeue) Type() string { return "session/dequeue" }

func (c cmdDequeue) run(ctx context.Context, a *sessionActor) (any, error) {
	tr, err := a.svc.repos.Turns.GetTx(ctx, a.svc.db.SQL(), c.turnID)
	if err != nil {
		return nil, ErrNotFound
	}
	if tr.Status != turn.Queued {
		return nil, fmt.Errorf("%w: turn %s is %s, not QUEUED", ErrConflict, tr.ID, tr.Status)
	}
	return nil, a.finish(ctx, msgFinishTurn{TurnID: tr.ID, Status: turn.Cancelled, Err: "dequeued"})
}

// TurnLookup loads a turn by id without a session (authorization uses it
// to resolve the owning session).
func (s *Services) TurnLookup(ctx context.Context, turnID string) (*turn.Turn, error) {
	tr, err := s.repos.Turns.GetTx(ctx, s.db.SQL(), turnID)
	if err != nil {
		return nil, ErrNotFound
	}
	return tr, nil
}

// drainAllQueues starts queued turns of idle sessions (startup, after
// recovery).
func (s *Services) drainAllQueues(ctx context.Context) {
	ids, err := s.repos.Turns.SessionsWithQueuedTx(ctx, s.db.SQL())
	if err != nil {
		s.log.Warn("queue: list sessions", "err", err)
		return
	}
	for _, id := range ids {
		if _, err := s.askActorWithin(ctx, id, cmdDrain{}, s.turnStartAskTimeout()); err != nil {
			s.log.Warn("queue: drain", "session", id, "err", err)
		}
	}
}

// drainSession starts the oldest queued turn of a session that is free.
func (s *Services) drainSession(ctx context.Context, sessionID string) {
	if _, err := s.askActorWithin(ctx, sessionID, cmdDrain{}, s.turnStartAskTimeout()); err != nil {
		s.log.Warn("queue: drain", "session", sessionID, "err", err)
	}
}

type cmdDrain struct{}

func (cmdDrain) Type() string { return "session/drain" }

func (cmdDrain) run(ctx context.Context, a *sessionActor) (any, error) {
	a.drainQueue(ctx)
	return nil, nil
}
