package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sxh-io/sxh/internal/actor/message"
	actorruntime "github.com/sxh-io/sxh/internal/actor/runtime"
	"github.com/sxh-io/sxh/internal/domain"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	eventspkg "github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/events/replay"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/workers"
	"github.com/sxh-io/sxh/internal/workspace"
)

// ErrNotFound is surfaced as protocol not-found.
var ErrNotFound = errors.New("application: not found")

// ErrConflict surfaces invalid state transitions and authorization limits.
var ErrConflict = errors.New("application: conflict")

// Services is the assembled control plane.
type Services struct {
	// unsaved: the ids NoPersistence answered true for.
	unsaved sync.Map
	// codeMode is the Code Mode module (codemode.go).
	codeMode *codeModeModule
	// describer returns skill descriptions for the session title
	// request (SetCommandDescriber).
	describerMu sync.Mutex
	describer   CommandDescriber
	// commandTrust: see SetCommandTrust (command_turn.go); guarded by
	// describerMu.
	commandTrust CommandTrustFunc
	// commandHeld: see SetCommandHeld (command_turn.go).
	commandHeld CommandHeldFunc
	// slow are the sessions whose model is to hear of a slow command.
	slow slowCommands
	// messagesBefore delivers the messages of other agents sent to a
	// running turn before a moment (the agents module's).
	messagesBefore atomic.Pointer[func(ctx context.Context, sessionID, turnID string, round int, before time.Time) ([]providers.Message, error)]

	cfg Config
	// states are the live sessions' runtime states (sessionstate.go).
	states sessionStates
	// keys is the store of `sxh auth set` (keys.go); keyEnvMu guards
	// carriedKeyEnv, the variables restarts carried from their callers;
	// reloadConfig reads the settings files as a successor would.
	keys          *keyStore
	keyEnvMu      sync.Mutex
	carriedKeyEnv map[string]bool
	// sessKeys holds the launching shells' key variables per session
	// (sessionkeys.go, OWN-100), in memory only.
	sessKeys     sessionKeyStore
	reloadConfig func() (Config, error)

	log      LoggerX
	metrics  MetricsX
	db       DBX
	repos    ReposX
	engine   EngineX
	bus      BusX
	dispatch DispatcherX
	events   *EventService
	provReg  ProvRegX
	workers  *workers.Manager
	perms    PermsX
	arts     ArtsX

	toolTimeout    time.Duration
	shellTimeout   time.Duration
	maxOutputBytes int
	maxIterations  uint64
	// retryPolicy is the model-request retry schedule.
	retryPolicy *providers.RetryPolicy
	// netEnvs builds the per-session environments of the daemon's own
	// requests (netenv.go).
	netEnvs *netEnvs

	start    time.Time
	boot     bootPhase // two-phase start: Open, then Start (daemon.go)
	shutdown atomic.Bool
	// handover is set by PrepareHandover: the daemon is handing over to
	// a successor (planned restart), so Close suspends running turns
	// and leaves background shells running for it (ARCH-18, ARCH-19).
	handover atomic.Bool
	// resumes lists the turns Recover keeps for resumeTurns;
	// resumeSessions their sessions (resume.go).
	resumes        []resumeEntry
	resumeSessions map[string]bool
	// respawnDelay is daemon.workers.respawnDelay; respawning holds the
	// sessions whose crashed turn waits for it (resume.go).
	respawnDelay time.Duration
	respawnMu    sync.Mutex
	respawning   map[string]bool
	// shutdownCh is closed (once) by Shutdown so the daemon main loop can
	// stop gracefully on runtime.shutdown (B17).
	shutdownCh   chan struct{}
	shutdownOnce sync.Once

	// Extension seams (see extensions.go and modules.go).
	ext extensions

	// execCtx is the daemon-scoped execution context: jobs live on it, not
	// on the protocol request that submitted them. It is cancelled by
	// Close (shutdown) only; per-execution cancellation goes through the
	// worker manager.
	execCtx    context.Context
	execCancel context.CancelCauseFunc
	// dispCancel stops the outbox dispatcher (Close).
	dispCancel context.CancelFunc
	// planSlugMu guards planSlugs, the plan slugs drawn by this daemon
	// (plan_slug.go).
	planSlugMu sync.Mutex
	planSlugs  map[string]string
}

// Accessors used by the server layer.
func (s *Services) Providers() ProvRegX       { return s.provReg }
func (s *Services) Logger() LoggerX           { return s.log }
func (s *Services) Metrics() MetricsX         { return s.metrics }
func (s *Services) Engine() EngineX           { return s.engine }
func (s *Services) Bus() BusX                 { return s.bus }
func (s *Services) Dispatcher() DispatcherX   { return s.dispatch }
func (s *Services) Workers() *workers.Manager { return s.workers }
func (s *Services) Perms() PermsX             { return s.perms }
func (s *Services) Uptime() time.Duration     { return time.Since(s.start) }
func (s *Services) ShuttingDown() bool        { return s.shutdown.Load() }

// Shutdown marks the daemon as shutting down: new protocol requests are
// rejected and ShutdownRequested fires. Close performs the actual
// teardown.
func (s *Services) Shutdown() {
	s.shutdown.Store(true)
	s.shutdownOnce.Do(func() {
		if s.shutdownCh != nil {
			close(s.shutdownCh)
		}
	})
}

// ShutdownRequested is closed once Shutdown has been called (for example
// by runtime.shutdown); the daemon's main loop selects on it next to OS
// signals and then runs the graceful-close sequence (B17).
func (s *Services) ShutdownRequested() <-chan struct{} { return s.shutdownCh }
func (s *Services) EventStore() eventStoreX            { return s.repos.EventStore }
func (s *Services) OutboxStats(ctx context.Context) (outboxStatsX, error) {
	return s.repos.Outbox.Stats(ctx)
}

// SessionCreate creates a primary session (idempotent by key).
func (s *Services) SessionCreate(ctx context.Context, name, workspacePath, idemKey string) (*session.Session, error) {
	return s.SessionCreateWith(ctx, CreateOptions{Name: name, WorkspacePath: workspacePath, IdempotencyKey: idemKey})
}

// CreateOptions configures SessionCreateWith.
type CreateOptions struct {
	Name           string
	WorkspacePath  string
	IdempotencyKey string
	// Lineage marks forks and subagent sessions (zero value: primary).
	// Phase 0 only records it; fork/subagent behaviour belongs to later
	// workstreams.
	Lineage session.Lineage
	// Config seeds the session configuration (provider, model, ...).
	Config map[string]string
	// Metadata seeds free-form session metadata.
	Metadata map[string]string
	// AllowUntrusted is set for a client that cannot ask the user (a
	// non-interactive run, Claude Code's -p): the workspace trust check
	// accepts a workspace nobody has decided about. The workspace stays
	// untrusted, so its project-scope configuration is not loaded.
	AllowUntrusted bool
	// Interactive is set by a client a person sits at (the terminal UI).
	// A session it creates without choosing a permission mode starts in
	// "auto", as Claude Code's does, unless a default mode is configured
	// or auto mode is turned off (interactiveStartMode).
	Interactive bool
	// NameSource "user" records the name as the user's (sxh --name), as
	// session.update records a rename.
	NameSource string
}

// SessionCreateWith creates a session with lineage and initial
// configuration. The durable session.created payload carries the lineage
// fields.
func (s *Services) SessionCreateWith(ctx context.Context, opts CreateOptions) (*session.Session, error) {
	idemKey := opts.IdempotencyKey
	if idemKey != "" {
		if raw, ok, err := s.repos.Idempotency.GetResultTx(ctx, s.db.SQL(), "session.create", idemKey); err == nil && ok {
			if existing, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), raw); err == nil {
				return existing, nil
			}
		}
	}
	ws, err := workspace.New(opts.WorkspacePath)
	if err != nil {
		return nil, fmt.Errorf("session create: %w", err)
	}
	checked := opts
	checked.WorkspacePath = ws.Root()
	if err := s.runSessionCreateChecks(ctx, checked); err != nil {
		return nil, fmt.Errorf("session create: %w", err)
	}
	sess := session.New(opts.Name, ws.Root())
	if opts.Lineage.Kind != "" {
		sess.Lineage = opts.Lineage
	}
	for k, v := range opts.Config {
		sess.Config[k] = v
	}
	for k, v := range opts.Metadata {
		sess.Metadata[k] = v
	}
	if opts.NameSource != "" {
		sess.Metadata[session.MetaNameSource] = opts.NameSource
	}
	if opts.Interactive {
		sess.Metadata[MetaInteractive] = "true"
		mode, nudge := s.interactiveStartMode(ctx, sess)
		if mode != "" {
			sess.Config[ConfigPermissionMode] = mode
		}
		if nudge != "" {
			sess.Metadata[MetaAutoDefaultNudge] = nudge
		}
	}
	if sess.Config[ConfigPermissionMode] == "bypassPermissions" {
		// permissions.ConfigBypassStarted: plan mode will not ask.
		sess.Config["permission_bypass_started"] = "true"
	}
	if err := sess.Validate(); err != nil {
		return nil, err
	}
	payload := map[string]any{
		"session_id": sess.ID, "status": sess.Status.String(), "name": sess.Name,
		"workspace_path": sess.WorkspacePath, "kind": string(sess.Kind),
		"parent_session_id": sess.ParentSessionID, "parent_turn_id": sess.ParentTurnID,
		"parent_call_id": sess.ParentCallID, "forked_from_turn_id": sess.ForkedFromTurnID,
	}
	if _, err := s.events.Commit(ctx, sess.ID, func(tx *sqlTx) error {
		if err := s.repos.Sessions.InsertTx(ctx, tx, sess); err != nil {
			return err
		}
		if idemKey != "" {
			return s.repos.Idempotency.PutTx(ctx, tx, "session.create", idemKey, sess.ID, 24*time.Hour)
		}
		return nil
	}, evm(event.SessionCreated, payload)); err != nil {
		return nil, err
	}
	if err := s.EnsureSessionActor(sess.ID); err != nil {
		return nil, err
	}
	if sess.Kind != session.KindSubagent {
		if am, ok := s.Module(AgentsModuleName).(*AgentsModule); ok {
			am.sweepStaleWorktrees(sess.WorkspacePath) // agents_sweep.go
		}
	}
	return sess, nil
}

// SessionFilter selects sessions for SessionListFiltered.
type SessionFilter = sqlite.SessionFilter

// SessionListFiltered lists sessions by status, kind, parent and
// workspace, most recent first.
func (s *Services) SessionListFiltered(ctx context.Context, f SessionFilter) ([]*session.Session, error) {
	if f.Kind != "" {
		if _, err := session.ParseKind(f.Kind); err != nil {
			return nil, err
		}
	}
	if f.WorkspacePath != "" {
		// Stored roots are absolute and cleaned (workspace.New).
		if abs, err := filepath.Abs(f.WorkspacePath); err == nil {
			f.WorkspacePath = filepath.Clean(abs)
		}
	}
	return s.repos.Sessions.ListFilteredTx(ctx, s.db.SQL(), f)
}

// ConfigNoPersistence marks a session that is not saved (session.create
// no_persistence): no transcript or job files are written for it or its
// subagents, session.list leaves it out, and its client deletes it.
const ConfigNoPersistence = "no_persistence"

// NoPersistence reports a session that is not saved, or a subagent of
// one.
func (s *Services) NoPersistence(ctx context.Context, sessionID string) bool {
	asked := sessionID
	if _, ok := s.unsaved.Load(asked); ok {
		return true // also after it was deleted: late events of its end
	}
	for i := 0; i < 16 && sessionID != ""; i++ {
		sess, err := s.SessionGet(ctx, sessionID)
		if err != nil {
			return false
		}
		if sess.Config[ConfigNoPersistence] == "true" {
			s.unsaved.Store(asked, struct{}{})
			return true
		}
		sessionID = sess.ParentSessionID
	}
	return false
}

// SessionGet loads one session.
func (s *Services) SessionGet(ctx context.Context, id string) (*session.Session, error) {
	// A live session's row is read once per write of the session rows
	// (SessionState.row, PERF-DMN-11).
	st := s.existingState(id)
	var gen uint64
	if st != nil {
		gen = s.db.RowsGen()
		if sess := st.cachedRow(gen); sess != nil {
			scopeSessionHits.Add(1)
			return sess, nil
		}
	}
	scopeSessionReads.Add(1)
	sess, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), id)
	if err != nil {
		return nil, ErrNotFound
	}
	if st != nil {
		st.storeRow(sess, gen)
	}
	return sess, nil
}

// SessionList lists sessions ordered by recency.
func (s *Services) SessionList(ctx context.Context, statuses []string, limit int) ([]*session.Session, error) {
	return s.repos.Sessions.ListTx(ctx, s.db.SQL(), statuses, limit)
}

// SessionUpdate renames / updates metadata via the session actor.
// clientMetadataKeys are the metadata keys a client may set one at a
// time (session.update merge_metadata).
//
// started_from ("agents_view") names where a client started the session;
// terminals show it in the header.
var clientMetadataKeys = map[string]bool{MetaTmuxSession: true, session.MetaHubRemovedAt: true, "started_from": true}

// SessionMergeMetadata sets single metadata keys of a session and keeps
// the others. Only keys a client owns are accepted.
func (s *Services) SessionMergeMetadata(ctx context.Context, id string, merge map[string]string) (*session.Session, error) {
	for k, v := range merge {
		if k == session.MetaHubRemovedAt && v != "" {
			// The daemon's clock: the overview compares it with the
			// session's turns (feature overview_removed).
			merge[k] = time.Now().UTC().Format(time.RFC3339Nano)
			continue
		}
		if !clientMetadataKeys[k] {
			return nil, fmt.Errorf("%w: metadata key %q cannot be set with merge_metadata", ErrInvalidConfig, k)
		}
		if len(v) > 256 || strings.ContainsAny(v, "\n\r\x00") {
			return nil, fmt.Errorf("%w: metadata %q: invalid value", ErrInvalidConfig, k)
		}
	}
	if _, err := s.askActor(ctx, id, msgUpdateSession{Merge: merge}); err != nil {
		return nil, err
	}
	return s.SessionGet(ctx, id)
}

func (s *Services) SessionUpdate(ctx context.Context, id, name string, metadata map[string]string) (*session.Session, error) {
	if _, err := s.askActor(ctx, id, msgUpdateSession{SetName: name != "", Name: name, Metadata: metadata}); err != nil {
		return nil, err
	}
	return s.SessionGet(ctx, id)
}

// SessionPause pauses or resumes a session.
func (s *Services) SessionPause(ctx context.Context, id string, resume bool) (*session.Session, error) {
	if _, err := s.askActor(ctx, id, msgPauseSession{Resume: resume}); err != nil {
		return nil, err
	}
	return s.SessionGet(ctx, id)
}

// ArchiveReasons are the reasons session.archive accepts, Claude Code's
// SessionEnd reasons: "" means "other".
var ArchiveReasons = []string{"clear", "resume", "logout", "prompt_input_exit", "other"}

// SessionArchive archives a session (terminal transition) for the
// reason "other".
func (s *Services) SessionArchive(ctx context.Context, id string) (*session.Session, error) {
	return s.SessionArchiveFor(ctx, id, "")
}

// SessionArchiveFor archives a session; reason (ArchiveReasons, ""
// = "other") rides on session.archived and is the SessionEnd hook's
// reason (EXT-01).
func (s *Services) SessionArchiveFor(ctx context.Context, id, reason string) (*session.Session, error) {
	if reason == "" {
		reason = "other"
	}
	if !slices.Contains(ArchiveReasons, reason) {
		return nil, fmt.Errorf("%w: reason must be one of %s", ErrInvalidConfig, strings.Join(ArchiveReasons, ", "))
	}
	sess, err := s.SessionGet(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := sess.Transition(session.Archived); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrConflict, err)
	}
	if _, err := s.events.Commit(ctx, id, func(tx *sqlTx) error {
		return s.repos.Sessions.UpdateTx(ctx, tx, sess)
	}, archivedEvent(sess, reason)); err != nil {
		return nil, err
	}
	return sess, nil
}

func archivedEvent(sess *session.Session, reason string) Event {
	return evm(event.SessionArchived, map[string]any{"session_id": sess.ID, "status": sess.Status.String(), "name": sess.Name, "reason": reason})
}

// SessionDelete removes an archived session, its subagent descendants
// and their dependent rows (see SessionDeleteTree).
func (s *Services) SessionDelete(ctx context.Context, id string) error {
	_, err := s.SessionDeleteTree(ctx, id, "")
	return err
}

// attachClient (actor path) persists the attachment.
func (s *Services) attachClient(ctx context.Context, sessionID, clientID, roleStr string) (*attachment.Attachment, error) {
	role, err := attachment.ParseRole(roleStr)
	if err != nil {
		return nil, err
	}
	a, err := attachment.New(sessionID, clientID, role)
	if err != nil {
		return nil, err
	}
	if err := s.db.WithTx(ctx, func(tx *sqlTx) error {
		return s.repos.Attachments.AttachTx(ctx, tx, a)
	}); err != nil {
		return nil, err
	}
	// As the row reads back (the time to the nanosecond, UTC).
	a.AttachedAt = time.Unix(0, a.AttachedAt.UnixNano()).UTC()
	return a, nil
}

// SessionAttach attaches a client with a role, enforcing transport-role
// dominance when authentication is enabled. Admin transports may grant
// any role; lesser transports may not exceed their own level.
func (s *Services) SessionAttach(ctx context.Context, sessionID, clientID, roleStr string, transportRole attachment.Role) (*attachment.Attachment, error) {
	if _, err := s.SessionGet(ctx, sessionID); err != nil {
		return nil, err
	}
	role, err := attachment.ParseRole(roleStr)
	if err != nil {
		return nil, err
	}
	if !transportRole.CanAdmin() && role.Level() > transportRole.Level() {
		return nil, fmt.Errorf("%w: transport role %s cannot attach as %s", ErrConflict, transportRole, role)
	}
	res, err := s.askActor(ctx, sessionID, msgAttach{ClientID: clientID, Role: roleStr})
	if err != nil {
		return nil, err
	}
	s.modsAttached(ctx, sessionID, clientID, true) // mods: session.attach
	if m, _ := s.Module(workspaceModuleName).(*workspaceModule); m != nil && role.CanControl() {
		// A client opening the session is Claude Code's resume: the
		// instruction files are read again before the next prompt.
		m.noteResumed(sessionID)
	}
	if a, ok := res.(*attachment.Attachment); ok && a != nil {
		// The attachment the actor wrote, without reading it back
		// (PERF-DMN-20).
		return a, nil
	}
	active, err := s.repos.Attachments.ActiveBySessionTx(ctx, s.db.SQL(), sessionID)
	if err != nil {
		return nil, err
	}
	for _, a := range active {
		if a.ClientID == clientID {
			return a, nil
		}
	}
	return nil, ErrNotFound
}

// SessionDetach detaches a client. Detaching never terminates the session
// or any running execution.
func (s *Services) SessionDetach(ctx context.Context, sessionID, clientID string) (bool, error) {
	if _, err := s.askActor(ctx, sessionID, msgDetach{ClientID: clientID}); err != nil {
		return false, err
	}
	s.modsAttached(ctx, sessionID, clientID, false) // mods: session.detach
	s.ext.mu.RLock()
	obs := append([]DetachObserver(nil), s.ext.detachObs...)
	s.ext.mu.RUnlock()
	for _, o := range obs {
		o(ctx, sessionID, clientID)
	}
	return true, nil
}

// ClientGone detaches a client whose last connection dropped (a crash, a
// killed terminal, a closed socket) from every session it was attached
// to, as session.detach would: Claude Code's process ends with its
// terminal.
func (s *Services) ClientGone(ctx context.Context, clientID string) {
	if clientID == "" {
		return
	}
	atts, err := s.repos.Attachments.ActiveByClientTx(ctx, s.db.SQL(), clientID)
	if err != nil {
		return
	}
	for _, a := range atts {
		if _, err := s.SessionDetach(ctx, a.SessionID, clientID); err != nil {
			s.Logger().Debug("detach of a dropped client", "session", a.SessionID, "client", clientID, "err", err)
		}
	}
}

// DetachObserver is told that a client detached from a session (after
// the detach is recorded).
type DetachObserver func(ctx context.Context, sessionID, clientID string)

// RegisterDetachObserver adds a DetachObserver.
func (s *Services) RegisterDetachObserver(o DetachObserver) {
	if o == nil {
		return
	}
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.detachObs = append(s.ext.detachObs, o)
}

// SessionAttachments lists active attachments.
func (s *Services) SessionAttachments(ctx context.Context, sessionID string) ([]*attachment.Attachment, error) {
	return s.repos.Attachments.ActiveBySessionTx(ctx, s.db.SQL(), sessionID)
}

// TurnGet loads one turn.
func (s *Services) TurnGet(ctx context.Context, sessionID, turnID string) (*turn.Turn, error) {
	tr, err := s.repos.Turns.GetTx(ctx, s.db.SQL(), turnID)
	if err != nil || tr.SessionID != sessionID {
		return nil, ErrNotFound
	}
	return tr, nil
}

// TurnList lists a session's turns.
func (s *Services) TurnList(ctx context.Context, sessionID string, limit int) ([]*turn.Turn, error) {
	return s.repos.Turns.ListBySessionTx(ctx, s.db.SQL(), sessionID, limit)
}

// ConversationList pages a session's items by sequence.
func (s *Services) ConversationList(ctx context.Context, sessionID string, afterSeq int64, limit int) ([]*conversation.Item, error) {
	rows, err := s.ConversationListWith(ctx, sessionID, afterSeq, limit, false)
	if err != nil {
		return nil, err
	}
	out := make([]*conversation.Item, 0, len(rows))
	for _, r := range rows {
		it := r.Item
		out = append(out, &it)
	}
	return out, nil
}

// ConversationListWith lists conversation items with their rewind state.
// Items hidden by session.rewind are left out unless includeRewound.
func (s *Services) ConversationListWith(ctx context.Context, sessionID string, afterSeq int64, limit int, includeRewound bool) ([]*sqlite.HistoryItem, error) {
	return sqlite.HistoryRepo{}.ListTx(ctx, s.db.SQL(), sessionID, afterSeq, limit, includeRewound)
}

// ConversationGet loads one item.
func (s *Services) ConversationGet(ctx context.Context, id string) (*conversation.Item, error) {
	it, err := s.repos.Items.GetTx(ctx, s.db.SQL(), id)
	if err != nil {
		return nil, ErrNotFound
	}
	return it, nil
}

// EventsReplay replays durable events after a cursor.
func (s *Services) EventsReplay(ctx context.Context, sessionID string, after int64, limit int, types []string) ([]eventspkg.Envelope, error) {
	return s.repos.EventStore.Replay(ctx, sessionID, after, limit, types)
}

// EventsLatest returns the durable high-water mark.
func (s *Services) EventsLatest(ctx context.Context, sessionID string) (int64, bool, error) {
	return s.repos.EventStore.Latest(ctx, sessionID)
}

// EventsSubscribe builds a race-free replay-to-live stream.
func (s *Services) EventsSubscribe(ctx context.Context, sessionID string, after int64, buffer int) (*replay.Stream, error) {
	return replay.NewLiveStream(ctx, s.repos.EventStore, s.bus, sessionID, after, buffer)
}

// artifactSink bridges the loop to the artifact store.
type artifactSink struct{ svc *Services }

func (a artifactSink) PutRef(ctx context.Context, sessionID string, data []byte, contentType string) (json.RawMessage, error) {
	ref, err := a.svc.arts.Put(ctx, sessionID, data, contentType)
	if err != nil {
		return nil, err
	}
	if err := a.svc.events.Durable(ctx, sessionID, event.ArtifactStored, map[string]any{
		"artifact_id": ref.ID, "sha256": ref.SHA256, "size": ref.Size, "content_type": contentType,
	}); err != nil {
		return nil, err
	}
	return ref.Marshal(), nil
}

// sessionActorID is the deterministic actor id of a session.
func sessionActorID(sessionID string) string { return "session:" + sessionID }

// EnsureSessionActor spawns (or reuses) the session's actor.
func (s *Services) EnsureSessionActor(sessionID string) error {
	if _, err := s.engine.Get(sessionActorID(sessionID)); err == nil {
		return nil
	}
	sid := sessionID
	_, err := s.engine.Spawn(sessionActorID(sid), "session", func() (actorruntime.Actor, error) {
		return &sessionActor{svc: s, sessID: sid}, nil
	})
	if err != nil && !strings.Contains(err.Error(), "duplicate") {
		return err
	}
	return nil
}

// askActor sends a request to a session's actor and waits for the reply.
func (s *Services) askActor(ctx context.Context, sessionID string, payload message.Message) (any, error) {
	if err := s.EnsureSessionActor(sessionID); err != nil {
		return nil, err
	}
	return s.askActorWithin(ctx, sessionID, payload, askTimeout)
}

// askTimeout bounds an ordinary session-actor Ask.
const askTimeout = 10 * time.Second

// askActorWithin is askActor with an explicit timeout.
func (s *Services) askActorWithin(ctx context.Context, sessionID string, payload message.Message, d time.Duration) (any, error) {
	if err := s.EnsureSessionActor(sessionID); err != nil {
		return nil, err
	}
	actx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	return s.engine.Ask(actx, sessionActorID(sessionID), payload)
}

// turnStartAskTimeout is the Ask timeout of commands that may start a
// turn: turn-start hooks run on the actor within TurnStartHookTimeout.
func (s *Services) turnStartAskTimeout() time.Duration {
	s.ext.mu.RLock()
	n := len(s.ext.turnStart)
	s.ext.mu.RUnlock()
	if n == 0 {
		return askTimeout
	}
	return askTimeout + TurnStartHookTimeout
}

// transitionTurnForApproval is the permissions turn hook: it moves the
// owning turn through the approval window via the session actor.
func (s *Services) transitionTurnForApproval(sessionID, turnID string, to turn.Status) error {
	_, err := s.askActor(context.Background(), sessionID, msgTurnApprovalState{TurnID: turnID, To: to})
	return err
}

// providerModel resolves the configured model for a provider name.
func (s *Services) providerModel(name string) string {
	if pc, ok := s.cfg.Providers.Registry[name]; ok {
		return pc.Model
	}
	return ""
}

var _ = domain.NewID
