package app

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// defaultView "chat" (Claude Code 2.1.337): interactive sessions run in
// brief mode, where the model writes to the user with SendUserMessage,
// and the transcript is the chat view (transcript.Options.Chat): "You"
// and "Claude" messages, without tool calls; ctrl+o shows everything.
// Claude Code turns brief mode on at start-up, for the sessions of the
// process; the TUI asks session.configure {brief: "true"} (daemon
// feature brief_mode) for each session it attaches that has no brief
// setting yet (an explicit "false", from --brief's absence elsewhere or
// a client, stays). --brief (session config brief) gives the same view.

type chatViewState struct{ asked map[string]bool }

func init() {
	RegisterAttachHook(func(m *Model) tea.Cmd { return m.chatDefaultView() })
	RegisterChangeHook(func(m *Model, ch state.Change) tea.Cmd {
		if !ch.Session && !ch.Reset {
			return nil
		}
		return m.chatDefaultView()
	})
}

// briefMode reports a session in brief mode (session config brief).
func (m *Model) briefMode() bool { return m.s != nil && m.s.Info().Config["brief"] == "true" }

// chatDefaultView turns brief mode on for defaultView "chat".
func (m *Model) chatDefaultView() tea.Cmd {
	sid := m.sid()
	if m.s == nil || sid == "" || m.prefs.String(prefs.DefaultView) != "chat" {
		return nil
	}
	if _, set := m.s.Info().Config["brief"]; set {
		return nil
	}
	if !m.gate("brief_mode") || !m.gate("session_configure") {
		return nil
	}
	st := feature[chatViewState](m, "chat_view")
	if st.asked == nil {
		st.asked = map[string]bool{}
	}
	if st.asked[sid] {
		return nil
	}
	st.asked[sid] = true
	return m.configureThen(map[string]any{"brief": "true"},
		func(*Model) tea.Cmd { return nil },
		// An observer cannot configure: the session keeps its view.
		func(*Model, error) tea.Cmd { return nil })
}
