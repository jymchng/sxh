package app

// $.session.load with rows (area 3): the daemon has branched the
// conversation (session.fork {at_item_id}) or asks for a rewind to a
// message; this client switches to the branch, or rewinds, once no turn
// runs and no dialog is up (a plugin calls it as a turn completes), and
// shows Claude Code 2.1.341's lines as the plugin's notices (live):
//
//	∷ lab: Branched session. You're now in the new one (<id>). Back to the original: /resume <old>, …
//	∷ lab: rewound the conversation

import (
	tea "charm.land/bubbletea/v2"
)

// modsLoadState holds the loads waiting for the session to be idle.
type modsLoadState struct {
	waiting []func(*Model) tea.Cmd
}

func modsLoadUI(m *Model) *modsLoadState { return feature[modsLoadState](m, "mods_load") }

func init() {
	RegisterUpdateHook(func(m *Model, _ tea.Msg) tea.Cmd {
		st := modsLoadUI(m)
		if len(st.waiting) == 0 || m.busy() || (m.dlg.Top() != nil && m.dlg.Top().Modal()) {
			return nil
		}
		run := st.waiting[0]
		st.waiting = st.waiting[1:]
		return run(m)
	})
}

// modsLoadRows runs a branch or a rewind of $.session.load, now or once
// the session is idle. It reports true when args name one.
func (m *Model) modsLoadRows(plugin string, args map[string]any) (tea.Cmd, bool) {
	str := func(k string) string { s, _ := args[k].(string); return s }
	var run func(*Model) tea.Cmd
	switch {
	case str("branch") != "":
		id, from := str("branch"), str("from")
		run = func(m *Model) tea.Cmd {
			if m.sid() != from {
				return nil // the terminal moved on meanwhile
			}
			return m.enterFork(from, "", "", id, plugin, func(m *Model, msg string) tea.Cmd {
				m.modsNotice(plugin, "Couldn't branch the session: "+msg)
				return nil
			})
		}
	case str("rewind_item") != "":
		item, pos, sid := str("rewind_item"), str("position"), str("session_id")
		run = func(m *Model) tea.Cmd {
			if m.sid() != sid {
				return nil
			}
			p := map[string]any{"session_id": sid, "to_item_id": item, "position": pos, "mode": "conversation"}
			return call(m, "session.rewind", p, func(m *Model, r rewindResult, err error) tea.Cmd {
				if err != nil {
					m.modsNotice(plugin, "Couldn't rewind the conversation: "+errText(err))
					return nil
				}
				m.s.SetExt(extLastRewind, r.RewindID)
				m.modsNotice(plugin, "rewound the conversation")
				return nil
			})
		}
	default:
		return nil, false
	}
	if m.busy() || (m.dlg.Top() != nil && m.dlg.Top().Modal()) {
		st := modsLoadUI(m)
		st.waiting = append(st.waiting, run)
		return nil, true
	}
	return run(m), true
}
