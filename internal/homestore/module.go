// Package homestore keeps the daemon's part of the ~/.sxh directory: the
// files Claude Code keeps under ~/.claude that sxh has as rows of its
// database. The database stays the source of truth; this module writes
// the same facts as files, in Claude Code's shapes and places, so that a
// user, a script or a tool that reads them finds what it expects:
//
//	projects/<slug>/<session>.jsonl                 transcript
//	projects/<slug>/<session>/subagents/agent-*.jsonl  subagent transcripts (+ .meta.json)
//	projects/<slug>/<session>/custom-title.json     the name a user gave the session
//	todos/<session>-agent-<session>.json            the TodoWrite list
//	tasks/<list>/<n>.json   (written by internal/tasks: the task list tools' store)
//	file-history/<session>/<hash>@v<n>              file versions kept for rewind
//	jobs/<short>/state.json                         state of a session
//	~/.sxh.json                                     per-project state (trust, last session figures)
//
// It also runs the retention sweep (cleanupPeriodDays) and removes a
// session's files when the session is deleted. The layout and what
// Claude Code stores are described in docs/cc-parity/claude-storage.md.
//
// Everything here is best effort and after the fact: a file that cannot
// be written is logged and never fails a turn, and a file that fell
// behind (the daemon was down, the file was removed) is brought up to
// date the next time its session has an event, or at start.
package homestore

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/sxhhome"
)

// ModuleName is the application module name.
const ModuleName = "homestore"

func init() {
	application.RegisterModule(ModuleName, func() application.Module { return &Module{} })
}

// Module is the home store application module.
type Module struct {
	app    *application.Services
	layout sxhhome.Layout
	log    *slog.Logger
	db     *sql.DB
	// artifactsDir is the blob store file versions are linked from.
	artifactsDir string

	// mu serializes file writes of one daemon; the files are small and
	// the writers few, so one lock is enough.
	mu sync.Mutex

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	// env caches what the sessions' environment files export.
	env envCache

	// view is the daemon's writer of the transcript files: what it
	// knows of each session (view.go), under mu. shadow is the
	// reference view of the golden test (nil in the daemon).
	view   *view
	shadow *view
	// marks are the database's write marks (PERF-DMN-14).
	marks    sqlite.Marks
	hasMarks bool
	// hold runs a function while no write transaction of this process
	// runs (the golden test's two views read the same database state).
	hold func(func())
	// deleted holds the sessions deleted while the daemon runs: their
	// events are ignored, so no listener writes their files again.
	deleted map[string]bool
	// unsaved holds the sessions whose transcript cannot be written
	// (health.go), under mu.
	unsaved map[string]unsavedTranscript
	// jobs is what the state.json writer remembers per session
	// (jobstate.go).
	jobs jobTracker
	// jobWrite serialises writeJobState: the watcher of a running turn
	// and the classifier's answer write the same file as the events do.
	jobWrite sync.Mutex

	// now is the clock (tests replace it); frozen stops it while the
	// golden test's two views write the same pass.
	now    func() time.Time
	frozen atomic.Pointer[time.Time]
}

// FromServices returns the module of a daemon (nil when not loaded).
func FromServices(s *application.Services) *Module {
	m, _ := s.Module(ModuleName).(*Module)
	return m
}

// Name implements application.Module.
func (m *Module) Name() string { return ModuleName }

// Layout returns the directory layout the module writes.
func (m *Module) Layout() sxhhome.Layout { return m.layout }

// Init implements application.Module.
func (m *Module) Init(s *application.Services) error {
	m.app = s
	cfg := s.Config()
	m.layout = sxhhome.For(cfg.DataDir)
	m.log = s.Logger()
	m.db = s.DB().SQL()
	m.artifactsDir = cfg.Artifacts.Dir
	m.now = func() time.Time {
		if t := m.frozen.Load(); t != nil {
			return *t
		}
		return time.Now()
	}
	m.ctx, m.cancel = context.WithCancel(context.Background())
	m.view = newView(false, "")
	m.marks, m.hasMarks = s.DB().Marks(), true
	m.deleted = map[string]bool{}
	if !m.layout.Valid() {
		return nil
	}
	s.OnEvent("*", m.onEvent)
	s.AddHooks(&agent.Hooks{AfterModelCall: []func(context.Context, *agent.CallState, *agent.ModelResult){m.afterModel}})
	s.RegisterSessionDeleteObserver(m.sessionDeleted)
	s.RegisterShellEnvProvider(m.sessionEnv)
	s.SetJobStateSource(m.hubJobState)
	return nil
}

// Recover implements application.Module: files that fell behind while
// the daemon was down (or that an earlier version never wrote) are
// brought up to date in the background, then the retention sweep runs
// and is repeated daily.
func (m *Module) Recover(context.Context) error {
	if !m.layout.Valid() {
		return nil
	}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		m.ensureStatic()
		m.backfill(m.ctx)
		m.writeScheduledTasks(m.ctx)
		m.cleanupLoop(m.ctx)
	}()
	return nil
}

// Close implements application.Module.
func (m *Module) Close(context.Context) error {
	if m.cancel != nil {
		m.cancel()
	}
	m.wg.Wait()
	return nil
}

// onEvent brings the files of the event's session up to date.
func (m *Module) onEvent(ctx context.Context, env events.Envelope) {
	if env.SessionID == "" || m.ctx.Err() != nil {
		return
	}
	m.mu.Lock()
	gone := m.deleted[env.SessionID]
	m.mu.Unlock()
	if gone {
		return
	}
	if m.app.NoPersistence(ctx, env.SessionID) {
		return // not saved: no file is kept for it
	}
	switch env.Type {
	case event.SubagentCompleted:
		// The run ended: the child's .meta.json says so.
		var p struct {
			Child string `json:"child_session_id"`
		}
		if json.Unmarshal(env.Payload, &p) == nil && p.Child != "" {
			m.refreshSubagentMeta(ctx, p.Child)
		}
	case event.TodoUpdated:
		m.writeTodos(env)
	case event.ScheduleCreated, event.ScheduleUpdated, event.ScheduleDeleted, event.ScheduleFired, event.ScheduleEnded:
		m.writeScheduledTasks(ctx)
	case event.TurnCompleted, event.TurnFailed, event.TurnCancelled, event.TurnInterrupted,
		event.SessionCompleted, event.SessionArchived, event.SessionFailed:
		m.recordProject(ctx, env.SessionID, env.Type)
		m.mirrorSession(ctx, env.SessionID)
	}
	var ended *endedTurn
	switch env.Type {
	case event.TurnCompleted, event.TurnFailed, event.TurnCancelled, event.TurnInterrupted:
		var p struct {
			TurnID string `json:"turn_id"`
		}
		_ = json.Unmarshal(env.Payload, &p)
		ended = &endedTurn{id: p.TurnID, completed: env.Type == event.TurnCompleted}
	}
	m.syncSession(ctx, env.SessionID, ended)
	switch env.Type {
	case event.SessionCreated, event.SessionUpdated, event.SessionPaused, event.SessionResumed,
		event.SessionCompleted, event.SessionTerminated, event.SessionArchived, event.SessionFailed,
		// A fork's history is copied after its session.created: its
		// state is that of the last copied turn, not "no prompt yet"
		// (OWN-122: a branch left behind read `answer question` under
		// Needs input, and counted as an agent in the footer).
		event.SessionForked,
		event.TurnStarted, event.TurnCompleted, event.TurnFailed, event.TurnCancelled, event.TurnInterrupted,
		// inFlight: background subagents and live schedules.
		event.SubagentStarted, event.SubagentCompleted, "schedule.created", "schedule.deleted", "schedule.ended",
		// tempo blocked and needs: a permission prompt or a question
		// opened or closed.
		event.PermissionRequested, event.PermissionApproved, event.PermissionCancelled, event.PermissionDenied, event.PermissionExpired,
		event.InteractionRequested, event.InteractionAnswered, event.InteractionCancelled:
		m.writeJobState(ctx, env.SessionID, env.Type == event.TurnStarted)
	}
}

// backfill writes the files of sessions whose transcript is behind
// their conversation.
func (m *Module) backfill(ctx context.Context) {
	rows, err := m.db.QueryContext(ctx, `
		SELECT s.id, COALESCE(h.path, ''), COALESCE(h.item_seq, 0),
			COALESCE((SELECT MAX(seq) FROM conversation_items c WHERE c.session_id = s.id), 0)
		FROM sessions s LEFT JOIN home_transcripts h ON h.session_id = s.id
		ORDER BY s.created_at`)
	if err != nil {
		m.log.Warn("homestore: backfill", "err", err)
		return
	}
	var ids []string
	for rows.Next() {
		var id, path string
		var have, want int64
		if rows.Scan(&id, &path, &have, &want) != nil || want == 0 {
			continue
		}
		if have >= want && strings.HasPrefix(path, m.layout.Projects()+string(filepath.Separator)) {
			if _, err := os.Stat(path); err == nil {
				continue
			}
		}
		ids = append(ids, id)
	}
	_ = rows.Close()
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		if m.app.NoPersistence(ctx, id) {
			continue
		}
		m.syncSession(ctx, id, nil)
	}
	if len(ids) > 0 {
		m.log.Info("homestore: transcripts brought up to date", "sessions", len(ids), "dir", m.layout.Projects())
	}
}
