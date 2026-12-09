package app

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
)

// /workflow-launch-exec: Claude Code 2.1.339 runs a workflow that
// claude.ai handed to the session (a workflow_launch event). sxh has no
// such hand-off, so the command is the hidden stub that answers as Claude
// Code does when no hand-off is pending (live capture 2026-12-09).
const workflowLaunchNone = "workflow-launch-exec: no pending launch handoff for this invocation (expected when a restored session replays the dispatch turn); nothing executed."

func init() {
	commands.Register(&commands.Command{
		Name:        "workflow-launch-exec",
		Description: "Execute a server-launched workflow handoff (workflow_launch event sessions only)",
		Hidden:      true,
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return m.record("workflow-launch-exec", args, workflowLaunchNone, recUser, toastFallback(workflowLaunchNone, 5*time.Second))
		},
	})
}
