package state

import (
	"encoding/json"
	"sort"
	"strings"
	"time"
)

// Background work mirrored from the daemon (BE-E1): managed processes,
// monitors, schedules (/loop) and the session goal (/goal). The records
// come from process.list / monitor.list / schedule.list / goal.get
// (Seed*) and from the durable process.*, monitor.*, schedule.* and
// goal.* events; live output comes from ephemeral process.output. The
// data is kept in the session's extension map under BackgroundKey.

// BackgroundKey is the Session.Ext key of the background mirror.
const BackgroundKey = "tui5.background"

// Process states (daemon strings).
const (
	ProcRunning = "running"
	ProcExited  = "exited"
	ProcKilled  = "killed"
	ProcLost    = "lost"
)

// Monitor states and end reasons (daemon strings).
const (
	MonActive  = "active"
	MonEnded   = "ended"
	MonFailed  = "failed"
	MonStopped = "stopped"
	MonExpired = "expired"

	MonReasonStreamEnded  = "stream_ended"
	MonReasonScriptFailed = "script_failed"
	MonReasonStopped      = "stopped"
	MonReasonExpired      = "expired"
	MonReasonLost         = "lost"
	MonReasonShutdown     = "daemon_shutdown"
	MonReasonFailed       = "failed"

	// ProcDetailShutdown is the detail of processes the daemon stopped
	// when it shut down.
	ProcDetailShutdown = "daemon_shutdown"
	// ProcDetailReaped starts the detail of a process the daemon stopped
	// for being idle (processes.idle_reap_after; BG-08).
	ProcDetailReaped = "reaped: idle for "
)

// ProcessTailCap bounds the live output kept per process.
const ProcessTailCap = 32 << 10

// Process is the daemon's process record plus live output.
type Process struct {
	ID           string `json:"id"`
	SessionID    string `json:"session_id"`
	TurnID       string `json:"turn_id,omitempty"`
	CallID       string `json:"call_id,omitempty"`
	Name         string `json:"name,omitempty"`
	Command      string `json:"command"`
	Cwd          string `json:"cwd,omitempty"`
	StartedBy    string `json:"started_by,omitempty"`
	PID          int    `json:"pid,omitempty"`
	Status       string `json:"status"`
	ExitCode     *int   `json:"exit_code,omitempty"`
	Signal       string `json:"signal,omitempty"`
	Detail       string `json:"detail,omitempty"`
	NotifyOnExit bool   `json:"notify_on_exit,omitempty"`
	Promoted     bool   `json:"promoted,omitempty"`
	// Via is why a foreground run was promoted (process.started "via":
	// "user", "send_now", "agent_message", ...); live events only.
	Via         string `json:"via,omitempty"`
	OutputBytes int64  `json:"output_bytes,omitempty"`
	// LogTruncated: older output was dropped from the daemon log
	// (processes.log_cap_bytes; BG-08).
	LogTruncated bool       `json:"log_truncated,omitempty"`
	StartedAt    time.Time  `json:"started_at"`
	EndedAt      *time.Time `json:"ended_at,omitempty"`

	// Tail is live output seen since the client attached (ephemeral
	// process.output), capped at ProcessTailCap. TailFrom is the log
	// offset of its first byte (-1 when unknown).
	Tail     string `json:"-"`
	TailFrom int64  `json:"-"`
	Rev      int64  `json:"-"`
}

// Running reports a live process.
func (p *Process) Running() bool { return p != nil && (p.Status == ProcRunning || p.Status == "") }

// Label is the description shown in lists: the name, else the command.
func (p *Process) Label() string {
	if p.Name != "" {
		return p.Name
	}
	return p.Command
}

// Monitor is the daemon's monitor record.
type Monitor struct {
	ID          string     `json:"id"`
	SessionID   string     `json:"session_id"`
	TurnID      string     `json:"turn_id,omitempty"`
	ProcessID   string     `json:"process_id"`
	Command     string     `json:"command,omitempty"`
	Description string     `json:"description"`
	Pattern     string     `json:"pattern,omitempty"`
	DeadlineAt  *time.Time `json:"deadline_at,omitempty"`
	State       string     `json:"state"`
	EndReason   string     `json:"end_reason,omitempty"`
	EndDetail   string     `json:"end_detail,omitempty"`
	FiredCount  int        `json:"fired_count"`
	LineCount   int64      `json:"line_count"`
	CreatedAt   time.Time  `json:"created_at"`
	EndedAt     *time.Time `json:"ended_at,omitempty"`
	ExitCode    *int       `json:"exit_code,omitempty"`
	Rev         int64      `json:"-"`
}

// Active reports a live monitor.
func (m *Monitor) Active() bool { return m != nil && (m.State == MonActive || m.State == "") }

// Schedule is the daemon's schedule record (/loop).
type Schedule struct {
	ID         string     `json:"id"`
	SessionID  string     `json:"session_id"`
	Prompt     string     `json:"prompt"`
	Kind       string     `json:"kind,omitempty"`
	Cron       string     `json:"cron,omitempty"`
	IntervalMS int64      `json:"interval_ms,omitempty"`
	NextRunAt  *time.Time `json:"next_run_at,omitempty"`
	Enabled    bool       `json:"enabled"`
	CreatedBy  string     `json:"created_by,omitempty"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	RunCount   int        `json:"run_count"`
	// MaxRuns is 1 for a job that fires once (CronCreate with
	// recurring false).
	MaxRuns    int        `json:"max_runs,omitempty"`
	LastRunAt  *time.Time `json:"last_run_at,omitempty"`
	LastTurnID string     `json:"last_turn_id,omitempty"`
	EndReason  string     `json:"end_reason,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	EndedAt    *time.Time `json:"ended_at,omitempty"`
}

// Live reports a schedule that can still fire.
func (s *Schedule) Live() bool { return s != nil && s.EndReason == "" }

// Goal is the session goal (/goal).
type Goal struct {
	Condition     string    `json:"condition"`
	MaxIterations uint64    `json:"max_iterations,omitempty"` // 0 = no limit
	Iterations    int       `json:"iterations"`
	Evaluations   int       `json:"evaluations"`
	LastReason    string    `json:"last_reason,omitempty"`
	SetAt         time.Time `json:"set_at"` // zero when unknown
	// Paused is a goal paused because only the user can unblock it
	// (goal.paused; goal.get `paused`); goal.resumed clears it.
	Paused bool `json:"paused,omitempty"`
	// PausedReason is why (the model's words when PausedBy is "model",
	// else a failure's or the evaluator's); PausedNotice is the daemon's
	// line for it, seen live only.
	PausedReason string `json:"paused_reason,omitempty"`
	PausedBy     string `json:"paused_by,omitempty"`
	PausedNotice string `json:"-"`
	// Tokens is the output tokens of the turns since goal.set and of the
	// evaluator calls (Claude Code 2.1.354: four responses of 100 input
	// and 10 output tokens are "40 tokens"; schedules.md "Goals"). TokensKnown is true
	// only when this mirror saw goal.set and every record since; a goal
	// read with goal.get or joined midway has no token count.
	Tokens      int64 `json:"-"`
	TokensKnown bool  `json:"-"`
	// Set when the goal ended (achieved or cleared).
	Achieved bool `json:"-"`
	// Unfinished: achieved only by the condition's own limit.
	Unfinished  bool      `json:"-"`
	Cleared     string    `json:"-"` // cleared reason ("user", "max_iterations", …)
	Turns       int       `json:"-"`
	DurationMs  int64     `json:"-"`
	AchievedMsg string    `json:"-"`
	EndedAt     time.Time `json:"-"`
}

// TurnCount is the goal's turns: the start turn plus the continuations
// (goal.achieved turns once it ended).
func (g *Goal) TurnCount() int {
	if g.Turns > 0 {
		return g.Turns
	}
	return 1 + g.Iterations
}

// Elapsed is the goal's running time: goal.achieved duration_ms, else the
// time since set_at (until it ended). ok is false when unknown.
func (g *Goal) Elapsed(now time.Time) (time.Duration, bool) {
	switch {
	case g.DurationMs > 0:
		return time.Duration(g.DurationMs) * time.Millisecond, true
	case g.SetAt.IsZero():
		return 0, false
	case !g.EndedAt.IsZero():
		return g.EndedAt.Sub(g.SetAt), true
	}
	return now.Sub(g.SetAt), true
}

// Background is the per-session mirror of background work.
type Background struct {
	procs     map[string]*Process
	procOrder []string
	mons      map[string]*Monitor
	monOrder  []string
	scheds    map[string]*Schedule
	schOrder  []string
	goal      *Goal
	lastGoal  *Goal             // the most recent ended goal (achieved or cleared)
	marks     map[string][]Mark // turn id → facts shown under its summary
	userStops map[string]bool   // ids this client asked to stop
	// Seeded records which lists were loaded from the daemon.
	Seeded map[string]bool
	Rev    int64
}

// Mark kinds: facts without an item, shown under a turn's summary row.
const (
	MarkGoalAchieved = "goal_achieved"
	MarkGoalNotMet   = "goal_not_met"
	MarkGoalCleared  = "goal_cleared"
	// MarkGoalPaused: goal.paused; Detail is the cause (turn_error,
	// blocked), Text the reason.
	MarkGoalPaused = "goal_paused"
	// MarkGoalFailed: the evaluator found the goal impossible (Claude
	// Code's "Goal couldn't be achieved"); Reason says why.
	MarkGoalFailed = "goal_failed"
	// MarkGoalRetry: a turn ended early and a re-prompt is armed
	// (goal.retry); Notice is Claude Code's line.
	MarkGoalRetry = "goal_retry"
	// MarkStopOverridden: a Stop hook, or the goal's check, blocked the
	// turn from ending too often (hook.stop_overridden); Notice says so.
	MarkStopOverridden = "stop_overridden"
	MarkTaskStopped    = "task_stopped"
)

// Mark is one fact attached to a turn (Text: the condition, reason or
// task description; Detail: a short qualifier).
type Mark struct {
	Kind, Text, Detail string
	Key                string // dedupe key (event id)
	At                 time.Time
	// Tokens is a token count for the row (goal achieved), shown only
	// when TokensKnown.
	Tokens      int64
	TokensKnown bool
	// Goal evaluation marks (MarkGoalNotMet, MarkGoalAchieved): the
	// goal's condition and the evaluator's reason (the `Goal:` and
	// `Reason:` lines of the detailed transcript), and for an achieved
	// goal its duration and turn count (zero when the daemon gave none).
	Condition, Reason string
	DurationMs        int64
	Turns             int
	// Unfinished: only the condition's own limit ended the goal.
	Unfinished bool
	// Notice is the daemon's line for the row, as Claude Code words it
	// (a paused goal, an armed retry, a goal an error cleared).
	Notice string
}

// NoteUserStop records that this client asked to stop a process, monitor
// or agent, so its end reads "stopped by the user".
func (b *Background) NoteUserStop(id string) { b.userStops[id] = true }

// UserStopped reports a stop this client asked for.
func (b *Background) UserStopped(id string) bool { return b.userStops[id] }

// MarksFor returns the facts attached to a turn.
func (b *Background) MarksFor(turnID string) []Mark { return b.marks[turnID] }

// addMark attaches a fact to turnID (or, when empty, the active turn,
// else the latest turn) and touches the turn's last item so its summary
// re-renders.
func (s *Session) addMark(turnID string, m Mark) Change {
	if turnID == "" || s.Turn(turnID) == nil {
		// The newest turn with items on screen: the newest turn can be a
		// queued one that never rendered (delivered mid-turn into another
		// turn, or discarded), whose marks would never show.
		if t := s.ActiveTurn(); t != nil {
			turnID = t.ID
		} else if n := len(s.items); n > 0 && s.items[n-1].TurnID != "" {
			turnID = s.items[n-1].TurnID
		} else if ts := s.Turns(); len(ts) > 0 {
			turnID = ts[len(ts)-1].ID
		}
	}
	if turnID == "" {
		return Change{}
	}
	b := s.Background()
	for _, x := range b.marks[turnID] {
		if m.Key != "" && x.Key == m.Key {
			return Change{}
		}
	}
	b.marks[turnID] = append(b.marks[turnID], m)
	b.touch(s)
	for i := len(s.items) - 1; i >= 0; i-- {
		if it := s.items[i]; it.TurnID == turnID {
			s.Touch(it)
			return Change{Items: []string{it.ID}, Workers: true}
		}
	}
	return Change{Workers: true}
}

// Background returns the session's background mirror (never nil).
func (s *Session) Background() *Background {
	if b, ok := s.Ext(BackgroundKey).(*Background); ok {
		return b
	}
	b := &Background{procs: map[string]*Process{}, mons: map[string]*Monitor{}, scheds: map[string]*Schedule{},
		marks: map[string][]Mark{}, userStops: map[string]bool{}, Seeded: map[string]bool{}}
	s.SetExt(BackgroundKey, b)
	return b
}

func (b *Background) touch(s *Session) { b.Rev = s.nextRev() }

// Processes returns every process, oldest first.
func (b *Background) Processes() []*Process {
	out := make([]*Process, 0, len(b.procOrder))
	for _, id := range b.procOrder {
		out = append(out, b.procs[id])
	}
	return out
}

// Process returns one process (nil when unknown).
func (b *Background) Process(id string) *Process { return b.procs[id] }

// ProcessForCall returns the process started by (or promoted from) a tool
// call, if any.
func (b *Background) ProcessForCall(callID string) *Process {
	if callID == "" {
		return nil
	}
	for _, id := range b.procOrder {
		if p := b.procs[id]; p.CallID == callID {
			return p
		}
	}
	return nil
}

// Monitors returns every monitor, oldest first.
func (b *Background) Monitors() []*Monitor {
	out := make([]*Monitor, 0, len(b.monOrder))
	for _, id := range b.monOrder {
		out = append(out, b.mons[id])
	}
	return out
}

// Monitor returns one monitor (nil when unknown).
func (b *Background) Monitor(id string) *Monitor { return b.mons[id] }

// MonitorOfProcess returns the monitor watching a process, if any.
func (b *Background) MonitorOfProcess(processID string) *Monitor {
	for _, id := range b.monOrder {
		if m := b.mons[id]; m.ProcessID == processID {
			return m
		}
	}
	return nil
}

// Schedules returns every schedule, oldest first.
func (b *Background) Schedules() []*Schedule {
	out := make([]*Schedule, 0, len(b.schOrder))
	for _, id := range b.schOrder {
		out = append(out, b.scheds[id])
	}
	return out
}

// Schedule returns one schedule.
func (b *Background) Schedule(id string) *Schedule { return b.scheds[id] }

// Goal returns the active goal (nil when none).
func (b *Background) Goal() *Goal { return b.goal }

// LastGoal returns the most recently ended goal (nil when none).
func (b *Background) LastGoal() *Goal { return b.lastGoal }

// RunningShells counts running processes that are not owned by a monitor.
func (b *Background) RunningShells() int {
	n := 0
	for _, p := range b.Processes() {
		if p.Running() && b.MonitorOfProcess(p.ID) == nil {
			n++
		}
	}
	return n
}

// ActiveMonitors counts live monitors.
func (b *Background) ActiveMonitors() int {
	n := 0
	for _, m := range b.Monitors() {
		if m.Active() {
			n++
		}
	}
	return n
}

func (b *Background) putProcess(s *Session, p *Process) *Process {
	if old := b.procs[p.ID]; old != nil {
		p.Tail, p.TailFrom = old.Tail, old.TailFrom
		if p.StartedAt.IsZero() {
			p.StartedAt = old.StartedAt
		}
		if p.Command == "" {
			p.Command = old.Command
		}
		*old = *p
		old.Rev = s.nextRev()
		b.touch(s)
		return old
	}
	p.TailFrom = -1
	p.Rev = s.nextRev()
	b.procs[p.ID] = p
	b.procOrder = append(b.procOrder, p.ID)
	sort.SliceStable(b.procOrder, func(i, j int) bool {
		return b.procs[b.procOrder[i]].StartedAt.Before(b.procs[b.procOrder[j]].StartedAt)
	})
	b.touch(s)
	return p
}

func (b *Background) putMonitor(s *Session, m *Monitor) *Monitor {
	if old := b.mons[m.ID]; old != nil {
		if m.CreatedAt.IsZero() {
			m.CreatedAt = old.CreatedAt
		}
		*old = *m
		old.Rev = s.nextRev()
		b.touch(s)
		return old
	}
	m.Rev = s.nextRev()
	b.mons[m.ID] = m
	b.monOrder = append(b.monOrder, m.ID)
	sort.SliceStable(b.monOrder, func(i, j int) bool {
		return b.mons[b.monOrder[i]].CreatedAt.Before(b.mons[b.monOrder[j]].CreatedAt)
	})
	b.touch(s)
	return m
}

func (b *Background) putSchedule(s *Session, sc *Schedule) {
	if old := b.scheds[sc.ID]; old != nil {
		*old = *sc
	} else {
		b.scheds[sc.ID] = sc
		b.schOrder = append(b.schOrder, sc.ID)
	}
	b.touch(s)
}

// ---- seeding from list RPCs ----

// SeedProcesses loads process.list results (records replace the mirror's).
func (s *Session) SeedProcesses(ps []Process) {
	b := s.Background()
	for i := range ps {
		p := ps[i]
		b.putProcess(s, &p)
	}
	b.Seeded["processes"] = true
	b.touch(s)
}

// SeedMonitors loads monitor.list results.
func (s *Session) SeedMonitors(ms []Monitor) {
	b := s.Background()
	for i := range ms {
		m := ms[i]
		b.putMonitor(s, &m)
	}
	b.Seeded["monitors"] = true
	b.touch(s)
}

// SeedSchedules loads schedule.list results.
func (s *Session) SeedSchedules(ss []Schedule) {
	b := s.Background()
	for i := range ss {
		sc := ss[i]
		b.putSchedule(s, &sc)
	}
	b.Seeded["schedules"] = true
	b.touch(s)
}

// SeedGoal loads goal.get (nil = no goal).
func (s *Session) SeedGoal(g *Goal) {
	b := s.Background()
	b.goal = g
	b.Seeded["goal"] = true
	b.touch(s)
}

// ---- reducers ----

func init() {
	Register("process.started", reduceProcessStarted)
	Register("process.exited", reduceProcessExited)
	Register("process.output", reduceProcessOutput)
	Register("monitor.started", reduceMonitorStarted)
	Register("monitor.event", reduceMonitorEvent)
	Register("monitor.ended", reduceMonitorEnded)
	for _, t := range []string{"schedule.created", "schedule.updated", "schedule.deleted", "schedule.fired", "schedule.ended"} {
		Register(t, reduceSchedule)
	}
	Register("usage.recorded", reduceGoalUsage)
	for _, t := range []string{"goal.set", "goal.evaluated", "goal.achieved", "goal.cleared", "goal.paused", "goal.resumed", "goal.retry", "goal.reprompt"} {
		Register(t, reduceGoal)
	}
	Register("hook.stop_overridden", func(s *Session, e Event) Change {
		var p struct {
			TurnID  string `json:"turn_id"`
			Message string `json:"message"`
		}
		if e.Sequence <= 0 || e.Decode(&p) != nil || p.Message == "" {
			return Change{}
		}
		return bgChange().Merge(s.addMark(p.TurnID, Mark{Kind: MarkStopOverridden, Notice: p.Message, Key: e.ID, At: e.At()}))
	})
}

// bgChange is what background reducers report: the views read the mirror
// on every frame, so only the session flag is raised (it also refreshes
// tool rows that show background state).
func bgChange(ids ...string) Change { return Change{Workers: true, Items: ids} }

// touchCall bumps the tool_call item of callID so its row re-renders.
func (s *Session) touchCall(callID string) []string {
	if it := s.ToolCallItem(callID); it != nil {
		s.Touch(it)
		return []string{it.ID}
	}
	return nil
}

func reduceProcessStarted(s *Session, e Event) Change {
	var p struct {
		Process
		ProcessID string `json:"process_id"`
	}
	if e.Decode(&p) != nil {
		return Change{}
	}
	rec := p.Process
	if rec.ID == "" {
		rec.ID = p.ProcessID
	}
	if rec.ID == "" {
		return Change{}
	}
	if rec.Status == "" {
		rec.Status = ProcRunning
	}
	if rec.StartedAt.IsZero() {
		rec.StartedAt = e.At()
	}
	b := s.Background()
	if old := b.procs[rec.ID]; old != nil && !old.Running() {
		return Change{} // a late start after the exit was applied
	}
	b.putProcess(s, &rec)
	return bgChange(s.touchCall(rec.CallID)...)
}

func reduceProcessExited(s *Session, e Event) Change {
	var p struct {
		ProcessID  string `json:"process_id"`
		ExitCode   *int   `json:"exit_code"`
		Reason     string `json:"reason"`
		Signal     string `json:"signal"`
		Detail     string `json:"detail"`
		Name       string `json:"name"`
		DurationMs int64  `json:"duration_ms"`
		Output     int64  `json:"output_bytes"`
		Truncated  bool   `json:"log_truncated"`
	}
	if e.Decode(&p) != nil || p.ProcessID == "" {
		return Change{}
	}
	b := s.Background()
	rec := b.procs[p.ProcessID]
	if rec == nil {
		rec = &Process{ID: p.ProcessID, SessionID: e.SessionID}
		if p.DurationMs > 0 {
			rec.StartedAt = e.At().Add(-time.Duration(p.DurationMs) * time.Millisecond)
		} else {
			rec.StartedAt = e.At()
		}
		rec = b.putProcess(s, rec)
	}
	st := p.Reason
	if st == "" || st == ProcRunning {
		st = ProcExited
	}
	rec.Status = st
	rec.ExitCode, rec.Signal, rec.Detail = p.ExitCode, p.Signal, p.Detail
	rec.LogTruncated = rec.LogTruncated || p.Truncated
	if p.Name != "" {
		rec.Name = p.Name
	}
	if p.Output > 0 {
		rec.OutputBytes = p.Output
	}
	at := e.At()
	rec.EndedAt = &at
	rec.Rev = s.nextRev()
	b.touch(s)
	ch := bgChange(s.touchCall(rec.CallID)...)
	if st == ProcKilled && b.userStops[rec.ID] && b.MonitorOfProcess(rec.ID) == nil && e.Sequence > 0 {
		ch = ch.Merge(s.addMark("", Mark{Kind: MarkTaskStopped, Text: rec.Label(), Detail: "user", Key: e.ID, At: at}))
	}
	return ch
}

func reduceProcessOutput(s *Session, e Event) Change {
	var p struct {
		ProcessID string `json:"process_id"`
		Offset    int64  `json:"offset"`
		Chunk     string `json:"chunk"`
	}
	if e.Decode(&p) != nil || p.ProcessID == "" || p.Chunk == "" {
		return Change{}
	}
	b := s.Background()
	rec := b.procs[p.ProcessID]
	if rec == nil {
		return Change{}
	}
	if rec.TailFrom < 0 {
		rec.TailFrom = p.Offset
	}
	rec.Tail += p.Chunk
	if over := len(rec.Tail) - ProcessTailCap; over > 0 {
		cut := over
		if i := strings.IndexByte(rec.Tail[over:], '\n'); i >= 0 {
			cut = over + i + 1
		}
		rec.Tail = rec.Tail[cut:]
		rec.TailFrom += int64(cut)
	}
	if end := p.Offset + int64(len(p.Chunk)); end > rec.OutputBytes {
		rec.OutputBytes = end
	}
	rec.Rev = s.nextRev()
	b.touch(s)
	return Change{Workers: true}
}

func reduceMonitorStarted(s *Session, e Event) Change {
	var p struct {
		Monitor
		MonitorID string `json:"monitor_id"`
	}
	if e.Decode(&p) != nil {
		return Change{}
	}
	m := p.Monitor
	if m.ID == "" {
		m.ID = p.MonitorID
	}
	if m.ID == "" {
		return Change{}
	}
	if m.State == "" {
		m.State = MonActive
	}
	if m.CreatedAt.IsZero() {
		m.CreatedAt = e.At()
	}
	b := s.Background()
	if old := b.mons[m.ID]; old != nil && !old.Active() {
		return Change{}
	}
	b.putMonitor(s, &m)
	return bgChange()
}

func reduceMonitorEvent(s *Session, e Event) Change {
	var p struct {
		MonitorID  string   `json:"monitor_id"`
		Lines      []string `json:"lines"`
		FiredCount int      `json:"fired_count"`
	}
	if e.Decode(&p) != nil || p.MonitorID == "" {
		return Change{}
	}
	b := s.Background()
	m := b.mons[p.MonitorID]
	if m == nil {
		return Change{}
	}
	if p.FiredCount > m.FiredCount {
		m.FiredCount = p.FiredCount
	}
	m.LineCount += int64(len(p.Lines))
	m.Rev = s.nextRev()
	b.touch(s)
	return bgChange()
}

func reduceMonitorEnded(s *Session, e Event) Change {
	var p struct {
		MonitorID  string `json:"monitor_id"`
		ProcessID  string `json:"process_id"`
		Reason     string `json:"reason"`
		State      string `json:"state"`
		FiredCount int    `json:"fired_count"`
		LineCount  int64  `json:"line_count"`
		Detail     string `json:"detail"`
		ExitCode   *int   `json:"exit_code"`
	}
	if e.Decode(&p) != nil || p.MonitorID == "" {
		return Change{}
	}
	b := s.Background()
	m := b.mons[p.MonitorID]
	if m == nil {
		m = b.putMonitor(s, &Monitor{ID: p.MonitorID, SessionID: e.SessionID, ProcessID: p.ProcessID, CreatedAt: e.At()})
	}
	m.State = p.State
	if m.State == "" {
		m.State = monStateFor(p.Reason)
	}
	m.EndReason, m.EndDetail, m.ExitCode = p.Reason, p.Detail, p.ExitCode
	m.FiredCount = max(m.FiredCount, p.FiredCount)
	m.LineCount = max(m.LineCount, p.LineCount)
	at := e.At()
	m.EndedAt = &at
	m.Rev = s.nextRev()
	b.touch(s)
	if p.Reason == MonReasonStopped && e.Sequence > 0 {
		by := ""
		if b.userStops[m.ID] {
			by = "user"
		}
		return bgChange().Merge(s.addMark("", Mark{Kind: MarkTaskStopped, Text: m.Description, Detail: by, Key: e.ID, At: at}))
	}
	return bgChange()
}

func monStateFor(reason string) string {
	switch reason {
	case MonReasonStreamEnded:
		return MonEnded
	case MonReasonStopped:
		return MonStopped
	case MonReasonExpired:
		return MonExpired
	}
	return MonFailed
}

func reduceSchedule(s *Session, e Event) Change {
	var p struct {
		ScheduleID string          `json:"schedule_id"`
		Schedule   json.RawMessage `json:"schedule"`
		Changed    map[string]any  `json:"changed"`
		TurnID     string          `json:"turn_id"`
		RunCount   int             `json:"run_count"`
		Reason     string          `json:"reason"`
		NextRunAt  *time.Time      `json:"next_run_at"`
	}
	if e.Decode(&p) != nil || p.ScheduleID == "" {
		return Change{}
	}
	b := s.Background()
	sc := b.scheds[p.ScheduleID]
	if len(p.Schedule) > 0 {
		var rec Schedule
		if json.Unmarshal(p.Schedule, &rec) == nil && rec.ID != "" {
			b.putSchedule(s, &rec)
			sc = b.scheds[rec.ID]
		}
	}
	if sc == nil {
		sc = &Schedule{ID: p.ScheduleID, SessionID: e.SessionID, Enabled: true, CreatedAt: e.At()}
		b.putSchedule(s, sc)
	}
	switch e.Type {
	case "schedule.updated":
		if v, ok := p.Changed["enabled"].(bool); ok {
			sc.Enabled = v
		}
		if v, ok := p.Changed["prompt"].(string); ok {
			sc.Prompt = v
		}
	case "schedule.fired":
		at := e.At()
		sc.LastRunAt, sc.LastTurnID = &at, p.TurnID
		if p.RunCount > 0 {
			sc.RunCount = p.RunCount
		}
	case "schedule.ended", "schedule.deleted":
		sc.EndReason = p.Reason
		if sc.EndReason == "" {
			sc.EndReason = "deleted"
		}
		at := e.At()
		sc.EndedAt = &at
	}
	if p.NextRunAt != nil {
		sc.NextRunAt = p.NextRunAt
	}
	b.touch(s)
	return bgChange()
}

func reduceGoal(s *Session, e Event) Change {
	var p struct {
		TurnID        string `json:"turn_id"`
		Error         string `json:"error"`
		Condition     string `json:"condition"`
		MaxIterations uint64 `json:"max_iterations"`
		Iteration     int    `json:"iteration"`
		Iterations    int    `json:"iterations"`
		Evaluations   int    `json:"evaluations"`
		Reason        string `json:"reason"`
		Cause         string `json:"cause"`
		Detail        string `json:"detail"`
		Notice        string `json:"notice"`
		Met           bool   `json:"met"`
		Blocked       bool   `json:"blocked"`
		Impossible    bool   `json:"impossible"`
		Unfinished    bool   `json:"unfinished"`
		Turns         int    `json:"turns"`
		DurationMs    int64  `json:"duration_ms"`
		Usage         *struct {
			InputTokens  int64 `json:"input_tokens"`
			OutputTokens int64 `json:"output_tokens"`
		} `json:"usage"`
	}
	if e.Decode(&p) != nil {
		return Change{}
	}
	b := s.Background()
	switch e.Type {
	case "goal.retry", "goal.reprompt":
		// The goal stays active; goal.retry has its notice row below.
	case "goal.set":
		b.goal = &Goal{Condition: p.Condition, MaxIterations: p.MaxIterations, SetAt: e.At(), TokensKnown: true}
	case "goal.evaluated":
		if b.goal == nil {
			b.goal = &Goal{Condition: p.Condition} // joined midway
		}
		b.goal.Evaluations++
		b.goal.Iterations = max(b.goal.Iterations, p.Iteration)
		b.goal.LastReason = p.Reason
		if p.MaxIterations > 0 {
			b.goal.MaxIterations = p.MaxIterations
		}
		switch {
		case p.Usage != nil:
			b.goal.Tokens += p.Usage.OutputTokens
		case p.Error == "":
			b.goal.TokensKnown = false // an evaluator call without usage
		}
	case "goal.paused", "goal.resumed":
		// BG-26: the evaluator found the agent blocked on the user; the
		// user's next turn resumes the goal.
		if b.goal == nil {
			b.goal = &Goal{Condition: p.Condition} // joined midway
		}
		b.goal.Paused = e.Type == "goal.paused"
		b.goal.PausedReason, b.goal.PausedNotice, b.goal.PausedBy = p.Reason, p.Notice, ""
		if p.Cause == "model" {
			b.goal.PausedBy = p.Cause
		}
	case "goal.achieved", "goal.cleared":
		g := b.goal
		if g == nil {
			g = &Goal{Condition: p.Condition}
		}
		ended := *g
		ended.EndedAt = e.At()
		if p.Condition != "" {
			ended.Condition = p.Condition
		}
		ended.Iterations = max(ended.Iterations, p.Iterations)
		ended.Evaluations = max(ended.Evaluations, p.Evaluations)
		if e.Type == "goal.achieved" {
			ended.Achieved, ended.Unfinished = true, p.Unfinished
			ended.AchievedMsg = p.Reason
			ended.Turns = p.Turns
			ended.DurationMs = p.DurationMs
		} else {
			ended.Cleared = p.Reason
			if ended.Cleared == "" {
				ended.Cleared = "user"
			}
		}
		b.lastGoal = &ended
		b.goal = nil
	}
	b.touch(s)
	ch := bgChange()
	if e.Sequence > 0 {
		switch {
		case e.Type == "goal.paused":
			ch = ch.Merge(s.addMark(p.TurnID, Mark{Kind: MarkGoalPaused, Text: p.Reason, Detail: p.Cause, Notice: p.Notice, Key: e.ID, At: e.At()}))
		case e.Type == "goal.retry" && p.Notice != "":
			ch = ch.Merge(s.addMark(p.TurnID, Mark{Kind: MarkGoalRetry, Notice: p.Notice, Detail: p.Cause, Key: e.ID, At: e.At()}))
		case e.Type == "goal.cleared" && p.Reason == "impossible":
			// Claude Code's failed goal row: "Goal couldn't be achieved".
			ended := b.lastGoal
			ch = ch.Merge(s.addMark(p.TurnID, Mark{Kind: MarkGoalFailed, Text: p.Condition, Key: e.ID, At: e.At(),
				Tokens: ended.Tokens, TokensKnown: ended.TokensKnown,
				Condition: ended.Condition, Reason: p.Detail, DurationMs: p.DurationMs, Turns: p.Turns}))
		case e.Type == "goal.cleared" && p.Reason == "error" && p.Notice != "":
			ch = ch.Merge(s.addMark(p.TurnID, Mark{Kind: MarkGoalCleared, Text: p.Condition, Detail: "error", Notice: p.Notice, Key: e.ID, At: e.At()}))
		case e.Type == "goal.evaluated" && !p.Met && p.Error == "" && !p.Blocked && !p.Impossible:
			// A blocked verdict pauses the goal (goal.paused follows):
			// nothing continues, so there is no "not yet met… continuing"
			// row, as in Claude Code for a paused goal.
			cond := p.Condition
			if cond == "" && b.goal != nil {
				cond = b.goal.Condition
			}
			ch = ch.Merge(s.addMark(p.TurnID, Mark{Kind: MarkGoalNotMet, Text: p.Reason, Key: e.ID, At: e.At(),
				Condition: cond, Reason: p.Reason}))
		case e.Type == "goal.achieved":
			ended := b.lastGoal
			ch = ch.Merge(s.addMark(p.TurnID, Mark{Kind: MarkGoalAchieved, Text: p.Condition, Key: e.ID, At: e.At(),
				Tokens: ended.Tokens, TokensKnown: ended.TokensKnown,
				Condition: ended.Condition, Reason: p.Reason, DurationMs: p.DurationMs, Turns: p.Turns, Unfinished: p.Unfinished}))
		case e.Type == "goal.cleared" && p.Reason != "" && p.Reason != "user":
			ch = ch.Merge(s.addMark("", Mark{Kind: MarkGoalCleared, Text: p.Condition, Detail: strings.ReplaceAll(p.Reason, "_", " "), Key: e.ID, At: e.At()}))
		case e.Type == "goal.cleared":
			// Cleared by a user (/goal clear, the Background dialog):
			// Claude Code prints "Goal cleared: <condition>" (BG-27).
			ch = ch.Merge(s.addMark("", Mark{Kind: MarkGoalCleared, Text: p.Condition, Key: e.ID, At: e.At()}))
		}
	}
	return ch
}

// reduceGoalUsage adds usage.recorded to the active goal's tokens: the
// goal's own turns (metadata.trigger goal_start / goal_continue) and any
// turn created after goal.set.
func reduceGoalUsage(s *Session, e Event) Change {
	g := s.Background().goal
	if g == nil || !g.TokensKnown {
		return Change{}
	}
	var r UsageRecord
	if e.Decode(&r) != nil {
		return Change{}
	}
	if t := s.Turn(r.TurnID); t != nil {
		trig := t.Metadata["trigger"]
		if trig != "goal_start" && trig != "goal_continue" && t.CreatedAt.Before(g.SetAt) {
			return Change{}
		}
	}
	g.Tokens += r.OutputTokens
	return bgChange()
}
