package providers

import "github.com/sxh-io/sxh/internal/claudemodel"

// ClaudeWindows is claudemodel.ClaudeWindows.
type ClaudeWindows = claudemodel.ClaudeWindows

// ClaudeContextWindows is claudemodel.ClaudeContextWindows: Claude Code
// 2.1.341's context and auto-compact windows of a Claude model.
func ClaudeContextWindows(model string) (ClaudeWindows, bool) {
	return claudemodel.ClaudeContextWindows(model)
}
