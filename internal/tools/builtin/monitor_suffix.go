package builtin

import "sync"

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
