package dto

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sxh-io/sxh/internal/goals"
	"github.com/sxh-io/sxh/internal/procs"
	"github.com/sxh-io/sxh/internal/scheduler"
)

// Process is the public representation of a managed background process
// (docs/protocol/processes.md).
type Process struct {
	ID           string `json:"id"`
	SessionID    string `json:"session_id"`
	TurnID       string `json:"turn_id,omitempty"`
	CallID       string `json:"call_id,omitempty"`
	Name         string `json:"name,omitempty"`
	Command      string `json:"command"`
	Cwd          string `json:"cwd"`
	StartedBy    string `json:"started_by"`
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

// FromProcess converts a process record; now computes runtime_ms of a
// running process.
func FromProcess(p *procs.Process, now time.Time) *Process {
	if p == nil {
		return nil
	}
	end := now
	if p.EndedAt != nil {
		end = *p.EndedAt
	}
	rt := end.Sub(p.StartedAt).Milliseconds()
	if rt < 0 {
		rt = 0
	}
	return &Process{
		ID: p.ID, SessionID: p.SessionID, TurnID: p.TurnID, CallID: p.CallID, Name: p.Name,
		Command: p.Command, Cwd: p.Cwd, StartedBy: p.StartedBy, PID: p.PID, Status: string(p.Status),
		ExitCode: p.ExitCode, Signal: p.Signal, Detail: p.Detail, NotifyOnExit: p.NotifyOnExit,
		Promoted: p.Promoted, OutputBytes: p.OutputBytes, LogTruncated: p.LogTruncated,
		LogPath: p.LogPath, RuntimeMS: rt,
		StartedAt: p.StartedAt, EndedAt: p.EndedAt,
	}
}

// FromProcesses converts a list.
func FromProcesses(list []*procs.Process, now time.Time) []*Process {
	out := make([]*Process, 0, len(list))
	for _, p := range list {
		out = append(out, FromProcess(p, now))
	}
	return out
}

// ProcessLogs is the result of process.logs.
type ProcessLogs struct {
	ProcessID  string `json:"process_id"`
	Chunk      string `json:"chunk"`
	Offset     int64  `json:"offset"`
	NextOffset int64  `json:"next_offset"`
	End        int64  `json:"end"`
	Truncated  bool   `json:"truncated"`
	EOF        bool   `json:"eof"`
}

// FromLogChunk converts a log read. Invalid UTF-8 becomes U+FFFD.
func FromLogChunk(processID string, c procs.LogChunk, eof bool) *ProcessLogs {
	text := string(c.Chunk)
	if !utf8.ValidString(text) {
		text = strings.ToValidUTF8(text, "�")
	}
	return &ProcessLogs{
		ProcessID: processID, Chunk: text, Offset: c.Offset, NextOffset: c.NextOffset,
		End: c.End, Truncated: c.Truncated, EOF: eof,
	}
}

// Monitor is the public representation of a monitor.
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

// FromMonitor converts a monitor record.
func FromMonitor(m *procs.Monitor) *Monitor {
	if m == nil {
		return nil
	}
	return &Monitor{
		ID: m.ID, SessionID: m.SessionID, TurnID: m.TurnID, ProcessID: m.ProcessID, Command: m.Command,
		Description: m.Description, Pattern: m.Pattern, DeadlineAt: m.DeadlineAt, State: string(m.State),
		EndReason: m.EndReason, EndDetail: m.EndDetail, FiredCount: m.FiredCount, LineCount: m.LineCount,
		CreatedAt: m.CreatedAt, EndedAt: m.EndedAt,
	}
}

// FromMonitors converts a list.
func FromMonitors(list []*procs.Monitor) []*Monitor {
	out := make([]*Monitor, 0, len(list))
	for _, m := range list {
		out = append(out, FromMonitor(m))
	}
	return out
}

// Schedule is the public representation of a schedule
// (docs/protocol/schedules.md).
type Schedule struct {
	ID           string     `json:"id"`
	SessionID    string     `json:"session_id"`
	Prompt       string     `json:"prompt"`
	Kind         string     `json:"kind"`
	IntervalMS   int64      `json:"interval_ms,omitempty"`
	Cron         string     `json:"cron,omitempty"`
	NextRunAt    *time.Time `json:"next_run_at,omitempty"`
	Enabled      bool       `json:"enabled"`
	CreatedBy    string     `json:"created_by"`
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

// FromSchedule converts a schedule record.
func FromSchedule(s *scheduler.Schedule) *Schedule {
	if s == nil {
		return nil
	}
	return &Schedule{
		ID: s.ID, SessionID: s.SessionID, Prompt: s.Prompt, Kind: s.Kind, IntervalMS: s.IntervalMS, Cron: s.Cron,
		NextRunAt: s.NextRunAt, Enabled: s.Enabled, CreatedBy: s.CreatedBy, ExpiresAt: s.ExpiresAt,
		MaxRuns: s.MaxRuns, RunCount: s.RunCount, SkippedCount: s.SkippedCount, LastRunAt: s.LastRunAt,
		LastTurnID: s.LastTurnID, EndReason: s.EndReason, EndDetail: s.EndDetail,
		CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt, EndedAt: s.EndedAt,
	}
}

// FromSchedules converts a list.
func FromSchedules(list []*scheduler.Schedule) []*Schedule {
	out := make([]*Schedule, 0, len(list))
	for _, s := range list {
		out = append(out, FromSchedule(s))
	}
	return out
}

// Goal is the public representation of a session goal.
type Goal struct {
	SessionID     string    `json:"session_id"`
	Condition     string    `json:"condition"`
	MaxIterations uint64    `json:"max_iterations"` // 0 = no limit
	Iterations    int       `json:"iterations"`
	Evaluations   int       `json:"evaluations"`
	SetBy         string    `json:"set_by,omitempty"`
	LastReason    string    `json:"last_reason,omitempty"`
	PendingTurnID string    `json:"pending_turn_id,omitempty"`
	SetAt         time.Time `json:"set_at"`
	UpdatedAt     time.Time `json:"updated_at"`
	// TurnID is set in the session.goal.set result: the turn started
	// toward the goal.
	TurnID string `json:"turn_id,omitempty"`
	// Paused (BG-26): the agent is blocked on the user; no continuation
	// is sent until the user starts a turn.
	Paused       bool       `json:"paused,omitempty"`
	PausedAt     *time.Time `json:"paused_at,omitempty"`
	PausedReason string     `json:"paused_reason,omitempty"`
	// Deferred (goal_deferral): the evaluation is deferred while the
	// session's background work runs.
	Deferred *goals.Deferred `json:"deferred,omitempty"`
}

// FromGoal converts a goal record.
func FromGoal(g *goals.Goal) *Goal {
	if g == nil {
		return nil
	}
	return &Goal{
		SessionID: g.SessionID, Condition: g.Condition, MaxIterations: g.MaxIterations,
		Iterations: g.Iterations, Evaluations: g.Evaluations, SetBy: g.SetBy, LastReason: g.LastReason,
		PendingTurnID: g.PendingTurnID, SetAt: g.SetAt, UpdatedAt: g.UpdatedAt,
		Paused: g.Paused(), PausedAt: g.PausedAt, PausedReason: g.PausedReason, Deferred: g.Deferred,
	}
}
