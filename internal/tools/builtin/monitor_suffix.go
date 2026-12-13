package builtin

import (
	"context"
	"sync"
)

// Monitor's description gains text when a session's settings turn a
// feature on (Claude Code 2.1.337 appends its PushNotification paragraph
// when push notifications are enabled). Modules register a suffix
// function; each returns "" when its feature is off for the session.
var (
	monitorSuffixMu sync.RWMutex
	monitorSuffixes []func(sessionID string) string
)

// RegisterMonitorPromptSuffix adds a function whose text is appended to
// Monitor's description for a session.
func RegisterMonitorPromptSuffix(fn func(sessionID string) string) {
	if fn == nil {
		return
	}
	monitorSuffixMu.Lock()
	defer monitorSuffixMu.Unlock()
	monitorSuffixes = append(monitorSuffixes, fn)
}

func monitorPromptSuffix(sessionID string) string {
	if sessionID == "" {
		return ""
	}
	monitorSuffixMu.RLock()
	defer monitorSuffixMu.RUnlock()
	out := ""
	for _, fn := range monitorSuffixes {
		out += fn(sessionID)
	}
	return out
}

// A monitor that a synchronous subagent starts is stopped at that
// subagent's final response (Claude Code 2.1.346: the result's
// endsWithFinalResponse, and another text). The agents module registers
// the check: whether sessionID is a subagent that its caller waits for.
var (
	monitorCallerMu     sync.RWMutex
	monitorCallerChecks []func(ctx context.Context, sessionID string) bool
)

// RegisterMonitorEndsWithCaller adds a check of whether a session's
// monitors end with its final response.
func RegisterMonitorEndsWithCaller(fn func(ctx context.Context, sessionID string) bool) {
	if fn == nil {
		return
	}
	monitorCallerMu.Lock()
	defer monitorCallerMu.Unlock()
	monitorCallerChecks = append(monitorCallerChecks, fn)
}

func monitorEndsWithCaller(ctx context.Context, sessionID string) bool {
	if sessionID == "" {
		return false
	}
	monitorCallerMu.RLock()
	defer monitorCallerMu.RUnlock()
	for _, fn := range monitorCallerChecks {
		if fn(ctx, sessionID) {
			return true
		}
	}
	return false
}
