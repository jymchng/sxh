package config

import (
	"fmt"
	"time"
)

// Area configuration of background processes, monitors, schedules and
// goals (BE-E1, docs/protocol/processes.md and schedules.md). Zero values
// select the documented defaults.

// Processes configures managed background processes.
type Processes struct {
	// LogCapBytes caps one process log on disk as a ring that drops
	// older output. 0, the default, is Claude Code's limit instead: the
	// log keeps everything up to 5 GB and a command that writes more is
	// killed ("Command killed: output file exceeded 5GB").
	LogCapBytes int64 `json:"log_cap_bytes"`
	// StopGrace is the time between SIGTERM and SIGKILL (default 5s).
	StopGrace Duration `json:"stop_grace"`
	// Shutdown is the graceful-shutdown policy: "stop" (default) stops
	// every process group; "leave" leaves them running (the next start
	// records them lost).
	Shutdown string `json:"shutdown"`
	// KeepOrphans leaves a surviving process group found at startup
	// alone instead of killing it.
	KeepOrphans bool `json:"keep_orphans"`
	// MaxRunning caps running processes per daemon (default 64);
	// MaxPerSession per session (default 16).
	MaxRunning    int `json:"max_running"`
	MaxPerSession int `json:"max_per_session"`
	// AutoBackgroundAfter promotes a foreground Bash call that runs
	// longer than this to the background (>= the shell timeout = at the
	// timeout instead of killing it). 0, the default, is Claude Code's
	// rule: at the call's timeout, except a command that starts with
	// sleep; negative turns promotion off (so does
	// agents.disable_background_tasks, as Claude Code's
	// CLAUDE_CODE_DISABLE_BACKGROUND_TASKS).
	AutoBackgroundAfter Duration `json:"auto_background_after"`
	// ExitTailLines is accepted and ignored: an exit notice is Claude
	// Code's <task-notification>, which quotes no output (the model
	// reads the output file).
	ExitTailLines int `json:"exit_tail_lines"`
	// IdleReapAfter stops a background process that wrote no output for
	// this long (0, the default, = never: sxh does not reap idle
	// processes unless asked to). A reap is logged, recorded in the
	// process detail and held as a notice for the agent (BG-08).
	IdleReapAfter Duration `json:"idle_reap_after"`
	// QuietCheckin is the silence after which a background command is
	// reported to the agent as still running ("… is still running after
	// …, with no new output for …"), the interval doubling after each
	// check-in. 0, the default, = off, as Claude Code's flag
	// (tengu_silent_heron) without its server; values under 10s are off.
	QuietCheckin Duration `json:"quiet_checkin"`
	// MoveForAgentReport moves a foreground command that has run for a
	// minute to the background when a subagent's message or report
	// waits behind it, so the turn reads it (Claude Code 2.1.337's
	// rule; off by default, as its flag without its server).
	MoveForAgentReport bool `json:"move_for_agent_report"`
	// MoveSleepingForMessage does the same, at once, for a person's
	// message behind a command that waits by sleeping (on by default, as
	// Claude Code 2.1.349, which runs a long sleep instead of refusing
	// it and moves it "when you send a message").
	MoveSleepingForMessage bool `json:"move_sleeping_for_message"`
}

// DefaultMonitorMaxDeadline is the maximum of a monitor's deadline when
// monitors.max_deadline is not set: 30 minutes, as Claude Code 2.1.354.
// internal/procs applies the same value (Config.MonitorMaxDeadline).
const DefaultMonitorMaxDeadline = 30 * time.Minute

// Monitors configures monitors.
type Monitors struct {
	DefaultDeadline Duration `json:"default_deadline"` // default 5m
	MaxDeadline     Duration `json:"max_deadline"`     // default 30m (DefaultMonitorMaxDeadline)
	BatchWindow     Duration `json:"batch_window"`     // default 200ms
	MaxLines        int      `json:"max_lines"`        // lines per event, default 3000
	MaxPerSession   int      `json:"max_per_session"`  // active monitors, default 16
	// WSAllowPrivate lets WebSocket monitors connect to private,
	// loopback and link-local addresses (default false: refused).
	WSAllowPrivate bool `json:"ws_allow_private"`
}

// Schedules configures scheduled and loop turns.
type Schedules struct {
	Tick          Duration `json:"tick"`           // due check period, default 1s
	MinInterval   Duration `json:"min_interval"`   // default 10s
	DefaultExpiry Duration `json:"default_expiry"` // default 720h (30 days)
	MaxPerSession int      `json:"max_per_session"`
	MaxWakeup     Duration `json:"max_wakeup"` // default 24h
}

// Goals configures the /goal evaluator.
type Goals struct {
	// Provider and Model select the evaluator model. An empty Provider
	// means the session's provider; an empty Model means that provider's
	// small, fast model (Claude Code's goal check is a prompt hook, which
	// runs on it), else the session's model.
	Provider      string   `json:"provider"`
	Model         string   `json:"model"`
	MaxIterations uint64   `json:"max_iterations"` // 0 (default) = no limit
	EvalTimeout   Duration `json:"eval_timeout"`   // default 60s
	// CheckinInterval is the first "Goal check-in" threshold while the
	// evaluation is deferred for running background work (default 30m;
	// negative turns check-ins off).
	CheckinInterval Duration `json:"checkin_interval"`
	// ModelTools offers the model the SetGoal, GetGoal and PauseGoal
	// tools (setting modelProposedGoals). Off by default, as Claude
	// Code 2.1.346 offers them neither inline nor deferred: its only
	// gate is a server flag (tengu_hazel_trellis), off without its
	// server. /goal works either way.
	ModelTools bool `json:"model_tools"`
}

func init() { RegisterValidator("processes", validateProcsArea) }

func validateProcsArea(c *Config) error {
	switch c.Processes.Shutdown {
	case "", "stop", "leave":
	default:
		return fmt.Errorf("processes.shutdown must be stop or leave, got %q", c.Processes.Shutdown)
	}
	for name, v := range map[string]int64{
		"processes.log_cap_bytes":   c.Processes.LogCapBytes,
		"processes.max_running":     int64(c.Processes.MaxRunning),
		"processes.max_per_session": int64(c.Processes.MaxPerSession),
		"processes.exit_tail_lines": int64(c.Processes.ExitTailLines),
		"monitors.max_lines":        int64(c.Monitors.MaxLines),
		"monitors.max_per_session":  int64(c.Monitors.MaxPerSession),
		"schedules.max_per_session": int64(c.Schedules.MaxPerSession),
	} {
		if v < 0 {
			return fmt.Errorf("%s must not be negative", name)
		}
	}
	for name, d := range map[string]Duration{
		"processes.stop_grace":      c.Processes.StopGrace,
		"processes.idle_reap_after": c.Processes.IdleReapAfter,
		"processes.quiet_checkin":   c.Processes.QuietCheckin,
		"monitors.default_deadline": c.Monitors.DefaultDeadline,
		"monitors.max_deadline":     c.Monitors.MaxDeadline,
		"monitors.batch_window":     c.Monitors.BatchWindow,
		"schedules.tick":            c.Schedules.Tick,
		"schedules.min_interval":    c.Schedules.MinInterval,
		"schedules.default_expiry":  c.Schedules.DefaultExpiry,
		"schedules.max_wakeup":      c.Schedules.MaxWakeup,
		"goals.eval_timeout":        c.Goals.EvalTimeout,
	} {
		if d.D() < 0 {
			return fmt.Errorf("%s must not be negative", name)
		}
	}
	if md, dd := c.Monitors.MaxDeadline.D(), c.Monitors.DefaultDeadline.D(); md > 0 && dd > md {
		return fmt.Errorf("monitors.default_deadline (%s) exceeds monitors.max_deadline (%s)", dd, md)
	}
	if md := c.Monitors.MaxDeadline.D(); md == 0 && c.Monitors.DefaultDeadline.D() > DefaultMonitorMaxDeadline {
		return fmt.Errorf("monitors.default_deadline exceeds the default max_deadline (%s)", DefaultMonitorMaxDeadline)
	}
	return nil
}
