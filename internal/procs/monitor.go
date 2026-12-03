package procs

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/domain"
)

// MonitorSpec describes a monitor to start. Exactly one of Command,
// ProcessID and WS is set.
type MonitorSpec struct {
	SessionID string
	TurnID    string
	// Command starts a new managed process owned by the monitor: it is
	// stopped when the monitor stops or expires.
	Command string
	Cwd     string
	Env     []string
	// ProcessID watches an existing running process of the same session.
	// Only output written after the monitor started is delivered, and the
	// process is left alone when the monitor ends.
	ProcessID string
	// WS opens a WebSocket instead (BG-19): each text frame is an event.
	// The socket is a managed process of its own (no child) owned by the
	// monitor, like a command.
	WS          *WSSource
	Description string
	// Pattern is an optional RE2 filter on stdout lines.
	Pattern string
	// Deadline ends the monitor (state expired) after this long. 0 selects
	// Config.MonitorDefaultDeadline; values above
	// Config.MonitorMaxDeadline are clamped to it.
	Deadline time.Duration
	// Persistent monitors have no deadline: they run until their stream
	// ends or they are stopped (plugin monitors, BG-20).
	Persistent bool
}

// monitorRT is the runtime of one active monitor.
type monitorRT struct {
	m        *Manager
	re       *regexp.Regexp
	ownsProc bool
	unsub    func()
	// ready is closed once monitor.started is committed; deliveries and
	// the end wait for it so no event precedes the record.
	ready chan struct{}

	// deliverMu serializes deliveries (and the end) of this monitor so
	// events and inputs keep their order.
	deliverMu sync.Mutex

	mu       sync.Mutex
	rec      Monitor
	pending  []string
	dropped  int // lines beyond the per-event cap in the pending batch
	timer    *time.Timer
	deadline *time.Timer
	inflight string // turn id of the last delivery, while it may still be queued
	ended    bool
}

// StartMonitor creates a monitor (durable monitor.started). Each batch
// of stdout lines that pass the filter becomes one monitor.event and one
// agent input; see docs/protocol/processes.md for the delivery rules.
func (m *Manager) StartMonitor(ctx context.Context, spec MonitorSpec) (*Monitor, error) {
	spec.Description = strings.TrimSpace(spec.Description)
	switch {
	case spec.SessionID == "":
		return nil, fmt.Errorf("%w: session_id is required", ErrInvalid)
	case spec.Description == "":
		return nil, fmt.Errorf("%w: description is required", ErrInvalid)
	case len(spec.Description) > 500:
		return nil, fmt.Errorf("%w: description is longer than 500 bytes", ErrInvalid)
	case countSet(spec.Command != "", spec.ProcessID != "", spec.WS != nil) != 1:
		return nil, fmt.Errorf("%w: give exactly one of command, process_id and ws", ErrInvalid)
	case spec.Deadline < 0:
		return nil, fmt.Errorf("%w: deadline must not be negative", ErrInvalid)
	}
	var re *regexp.Regexp
	if spec.Pattern != "" {
		if len(spec.Pattern) > 1000 {
			return nil, fmt.Errorf("%w: pattern is longer than 1000 bytes", ErrInvalid)
		}
		var err error
		if re, err = regexp.Compile(spec.Pattern); err != nil {
			return nil, fmt.Errorf("%w: pattern: %v", ErrInvalid, err)
		}
	}
	if n := len(m.activeMonitors(spec.SessionID)); n >= m.cfg.MaxMonitorsPerSession {
		return nil, fmt.Errorf("%w: %d monitors are active in this session", ErrLimit, n)
	}

	switch {
	case spec.Persistent:
		spec.Deadline = 0
	case spec.Deadline == 0 && m.cfg.MonitorDefaultDeadline > 0:
		spec.Deadline = m.cfg.MonitorDefaultDeadline
	}
	if !spec.Persistent && m.cfg.MonitorMaxDeadline > 0 && spec.Deadline > m.cfg.MonitorMaxDeadline {
		spec.Deadline = m.cfg.MonitorMaxDeadline
	}

	now := time.Now().UTC()
	rt := &monitorRT{m: m, re: re, ready: make(chan struct{}), rec: Monitor{
		ID: domain.NewID(PrefixMonitor), SessionID: spec.SessionID, TurnID: spec.TurnID,
		Command: spec.Command, Description: spec.Description, Pattern: spec.Pattern,
		State: MonitorActive, CreatedAt: now,
	}}
	if spec.Deadline > 0 {
		d := now.Add(spec.Deadline)
		rt.rec.DeadlineAt = &d
	}

	var p *proc
	if spec.WS != nil {
		u, err := validateWS(*spec.WS)
		if err != nil {
			return nil, err
		}
		if !m.cfg.WSAllowPrivate {
			if err := checkWSHost(ctx, u.Hostname()); err != nil {
				return nil, err
			}
		}
		ss := StartSpec{
			SessionID: spec.SessionID, TurnID: spec.TurnID, Command: "websocket " + u.String(), Cwd: spec.Cwd,
			Name: "monitor: " + spec.Description, StartedBy: StartedByMonitor,
		}
		if err := ss.validate(); err != nil {
			return nil, err
		}
		if err := m.checkLimits(spec.SessionID); err != nil {
			return nil, err
		}
		rt.rec.Command = ss.Command
		if p, err = m.spawnVirtual(ss, m.wsSource(u, spec.WS.Protocols), func(p *proc) {
			rt.unsub = p.subscribeLocked(rt.onLine, rt.onProcessExit)
		}); err != nil {
			return nil, err
		}
		rt.ownsProc = true
	} else if spec.Command != "" {
		ss := StartSpec{
			SessionID: spec.SessionID, TurnID: spec.TurnID, Command: spec.Command, Cwd: spec.Cwd, Env: spec.Env,
			Name: "monitor: " + spec.Description, StartedBy: StartedByMonitor,
		}
		if err := ss.validate(); err != nil {
			return nil, err
		}
		if err := m.checkLimits(spec.SessionID); err != nil {
			return nil, err
		}
		// The monitor must be subscribed before the first byte of output,
		// so the process is spawned with the subscription in place.
		var err error
		if p, err = m.spawn(ss, nil, true, func(p *proc) {
			rt.unsub = p.subscribeLocked(rt.onLine, rt.onProcessExit)
		}); err != nil {
			return nil, err
		}
		rt.ownsProc = true
	} else {
		p = m.liveProc(spec.ProcessID)
		if p == nil {
			if _, err := m.deps.Store.GetProcess(ctx, spec.ProcessID); err != nil {
				return nil, fmt.Errorf("%w: process %s", ErrNotFound, spec.ProcessID)
			}
			return nil, fmt.Errorf("%w: process %s is not running", ErrConflict, spec.ProcessID)
		}
		p.mu.Lock()
		managed, sid := p.managed, p.rec.SessionID
		p.mu.Unlock()
		if !managed || sid != spec.SessionID {
			return nil, fmt.Errorf("%w: process %s", ErrNotFound, spec.ProcessID)
		}
	}
	rt.rec.ProcessID = p.rec.ID

	m.mu.Lock()
	if m.closing {
		m.mu.Unlock()
		return nil, ErrClosed
	}
	m.monitors[rt.rec.ID] = rt
	m.mu.Unlock()

	rec := rt.snapshot()
	err := m.deps.Store.InsertMonitor(ctx, &rec, Event{Type: EventMonitorStarted, Payload: monitorStartedPayload(rec)})
	if err != nil {
		rt.mu.Lock()
		rt.ended = true
		rt.mu.Unlock()
	}
	close(rt.ready)
	if err != nil {
		m.dropMonitor(rt)
		if rt.ownsProc {
			_, _ = m.Stop(ctx, p.rec.ID, "KILL", "monitor could not be recorded")
		}
		return nil, fmt.Errorf("procs: record monitor: %w", err)
	}
	if !rt.ownsProc {
		cancel, ok := p.subscribe(rt.onLine, rt.onProcessExit)
		if !ok {
			rt.end(ReasonStreamEnded, "the process ended before the monitor attached", nil)
			out := rt.snapshot()
			return &out, nil
		}
		rt.mu.Lock()
		rt.unsub = cancel
		rt.mu.Unlock()
	}
	if spec.Deadline > 0 {
		rt.mu.Lock()
		if !rt.ended {
			rt.deadline = time.AfterFunc(spec.Deadline, func() {
				rt.end(ReasonExpired, fmt.Sprintf("after %s", spec.Deadline), nil)
			})
		}
		rt.mu.Unlock()
	}
	out := rt.snapshot()
	return &out, nil
}

func (m *Manager) dropMonitor(rt *monitorRT) {
	m.mu.Lock()
	delete(m.monitors, rt.rec.ID)
	m.mu.Unlock()
}

func (m *Manager) activeMonitors(sessionID string) []*monitorRT {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*monitorRT
	for _, rt := range m.monitors {
		if sessionID == "" || rt.rec.SessionID == sessionID {
			out = append(out, rt)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].rec.ID < out[j].rec.ID })
	return out
}

func (rt *monitorRT) snapshot() Monitor {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.rec
}

// onLine receives one stdout line on the process's output goroutine.
func (rt *monitorRT) onLine(line string) {
	if rt.re != nil && !rt.re.MatchString(line) {
		return // filtered: never buffered, never a turn
	}
	cfg := rt.m.cfg
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.ended {
		return
	}
	rt.rec.LineCount++
	if len(rt.pending) < cfg.MonitorMaxLines {
		if len(line) > cfg.MonitorMaxLineBytes {
			line = strings.ToValidUTF8(line[:cfg.MonitorMaxLineBytes], "") + "… [line truncated]"
		}
		rt.pending = append(rt.pending, strings.ToValidUTF8(line, "�"))
	} else {
		rt.dropped++
	}
	if rt.timer == nil {
		rt.timer = time.AfterFunc(cfg.MonitorWindow, rt.flush)
	}
}

// flush delivers the pending batch when the batching window closes.
func (rt *monitorRT) flush() {
	<-rt.ready
	rt.deliverMu.Lock()
	defer rt.deliverMu.Unlock()

	rt.mu.Lock()
	rt.timer = nil
	if rt.ended || len(rt.pending) == 0 {
		rt.mu.Unlock()
		return
	}
	// Back-pressure: while the previous delivery is still waiting in the
	// session queue, keep accumulating instead of queueing another turn.
	if rt.inflight != "" && rt.m.deps.TurnQueued != nil {
		inflight := rt.inflight
		rt.mu.Unlock()
		queued := rt.m.deps.TurnQueued(context.Background(), inflight)
		rt.mu.Lock()
		if queued && !rt.ended {
			rt.timer = time.AfterFunc(rt.m.cfg.MonitorWindow, rt.flush)
			rt.mu.Unlock()
			return
		}
		rt.inflight = ""
		if rt.ended {
			rt.mu.Unlock()
			return
		}
	}
	lines, dropped := rt.pending, rt.dropped
	rt.pending, rt.dropped = nil, 0
	rt.rec.FiredCount++
	rec := rt.rec
	rt.mu.Unlock()

	rt.deliver(rec, lines, dropped, "")
}

// deliver commits one monitor.event and injects the input. Callers hold
// deliverMu.
func (rt *monitorRT) deliver(rec Monitor, lines []string, dropped int, endNote string) {
	m := rt.m
	if m.isClosing() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if len(lines) > 0 {
		if err := m.deps.Store.UpdateMonitor(ctx, &rec, Event{Type: EventMonitorEvent, Payload: map[string]any{
			"monitor_id": rec.ID, "session_id": rec.SessionID, "process_id": rec.ProcessID,
			"lines": lines, "truncated": dropped, "fired_count": rec.FiredCount,
		}}); err != nil {
			m.log.Error("procs: record monitor event", "monitor", rec.ID, "err", err)
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[monitor %s %q] ", rec.ID, rec.Description)
	if len(lines) > 0 {
		if len(lines) == 1 {
			b.WriteString("1 new stdout line:\n")
		} else {
			fmt.Fprintf(&b, "%d new stdout lines:\n", len(lines))
		}
		b.WriteString(strings.Join(lines, "\n"))
		if dropped > 0 {
			fmt.Fprintf(&b, "\n[+%d lines not shown; the full output is in the log: process_output {\"process_id\":%q}]", dropped, rec.ProcessID)
		}
		if endNote != "" {
			b.WriteString("\n")
		}
	}
	kind := KindMonitorEvent
	if endNote != "" {
		b.WriteString(endNote)
		kind = KindMonitorEnded
	}
	b.WriteString("\n(This is an automatic monitor event, not a message from the user.)")
	turnID, err := m.enqueue(rec.SessionID, b.String(), SourceMonitor, map[string]string{
		MetaKind: kind, MetaMonitorID: rec.ID, MetaProcessID: rec.ProcessID,
	})
	if err != nil {
		if endNote == "" {
			// The session cannot take inputs any more (closed, paused):
			// a monitor nobody hears is ended instead of piling up.
			go rt.end(ReasonFailed, "delivery failed: "+err.Error(), nil)
		}
		return
	}
	rt.mu.Lock()
	rt.inflight = turnID
	rt.mu.Unlock()
}

// onProcessExit ends the monitor when its process ends.
func (rt *monitorRT) onProcessExit(rec Process) {
	switch {
	case rec.Status == StatusKilled:
		rt.end(ReasonStopped, "the process was stopped", rec.ExitCode)
	case rec.ExitCode != nil && *rec.ExitCode == 0:
		rt.end(ReasonStreamEnded, rec.Detail, rec.ExitCode)
	default:
		detail := rec.Detail // a virtual source's reason (WebSocket close)
		if rec.Signal != "" {
			detail = "signal " + rec.Signal
		}
		rt.end(ReasonScriptFailed, detail, rec.ExitCode)
	}
}

// end finishes the monitor once: the pending lines are delivered with
// the end notice, the record and durable monitor.ended are committed,
// and an owned process is stopped.
func (rt *monitorRT) end(reason, detail string, exitCode *int) {
	<-rt.ready
	rt.deliverMu.Lock()
	defer rt.deliverMu.Unlock()
	m := rt.m

	rt.mu.Lock()
	if rt.ended {
		rt.mu.Unlock()
		return
	}
	rt.ended = true
	if rt.timer != nil {
		rt.timer.Stop()
		rt.timer = nil
	}
	if rt.deadline != nil {
		rt.deadline.Stop()
	}
	lines, dropped := rt.pending, rt.dropped
	rt.pending, rt.dropped = nil, 0
	now := time.Now().UTC()
	rt.rec.EndedAt, rt.rec.EndReason, rt.rec.EndDetail = &now, reason, detail
	switch reason {
	case ReasonStreamEnded:
		rt.rec.State = MonitorEnded
	case ReasonStopped:
		rt.rec.State = MonitorStopped
	case ReasonExpired:
		rt.rec.State = MonitorExpired
	default:
		rt.rec.State = MonitorFailed
	}
	if len(lines) > 0 && reason != ReasonStopped {
		rt.rec.FiredCount++
	}
	rec := rt.rec
	unsub := rt.unsub
	rt.mu.Unlock()

	if unsub != nil {
		unsub()
	}
	m.dropMonitor(rt)
	if m.isClosing() {
		return // the record stays active; Recover ends it as lost
	}

	// stopped: the user or the agent asked for silence, so no turn is
	// spent on it (the event still records it).
	var note string
	switch reason {
	case ReasonStreamEnded:
		note = "Monitor ended: the stream ended (the command exited with code 0)."
		if detail != "" {
			note = "Monitor ended: the stream ended (" + detail + ")."
		}
	case ReasonScriptFailed:
		note = "Monitor ended: the script failed"
		if exitCode != nil {
			note += fmt.Sprintf(" (exit %d", *exitCode)
			if detail != "" {
				note += ", " + detail
			}
			note += ")"
		}
		note += fmt.Sprintf(". Its output, including stderr, is in the log: process_output {\"process_id\":%q}.", rec.ProcessID)
	case ReasonExpired:
		note = fmt.Sprintf("Monitor expired %s with %d events delivered.", detail, rec.FiredCount)
		if rt.ownsProc {
			note += " Its command was stopped."
		}
		note += " Re-arm it if you still need the watch."
	case ReasonFailed:
		note = "" // nobody to tell
	}
	if note != "" {
		rt.deliver(rec, lines, dropped, note)
	}
	payload := endedPayload(rec)
	if exitCode != nil {
		payload["exit_code"] = *exitCode
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	if err := m.deps.Store.UpdateMonitor(ctx, &rec, Event{Type: EventMonitorEnded, Payload: payload}); err != nil {
		m.log.Error("procs: record monitor end", "monitor", rec.ID, "err", err)
	}
	cancel()
	if rt.ownsProc && (reason == ReasonStopped || reason == ReasonExpired || reason == ReasonFailed) {
		m.bg.Add(1)
		go func() {
			defer m.bg.Done()
			_, _ = m.Stop(context.Background(), rec.ProcessID, "", "monitor "+reason)
		}()
	}
}

// shutdown silences the monitor for daemon shutdown. With record the
// monitor ends durably with reason daemon_shutdown and a notice is held
// for the agent; without (processes are left running) the record stays
// active and the next Recover ends it as lost.
func (rt *monitorRT) shutdown(record bool) {
	rt.mu.Lock()
	already := rt.ended
	rt.ended = true
	if rt.timer != nil {
		rt.timer.Stop()
	}
	if rt.deadline != nil {
		rt.deadline.Stop()
	}
	if already || !record {
		rt.mu.Unlock()
		return
	}
	now := time.Now().UTC()
	rt.rec.State, rt.rec.EndReason, rt.rec.EndedAt = MonitorFailed, ReasonDaemonShutdown, &now
	rec := rt.rec
	rt.mu.Unlock()
	select {
	case <-rt.ready:
	default:
		return // never recorded as started
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := rt.m.deps.Store.UpdateMonitor(ctx, &rec, Event{Type: EventMonitorEnded, Payload: endedPayload(rec)}); err != nil {
		rt.m.log.Error("procs: record monitor end", "monitor", rec.ID, "err", err)
		return
	}
	rt.m.AddNotice(ctx, rec.SessionID, NoticeShutdown, fmt.Sprintf(
		"[process manager] Monitor %s %q ended because the sxh daemon shut down. It delivers nothing more. Start a new monitor if you still need the watch.",
		rec.ID, rec.Description))
}

func monitorStartedPayload(rec Monitor) map[string]any {
	out := map[string]any{
		"monitor_id": rec.ID, "session_id": rec.SessionID, "process_id": rec.ProcessID,
		"description": rec.Description,
	}
	if rec.Command != "" {
		out["command"] = rec.Command
	}
	if rec.Pattern != "" {
		out["pattern"] = rec.Pattern
	}
	if rec.DeadlineAt != nil {
		out["deadline_at"] = rec.DeadlineAt.Format(time.RFC3339Nano)
	}
	if rec.TurnID != "" {
		out["turn_id"] = rec.TurnID
	}
	return out
}

func endedPayload(rec Monitor) map[string]any {
	out := map[string]any{
		"monitor_id": rec.ID, "session_id": rec.SessionID, "process_id": rec.ProcessID,
		"reason": rec.EndReason, "state": string(rec.State),
		"fired_count": rec.FiredCount, "line_count": rec.LineCount,
	}
	if rec.EndDetail != "" {
		out["detail"] = rec.EndDetail
	}
	return out
}

// GetMonitor returns a monitor record (live counters when active).
func (m *Manager) GetMonitor(ctx context.Context, id string) (*Monitor, error) {
	m.mu.Lock()
	rt := m.monitors[id]
	m.mu.Unlock()
	if rt != nil {
		rec := rt.snapshot()
		return &rec, nil
	}
	return m.deps.Store.GetMonitor(ctx, id)
}

// ListMonitors lists a session's monitors, newest first.
func (m *Manager) ListMonitors(ctx context.Context, sessionID string) ([]*Monitor, error) {
	list, err := m.deps.Store.ListMonitors(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, rec := range list {
		if rt := m.monitors[rec.ID]; rt != nil {
			live := rt.snapshot()
			list[i] = &live
		}
	}
	return list, nil
}

// StopMonitor ends a monitor with reason stopped. A command-based
// monitor's process is stopped too. Stopping an ended monitor returns
// its record unchanged.
func (m *Manager) StopMonitor(ctx context.Context, id, detail string) (*Monitor, error) {
	m.mu.Lock()
	rt := m.monitors[id]
	m.mu.Unlock()
	if rt == nil {
		return m.deps.Store.GetMonitor(ctx, id)
	}
	if detail == "" {
		detail = "stop requested"
	}
	rt.end(ReasonStopped, detail, nil)
	rec := rt.snapshot()
	return &rec, nil
}

// StopMonitorByUser stops a monitor on a user's request (monitor.stop)
// and, when it was active, holds a notice for the agent: the stop itself
// starts no turn.
func (m *Manager) StopMonitorByUser(ctx context.Context, id string) (*Monitor, error) {
	before, err := m.GetMonitor(ctx, id)
	if err != nil {
		return nil, err
	}
	rec, err := m.StopMonitor(ctx, id, "stopped by user")
	if err != nil {
		return nil, err
	}
	if before.State == MonitorActive {
		m.AddNotice(ctx, rec.SessionID, NoticeStopped, fmt.Sprintf(
			"[process manager] The user stopped monitor %s %q. It delivers nothing more.", rec.ID, rec.Description))
	}
	return rec, nil
}

// MonitorsOfProcess returns the active monitors watching a process.
func (m *Manager) MonitorsOfProcess(processID string) []Monitor {
	var out []Monitor
	for _, rt := range m.activeMonitors("") {
		if rec := rt.snapshot(); rec.ProcessID == processID {
			out = append(out, rec)
		}
	}
	return out
}

func countSet(flags ...bool) int {
	n := 0
	for _, f := range flags {
		if f {
			n++
		}
	}
	return n
}
