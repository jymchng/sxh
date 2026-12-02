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
		"process.list": ok(map[string]any{"processes": []any{map[string]any{
			"id": "prc_1", "session_id": "ses-1", "command": "make slow", "status": "running", "started_by": "agent", "started_at": fixedNow}}}),
		"monitor.list":     ok(map[string]any{"monitors": []any{}}),
		"schedule.list":    ok(map[string]any{"schedules": []any{}}),
		"session.goal.get": ok(map[string]any{"goal": nil}),
		"session.tree":     ok(map[string]any{"root": map[string]any{"session_id": "ses-1"}}),
		"process.logs":     ok(map[string]any{"process_id": "prc_1", "chunk": "compiling module 7 of 9\n", "offset": 0, "next_offset": 24, "end": 24}),
		"session.overview": ok(map[string]any{"sessions": hubEntries()}),
	}
	x := startL2With(t, 100, 30, func(l *daemonlink.FakeLink) {
		base := []string{"durable_events", "ephemeral_events", "replay", "replay_to_live", "multi_client", "approvals", "tools"}
		l.Caps = daemonlink.CapabilitiesFrom("0.1.0", tui5Methods, append(base, tui5Features...))
		l.CallFn = func(method string, params any) (any, error) {
			h, found := r[method]
			if !found {
				return nil, &daemonlink.RPCError{Method: method, Code: daemonlink.CodeMethodNotFound, Message: "method not found"}
			}
			p, _ := params.(map[string]any)
			return h(p)
		}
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
	x.waitFor("? for shortcuts")
}
