package app

import (
	"encoding/json"

	tea "charm.land/bubbletea/v2"
)

// sessionStartHooks asks sxh-daemon to run the session's SessionStart
// hooks now (hooks.session_start): at the program's start and for the
// session a /clear or /new made. Claude Code 2.1.351 runs them when the
// session opens and at once on /clear, not with the first prompt
// (docs/cc-parity/captures/cc-2.1.351/hooks-session-start); the rows
// they print arrive as events. nil when the daemon does not have the
// method or this client cannot drive the session (the hooks then run
// with the first prompt). then runs once the hooks ended (at once
// without the call): what it adds to the conversation comes after the
// hooks' rows.
func (m *Model) sessionStartHooks(then tea.Cmd) tea.Cmd {
	if m.sid() == "" || !m.o.Caps.HasMethod("hooks.session_start") || !m.o.Role.CanSubmit() {
		return then
	}
	return call(m, "hooks.session_start", map[string]any{"session_id": m.sid()}, func(m *Model, _ json.RawMessage, _ error) tea.Cmd {
		return then
	})
}
