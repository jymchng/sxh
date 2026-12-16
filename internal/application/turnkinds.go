package application

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// Turn kinds (BE-B). A turn whose metadata names a kind (turn.MetaKind)
// is not an agent turn: it contributes no user_message, runs no
// turn-start (prompt) hooks, and its execution is the TurnRunner
// registered for the kind instead of the agent loop. Compaction is the
// first such kind.

// TurnRun describes a turn of a registered kind handed to its runner.
type TurnRun struct {
	SessionID     string
	TurnID        string
	WorkspacePath string
	Input         string
	// Meta is a copy of the turn metadata (kind, source and the kind's
	// own parameters).
	Meta map[string]string
	// Settings are the session's model settings when the turn started.
	Settings agent.ModelSettings
}

// TurnRunner executes a turn of a registered kind on a worker
// goroutine. The returned text becomes the turn result; an error fails
// the turn; ctx is cancelled by turn.cancel (the turn ends CANCELLED) and
// by daemon shutdown (INTERRUPTED). The runner commits its own durable
// state through the event service.
type TurnRunner func(ctx context.Context, run TurnRun) (result string, err error)

// RegisterTurnRunner installs the runner of a turn kind (Module.Init).
// Registering a kind again replaces its runner.
func (s *Services) RegisterTurnRunner(kind string, r TurnRunner) {
	if kind == "" || r == nil {
		return
	}
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	if s.ext.runners == nil {
		s.ext.runners = map[string]TurnRunner{}
	}
	s.ext.runners[kind] = r
}

func (s *Services) turnRunner(kind string) TurnRunner {
	s.ext.mu.RLock()
	defer s.ext.mu.RUnlock()
	return s.ext.runners[kind]
}

// KindTurnOptions describes a turn of a registered kind.
type KindTurnOptions struct {
	SessionID string
	Kind      string
	// Input is the turn's input text (shown in turn listings; required).
	Input          string
	IdempotencyKey string
	// Meta is copied into the turn metadata (kind and source are set by
	// SubmitKindTurn).
	Meta map[string]string
	// Check, when set, runs inside the session actor right before the turn
	// is created; an error rejects the submission (e.g. nothing to do).
	Check func(ctx context.Context) error
}

// ErrSessionBusy builds the conflict a kind turn gets on a busy session:
// -32002 "session_busy" with data {turn_id}.
func ErrSessionBusy(turnID string) error {
	return NewCodedError(codeConflict, "session_busy", map[string]any{"turn_id": turnID})
}

// codeConflict is the protocol's conflict code (-32002).
const codeConflict = -32002

// SubmitKindTurn creates and starts a turn of a registered kind. It never
// queues: a session with an active or queued turn rejects it with
// ErrSessionBusy. Idempotent by key (scope "turn.<kind>:<session>").
func (s *Services) SubmitKindTurn(ctx context.Context, opts KindTurnOptions) (*turn.Turn, error) {
	if opts.Kind == "" || opts.Kind == turn.KindAgent {
		return nil, fmt.Errorf("turn: a kind is required")
	}
	if s.turnRunner(opts.Kind) == nil {
		return nil, fmt.Errorf("turn: no runner for turn kind %q", opts.Kind)
	}
	if strings.TrimSpace(opts.Input) == "" {
		return nil, fmt.Errorf("turn: input is required")
	}
	sess, err := s.SessionGet(ctx, opts.SessionID)
	if err != nil {
		return nil, err
	}
	if sess.Status.Terminal() || sess.Status == session.Paused {
		return nil, fmt.Errorf("%w: session %s is %s", ErrConflict, sess.ID, sess.Status)
	}
	res, err := s.askActor(ctx, opts.SessionID, cmdKindSubmit{opts: opts})
	if err != nil {
		return nil, err
	}
	id, _ := res.(string)
	return s.repos.Turns.GetTx(ctx, s.db.SQL(), id)
}

type cmdKindSubmit struct{ opts KindTurnOptions }

func (cmdKindSubmit) Type() string { return "session/submit-kind" }

func (c cmdKindSubmit) run(ctx context.Context, a *sessionActor) (any, error) {
	s, opts := a.svc, c.opts
	idemScope := "turn." + opts.Kind + ":" + opts.SessionID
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
	if sess.Status.Terminal() || sess.Status == session.Paused {
		return nil, fmt.Errorf("%w: session %s is %s", ErrConflict, sess.ID, sess.Status)
	}
	if cur := a.activeTurn(ctx, sess); cur != nil {
		return nil, ErrSessionBusy(cur.ID)
	}
	if queued, err := s.repos.Turns.QueuedBySessionTx(ctx, s.db.SQL(), sess.ID); err != nil {
		return nil, err
	} else if len(queued) > 0 {
		return nil, ErrSessionBusy(queued[0].ID)
	}
	if opts.Check != nil {
		if err := opts.Check(ctx); err != nil {
			return nil, err
		}
	}
	tr := turn.New(sess.ID, opts.Input)
	for k, v := range opts.Meta {
		tr.Metadata[k] = v
	}
	tr.Metadata[turn.MetaKind] = opts.Kind
	tr.Metadata[turn.MetaSource] = SourceUser
	if err := tr.Validate(); err != nil {
		return nil, err
	}
	if err := s.db.WithTx(ctx, func(tx *sqlTx) error {
		if err := s.repos.Turns.InsertTx(ctx, tx, tr); err != nil {
			return err
		}
		if opts.IdempotencyKey == "" {
			return nil
		}
		return s.repos.Idempotency.PutTx(ctx, tx, idemScope, opts.IdempotencyKey, tr.ID, 24*time.Hour)
	}); err != nil {
		return nil, err
	}
	if err := a.startTurn(ctx, tr, false); err != nil {
		return nil, err
	}
	return tr.ID, nil
}

// ---- module access for the history area ----

// Artifacts exposes the artifact store (artifact.get, file snapshots).
func (s *Services) Artifacts() ArtsX { return s.arts }

// ModelSettings resolves the provider, model, system prompt and effort
// the session's next model call would use.
func (s *Services) ModelSettings(ctx context.Context, sessionID string) (agent.ModelSettings, error) {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return agent.ModelSettings{}, err
	}
	return s.modelSettings(sess)
}

// PreviewRequest assembles the request the session's next model call
// would send (system prompt with attributed sections, offered tools,
// history through the loop's history views) without calling the model or
// running any per-call hook. Context accounting and side queries use it.
//
// The preview is kept in the session's SessionState and built again only
// when one of its inputs changed (PERF-DMN-10, promptstate.go).
func (s *Services) PreviewRequest(ctx context.Context, sessionID string) (*agent.Preview, error) {
	// One preview is one call's worth of hooks (PERF-DMN-11).
	ctx = withLocalScope(ctx, sessionID)
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if noPromptCache(ctx) {
		return s.buildPreview(ctx, sess)
	}
	key, ok := s.promptKey(ctx, sess)
	st := s.sessionState(sessionID)
	if ok {
		if p := st.cachedPreview(key); p != nil {
			promptHits.Add(1)
			if VerifyPromptState() {
				fresh, err := s.buildPreview(ctx, sess)
				if again, ok := s.promptKey(ctx, sess); err == nil && ok && again == key && !SamePreview(p, fresh) {
					PromptStateMismatch("request preview", sessionID, previewView(p), previewView(fresh))
				}
			}
			return clonePreview(p), nil
		}
	}
	promptMisses.Add(1)
	p, err := s.buildPreview(ctx, sess)
	if err != nil || !ok {
		return p, err
	}
	// Kept only when nothing changed while it was built.
	if again, ok := s.promptKey(ctx, sess); ok && again == key {
		st.storePreview(key, p)
		return clonePreview(p), nil
	}
	return p, nil
}

// buildPreview assembles a session's request preview from scratch.
func (s *Services) buildPreview(ctx context.Context, sess *session.Session) (*agent.Preview, error) {
	initial, err := s.modelSettings(sess)
	if err != nil {
		return nil, err
	}
	loop, err := s.newLoop(sess, sess.CurrentTurnID, initial, nil)
	if err != nil {
		return nil, err
	}
	return loop.Preview(ctx, agent.TurnRequest{
		SessionID: sess.ID, TurnID: sess.CurrentTurnID, WorkspacePath: sess.WorkspacePath,
		Model: initial.Model, SystemPrompt: initial.System, Effort: initial.Effort,
	})
}

// HistoryMessages maps conversation items to provider messages with every
// registered ItemMapper, as the agent loop does.
func (s *Services) HistoryMessages(items []conversation.Item) []providers.Message {
	return agent.HistoryToMessagesWith(items, s.loopHooks().ItemMappers)
}

// ---- session snapshot seam ----

// SessionSnapshotter is implemented by modules that contribute fields to
// session.snapshot (pending_interactions, latest_todos, usage_totals,
// processes, ...). Returned keys are merged into the snapshot result;
// absent data must be absent (nil map or missing key), never invented.
// It is satisfied structurally: modules need not import anything.
type SessionSnapshotter interface {
	SessionSnapshot(ctx context.Context, sessionID string) (map[string]any, error)
}

// SnapshotContributions collects the session.snapshot fields of every
// module implementing SessionSnapshotter, in module order. A module that
// fails is skipped (and logged): the snapshot stays usable.
func (s *Services) SnapshotContributions(ctx context.Context, sessionID string) map[string]any {
	out := map[string]any{}
	for _, m := range s.moduleList() {
		sn, ok := m.(SessionSnapshotter)
		if !ok {
			continue
		}
		fields, err := sn.SessionSnapshot(ctx, sessionID)
		if err != nil {
			s.log.Warn("snapshot: module failed", "module", m.Name(), "session", sessionID, "err", err)
			continue
		}
		for k, v := range fields {
			if _, taken := out[k]; !taken && v != nil {
				out[k] = v
			}
		}
	}
	return out
}

// kindStartedFields adds the kind of a non-agent turn to turn.started.
func kindStartedFields(tr *turn.Turn, started map[string]any) {
	if k := tr.Kind(); k != turn.KindAgent {
		started["kind"] = k
	}
}

var _ = event.TurnStarted
