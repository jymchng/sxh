package app

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// TestL2TUI5TasksAndHub runs the real program in a terminal emulator:
// attach seeds the background mirror, ↓ focuses the tasks pill, Enter
// opens /tasks and a shell's output, ← ← opens the hub and Esc returns.
func TestL2TUI5TasksAndHub(t *testing.T) {
	r := router{
		"process.list": okv(map[string]any{"processes": []any{map[string]any{
			"id": "prc_1", "session_id": "ses-1", "command": "make slow", "status": "running", "started_by": "agent", "started_at": fixedNow}}}),
		"monitor.list":     okv(map[string]any{"monitors": []any{}}),
		"schedule.list":    okv(map[string]any{"schedules": []any{}}),
		"session.goal.get": okv(map[string]any{"goal": nil}),
		"session.tree":     okv(map[string]any{"root": map[string]any{"session_id": "ses-1"}}),
		"process.logs":     okv(map[string]any{"process_id": "prc_1", "chunk": "compiling module 7 of 9\n", "offset": 0, "next_offset": 24, "end": 24}),
		"session.overview": okv(map[string]any{"sessions": hubEntries()}),
	}
	x := startL2(t, 100, 30, func(l *daemonlink.FakeLink) {
		base := []string{"durable_events", "ephemeral_events", "replay", "replay_to_live", "multi_client", "approvals", "tools"}
		l.Caps = daemonlink.CapabilitiesFrom("0.1.0", tui5Methods, append(base, tui5Features...))
		l.CallFn = r.callFn()
	})
	x.waitFor("1 shell")
	x.key(tea.KeyDown, 0)
	x.waitFor("enter to view tasks")
	x.key(tea.KeyEnter, 0)
	x.waitFor("Earlier in this session (0)")
	x.key(tea.KeyEnter, 0)
	x.waitFor("compiling module 7 of 9")
	x.waitFor("Command:")
	x.key(tea.KeyEscape, 0)
	x.waitGone("compiling module 7 of 9")
	x.key(tea.KeyLeft, 0)
	x.waitFor("press ← again for the agent list")
	x.key(tea.KeyLeft, 0)
	x.waitFor("refreshing every 2s")
	x.waitFor("refactor parser")
	x.key(tea.KeyEscape, 0)
	x.waitGone("refactor parser")
	// Back on the session: the pill, then its hint last (no `? for
	// shortcuts` beside the pill, as in Claude Code).
	x.waitFor("1 shell · ")
	x.waitFor("↓ to manage")
}
