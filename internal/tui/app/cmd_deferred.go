package app

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// Commands typed while a turn runs (CMD-51, COMP-31). Like Claude Code,
// only immediate commands run at once; any other built-in command waits
// for the turn end: it shows under the queued prompts and runs, in order,
// once the session is idle. Prompts produced by commands (custom
// commands, skills) already wait through turn.submit delivery
// "turn_end" (midturn.go).

// immediateCommands are CC's immediate commands that sxh has (status,
// tasks, usage, model, effort, rename, permissions, mcp, hooks, plugin,
// skills, btw, color, focus, goal, feedback, exit), /context (adapted:
// it only reads daemon state), and sxh's commands that act on the
// running turn or only open a view of live state.
var immediateCommands = []string{
	// Claude Code 2.1.335 `immediate: true`.
	"status", "tasks", "usage", "model", "effort", "rename", "permissions", "mcp", "hooks",
	"plugin", "skills", "btw", "color", "focus", "goal", "feedback", "exit", "autocompact",
	// Adapted (CMD-51).
	"context",
	// sxh: the running turn, its approvals and agents, live views.
	"interrupt", "steer", "unqueue", "stop-agents", "approvals", "agents", "back", "hub",
	"list-agents", "msg", "todos",
}

type deferredCmds struct {
	list []string // "/name args", in order
}

func deferred(m *Model) *deferredCmds { return feature[deferredCmds](m, "partc.deferred") }

func init() {
	RegisterSetupHook(func(m *Model) tea.Cmd {
		commands.MarkImmediate(immediateCommands...)
		return nil
	})
	RegisterSubmitHook(func(m *Model, sub composer.Submission) (tea.Cmd, bool) {
		if sub.Command == "" || !m.turnBusy() {
			return nil, false
		}
		c, ok := commands.Lookup(sub.Command)
		if !ok || c.Immediate || commands.Availability(c, m.gate) != "" {
			return nil, false // unknown and unavailable commands answer at once
		}
		line := "/" + c.Name
		if a := strings.TrimSpace(sub.Args); a != "" {
			line += " " + a
		}
		st := deferred(m)
		st.list = append(st.list, line)
		return nil, true
	})
	RegisterChangeHook(func(m *Model, ch state.Change) tea.Cmd { return m.runDeferred() })
	RegisterFrameHook(func(m *Model) tea.Cmd { return m.runDeferred() })
	RegisterDeadlineHook(func(m *Model) time.Time {
		if len(deferred(m).list) > 0 && !m.turnBusy() {
			return m.now
		}
		return time.Time{}
	})
	RegisterLiveRows(func(m *Model, w int) []string {
		st := deferred(m)
		if len(st.list) == 0 {
			return nil
		}
		var out []string
		for _, l := range st.list {
			out = append(out, transcript.UserPrompt(l, w, m.trOptions(), transcript.UserPromptStyle{Dim: true, MaxLines: 1})...)
		}
		return append(out, m.th.Render(theme.Subtle, "  "+m.g.Gutter+"  Queued"))
	})
}

// turnBusy reports a running or queued turn (the session is not idle).
func (m *Model) turnBusy() bool {
	return m.busy() || len(m.s.QueuedUserTurns()) > 0 || len(m.queue) > 0
}

// runDeferred runs the next waiting command once the session is idle.
func (m *Model) runDeferred() tea.Cmd {
	st := deferred(m)
	if len(st.list) == 0 || m.turnBusy() || m.s.Conn().State != state.ConnConnected {
		return nil
	}
	line := st.list[0]
	st.list = st.list[1:]
	name, args, _ := commands.Parse(line)
	return m.runCommand(name, args)
}
