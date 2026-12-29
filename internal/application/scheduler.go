package application

import (
	"context"
	"fmt"
	"sync"

	"github.com/sxh-io/sxh/internal/bundledskills"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/scheduler"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workspace"
)

// SchedulerModuleName is the module owning schedules and wake-ups
// (BE-E1, docs/protocol/schedules.md).
const SchedulerModuleName = "scheduler"

func init() {
	RegisterModule(SchedulerModuleName, func() Module { return &SchedulerModule{} })
}

// SchedulerModule wires the scheduler (internal/scheduler) into the
// daemon: durable schedules through EventService.Commit, fires through
// EnqueueInput, the ScheduleWakeup tool and the scheduler goroutine.
type SchedulerModule struct {
	s   *Services
	svc *scheduler.Service
	// loops is each session's /loop fire state (bundledskills.LoopState).
	loops sync.Map
	// batch holds the sessions that got an input in the tick under way
	// (nil outside one): their inputs wait in the queue and start
	// together when the tick ends.
	batchMu sync.Mutex
	batch   map[string]bool
}

// beginBatch implements scheduler.Deps.Batch.
func (m *SchedulerModule) beginBatch(ctx context.Context) func() {
	m.batchMu.Lock()
	m.batch = map[string]bool{}
	m.batchMu.Unlock()
	return func() {
		m.batchMu.Lock()
		held := m.batch
		m.batch = nil
		m.batchMu.Unlock()
		for id := range held {
			m.s.drainSession(context.WithoutCancel(ctx), id)
		}
	}
}

// enqueue implements scheduler.Deps.Enqueue. In a tick with several due
// jobs the input is held in the session's queue until the tick ends.
func (m *SchedulerModule) enqueue(ctx context.Context, sessionID, input, source string, meta map[string]string) (string, error) {
	s := m.s
	m.batchMu.Lock()
	hold := m.batch != nil
	if hold {
		m.batch[sessionID] = true
	}
	m.batchMu.Unlock()
	var id string
	var err error
	if !hold {
		id, err = s.enqueueTurnID(ctx, sessionID, input, source, meta)
	} else if s.ShuttingDown() {
		err = fmt.Errorf("%w: daemon is shutting down", ErrConflict)
	} else {
		opts := SubmitOptions{SessionID: sessionID, Input: input, Queue: true, Hold: true, Source: source, Meta: meta}
		if opts.Input, err = s.modsReceive(ctx, opts); err == nil { // mods: session.receive
			var tr *turn.Turn
			if tr, err = s.TurnSubmitWith(ctx, opts); err == nil {
				id = tr.ID
			}
		}
	}
	if err != nil && s.ShuttingDown() {
		// The run is given back; Recover treats it as missed.
		return "", fmt.Errorf("%w: %v", scheduler.ErrShuttingDown, err)
	}
	return id, err
}

// expandLoop expands the bundled /loop skill's sentinels when a schedule
// fires (Claude Code 2.1.337): <<autonomous-loop>> becomes the
// autonomous-loop instructions, <<loop.md>> the session's loop.md
// (.sxh/loop.md of the workspace, else ~/.sxh/loop.md), read now.
func (m *SchedulerModule) expandLoop(ctx context.Context, sessionID, prompt string) string {
	switch prompt {
	case bundledskills.SentinelAutonomous, bundledskills.SentinelAutonomousDynamic,
		bundledskills.SentinelLoopFile, bundledskills.SentinelLoopFileDynamic:
	default:
		return prompt
	}
	v, _ := m.loops.LoadOrStore(sessionID, &bundledskills.LoopState{})
	file := func() (bundledskills.LoopFile, bool) {
		ws := ""
		if sess, err := m.s.SessionGet(ctx, sessionID); err == nil {
			ws = sess.WorkspacePath
		}
		user := m.s.cfg.Extensions.UserDir
		if user == "" {
			user = sxhhome.Dir()
		}
		return bundledskills.ReadLoopFile(bundledskills.LoopFilePaths(ws, user)...)
	}
	out, ok := bundledskills.ExpandLoopPrompt(v.(*bundledskills.LoopState), prompt, file)
	if !ok {
		return prompt
	}
	return out
}

// Name implements Module.
func (m *SchedulerModule) Name() string { return SchedulerModuleName }

// Service returns the scheduler (nil before Init).
func (m *SchedulerModule) Service() *scheduler.Service { return m.svc }

// SchedulerOf returns the daemon's scheduler, or nil when the module is
// not loaded.
func SchedulerOf(s *Services) *scheduler.Service {
	if sm, ok := s.Module(SchedulerModuleName).(*SchedulerModule); ok {
		return sm.svc
	}
	return nil
}

// Init implements Module.
func (m *SchedulerModule) Init(s *Services) error {
	m.s = s
	c := s.cfg.Schedules
	svc, err := scheduler.New(scheduler.Config{
		Tick: c.Tick.D(), MinInterval: c.MinInterval.D(), DefaultExpiry: c.DefaultExpiry.D(),
		MaxPerSession: c.MaxPerSession, MaxWakeup: c.MaxWakeup.D(),
	}, scheduler.Deps{
		Store: schedStore{s}, Enqueue: m.enqueue, Batch: m.beginBatch,
		TurnQueued: s.turnQueued, SessionBusy: s.sessionBusy,
		Notice: s.holdNotice, Expand: m.expandLoop, Logger: s.log,
		Disabled: s.cronDisabled,
	})
	if err != nil {
		return err
	}
	m.svc = svc
	s.RegisterToolProvider(func(_ *workspace.Workspace, info builtin.SessionInfo) ([]tools.Tool, error) {
		return builtin.ScheduleTools(svc, info, builtin.ScheduleToolOptions{BackgroundAgents: s.runningBackgroundAgents, Disabled: s.cronDisabled, Subagent: s.notMainConversation, Owner: s.cronOwner}), nil
	})
	for _, typ := range []string{event.SessionArchived, event.SessionTerminated} {
		s.OnEvent(typ, func(ctx context.Context, env events.Envelope) {
			svc.DeleteSession(ctx, env.SessionID)
			m.loops.Delete(env.SessionID)
		})
	}
	return nil
}

// Recover implements Module: missed runs are skipped (never fired at
// startup), then the scheduler goroutine starts.
func (m *SchedulerModule) Recover(ctx context.Context) error {
	if err := m.svc.Recover(ctx); err != nil {
		return err
	}
	m.svc.Run()
	return nil
}

// Close implements Module.
func (m *SchedulerModule) Close(ctx context.Context) error { return m.svc.Close(ctx) }

// sessionBusy reports a turn of the session running or waiting in its
// queue.
func (s *Services) sessionBusy(ctx context.Context, sessionID string) bool {
	var one int
	err := s.db.SQL().QueryRowContext(ctx, `SELECT 1 FROM turns WHERE session_id=? AND status IN (?,?,?,?) LIMIT 1`,
		sessionID, turn.Queued, turn.Pending, turn.Running, turn.WaitingForApproval).Scan(&one)
	return err == nil
}

// WakeupsCancelled is what an interrupt cancelled (CancelWakeups).
type WakeupsCancelled struct {
	// Schedules are the pending wake-ups that ended (reason cancelled).
	Schedules []*scheduler.Schedule
	// TurnIDs are wake-up turns that had fired and still waited in the
	// queue; they are dequeued.
	TurnIDs []string
}

// Count is the number of wake-ups cancelled.
func (w WakeupsCancelled) Count() int { return len(w.Schedules) + len(w.TurnIDs) }

// CancelWakeups cancels the session's pending wake-ups for an interrupt
// by the user (Claude Code 2.1.337: Esc or Ctrl+C, on a running turn or
// on the idle session, cancels every pending dynamic /loop wake-up and
// shows "Pending wakeup cancelled"; docs/cc-parity/goal-deferral.md).
// The wake-ups the agent set with ScheduleWakeup end with reason
// cancelled, a wake-up turn still waiting in the queue is dequeued, and
// an ephemeral schedule.wakeups_cancelled tells the clients when
// anything was cancelled. Other schedules (/loop <interval>, the cron
// tools, schedule.create) and goal check-ins are kept, as in Claude Code.
func (s *Services) CancelWakeups(ctx context.Context, sessionID string) (WakeupsCancelled, error) {
	var out WakeupsCancelled
	svc := SchedulerOf(s)
	if svc == nil {
		return out, nil
	}
	ended, err := svc.CancelWakeups(ctx, sessionID)
	if err != nil {
		return out, err
	}
	out.Schedules = ended
	queued, err := s.repos.Turns.QueuedBySessionTx(ctx, s.db.SQL(), sessionID)
	if err != nil {
		return out, err
	}
	for _, q := range queued {
		if q.Metadata[turn.MetaSource] != SourceSchedule || q.Metadata[scheduler.MetaKind] != scheduler.KindWakeup {
			continue
		}
		if _, err := s.TurnQueueRemove(ctx, q.ID); err != nil {
			s.log.Warn("scheduler: dequeue a cancelled wake-up", "turn", q.ID, "err", err)
			continue
		}
		out.TurnIDs = append(out.TurnIDs, q.ID)
	}
	if out.Count() > 0 {
		p := map[string]any{"session_id": sessionID, "cancelled": out.Count(), "reason": scheduler.DetailInterrupt}
		if len(out.Schedules) > 0 {
			ids := make([]string, len(out.Schedules))
			for i, sch := range out.Schedules {
				ids[i] = sch.ID
			}
			p["schedule_ids"] = ids
		}
		if len(out.TurnIDs) > 0 {
			p["turn_ids"] = out.TurnIDs
		}
		s.events.Ephemeral(ctx, sessionID, event.ScheduleWakeupsCancelled, p)
	}
	return out, nil
}

// TurnInterrupt cancels a turn for the user (turn.cancel, agent.cancel):
// TurnCancel, and the session's pending wake-ups are cancelled with it
// (CancelWakeups) — before the turn stops, so that none starts when the
// queue drains, and once more after the stop was requested, for a
// wake-up the turn was setting meanwhile. Cancelling a queued turn
// interrupts nothing and keeps them. Turns the daemon cancels for
// its own reasons (send now, a parent that stopped waiting for a
// background child) use TurnCancel.
func (s *Services) TurnInterrupt(ctx context.Context, sessionID, turnID string) (*turn.Turn, error) {
	tr, err := s.repos.Turns.GetTx(ctx, s.db.SQL(), turnID)
	if err != nil || tr.SessionID != sessionID {
		return nil, ErrNotFound
	}
	if tr.Status.Terminal() || tr.Status == turn.Queued {
		// Not the session's running turn: nothing was interrupted (a
		// queued turn taken out of the queue, a turn already over).
		return s.TurnCancel(ctx, sessionID, turnID)
	}
	if _, err := s.CancelWakeups(ctx, sessionID); err != nil {
		s.log.Warn("scheduler: cancel wake-ups on interrupt", "session", sessionID, "err", err)
	}
	// The user's stop: the loop records it as Claude Code does
	// (agent.ErrUserInterrupt).
	// A subagent the user stops records the refusal alone, also for the
	// call that was running (agent.ErrUserStoppedTask).
	cause := agent.ErrUserInterrupt
	if s.notMainConversation(ctx, sessionID) {
		cause = agent.ErrUserStoppedTask
	}
	err = s.modsStop(ctx, sessionID, func() (err error) { tr, err = s.turnCancel(ctx, sessionID, turnID, cause); return err }) // mods: session.stop
	if err != nil {
		return nil, err
	}
	if _, err := s.CancelWakeups(ctx, sessionID); err != nil {
		s.log.Warn("scheduler: cancel wake-ups on interrupt", "session", sessionID, "err", err)
	}
	return tr, nil
}

// turnStopTask cancels a subagent's running turn for Claude's stop of
// it (TaskStop by its parent): the loop records the calls it cut as
// stopped with the task (agent.ErrTaskStopped), and the child's pending
// wake-ups are cancelled as the user's stop cancels them.
func (s *Services) turnStopTask(ctx context.Context, sessionID, turnID string) (*turn.Turn, error) {
	if _, err := s.CancelWakeups(ctx, sessionID); err != nil {
		s.log.Warn("scheduler: cancel wake-ups on task stop", "session", sessionID, "err", err)
	}
	tr, err := s.turnCancel(ctx, sessionID, turnID, agent.ErrTaskStopped)
	if err != nil {
		return nil, err
	}
	if _, err := s.CancelWakeups(ctx, sessionID); err != nil {
		s.log.Warn("scheduler: cancel wake-ups on task stop", "session", sessionID, "err", err)
	}
	return tr, nil
}

// envDisableCron is Claude Code's switch that turns scheduled tasks off.
const envDisableCron = "CLAUDE_CODE_DISABLE_CRON"

// cronDisabled reports a session whose scheduled tasks are off: the
// variable is set in its environment (settings env, then the daemon's).
// CronCreate is then not offered and nothing the session scheduled
// fires; CronList says so and CronDelete still removes jobs.
func (s *Services) cronDisabled(ctx context.Context, sessionID string) bool {
	return EnvTruthy(s.SessionEnvLookup(ctx, sessionID), envDisableCron)
}

// cronOwner is the session that owns the scheduled tasks a session's
// Cron tools manage: the main conversation of a subagent (whose own
// session ends with its task), else the session itself.
func (s *Services) cronOwner(ctx context.Context, sessionID string) string {
	id := sessionID
	for i := 0; i < 16; i++ {
		sess, err := s.SessionGet(ctx, id)
		if err != nil || sess.Kind != session.KindSubagent || sess.Config[ConfigTeammate] != "" || sess.ParentSessionID == "" {
			break
		}
		id = sess.ParentSessionID
	}
	return id
}

// notMainConversation reports a subagent's or a teammate's session
// (ScheduleWakeup is refused there, Claude Code 2.1.347 S347-07).
func (s *Services) notMainConversation(ctx context.Context, sessionID string) bool {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return false
	}
	return sess.Kind == session.KindSubagent
}
