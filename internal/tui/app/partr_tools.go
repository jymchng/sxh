package app

import "github.com/sxh-io/sxh/internal/tui/transcript"

// The hub stream registers the monitor tool's header (app imports hub,
// so that init has run); its started line is Claude Code's
// "Monitor started · task <id> · timeout <t>" (REND-16).
func init() {
	if r, ok := transcript.LookupTool("Monitor"); ok && r.Body == nil {
		r.Body = transcript.MonitorBody
		transcript.RegisterTool("Monitor", r)
	}
}
