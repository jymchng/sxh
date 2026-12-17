package builtin

import "context"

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
