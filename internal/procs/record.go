// Package procs is the daemon-owned process manager: background shell
// processes (own process group, output tee'd to a size-capped log and to
// live events), foreground shell executions that can be promoted to the
// background, and monitors that turn a process's stdout lines into agent
// turns.
//
// Processes and monitors are durable records owned by the daemon, not by
// a client: they survive client exit, and after a daemon restart their
// records, logs and end states remain (a process that was running is
// recorded as lost, see Manager.Recover).
//
// The package is independent of the application and storage layers: it
// talks to them through Store (records + durable events in one
// transaction) and Deps (ephemeral events, turn injection).
package procs

import (
	"context"
	"errors"
	"time"
)

// Status is the lifecycle state of a managed process.
type Status string

// Process states. Running is the only non-terminal state.
const (
	StatusRunning Status = "running"
	StatusExited  Status = "exited" // ended on its own (any exit code, or a signal nobody here sent)
	StatusKilled  Status = "killed" // ended after a stop request
	StatusLost    Status = "lost"   // was running when the daemon stopped; found on recovery
)

// Terminal reports whether s is a final state.
func (s Status) Terminal() bool { return s != StatusRunning && s != "" }

// Who started a process.
const (
	StartedByAgent   = "agent"   // execute_shell run_in_background, promoted tool call
	StartedByUser    = "user"    // process.start RPC
	StartedByMonitor = "monitor" // command-based monitor
)

// Process is the durable record of one managed process.
type Process struct {
	ID        string `json:"id"`
	SessionID string `json:"session_id"`
	TurnID    string `json:"turn_id,omitempty"`
	CallID    string `json:"call_id,omitempty"`
	Name      string `json:"name,omitempty"`
	Command   string `json:"command"`
	Cwd       string `json:"cwd"`
	StartedBy string `json:"started_by"`
	PID       int    `json:"pid"`
	PGID      int    `json:"pgid"`
	// StartTicks is the kernel start time of PID (see
	// execution.ProcessStartTicks); 0 when unknown. Recovery uses it to
	// tell our orphan from a reused pid.
	StartTicks int64  `json:"-"`
	Status     Status `json:"status"`
	// ExitCode is nil while running and for lost processes. A process
	// ended by a signal reports 128+signal (shell convention) and Signal.
	ExitCode *int   `json:"exit_code,omitempty"`
	Signal   string `json:"signal,omitempty"`
	// Detail qualifies the end ("stop requested", "daemon restart", ...).
	Detail string `json:"detail,omitempty"`
	// NotifyOnExit makes the exit an agent turn (process-exit trigger).
	NotifyOnExit bool `json:"notify_on_exit"`
	// Promoted is true for a foreground tool call moved to the background.
	Promoted bool   `json:"promoted,omitempty"`
	LogPath  string `json:"log_path"`
	// OutputBytes is the total number of output bytes written so far
	// (the next log offset). The log itself may hold fewer bytes (ring).
	OutputBytes int64 `json:"output_bytes"`
	// LogTruncated is true once older output was dropped from the log
	// (processes.log_cap_bytes). Derived from the log, not stored.
	LogTruncated bool       `json:"log_truncated,omitempty"`
	StartedAt    time.Time  `json:"started_at"`
	EndedAt      *time.Time `json:"ended_at,omitempty"`
}

// MonitorState is the lifecycle state of a monitor.
type MonitorState string

// Monitor states. Active is the only non-terminal state.
const (
	MonitorActive  MonitorState = "active"
	MonitorEnded   MonitorState = "ended"   // the stream ended (process exited 0)
	MonitorFailed  MonitorState = "failed"  // the script failed, or the process was lost
	MonitorStopped MonitorState = "stopped" // stopped by a user or the agent
	MonitorExpired MonitorState = "expired" // deadline reached
)

// Monitor end reasons (Monitor.EndReason, monitor.ended {reason}).
const (
	ReasonStreamEnded  = "stream_ended"
	ReasonScriptFailed = "script_failed"
	ReasonStopped      = "stopped"
	ReasonExpired      = "expired"
	ReasonLost         = "lost"
	ReasonFailed       = "failed" // delivery impossible (session closed, ...)
	// ReasonDaemonShutdown ends a monitor when the daemon shuts down
	// gracefully. Process.Detail carries the same word for processes
	// stopped by the shutdown.
	ReasonDaemonShutdown = "daemon_shutdown"
)

// Monitor is the durable record of one monitor: a watch on the stdout of
// a managed process whose line batches become agent turns.
type Monitor struct {
	ID        string `json:"id"`
	SessionID string `json:"session_id"`
	TurnID    string `json:"turn_id,omitempty"`
	ProcessID string `json:"process_id"`
	// Command is set for command-based monitors (the monitor started and
	// owns the process); empty when watching an existing process.
	Command     string `json:"command,omitempty"`
	Description string `json:"description"`
	// Pattern is an optional RE2 line filter: only matching stdout lines
	// are delivered (and only they can start a turn).
	Pattern    string       `json:"pattern,omitempty"`
	DeadlineAt *time.Time   `json:"deadline_at,omitempty"`
	State      MonitorState `json:"state"`
	EndReason  string       `json:"end_reason,omitempty"`
	EndDetail  string       `json:"end_detail,omitempty"`
	// FiredCount is the number of monitor.event deliveries.
	FiredCount int `json:"fired_count"`
	// LineCount is the number of stdout lines that passed the filter.
	LineCount int64      `json:"line_count"`
	CreatedAt time.Time  `json:"created_at"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
}

// Event is a durable event committed together with a record change.
type Event struct {
	Type    string
	Payload map[string]any
}

// Durable and ephemeral event type names of this area.
const (
	EventProcessStarted = "process.started"
	EventProcessExited  = "process.exited"
	EventProcessOutput  = "process.output" // ephemeral
	EventMonitorStarted = "monitor.started"
	EventMonitorEvent   = "monitor.event"
	EventMonitorEnded   = "monitor.ended"
)

// Store persists process and monitor records. Every write commits the
// record change and the given durable events in ONE transaction (the
// application implements it over EventService.Commit).
type Store interface {
	InsertProcess(ctx context.Context, p *Process, evs ...Event) error
	UpdateProcess(ctx context.Context, p *Process, evs ...Event) error
	GetProcess(ctx context.Context, id string) (*Process, error)
	// ListProcesses lists a session's processes, newest first; an empty
	// sessionID lists every session.
	ListProcesses(ctx context.Context, sessionID string) ([]*Process, error)
	RunningProcesses(ctx context.Context) ([]*Process, error)

	InsertMonitor(ctx context.Context, m *Monitor, evs ...Event) error
	UpdateMonitor(ctx context.Context, m *Monitor, evs ...Event) error
	GetMonitor(ctx context.Context, id string) (*Monitor, error)
	ListMonitors(ctx context.Context, sessionID string) ([]*Monitor, error)
	ActiveMonitors(ctx context.Context) ([]*Monitor, error)

	// AddNotice durably holds a notice for the session's agent.
	// TakeNotices returns the held notices oldest first and marks them
	// delivered in one transaction, so each is handed out once.
	AddNotice(ctx context.Context, sessionID, kind, text string) error
	TakeNotices(ctx context.Context, sessionID string) ([]string, error)
}

// Errors returned by the manager. Transport layers map them to protocol
// errors.
var (
	ErrNotFound = errors.New("procs: not found")
	ErrConflict = errors.New("procs: conflict")
	ErrInvalid  = errors.New("procs: invalid request")
	ErrLimit    = errors.New("procs: limit reached")
	ErrClosed   = errors.New("procs: manager is shutting down")
)
