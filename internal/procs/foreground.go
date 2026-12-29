package procs

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/sxh-io/sxh/internal/execution"
)

// ForegroundSpec describes a foreground shell execution (an
// Bash tool call) run through the manager so that it can be
// promoted to a managed background process while it runs.
type ForegroundSpec struct {
	SessionID string
	TurnID    string
	CallID    string
	Command   string
	// Name is a short description of the command (the Bash
	// description); Argv is executed instead of the configured shell
	// running Command when set (see StartSpec.Argv).
	Name string
	Argv []string
	Cwd  string
	Env  []string
	// Timeout kills the process group when it elapses (default 60s).
	Timeout time.Duration
	// MaxOutputBytes caps each buffered stream of the result (default
	// 1 MiB). OnOutput still sees everything.
	MaxOutputBytes int64
	// OnOutput receives output chunks as they arrive (live tool.output).
	// It must not block; p must not be retained.
	OnOutput func(stream string, p []byte)
	// AutoBackgroundAfter promotes the run to the background instead of
	// waiting further once it has run this long; a value >= Timeout
	// promotes it at the timeout instead of killing it. 0 disables.
	AutoBackgroundAfter time.Duration
	// StartedBy records who started the command (default
	// StartedByAgent): StartedByUser for a user "!" command.
	StartedBy string
	// MergeOutput gives the command one pipe for stdout and stderr (see
	// StartSpec.MergeOutput).
	MergeOutput bool
	// OnExit is StartSpec.OnExit, for a run that moved to the
	// background.
	OnExit func(rec Process) ExitNote
	// OnStart is called once the command runs, with its process id:
	// the id it keeps if it moves to the background. It must not block.
	OnStart func(processID string)
}

// ForegroundResult is the outcome of a foreground run.
type ForegroundResult struct {
	ExitCode int
	Signal   string
	Stdout   []byte
	Stderr   []byte
	Duration time.Duration
	TimedOut bool
	// Backgrounded is set when the run was promoted: the process keeps
	// running as this managed process and Stdout/Stderr hold the output
	// captured so far. ExitCode is meaningless then.
	Backgrounded *Process
	// Auto is true when the promotion came from AutoBackgroundAfter.
	Auto bool
	// Via is what promoted the run: ViaToolBackground (the user's
	// Ctrl+B), ViaSendNow (a message sent now) or ViaAutoBackground.
	Via string
}

// What promotes a foreground run (process.started "via").
const (
	ViaToolBackground = "tool.background"
	ViaAutoBackground = "auto_background"
	// ViaSendNow: the run was moved so that a message the user sent
	// while it ran reaches the model (turn.send_now, COMP-30).
	ViaSendNow = "send_now"
	// ViaAgentMessage: moved so that a message another agent sent to
	// this one is read at once (Claude Code's SendMessage "Moved N
	// running tool call(s) to the background", 2.1.317).
	ViaAgentMessage = "agent_message"
	// ViaAgentReport: moved after a minute so that a subagent's message
	// or report waiting behind it is read (backgroundedForAgentReport).
	ViaAgentReport = "agent_report"
	// ViaSleep: a sleeping command moved so that a person's message
	// waiting behind it is read.
	ViaSleep = "sleep_for_message"
)

// ForMessage reports a promotion made so that a waiting message is read.
func ForMessage(via string) bool {
	return via == ViaSendNow || via == ViaAgentMessage || via == ViaAgentReport || via == ViaSleep
}

// fgState is the capture state of a foreground run. It is guarded by the
// owning proc's mutex.
type fgState struct {
	limit    int64
	stdout   []byte
	stderr   []byte
	onOutput func(string, []byte)
	promoted chan struct{} // closed by Background
	detached bool
	// stopped is set when the run is stopped (timeout, cancellation):
	// what the command writes once it got SIGTERM is not part of the
	// result, as in Claude Code 2.1.337, whose result is made when the
	// stop begins.
	stopped bool
	// reported is set when RunForeground returns. Until then a promoted
	// run that exits is reported by the call itself, with its whole
	// output, and finish sends no exit notice; after a "moved to the
	// background" result the exit notice reports it. Either way the
	// model hears of the end once (Claude Code 2.1.336: a backgrounded
	// Bash call whose command finishes before the call returns returns
	// the result and marks the task notified).
	reported bool
	code     int
	signal   string
	via      string // what promoted the run (promote)
	// timeout is the call's own time limit (ForegroundSpec.Timeout).
	timeout time.Duration
}

func (f *fgState) capture(stream string, b []byte) {
	if f.detached || f.stopped {
		return
	}
	dst := &f.stdout
	if stream == "stderr" {
		dst = &f.stderr
	}
	if room := f.limit - int64(len(*dst)); room > 0 {
		if int64(len(b)) > room {
			*dst = append(*dst, b[:room]...)
		} else {
			*dst = append(*dst, b...)
		}
	}
	if f.onOutput != nil {
		f.onOutput(stream, b)
	}
}

func (f *fgState) finish(code int, signal string) { f.code, f.signal = code, signal }

// shimStopAckWait bounds the wait for the shim's answer to a stop
// request.
const shimStopAckWait = 2 * time.Second

// ForegroundKillGrace is the time between SIGTERM and SIGKILL when a
// foreground run is stopped (timeout, cancellation).
var ForegroundKillGrace = execution.DefaultGrace

func fgKey(sessionID, callID string) string { return sessionID + "\x00" + callID }

// RunForeground runs a shell command and waits for it. The run ends in
// one of four ways: the process exits; the timeout elapses (the process
// group is killed, TimedOut); ctx is cancelled (the group is killed and
// ctx.Err() returned); or the run is promoted to the background by
// Background or AutoBackgroundAfter (Backgrounded is set and the process
// keeps running under the manager).
func (m *Manager) RunForeground(ctx context.Context, spec ForegroundSpec) (ForegroundResult, error) {
	if spec.Timeout <= 0 {
		spec.Timeout = 60 * time.Second
	}
	if spec.MaxOutputBytes <= 0 {
		spec.MaxOutputBytes = 1 << 20
	}
	ss := StartSpec{
		SessionID: spec.SessionID, TurnID: spec.TurnID, CallID: spec.CallID,
		Command: spec.Command, Name: spec.Name, Argv: spec.Argv, Cwd: spec.Cwd, Env: spec.Env, StartedBy: spec.StartedBy,
		NotifyOnExit: true, MergeOutput: spec.MergeOutput, OnExit: spec.OnExit,
	}
	if ss.StartedBy == "" {
		ss.StartedBy = StartedByAgent
	}
	if ss.SessionID == "" {
		ss.SessionID = "-" // direct tool use outside a session: never promotable
	}
	if err := ss.validate(); err != nil {
		return ForegroundResult{}, err
	}
	ss.SessionID = spec.SessionID
	fg := &fgState{limit: spec.MaxOutputBytes, onOutput: spec.OnOutput, promoted: make(chan struct{}), timeout: spec.Timeout}
	start := time.Now()
	p, err := m.spawn(ss, fg, false, nil)
	if err != nil {
		return ForegroundResult{}, err
	}
	if spec.OnStart != nil {
		spec.OnStart(p.rec.ID) // set at spawn, never changed
	}
	promotable := spec.SessionID != "" && spec.CallID != ""
	if promotable {
		key := fgKey(spec.SessionID, spec.CallID)
		m.mu.Lock()
		m.fg[key] = p
		m.mu.Unlock()
		defer func() {
			m.mu.Lock()
			if m.fg[key] == p {
				delete(m.fg, key)
			}
			m.mu.Unlock()
		}()
	}

	timeout := time.NewTimer(spec.Timeout)
	defer timeout.Stop()
	var auto <-chan time.Time
	if promotable && spec.AutoBackgroundAfter > 0 && spec.AutoBackgroundAfter < spec.Timeout {
		t := time.NewTimer(spec.AutoBackgroundAfter)
		defer t.Stop()
		auto = t.C
	}
	resultLocked := func() ForegroundResult {
		return ForegroundResult{
			ExitCode: fg.code, Signal: fg.signal, Duration: time.Since(start),
			Stdout: append([]byte(nil), fg.stdout...), Stderr: append([]byte(nil), fg.stderr...),
		}
	}
	result := func() ForegroundResult {
		p.mu.Lock()
		defer p.mu.Unlock()
		fg.reported = true
		return resultLocked()
	}
	// backgrounded reports a promoted run as moved to the background,
	// unless the command already ended: then the call returns its result
	// and no exit notice follows (fgState.reported).
	backgrounded := func(isAuto bool) ForegroundResult {
		p.mu.Lock()
		defer p.mu.Unlock()
		fg.reported = true
		res := resultLocked()
		if p.exited {
			return res
		}
		fg.detached = true
		rec := p.rec
		res.Backgrounded, res.Auto, res.Via = &rec, isAuto, fg.via
		return res
	}
	// kill ends the group unless the run was promoted meanwhile: SIGTERM,
	// then SIGKILL to what is left of it after the grace period, as
	// Claude Code 2.1.337 stops a Bash command.
	kill := func() (promotedInstead bool) {
		p.mu.Lock()
		if p.managed {
			p.mu.Unlock()
			return true
		}
		grp := groupOf(p.rec)
		// Mark the run as ending so a late promotion is refused.
		p.stopRequested = true
		cut, ctl := p.stopCut, p.ctl
		p.mu.Unlock()
		// Cut the output now: what the command wrote before the stop is
		// kept, even if still in a pipe; what it writes once it got
		// SIGTERM is not (Claude Code makes the result when the stop
		// begins).
		switch {
		case p.out != nil:
			p.out.Stop()
		case cut != nil && ctl != nil:
			if _, err := ctl.Write([]byte{shimStopByte}); err == nil {
				select {
				case <-cut:
				case <-p.done:
				case <-time.After(shimStopAckWait):
				}
			}
		}
		p.mu.Lock()
		fg.stopped = true
		p.mu.Unlock()
		grp.Terminate(ForegroundKillGrace)
		select {
		case <-p.done:
		case <-time.After(m.cfg.WaitDelay + shutdownExtraWait):
		}
		return false
	}
	isAuto := false
	for {
		select {
		case <-p.done:
			return result(), nil // promoted or not: the call reports the end
		case <-fg.promoted:
			if m.promotedHook != nil {
				m.promotedHook(p.done)
			}
			return backgrounded(isAuto), nil
		case <-auto:
			auto = nil
			if _, err := m.promote(p, ViaAutoBackground); err == nil {
				isAuto = true
			}
		case <-timeout.C:
			if promotable && spec.AutoBackgroundAfter >= spec.Timeout {
				// Background instead of killing at the timeout.
				if _, err := m.promote(p, ViaAutoBackground); err == nil {
					isAuto = true
					continue // fg.promoted is closed: returns backgrounded
				}
			}
			if kill() {
				return backgrounded(isAuto), nil
			}
			res := result()
			// Claude Code reports 143 for a command stopped at its
			// timeout, whatever it did with the SIGTERM.
			res.TimedOut, res.ExitCode, res.Signal = true, execution.TimeoutExitCode, "TERM"
			return res, nil
		case <-ctx.Done():
			// The caller's deadline (the tool executor's timeout) is the
			// same timeout seen from outside: background instead of
			// killing when configured to. A cancellation still kills.
			if promotable && spec.AutoBackgroundAfter >= spec.Timeout && errors.Is(ctx.Err(), context.DeadlineExceeded) {
				if _, err := m.promote(p, ViaAutoBackground); err == nil {
					return backgrounded(true), nil
				}
			}
			if kill() {
				return backgrounded(isAuto), nil
			}
			return result(), ctx.Err()
		}
	}
}

// Background promotes the running foreground execution of the given tool
// call to a managed background process (durable process.started with
// promoted=true). The tool call returns early; output keeps flowing into
// the process log, which starts at the beginning of the command's output.
// fgRegisterWait is how long Background waits for a call that has not
// registered its process yet.
const fgRegisterWait = 3 * time.Second

// ErrBackgroundDisabled is Claude Code's answer to a request to move a
// command to the background in a session with background tasks off
// (the bundle's qTn).
var ErrBackgroundDisabled = fmt.Errorf("%w: Background tasks are disabled in this session.", ErrConflict)

func (m *Manager) Background(ctx context.Context, sessionID, callID string) (*Process, error) {
	return m.BackgroundVia(ctx, sessionID, callID, ViaToolBackground)
}

// BackgroundVia is Background with the reason recorded in
// process.started and reported to the tool call (ForegroundResult.Via).
func (m *Manager) BackgroundVia(ctx context.Context, sessionID, callID, via string) (*Process, error) {
	if sessionID == "" || callID == "" {
		return nil, fmt.Errorf("%w: session_id and call_id are required", ErrInvalid)
	}
	if m.deps.BackgroundDisabled != nil && m.deps.BackgroundDisabled(sessionID) {
		return nil, ErrBackgroundDisabled
	}
	// The client sees the call running as soon as the tool starts; the
	// command registers here a moment later, once its process exists.
	// A request in that window waits for it rather than failing.
	deadline := time.Now().Add(fgRegisterWait)
	var p *proc
	for {
		m.mu.Lock()
		p = m.fg[fgKey(sessionID, callID)]
		m.mu.Unlock()
		if p != nil || time.Now().After(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
	if p == nil {
		return nil, fmt.Errorf("%w: no running shell execution for call %s", ErrNotFound, callID)
	}
	if forAgent(via) {
		p.mu.Lock()
		command := p.rec.Command
		p.mu.Unlock()
		if CommitsOrPushes(command) {
			return nil, ErrKeepsForeground
		}
	}
	if err := m.checkLimits(sessionID); err != nil {
		return nil, err
	}
	return m.promote(p, via)
}

// ForegroundCall returns the command and start time of the session's
// running foreground shell execution of a call; ok is false when the
// call runs no registered foreground command.
func (m *Manager) ForegroundCall(sessionID, callID string) (command string, startedAt time.Time, ok bool) {
	m.mu.Lock()
	p := m.fg[fgKey(sessionID, callID)]
	m.mu.Unlock()
	if p == nil {
		return "", time.Time{}, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.rec.Command, p.rec.StartedAt, true
}

// ForegroundCalls lists the call ids of the session's running foreground
// shell executions (those tool.background can promote).
func (m *Manager) ForegroundCalls(sessionID string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for _, p := range m.fg {
		if p.rec.SessionID == sessionID {
			out = append(out, p.rec.CallID)
		}
	}
	return out
}

func (m *Manager) promote(p *proc, via string) (*Process, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case p.managed:
		rec := p.rec
		return &rec, nil // already promoted: idempotent
	case p.exited || p.stopRequested:
		return nil, fmt.Errorf("%w: the command already finished", ErrConflict)
	}
	p.rec.Promoted = true
	rec := p.rec
	rec.OutputBytes = p.log.end()
	payload := startedPayload(rec)
	payload["via"] = via
	payload["output_bytes"] = rec.OutputBytes
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := m.deps.Store.InsertProcess(ctx, &rec, Event{Type: EventProcessStarted, Payload: payload}); err != nil {
		p.rec.Promoted = false
		return nil, fmt.Errorf("procs: record process: %w", err)
	}
	p.managed = true
	if p.fg != nil {
		p.fg.via = via
	}
	if p.ctl != nil {
		// The shim keeps the command when the daemon goes away (shim.go).
		_, _ = p.ctl.Write([]byte{'P'})
	}
	close(p.fg.promoted) // the output is captured until the call returns
	// The watchdogs of a background command start now (watchdog.go). A
	// command moved for a message keeps the time its call asked for on
	// top of the background limit.
	extra := time.Duration(0)
	if ForMessage(via) {
		extra = p.fg.timeout
	}
	go m.watchPromoted(p, extra)

	return &rec, nil
}
