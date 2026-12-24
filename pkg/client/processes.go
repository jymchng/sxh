package client

import (
	"context"
	"time"
)

// Background processes, monitors, tool.background, schedules and goals
// (docs/protocol/processes.md, docs/protocol/schedules.md). Feature
// strings: processes, process_logs, tool_background,
// process_exit_trigger, monitors, monitor_filters, schedules,
// ScheduleWakeup, goals.

// Process is a managed background process. Status is running, exited,
// killed or lost (lost = it was running when the daemon went away;
// show it as interrupted).
type Process struct {
	ID           string `json:"id"`
	SessionID    string `json:"session_id"`
	TurnID       string `json:"turn_id,omitempty"`
	CallID       string `json:"call_id,omitempty"`
	Name         string `json:"name,omitempty"`
	Command      string `json:"command"`
	Cwd          string `json:"cwd"`
	StartedBy    string `json:"started_by"` // agent | user | monitor
	PID          int    `json:"pid"`
	Status       string `json:"status"`
	ExitCode     *int   `json:"exit_code,omitempty"`
	Signal       string `json:"signal,omitempty"`
	Detail       string `json:"detail,omitempty"`
	NotifyOnExit bool   `json:"notify_on_exit"`
	Promoted     bool   `json:"promoted,omitempty"`
	OutputBytes  int64  `json:"output_bytes"`
	// LogTruncated: older output was dropped from the log
	// (processes.log_cap_bytes); offsets still count from the start.
	LogTruncated bool       `json:"log_truncated,omitempty"`
	LogPath      string     `json:"log_path"`
	RuntimeMS    int64      `json:"runtime_ms"`
	StartedAt    time.Time  `json:"started_at"`
	EndedAt      *time.Time `json:"ended_at,omitempty"`
}

// Running reports whether the process is still running.
func (p Process) Running() bool { return p.Status == "running" }

// ProcessStartOptions are the optional process.start fields.
type ProcessStartOptions struct {
	Name string `json:"name,omitempty"`
	// Cwd is relative to the session workspace (default: its root).
	Cwd          string `json:"cwd,omitempty"`
	NotifyOnExit bool   `json:"notify_on_exit,omitempty"`
}

// ProcessStart starts a background process in the session (controller).
func (c *Client) ProcessStart(ctx context.Context, sessionID, command string, opts ProcessStartOptions) (*Process, error) {
	var out Process
	err := c.Do(ctx, "process.start", map[string]any{
		"session_id": sessionID, "command": command, "name": opts.Name, "cwd": opts.Cwd,
		"notify_on_exit": opts.NotifyOnExit,
	}, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// ProcessListOptions filters process.list. An empty SessionID lists
// every session.
type ProcessListOptions struct {
	SessionID string `json:"session_id,omitempty"`
	Status    string `json:"status,omitempty"`
	Limit     int    `json:"limit,omitempty"`
}

// ProcessList lists processes, newest first.
func (c *Client) ProcessList(ctx context.Context, opts ProcessListOptions) ([]Process, error) {
	var out struct {
		Processes []Process `json:"processes"`
	}
	if err := c.Do(ctx, "process.list", opts, &out); err != nil {
		return nil, err
	}
	return out.Processes, nil
}

// ProcessGet loads one process.
func (c *Client) ProcessGet(ctx context.Context, processID string) (*Process, error) {
	var out Process
	if err := c.Do(ctx, "process.get", map[string]any{"process_id": processID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ProcessLogsOptions selects a part of a process log: Offset reads
// forward (default 0); TailLines > 0 returns the last lines instead.
type ProcessLogsOptions struct {
	Offset    int64 `json:"offset,omitempty"`
	TailLines int   `json:"tail_lines,omitempty"`
	MaxBytes  int64 `json:"max_bytes,omitempty"`
}

// ProcessLogs is one read of a process log. Offsets are byte offsets of
// the process's whole output; page with NextOffset. EOF is true when the
// process ended and the chunk reaches End.
type ProcessLogs struct {
	ProcessID  string `json:"process_id"`
	Chunk      string `json:"chunk"`
	Offset     int64  `json:"offset"`
	NextOffset int64  `json:"next_offset"`
	End        int64  `json:"end"`
	Truncated  bool   `json:"truncated"`
	EOF        bool   `json:"eof"`
}

// ProcessLogs reads a process log.
func (c *Client) ProcessLogs(ctx context.Context, processID string, opts ProcessLogsOptions) (*ProcessLogs, error) {
	var out ProcessLogs
	err := c.Do(ctx, "process.logs", map[string]any{
		"process_id": processID, "offset": opts.Offset, "tail_lines": opts.TailLines, "max_bytes": opts.MaxBytes,
	}, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// ProcessStop stops a process: signal (default TERM) to its process
// group, SIGKILL after the grace period (controller).
func (c *Client) ProcessStop(ctx context.Context, processID, signal string) (*Process, error) {
	var out Process
	if err := c.Do(ctx, "process.stop", map[string]any{"process_id": processID, "signal": signal}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ToolBackground moves the running Bash call callID of the
// session to the background (Ctrl+B) and returns the managed process
// (controller).
func (c *Client) ToolBackground(ctx context.Context, sessionID, callID string) (*Process, error) {
	var out Process
	if err := c.Do(ctx, "tool.background", map[string]any{"session_id": sessionID, "call_id": callID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Monitor watches a process's stdout; line batches become agent turns.
// State is active, ended, failed, stopped or expired.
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
}

// MonitorListOptions filters monitor.list.
type MonitorListOptions struct {
	SessionID string `json:"session_id,omitempty"`
	State     string `json:"state,omitempty"`
	Limit     int    `json:"limit,omitempty"`
}

// MonitorList lists monitors, newest first.
func (c *Client) MonitorList(ctx context.Context, opts MonitorListOptions) ([]Monitor, error) {
	var out struct {
		Monitors []Monitor `json:"monitors"`
	}
	if err := c.Do(ctx, "monitor.list", opts, &out); err != nil {
		return nil, err
	}
	return out.Monitors, nil
}

// MonitorGet loads one monitor.
func (c *Client) MonitorGet(ctx context.Context, monitorID string) (*Monitor, error) {
	var out Monitor
	if err := c.Do(ctx, "monitor.get", map[string]any{"monitor_id": monitorID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// MonitorStop stops a monitor (controller). No model turn is spent.
func (c *Client) MonitorStop(ctx context.Context, monitorID string) (*Monitor, error) {
	var out Monitor
	if err := c.Do(ctx, "monitor.stop", map[string]any{"monitor_id": monitorID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Schedule is a recurring or one-shot scheduled turn. EndReason is
// empty while it is live.
type Schedule struct {
	ID           string     `json:"id"`
	SessionID    string     `json:"session_id"`
	Prompt       string     `json:"prompt"`
	Kind         string     `json:"kind"` // recurring | once
	IntervalMS   int64      `json:"interval_ms,omitempty"`
	Cron         string     `json:"cron,omitempty"`
	NextRunAt    *time.Time `json:"next_run_at,omitempty"`
	Enabled      bool       `json:"enabled"`
	CreatedBy    string     `json:"created_by"` // user | agent
	ExpiresAt    *time.Time `json:"expires_at,omitempty"`
	MaxRuns      int        `json:"max_runs,omitempty"`
	RunCount     int        `json:"run_count"`
	SkippedCount int        `json:"skipped_count,omitempty"`
	LastRunAt    *time.Time `json:"last_run_at,omitempty"`
	LastTurnID   string     `json:"last_turn_id,omitempty"`
	EndReason    string     `json:"end_reason,omitempty"`
	EndDetail    string     `json:"end_detail,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
	EndedAt      *time.Time `json:"ended_at,omitempty"`
}

// ScheduleCreateOptions times a schedule: exactly one of IntervalMS,
// Cron and DelayMS (one-shot). RunNow (what /loop uses) fires the first
// run during the call; the result's LastTurnID is its turn.
type ScheduleCreateOptions struct {
	IntervalMS int64      `json:"interval_ms,omitempty"`
	Cron       string     `json:"cron,omitempty"`
	DelayMS    int64      `json:"delay_ms,omitempty"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	MaxRuns    int        `json:"max_runs,omitempty"`
	RunNow     bool       `json:"run_now,omitempty"`
}

// ScheduleCreate creates a schedule in the session (controller).
func (c *Client) ScheduleCreate(ctx context.Context, sessionID, prompt string, opts ScheduleCreateOptions) (*Schedule, error) {
	params := map[string]any{"session_id": sessionID, "prompt": prompt, "run_now": opts.RunNow}
	if opts.IntervalMS != 0 {
		params["interval_ms"] = opts.IntervalMS
	}
	if opts.Cron != "" {
		params["cron"] = opts.Cron
	}
	if opts.DelayMS != 0 {
		params["delay_ms"] = opts.DelayMS
	}
	if opts.ExpiresAt != nil {
		params["expires_at"] = opts.ExpiresAt
	}
	if opts.MaxRuns != 0 {
		params["max_runs"] = opts.MaxRuns
	}
	var out Schedule
	if err := c.Do(ctx, "schedule.create", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ScheduleList lists a session's schedules (every session when
// sessionID is empty), oldest first.
func (c *Client) ScheduleList(ctx context.Context, sessionID string, includeEnded bool) ([]Schedule, error) {
	var out struct {
		Schedules []Schedule `json:"schedules"`
	}
	if err := c.Do(ctx, "schedule.list", map[string]any{"session_id": sessionID, "include_ended": includeEnded}, &out); err != nil {
		return nil, err
	}
	return out.Schedules, nil
}

// ScheduleGet loads one schedule.
func (c *Client) ScheduleGet(ctx context.Context, scheduleID string) (*Schedule, error) {
	var out Schedule
	if err := c.Do(ctx, "schedule.get", map[string]any{"schedule_id": scheduleID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ScheduleUpdate pauses/resumes (enabled) or re-words (prompt) a
// schedule; nil fields are left alone (controller).
func (c *Client) ScheduleUpdate(ctx context.Context, scheduleID string, enabled *bool, prompt *string) (*Schedule, error) {
	params := map[string]any{"schedule_id": scheduleID}
	if enabled != nil {
		params["enabled"] = *enabled
	}
	if prompt != nil {
		params["prompt"] = *prompt
	}
	var out Schedule
	if err := c.Do(ctx, "schedule.update", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ScheduleDelete deletes a schedule (controller) and returns it.
func (c *Client) ScheduleDelete(ctx context.Context, scheduleID string) (*Schedule, error) {
	var out struct {
		Schedule Schedule `json:"schedule"`
	}
	if err := c.Do(ctx, "schedule.delete", map[string]any{"schedule_id": scheduleID}, &out); err != nil {
		return nil, err
	}
	return &out.Schedule, nil
}

// ScheduleMove hands a live schedule to session sessionID, keeping its
// id, timing and jitter (feature schedule_move; controller of both
// sessions).
func (c *Client) ScheduleMove(ctx context.Context, scheduleID, sessionID string) (*Schedule, error) {
	var out Schedule
	if err := c.Do(ctx, "schedule.move", map[string]any{"schedule_id": scheduleID, "session_id": sessionID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ScheduleWakeupsCancel cancels the session's pending wake-ups (the
// wake-ups its agent set with ScheduleWakeup), as the user's interrupt
// of an idle session does (controller). It returns the wake-ups that
// ended (end_reason "cancelled"). turn.cancel does the same for a
// session whose turn runs.
func (c *Client) ScheduleWakeupsCancel(ctx context.Context, sessionID string) ([]Schedule, error) {
	var out struct {
		Schedules []Schedule `json:"schedules"`
	}
	if err := c.Do(ctx, "schedule.wakeups.cancel", map[string]any{"session_id": sessionID}, &out); err != nil {
		return nil, err
	}
	return out.Schedules, nil
}

// Goal is a session's /goal condition and loop counters.
type Goal struct {
	SessionID     string    `json:"session_id"`
	Condition     string    `json:"condition"`
	MaxIterations int       `json:"max_iterations"`
	Iterations    int       `json:"iterations"`
	Evaluations   int       `json:"evaluations"`
	SetBy         string    `json:"set_by,omitempty"`
	LastReason    string    `json:"last_reason,omitempty"`
	PendingTurnID string    `json:"pending_turn_id,omitempty"`
	SetAt         time.Time `json:"set_at"`
	UpdatedAt     time.Time `json:"updated_at"`
	// TurnID is set by GoalSet: the turn started toward the goal.
	TurnID string `json:"turn_id,omitempty"`
	// Paused (feature goal_pause): the agent is blocked on the user; no
	// continuation is sent until the user starts a turn.
	Paused       bool       `json:"paused,omitempty"`
	PausedAt     *time.Time `json:"paused_at,omitempty"`
	PausedReason string     `json:"paused_reason,omitempty"`
	// Deferred (feature goal_deferral): the evaluation is deferred while
	// the session's background work runs.
	Deferred *GoalDeferred `json:"deferred,omitempty"`
}

// GoalDeferred is a deferred goal evaluation (feature goal_deferral).
type GoalDeferred struct {
	Since         time.Time  `json:"since"`
	Checkins      int        `json:"checkins"`
	IdleCheckins  int        `json:"idle_checkins"`
	NextCheckinAt *time.Time `json:"next_checkin_at,omitempty"`
}

// GoalSet sets the session's goal and starts a turn toward it
// (controller). maxIterations 0 selects the daemon default.
// GoalSet sets the session goal. maxIterations 0 uses the daemon's
// goals.max_iterations (no limit by default).
func (c *Client) GoalSet(ctx context.Context, sessionID, condition string, maxIterations uint64) (*Goal, error) {
	params := map[string]any{"session_id": sessionID, "condition": condition}
	if maxIterations > 0 {
		params["max_iterations"] = maxIterations
	}
	var out Goal
	if err := c.Do(ctx, "session.goal.set", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GoalGet returns the session's goal, or nil when none is set.
func (c *Client) GoalGet(ctx context.Context, sessionID string) (*Goal, error) {
	var out struct {
		Goal *Goal `json:"goal"`
	}
	if err := c.Do(ctx, "session.goal.get", map[string]any{"session_id": sessionID}, &out); err != nil {
		return nil, err
	}
	return out.Goal, nil
}

// GoalClear removes the session's goal (controller) and reports whether
// one was set.
func (c *Client) GoalClear(ctx context.Context, sessionID string) (bool, error) {
	var out struct {
		Cleared bool `json:"cleared"`
	}
	if err := c.Do(ctx, "session.goal.clear", map[string]any{"session_id": sessionID}, &out); err != nil {
		return false, err
	}
	return out.Cleared, nil
}
