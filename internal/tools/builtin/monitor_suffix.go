package builtin

import (
	"context"
	"encoding/json"
	"time"
)

// MonitorHooks are what a daemon's modules add to its Monitor tool. They
// belong to one daemon (Services), never to the process: a process that
// runs several daemons one after another (tests) must not call the hooks
// of a closed one, which would read its sessions outside any session
// state (PERF-GUARD-02).
type MonitorHooks struct {
	// Suffixes add text to Monitor's description for a session when its
	// settings turn a feature on (Claude Code 2.1.337 appends its
	// PushNotification paragraph when push notifications are enabled);
	// each returns "" when its feature is off for the session.
	Suffixes []func(sessionID string) string
	// EndsWithCaller report whether a session's monitors end with its
	// final response: a monitor that a synchronous subagent starts is
	// stopped at that subagent's final response (Claude Code 2.1.346:
	// the result's endsWithFinalResponse, and another text).
	EndsWithCaller []func(ctx context.Context, sessionID string) bool
	// SingleShot reports a -p run of one text prompt: its monitors run
	// at most 10 minutes, those of other sessions 30 (Claude Code
	// 2.1.354, live).
	SingleShot func(ctx context.Context, sessionID string) bool
	// Shell prepares a Monitor command as a Bash command is prepared:
	// the session's shell, environment and working directory, and the
	// command sandbox when Bash's would run in it (Claude Code 2.1.349:
	// sandboxed Monitor commands follow Bash's permission rules,
	// sandbox.autoAllowBashIfSandboxed included). Nil runs the command
	// in the configured shell in the workspace root.
	Shell ShellEnv
}

func (h MonitorHooks) promptSuffix(sessionID string) string {
	if sessionID == "" {
		return ""
	}
	out := ""
	for _, fn := range h.Suffixes {
		if fn != nil {
			out += fn(sessionID)
		}
	}
	return out
}

func (h MonitorHooks) endsWithCaller(ctx context.Context, sessionID string) bool {
	if sessionID == "" {
		return false
	}
	for _, fn := range h.EndsWithCaller {
		if fn != nil && fn(ctx, sessionID) {
			return true
		}
	}
	return false
}

// The longest monitor of a -p run of one prompt and of other sessions.
const (
	monitorMaxSingleShot = 10 * time.Minute
	monitorMax           = 30 * time.Minute
)

// maxDeadline is the longest monitor of the session.
func (h MonitorHooks) maxDeadline(ctx context.Context, sessionID string) time.Duration {
	if sessionID != "" && h.SingleShot != nil && h.SingleShot(ctx, sessionID) {
		return monitorMaxSingleShot
	}
	return monitorMax
}

// monitorTexts are Monitor's description and schema for a session whose
// monitors run at most limit (tools.json holds those of a -p run).
func monitorTexts(limit time.Duration) (string, json.RawMessage) {
	if limit == monitorMax {
		return ClaudeCodeDescription("Monitor", "at most 10 minutes", "at most 30 minutes"),
			ClaudeCodeSchema("Monitor", "Deadlines above 600000ms are capped to 600000ms", "Deadlines above 1800000ms are capped to 1800000ms")
	}
	return ClaudeCodeDescription("Monitor"), ClaudeCodeSchema("Monitor")
}
