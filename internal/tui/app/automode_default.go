package app

import (
	"encoding/json"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// The auto-mode default question (Claude Code 2.1.341, live): when the
// user's settings start a session in manual, accept edits or plan mode
// while auto mode is available, the first such session asks "Make auto
// mode your default permission mode?". Yes writes permissions.defaultMode
// "auto" to the user settings and switches the session to auto; either
// answer records hasSeenAutoDefaultNudge (and Yes hasSeenAutoModeEntryWarning)
// in ~/.sxh.json, so it is asked once. sxh-daemon marks such a session
// with metadata auto_default_nudge (feature auto_default_nudge).

// metaAutoDefaultNudge is application.MetaAutoDefaultNudge.
const metaAutoDefaultNudge = "auto_default_nudge"

type autoDefaultUI struct{ done bool }

func init() {
	RegisterAttachHook(func(m *Model) tea.Cmd { return m.autoDefaultNudge() })
	RegisterChangeHook(func(m *Model, ch state.Change) tea.Cmd {
		if !ch.Session && !ch.Reset {
			return nil
		}
		return m.autoDefaultNudge()
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(dialogs.AutoDefaultNudgeMsg); ok {
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.autoDefaultAnswered(msg.(dialogs.AutoDefaultNudgeMsg)) }
		}
		return nil
	})
}

func (m *Model) autoDefaultNudge() tea.Cmd {
	st := feature[autoDefaultUI](m, "auto_default_nudge")
	mode := m.s.Meta(metaAutoDefaultNudge)
	if st.done || mode == "" || !m.o.Role.CanSubmit() {
		return nil
	}
	st.done = true
	if m.prefs.Bool(prefs.SeenAutoDefaultNudge, false) || m.s.PermissionMode() == ModeAuto {
		return nil
	}
	return m.Push(dialogs.NewAutoDefaultNudge(mode))
}

func (m *Model) autoDefaultAnswered(a dialogs.AutoDefaultNudgeMsg) tea.Cmd {
	if !a.Yes {
		return m.setPref(prefs.SeenAutoDefaultNudge, true)
	}
	// The entry notice is not shown after this Yes (Claude Code records
	// both flags).
	autoNoticeState(m).done = true
	save := m.setPrefs(prefs.Change{Pref: prefs.SeenAutoDefaultNudge, Value: true}, prefs.Change{Pref: prefs.SeenAutoEntryWarning, Value: true})
	write := call(m, "settings.update", map[string]any{"session_id": m.sid(), "scope": "user", "key": "permissions.defaultMode", "op": "set", "value": ModeAuto},
		func(m *Model, _ json.RawMessage, err error) tea.Cmd {
			if err != nil {
				m.toasts.Show("Could not save auto mode as the default: "+errText(err), m.now, 6*time.Second)
			}
			return nil
		})
	return tea.Batch(save, write, m.setMode(ModeAuto))
}
