package application

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/domain"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/execution"
	"github.com/sxh-io/sxh/internal/goals"
	"github.com/sxh-io/sxh/internal/procs"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/scheduler"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workspace"
)

// processShim is the binary that supervises child processes (the
// sxh-daemon binary itself, see procs.RunShim); empty runs children on
// the daemon's pipes, ending with it. UseProcessShim sets it.
var processShim string

// UseProcessShim makes the process manager of daemons created
// afterwards run every child under the shim at binary (ARCH-19,
// feature shell_adopt): background shells then survive a restart or a
// crash and the next daemon adopts them. cmd/sxh-daemon passes its own
// binary; in-process daemons (tests, embedders) leave it unset.
func UseProcessShim(binary string) { processShim = binary }

// ShellAdoption reports whether this daemon's background shells run
// under the process shim, so they survive a restart or a crash
// (feature shell_adopt).
func (s *Services) ShellAdoption() bool { return processShim != "" && ProcsOf(s) != nil }

// ProcsModuleName is the module owning background processes and
// monitors (BE-E1, docs/protocol/processes.md).
const ProcsModuleName = "procs"

func init() {
	RegisterModule(ProcsModuleName, func() Module { return &ProcsModule{} })
}

// ProcsModule wires the process manager (internal/procs) into the
// daemon: durable records through EventService.Commit, turn injection
// through EnqueueInput, the Bash runner, the agent tools, the
// monitor permission gate, held notices and restart recovery.
type ProcsModule struct {
	s   *Services
	mgr *procs.Manager
}

// Name implements Module.
func (m *ProcsModule) Name() string { return ProcsModuleName }

// Manager returns the process manager (nil before Init).
func (m *ProcsModule) Manager() *procs.Manager { return m.mgr }

// ProcsOf returns the daemon's process manager, or nil when the procs
// module is not loaded.
func ProcsOf(s *Services) *procs.Manager {
	if pm, ok := s.Module(ProcsModuleName).(*ProcsModule); ok {
		return pm.mgr
	}
	return nil
}

// Init implements Module.
func (m *ProcsModule) Init(s *Services) error {
	m.s = s
	c := s.cfg
	mgr, err := procs.NewManager(procs.Config{
		Dir:                    filepath.Join(c.DataDir, "procs"),
		LogCapBytes:            c.Processes.LogCapBytes,
		StopGrace:              c.Processes.StopGrace.D(),
		LeaveOnShutdown:        c.Processes.Shutdown == "leave",
		KeepOrphans:            c.Processes.KeepOrphans,
		MaxRunning:             c.Processes.MaxRunning,
		MaxPerSession:          c.Processes.MaxPerSession,
		MonitorWindow:          c.Monitors.BatchWindow.D(),
		MonitorMaxLines:        c.Monitors.MaxLines,
		MaxMonitorsPerSession:  c.Monitors.MaxPerSession,
		MonitorDefaultDeadline: c.Monitors.DefaultDeadline.D(),
		MonitorMaxDeadline:     c.Monitors.MaxDeadline.D(),
		ExitTailLines:          c.Processes.ExitTailLines,
		IdleReapAfter:          c.Processes.IdleReapAfter.D(),
		QuietCheckin:           c.Processes.QuietCheckin.D(),
		WSAllowPrivate:         c.Monitors.WSAllowPrivate,
		Shell:                  s.shellArgvFor, // the user's shell, snapshot and session env (shell.go)
		ShimBinary:             processShim,
	}, procs.Deps{
		Store: procStore{s},
		Emit: func(sessionID, typ string, payload map[string]any) {
			s.events.Ephemeral(context.Background(), sessionID, typ, payload)
		},
		Enqueue:            s.enqueueOrHold,
		TurnQueued:         s.turnQueued,
		BackgroundDeadline: s.backgroundDeadline,
		SessionBusy:        func(id string) bool { return s.sessionBusy(context.Background(), id) },
		LastUserInput:      s.lastUserInput,
		BackgroundDisabled: s.backgroundTasksDisabled,
		Logger:             s.log,
	})
	if err != nil {
		return err
	}
	m.mgr = mgr
	autoAfter := c.Processes.AutoBackgroundAfter.D()
	if c.Agents.DisableBackgroundTasks {
		autoAfter = -1 // Claude Code's CLAUDE_CODE_DISABLE_BACKGROUND_TASKS
	}
	s.SetShellRunner(procShellRunner{mgr: mgr, autoAfter: autoAfter, defaultTimeout: c.Tools.ShellTimeout.D(), disabled: s.backgroundTasksDisabled})
	s.RegisterToolProvider(func(ws *workspace.Workspace, info builtin.SessionInfo) ([]tools.Tool, error) {
		return builtin.ProcessTools(mgr, ws, info, s.monitorHookList(), s.taskStopRunning, s.taskStopperList()...), nil
	})
	s.RegisterConfigValidator(ConfigPrintSingleShot, func(_ context.Context, c ConfigCheck) error {
		switch c.Value {
		case "", "true", "false":
			return nil
		}
		return NewCodedError(-32602, "invalid params", ConfigPrintSingleShot+" must be true or false")
	})
	s.AddHooks(&agent.Hooks{BeforeToolCall: []func(context.Context, *agent.ToolCallInfo) (*tools.Result, error){m.monitorGate}})
	s.RegisterTurnStartHook(m.deliverNotices)
	s.OnEvent(event.SessionArchived, func(ctx context.Context, env events.Envelope) {
		mgr.StopSession(ctx, env.SessionID, "session archived")
	})
	s.OnEvent(event.SessionTerminated, func(ctx context.Context, env events.Envelope) {
		mgr.StopSession(ctx, env.SessionID, "session terminated")
	})
	return nil
}

// Recover implements Module: background shells that survived under
// their shim are adopted, other processes and monitors are lost (durable
// events, held notices, orphan groups killed), then the automatic inputs
// that were still queued are taken out of the queue (except in sessions
// whose turn resumes). Only an adopted shell that ended while no daemon
// ran starts a model turn, with its completion notice.
func (m *ProcsModule) Recover(ctx context.Context) error {
	if err := m.mgr.Recover(ctx); err != nil {
		return err
	}
	if err := m.s.dequeueAutomaticInputs(ctx); err != nil {
		return err
	}
	// Background shells that outlived the previous daemon are followed
	// again; one that ended meanwhile delivers its completion notice.
	m.mgr.StartAdopted()
	return nil
}

// Close implements Module: managed processes are stopped (or left, see
// processes.shutdown) without exit turns. A daemon handing over to its
// successor leaves its background shells running for it (ARCH-19).
func (m *ProcsModule) Close(ctx context.Context) error {
	if m.s.HandingOver() {
		return m.mgr.Handoff(ctx)
	}
	return m.mgr.Close(ctx)
}

// monitorGate authorizes a command-based monitor call under the
// Bash rules (a monitor runs an arbitrary command, so shell
// permission = monitor permission). Watching an existing process needs
// no shell decision.
func (m *ProcsModule) monitorGate(ctx context.Context, call *agent.ToolCallInfo) (*tools.Result, error) {
	if call.Name != "Monitor" {
		return nil, nil
	}
	var a struct {
		Command     string `json:"command"`
		Description string `json:"description"`
	}
	if err := json.Unmarshal(call.Input, &a); err != nil || strings.TrimSpace(a.Command) == "" {
		return nil, nil // the tool reports bad input itself
	}
	approved, reason, err := m.s.perms.Check(ctx, tools.CheckRequest{
		SessionID: call.SessionID, TurnID: call.TurnID, Tool: "Bash", Operation: "monitor",
		Resource: a.Command, RequestedBy: "agent", CallID: call.CallID, Input: call.Input,
		Summary: "Monitor: " + a.Description + "\n" + a.Command, Effects: []tools.Effect{tools.EffectShell},
	})
	switch {
	case err != nil:
		return &tools.Result{Output: "permission check failed: " + err.Error(), IsError: true}, nil
	case !approved:
		if r, bare := tools.CutBare(reason); bare {
			return &tools.Result{Output: r, IsError: true}, nil
		}
		return &tools.Result{Output: "denied by permission policy: " + reason, IsError: true}, nil
	}
	return nil, nil
}

// deliverNotices hands the notices held for a session to the model as
// additional context of the next user-initiated turn.
func (m *ProcsModule) deliverNotices(ctx context.Context, t TurnStart) (TurnStartDecision, error) {
	if t.Source != SourceUser && t.Source != "" {
		return TurnStartDecision{}, nil
	}
	texts, err := m.s.takeNotices(ctx, t.SessionID)
	if err != nil {
		m.s.log.Warn("procs: take held notices", "session", t.SessionID, "err", err)
		return TurnStartDecision{}, nil // never fail a user's turn over notices
	}
	if len(texts) == 0 {
		return TurnStartDecision{}, nil
	}
	return TurnStartDecision{AdditionalContext: heldNoticesText(texts)}, nil
}

// heldNoticesText is the context the held notices add to the user's
// turn. A held <task-notification> (a task the user stopped) is Claude
// Code's queued notification delivered with the user's message, in its
// in-human-turn frame (BG-35); sxh's own notices (idle reaping, daemon
// shutdown, crash recovery) follow under their header.
func heldNoticesText(texts []string) string {
	var tasks, own []string
	for _, t := range texts {
		if agent.IsTaskNotification(t) || agent.IsHumanTurnNotification(t) {
			tasks = append(tasks, agent.TaskNotificationInHumanTurnText(t))
		} else {
			own = append(own, t)
		}
	}
	if len(own) > 0 {
		tasks = append(tasks, "[sxh notices held since your last turn]\n"+strings.Join(own, "\n\n"))
	}
	return strings.Join(tasks, "\n")
}

// ---- shared helpers of the BE-E1 modules ----

// enqueueTurnID adapts EnqueueInput to the turn-id callbacks of procs,
// scheduler and goals.
func (s *Services) enqueueTurnID(ctx context.Context, sessionID, input, source string, meta map[string]string) (string, error) {
	if s.ShuttingDown() {
		return "", fmt.Errorf("%w: daemon is shutting down", ErrConflict)
	}
	tr, err := s.EnqueueInput(ctx, sessionID, input, source, meta)
	if err != nil {
		return "", err
	}
	return tr.ID, nil
}

// enqueueOrHold is the procs Enqueue callback (process exits, monitor
// events): deliverNotice.
func (s *Services) enqueueOrHold(ctx context.Context, sessionID, input, source string, meta map[string]string) (string, error) {
	return s.deliverNotice(ctx, sessionID, input, source, meta)
}

// noticeAttempts bounds the delivery attempts of one automatic input
// whose session actor did not answer in time.
const noticeAttempts = 3

// deliverNotice hands an automatic input (a task notification: process
// exit, monitor event, subagent completion) to its session exactly once:
// it starts a turn when the session is idle and is queued otherwise.
//
// Nothing is lost on the way. The caller's deadline does not apply (a
// session actor busy with a slow turn-start hook answers late, not
// never): each attempt gets the full turn-start ask timeout, and an
// attempt that timed out is retried with the same idempotency key, so a
// submit the actor still ran is not queued twice. An input the session
// cannot take now (the daemon is stopping, the session is paused, the
// actor never answered) is held as a notice for the session's next user
// turn. Only a session that is gone or closed drops it.
func (s *Services) deliverNotice(ctx context.Context, sessionID, input, source string, meta map[string]string) (string, error) {
	ctx = context.WithoutCancel(ctx)
	key := "notice:" + domain.NewID("ntc")
	var err error
	for attempt := 1; attempt <= noticeAttempts; attempt++ {
		if s.ShuttingDown() {
			err = fmt.Errorf("%w: daemon is shutting down", ErrConflict)
			break
		}
		var tr *turn.Turn
		actx, cancel := context.WithTimeout(ctx, s.turnStartAskTimeout()+askTimeout)
		tr, err = s.TurnSubmitWith(actx, SubmitOptions{SessionID: sessionID, Input: input, Queue: true, Source: source, Meta: meta, IdempotencyKey: key})
		cancel()
		if err == nil {
			return tr.ID, nil
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			break
		}
	}
	if s.noticeHoldable(ctx, sessionID) {
		text := fmt.Sprintf("[sxh] This automatic input (%s) could not be delivered when it arrived (%v); it was not run:\n%s", source, err, input)
		if s.ShuttingDown() {
			text = fmt.Sprintf("[sxh] This automatic input (%s) arrived while the daemon was stopping; it was not run:\n%s", source, input)
		}
		if herr := s.holdNotice(ctx, sessionID, procs.NoticeDequeued, text); herr != nil {
			s.log.Warn("notice: hold undelivered input", "session", sessionID, "err", herr)
		} else {
			s.log.Info("notice: held for the next user turn", "session", sessionID, "source", source, "err", err)
		}
	}
	return "", err
}

// deliverNoticeBlocks is deliverNotice for an input of several text
// blocks, each ending with its own newline but the last.
func (s *Services) deliverNoticeBlocks(ctx context.Context, sessionID string, blocks []string, source string, meta map[string]string) (string, error) {
	if len(blocks) > 1 {
		raw, err := json.Marshal(blocks)
		if err != nil {
			return "", err
		}
		meta[turn.MetaInputBlocks] = string(raw)
	}
	return s.deliverNotice(ctx, sessionID, strings.Join(blocks, ""), source, meta)
}

// noticeHoldable reports whether a session can still receive a held
// notice (it exists and is not closed or terminal).
func (s *Services) noticeHoldable(ctx context.Context, sessionID string) bool {
	sess, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), sessionID)
	return err == nil && !sess.Status.Terminal() && !sess.Closed()
}

// turnQueued reports whether a turn is still waiting in its session
// queue (back-pressure of monitors, schedules and goals).
func (s *Services) turnQueued(ctx context.Context, turnID string) bool {
	tr, err := s.repos.Turns.GetTx(ctx, s.db.SQL(), turnID)
	return err == nil && tr.Status == turn.Queued
}

// holdNotice durably holds a notice for a session's agent.
func (s *Services) holdNotice(ctx context.Context, sessionID, kind, text string) error {
	return s.db.WithTx(ctx, func(tx *sqlTx) error {
		return sqlite.NoticeRepo{}.AddTx(ctx, tx, sessionID, kind, text, time.Now().UTC())
	})
}

// takeNotices returns and marks delivered the session's held notices.
func (s *Services) takeNotices(ctx context.Context, sessionID string) ([]string, error) {
	var out []string
	err := s.db.WithTx(ctx, func(tx *sqlTx) error {
		var err error
		out, err = sqlite.NoticeRepo{}.TakeTx(ctx, tx, sessionID, time.Now().UTC())
		return err
	})
	return out, err
}

// automaticKinds are the system-source inputs of BE-E1 that a restart
// must not run (user-requested ones, such as a goal's first turn, stay).
var automaticKinds = map[string]bool{
	procs.KindProcessExit:  true,
	procs.KindProcessLost:  true,
	goals.KindGoalContinue: true,
	goals.KindGoalCheckin:  true,
}

func isAutomaticInput(meta map[string]string) bool {
	switch meta["source"] {
	case SourceMonitor, SourceSchedule:
		return true
	case SourceSystem:
		return automaticKinds[meta[procs.MetaKind]]
	}
	return false
}

// dequeueAutomaticInputs removes the automatic inputs that were still
// queued when the daemon stopped, so that the queue drain after recovery
// does not start a model turn nobody asked for. Sessions whose turn is
// resumed keep their queue. Each input is held as a
// notice instead (and the dequeue is visible as turn.cancelled with
// error "dequeued").
func (s *Services) dequeueAutomaticInputs(ctx context.Context) error {
	ids, err := s.repos.Turns.SessionsWithQueuedTx(ctx, s.db.SQL())
	if err != nil {
		return fmt.Errorf("procs: queued sessions: %w", err)
	}
	for _, sid := range ids {
		if s.resuming(sid) {
			// The session's turn continues (resume.go): its queue runs
			// after it, as it would have without the restart.
			continue
		}
		queued, err := s.repos.Turns.QueuedBySessionTx(ctx, s.db.SQL(), sid)
		if err != nil {
			return fmt.Errorf("procs: queued turns: %w", err)
		}
		for _, tr := range queued {
			if !isAutomaticInput(tr.Metadata) {
				continue
			}
			if _, err := s.TurnQueueRemove(ctx, tr.ID); err != nil {
				s.log.Warn("procs: dequeue automatic input", "turn", tr.ID, "err", err)
				continue
			}
			text := fmt.Sprintf("[sxh] This automatic input (%s) was waiting in the queue when the daemon stopped; it was not run after the restart:\n%s",
				tr.Metadata["source"], tr.Input)
			if err := s.holdNotice(ctx, sid, procs.NoticeDequeued, text); err != nil {
				return fmt.Errorf("procs: hold dequeued input: %w", err)
			}
		}
	}
	return nil
}

// ---- store adapter: records + durable events in one transaction ----

type procStore struct{ s *Services }

func areaEvents[E any](evs []E, conv func(E) (string, map[string]any)) []Event {
	out := make([]Event, 0, len(evs))
	for _, e := range evs {
		typ, payload := conv(e)
		out = append(out, evm(typ, payload))
	}
	return out
}

func procEvents(evs []procs.Event) []Event {
	return areaEvents(evs, func(e procs.Event) (string, map[string]any) { return e.Type, e.Payload })
}

func procErr(err error) error {
	if errors.Is(err, sqlite.ErrNotFound) {
		return fmt.Errorf("%w: %v", procs.ErrNotFound, err)
	}
	return err
}

func (st procStore) InsertProcess(ctx context.Context, p *procs.Process, evs ...procs.Event) error {
	_, err := st.s.events.Commit(ctx, p.SessionID, func(tx *sqlTx) error {
		return sqlite.ProcessRepo{}.InsertTx(ctx, tx, p)
	}, procEvents(evs)...)
	return procErr(err)
}

func (st procStore) UpdateProcess(ctx context.Context, p *procs.Process, evs ...procs.Event) error {
	_, err := st.s.events.Commit(ctx, p.SessionID, func(tx *sqlTx) error {
		return sqlite.ProcessRepo{}.UpdateTx(ctx, tx, p)
	}, procEvents(evs)...)
	return procErr(err)
}

func (st procStore) GetProcess(ctx context.Context, id string) (*procs.Process, error) {
	p, err := sqlite.ProcessRepo{}.GetTx(ctx, st.s.db.SQL(), id)
	return p, procErr(err)
}

func (st procStore) ListProcesses(ctx context.Context, sessionID string) ([]*procs.Process, error) {
	return sqlite.ProcessRepo{}.ListTx(ctx, st.s.db.SQL(), sessionID, 0)
}

func (st procStore) RunningProcesses(ctx context.Context) ([]*procs.Process, error) {
	return sqlite.ProcessRepo{}.RunningTx(ctx, st.s.db.SQL())
}

func (st procStore) InsertMonitor(ctx context.Context, m *procs.Monitor, evs ...procs.Event) error {
	_, err := st.s.events.Commit(ctx, m.SessionID, func(tx *sqlTx) error {
		return sqlite.MonitorRepo{}.InsertTx(ctx, tx, m)
	}, procEvents(evs)...)
	return procErr(err)
}

func (st procStore) UpdateMonitor(ctx context.Context, m *procs.Monitor, evs ...procs.Event) error {
	_, err := st.s.events.Commit(ctx, m.SessionID, func(tx *sqlTx) error {
		return sqlite.MonitorRepo{}.UpdateTx(ctx, tx, m)
	}, procEvents(evs)...)
	return procErr(err)
}

func (st procStore) GetMonitor(ctx context.Context, id string) (*procs.Monitor, error) {
	m, err := sqlite.MonitorRepo{}.GetTx(ctx, st.s.db.SQL(), id)
	return m, procErr(err)
}

func (st procStore) ListMonitors(ctx context.Context, sessionID string) ([]*procs.Monitor, error) {
	return sqlite.MonitorRepo{}.ListTx(ctx, st.s.db.SQL(), sessionID, 0)
}

func (st procStore) ActiveMonitors(ctx context.Context) ([]*procs.Monitor, error) {
	return sqlite.MonitorRepo{}.ActiveTx(ctx, st.s.db.SQL())
}

// MoveProcess gives a process another session (procs.SessionMover):
// the old session records process.moved, the new one process.started.
func (st procStore) MoveProcess(ctx context.Context, p *procs.Process, from string, fromEvs, toEvs []procs.Event) error {
	if _, err := st.s.events.Commit(ctx, p.SessionID, func(tx *sqlTx) error {
		return sqlite.ProcessRepo{}.MoveTx(ctx, tx, p.ID, p.SessionID)
	}, procEvents(toEvs)...); err != nil {
		return procErr(err)
	}
	_, err := st.s.events.Commit(ctx, from, func(*sqlTx) error { return nil }, procEvents(fromEvs)...)
	return procErr(err)
}

// MoveMonitor gives a monitor another session (procs.SessionMover).
func (st procStore) MoveMonitor(ctx context.Context, m *procs.Monitor, from string, fromEvs, toEvs []procs.Event) error {
	if _, err := st.s.events.Commit(ctx, m.SessionID, func(tx *sqlTx) error {
		return sqlite.MonitorRepo{}.MoveTx(ctx, tx, m.ID, m.SessionID)
	}, procEvents(toEvs)...); err != nil {
		return procErr(err)
	}
	_, err := st.s.events.Commit(ctx, from, func(*sqlTx) error { return nil }, procEvents(fromEvs)...)
	return procErr(err)
}

func (st procStore) AddNotice(ctx context.Context, sessionID, kind, text string) error {
	return st.s.holdNotice(ctx, sessionID, kind, text)
}

func (st procStore) TakeNotices(ctx context.Context, sessionID string) ([]string, error) {
	return st.s.takeNotices(ctx, sessionID)
}

// ---- Bash runner ----

type procShellRunner struct {
	mgr       *procs.Manager
	autoAfter time.Duration
	// disabled reports a session with background tasks off.
	disabled func(sessionID string) bool
	// defaultTimeout is tools.shell_timeout: an auto_background_after at
	// or above it means "at the timeout".
	defaultTimeout time.Duration
}

// autoBackgroundAfter resolves processes.auto_background_after for a
// call with its own timeout. "At the timeout instead of killing" (a
// value at or above the default timeout) follows the call's timeout, so
// a longer timeout the model asked for is not cut short, and a shorter
// one still backgrounds instead of killing (BG-07).
//
// 0 is Claude Code's default: at the call's timeout (its own or the
// default); negative is off.
func (r procShellRunner) autoBackgroundAfter(callTimeout time.Duration) time.Duration {
	if r.autoAfter < 0 {
		return 0
	}
	if r.autoAfter == 0 {
		if callTimeout > 0 {
			return callTimeout
		}
		return r.defaultTimeout
	}
	if r.autoAfter > 0 && r.defaultTimeout > 0 && r.autoAfter >= r.defaultTimeout && callTimeout > r.autoAfter {
		return callTimeout
	}
	return r.autoAfter
}

func (r procShellRunner) RunShell(ctx context.Context, req builtin.ShellRequest) (execution.Result, *builtin.BackgroundProcess, error) {
	autoAfter := r.autoBackgroundAfter(req.Timeout)
	if r.disabled != nil && r.disabled(req.SessionID) {
		autoAfter = 0 // background tasks are off in this session
	}
	// Claude Code 2.1.349 dropped 2.1.337's exemption of a command that
	// starts with sleep (the bundle's d8i): a long sleep runs and moves
	// to the background at its timeout like any command (D349-45).
	res, err := r.mgr.RunForeground(ctx, procs.ForegroundSpec{
		SessionID: req.SessionID, TurnID: req.TurnID, CallID: req.CallID, Command: req.Command,
		Name: req.Description, Argv: req.Argv,
		Cwd: req.Dir, Env: req.Env, Timeout: req.Timeout, MaxOutputBytes: req.MaxOutputBytes,
		OnOutput: req.OnOutput, OnExit: req.OnExit, AutoBackgroundAfter: autoAfter,
		// One pipe: the model reads the output in the order it was
		// written, as Claude Code's Bash tool does (TOOL-87).
		MergeOutput: true,
	})
	out := execution.Result{ExitCode: res.ExitCode, Stdout: res.Stdout, Stderr: res.Stderr, Duration: res.Duration, TimedOut: res.TimedOut}
	if sig, err := execution.ParseSignal(res.Signal); err == nil && res.Signal != "" && !res.TimedOut {
		out.ExitCode, out.Signal = -1, int(sig) // the Bash tool names it (as execution.Run reports it)
	}
	if err != nil {
		return out, nil, err
	}
	if bg := res.Backgrounded; bg != nil {
		after := time.Duration(0)
		if res.Auto {
			after = autoAfter
		}
		return out, &builtin.BackgroundProcess{ID: bg.ID, PID: bg.PID, Auto: res.Auto, LogPath: bg.LogPath, After: after, Timeout: req.Timeout,
			ForMessage: procs.ForMessage(res.Via), ForAgentReport: res.Via == procs.ViaAgentReport || res.Via == procs.ViaSleep}, nil
	}
	return out, nil, nil
}

func (r procShellRunner) StartBackground(ctx context.Context, req builtin.ShellRequest) (*builtin.BackgroundProcess, error) {
	rec, err := r.mgr.Start(ctx, procs.StartSpec{
		SessionID: req.SessionID, TurnID: req.TurnID, CallID: req.CallID, Command: req.Command,
		Name: req.Description, Argv: req.Argv,
		Cwd: req.Dir, Env: req.Env, StartedBy: procs.StartedByAgent, NotifyOnExit: true, MergeOutput: true,
		Timeout: req.Timeout, OnExit: req.OnExit,
	})
	if err != nil {
		return nil, err
	}
	return &builtin.BackgroundProcess{ID: rec.ID, PID: rec.PID, LogPath: rec.LogPath}, nil
}

// ---- scheduler and goals stores (used by their modules) ----

type schedStore struct{ s *Services }

func schedEvents(evs []scheduler.Event) []Event {
	return areaEvents(evs, func(e scheduler.Event) (string, map[string]any) { return e.Type, e.Payload })
}

func schedErr(err error) error {
	switch {
	case errors.Is(err, sqlite.ErrNotFound):
		return fmt.Errorf("%w: %v", scheduler.ErrNotFound, err)
	case errors.Is(err, sqlite.ErrConflict):
		return fmt.Errorf("%w: %v", scheduler.ErrConflict, err)
	}
	return err
}

func (st schedStore) Insert(ctx context.Context, sch *scheduler.Schedule, evs ...scheduler.Event) error {
	_, err := st.s.events.Commit(ctx, sch.SessionID, func(tx *sqlTx) error {
		return sqlite.ScheduleRepo{}.InsertTx(ctx, tx, sch)
	}, schedEvents(evs)...)
	return schedErr(err)
}

func (st schedStore) Update(ctx context.Context, sch *scheduler.Schedule, evs ...scheduler.Event) error {
	v := sch.Version
	_, err := st.s.events.Commit(ctx, sch.SessionID, func(tx *sqlTx) error {
		sch.Version = v // a busy retry re-runs this function
		return sqlite.ScheduleRepo{}.UpdateTx(ctx, tx, sch)
	}, schedEvents(evs)...)
	if err != nil {
		sch.Version = v
	}
	return schedErr(err)
}

func (st schedStore) Delete(ctx context.Context, sch *scheduler.Schedule, evs ...scheduler.Event) error {
	_, err := st.s.events.Commit(ctx, sch.SessionID, func(tx *sqlTx) error {
		return sqlite.ScheduleRepo{}.DeleteTx(ctx, tx, sch.ID)
	}, schedEvents(evs)...)
	return schedErr(err)
}

func (st schedStore) Get(ctx context.Context, id string) (*scheduler.Schedule, error) {
	sch, err := sqlite.ScheduleRepo{}.GetTx(ctx, st.s.db.SQL(), id)
	return sch, schedErr(err)
}

func (st schedStore) List(ctx context.Context, sessionID string) ([]*scheduler.Schedule, error) {
	return sqlite.ScheduleRepo{}.ListTx(ctx, st.s.db.SQL(), sessionID)
}

func (st schedStore) Due(ctx context.Context, now time.Time) ([]*scheduler.Schedule, error) {
	return sqlite.ScheduleRepo{}.DueTx(ctx, st.s.db.SQL(), now)
}

func (st schedStore) PruneEnded(ctx context.Context, cutoff time.Time) (int, error) {
	var n int
	err := st.s.db.WithTx(ctx, func(tx *sqlTx) error {
		var err error
		n, err = sqlite.ScheduleRepo{}.PruneEndedTx(ctx, tx, cutoff)
		return err
	})
	return n, err
}

type goalStore struct{ s *Services }

func goalEvents(evs []goals.Event) []Event {
	return areaEvents(evs, func(e goals.Event) (string, map[string]any) { return e.Type, e.Payload })
}

func (st goalStore) Get(ctx context.Context, sessionID string) (*goals.Goal, error) {
	g, err := sqlite.GoalRepo{}.GetTx(ctx, st.s.db.SQL(), sessionID)
	if errors.Is(err, sqlite.ErrNotFound) {
		return nil, goals.ErrNotFound
	}
	return g, err
}

func (st goalStore) Put(ctx context.Context, g *goals.Goal, evs ...goals.Event) error {
	_, err := st.s.events.Commit(ctx, g.SessionID, func(tx *sqlTx) error {
		return sqlite.GoalRepo{}.PutTx(ctx, tx, g)
	}, goalEvents(evs)...)
	return err
}

func (st goalStore) Delete(ctx context.Context, sessionID string, evs ...goals.Event) error {
	_, err := st.s.events.Commit(ctx, sessionID, func(tx *sqlTx) error {
		return sqlite.GoalRepo{}.DeleteTx(ctx, tx, sessionID)
	}, goalEvents(evs)...)
	return err
}

// bgWork tracks goroutines a module starts (listeners hand slow work to
// them) so Close can wait for them.
type bgWork struct {
	mu     sync.Mutex
	wg     sync.WaitGroup
	ctx    context.Context
	cancel context.CancelFunc
	closed bool
}

func newBgWork() *bgWork {
	ctx, cancel := context.WithCancel(context.Background())
	return &bgWork{ctx: ctx, cancel: cancel}
}

func (b *bgWork) spawn(fn func(ctx context.Context)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		fn(b.ctx)
	}()
}

func (b *bgWork) close(ctx context.Context) error {
	b.mu.Lock()
	b.closed = true
	b.mu.Unlock()
	b.cancel()
	done := make(chan struct{})
	go func() { b.wg.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Background time limit (Claude Code 2.1.337: fzt, pzt, eje, f9o). In a
// session nobody watches (-p, the SDK: entrypoint sdk-cli, or a session
// marked non-interactive) a background command is stopped when it has
// run for its limit: the call's `timeout`, else 30 minutes
// (BASH_DEFAULT_BACKGROUND_TIMEOUT_MS raises it; 10 minutes for a
// single-prompt -p run), never under the Bash default timeout and at
// most 2 hours (or BASH_MAX_TIMEOUT_MS when that is longer).
const (
	bgDefaultLimit    = 30 * time.Minute // lRd
	bgPrintLimit      = 10 * time.Minute // vn
	bgMaxLimit        = 2 * time.Hour    // Wci
	envBashBgTimeout  = "BASH_DEFAULT_BACKGROUND_TIMEOUT_MS"
	bgMaxMilliseconds = 2147483647
)

// ConfigPrintSingleShot marks a -p session that runs one text prompt
// (not --input-format stream-json): its background limit is 10 minutes.
const ConfigPrintSingleShot = "print_single_shot"

// printSingleShot reports whether the root of sessionID's tree is a -p
// run of one text prompt.
func (s *Services) printSingleShot(ctx context.Context, sessionID string) bool {
	root, _ := s.unattendedRoot(ctx, sessionID)
	return root != nil && root.Config[ConfigPrintSingleShot] == "true"
}

// backgroundLimits returns the default background time limit of the
// session and its maximum; 0, 0 for a session someone watches.
func (s *Services) backgroundLimits(sessionID string) (def, max time.Duration) {
	ctx := context.Background()
	root, unattended := s.unattendedRoot(ctx, sessionID)
	if !unattended {
		return 0, 0
	}
	lookup := s.SessionEnvLookup(ctx, sessionID)
	fgDef, fgMax := bashTimeouts(lookup)
	if fgDef <= 0 {
		fgDef = s.cfg.Tools.ShellTimeout.D()
	}
	if fgDef <= 0 {
		fgDef = builtin.DefaultShellConfig().Timeout
	}
	if fgMax <= 0 {
		fgMax = s.cfg.Tools.MaxTimeout()
	}
	if fgMax < fgDef {
		fgMax = fgDef
	}
	max = bgMaxLimit
	if fgMax > max {
		max = fgMax
	}
	if max > bgMaxMilliseconds*time.Millisecond {
		max = bgMaxMilliseconds * time.Millisecond
	}
	if root.Config[ConfigPrintSingleShot] == "true" {
		def = bgPrintLimit
	} else {
		def = bgDefaultLimit
		if n, ok := EnvInt(lookup, envBashBgTimeout, 1, 0); ok && time.Duration(n)*time.Millisecond > def {
			def = time.Duration(n) * time.Millisecond
		}
	}
	if def < fgDef {
		def = fgDef
	}
	if def > max {
		def = max
	}
	return def, max
}

// unattendedRoot returns the root session of sessionID's tree and
// whether nobody watches it (Claude Code's non-interactive session: -p,
// the SDK).
func (s *Services) unattendedRoot(ctx context.Context, sessionID string) (*session.Session, bool) {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return nil, false
	}
	root := sess
	if am := s.Agents(); am != nil && sess.Kind == session.KindSubagent {
		if r, err := s.SessionGet(ctx, am.rootOf(ctx, sess.ID)); err == nil {
			root = r
		}
	}
	return root, root.Config[ConfigEntrypoint] == EntrypointHeadless || root.Config[ConfigNonInteractive] == "true"
}

// Unattended reports a session nobody watches (-p, the SDK).
func (s *Services) Unattended(ctx context.Context, sessionID string) bool {
	_, un := s.unattendedRoot(ctx, sessionID)
	return un
}

// BackgroundTasksDisabled is backgroundTasksDisabled for other modules.
func (s *Services) BackgroundTasksDisabled(sessionID string) bool {
	return s.backgroundTasksDisabled(sessionID)
}

// backgroundDeadline is procs.Deps.BackgroundDeadline: the limit of a
// command started with the given timeout.
func (s *Services) backgroundDeadline(sessionID string, requested time.Duration) (limit, max time.Duration) {
	def, max := s.backgroundLimits(sessionID)
	if def <= 0 {
		return 0, 0
	}
	limit = def
	if requested > 0 {
		limit = requested
	}
	if limit > max {
		limit = max
	}
	return limit, max
}

// lastUserInput is when the user last sent input to the session (zero
// when never or unknown).
func (s *Services) lastUserInput(sessionID string) time.Time {
	var at sql.NullInt64 // UnixNano
	err := s.db.SQL().QueryRowContext(context.Background(),
		`SELECT MAX(created_at) FROM turns WHERE session_id=? AND json_extract(metadata, '$.source')=?`, sessionID, SourceUser).Scan(&at)
	if err != nil || !at.Valid || at.Int64 <= 0 {
		return time.Time{}
	}
	return time.Unix(0, at.Int64)
}

// envDisableBackgroundTasks is Claude Code's switch that turns every
// background task off.
const envDisableBackgroundTasks = "CLAUDE_CODE_DISABLE_BACKGROUND_TASKS"

// backgroundTasksDisabled reports a session in which nothing runs in
// the background (Claude Code's v_): agents.disable_background_tasks
// (the daemon's SXH_DISABLE_BACKGROUND_TASKS), or the variable in the
// session's environment (settings env). Bash then has no
// run_in_background, Ctrl+B (tool.background) answers "Background
// tasks are disabled in this session.", nothing is moved for a message
// or at a timeout, and MCP calls are not moved either.
func (s *Services) backgroundTasksDisabled(sessionID string) bool {
	if s.cfg.Agents.DisableBackgroundTasks {
		return true
	}
	return EnvTruthy(s.SessionEnvLookup(context.Background(), sessionID), envDisableBackgroundTasks)
}
