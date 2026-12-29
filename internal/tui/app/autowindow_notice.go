package app

import (
	"encoding/json"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// The lower automatic window notice (Claude Code 2.1.358, live, captures
// cc-2.1.358/sessions/auto-compact.txt; in its texts since 2.1.351):
//
//	∷ This session is on auto, which now autocompacts near 400k tokens instead of 1m to lower the cost of long
//	  sessions. To opt out, run /autocompact 1m.
//
// It is a row of the conversation, above the answer whose request first
// used 232,000 tokens of context or more (measured with the parity stub:
// a reply reporting 231,000 input tokens shows nothing, one reporting
// 232,000 shows it; the automatic compaction itself comes at 367,000).
// It shows when the automatic window is `auto` and stands for less than
// the model's window (400k for the 1M models), once: Claude Code keeps
// who it told in lowerAutoWindowToldTo of its global state (its user
// id), and a second crossing in the same session, after a compaction,
// shows nothing. sxh has no user id and keeps `["sxh"]` under the same
// key of ~/.sxh.json.

// lowerAutoWindowAt is the context use that brings the notice, for the
// 400k automatic window (58 % of it).
const lowerAutoWindowAt = 232000

var lowerAutoWindowToldTo = prefs.G("lowerAutoWindowToldTo")

type autoWindowUI struct {
	asked bool // decided (or being decided) for this run
}

func init() {
	RegisterChangeHook(func(m *Model, ch state.Change) tea.Cmd {
		if !ch.Usage {
			return nil
		}
		return m.lowerAutoWindowNotice()
	})
}

func (m *Model) lowerAutoWindowTold() bool {
	raw, ok := m.prefs.Raw(lowerAutoWindowToldTo)
	if !ok {
		return false
	}
	var to []string
	return json.Unmarshal(raw, &to) == nil && len(to) > 0
}

func (m *Model) lowerAutoWindowNotice() tea.Cmd {
	st := feature[autoWindowUI](m, "auto_window_notice")
	u := m.s.Usage()
	if st.asked || m.sid() == "" || !u.Known || u.LastInput < lowerAutoWindowAt || !m.gate("context_accounting") || m.lowerAutoWindowTold() {
		return nil
	}
	st.asked = true
	sid := m.sid()
	return call(m, "session.context", map[string]any{"session_id": sid}, func(m *Model, p acPolicy, err error) tea.Cmd {
		if err != nil || m.sid() != sid {
			st.asked = false
			return nil
		}
		// A window raised for the load is not the lower automatic one:
		// Claude Code 2.1.358 shows no notice then (live, terminal
		// probe t2: a first reply of 300k, the window raised to 631.7k).
		if p.LoadRaise != nil || !p.AutoCompact || p.source() != "auto" || p.AutoWindow <= 0 || p.AutoWindow >= p.ContextWindow ||
			m.s.Usage().LastInput < p.AutoWindow*lowerAutoWindowAt/400000 || m.lowerAutoWindowTold() {
			return nil
		}
		text := "This session is on auto, which now autocompacts near " + ccTokens(p.AutoWindow) + " tokens instead of " +
			ccTokens(p.ContextWindow) + " to lower the cost of long sessions. To opt out, run /autocompact " + ccTokens(p.ContextWindow) + "."
		// Above the answer: after the last prompt.
		var seq int64
		at := m.now
		items := m.s.Items()
		for i := len(items) - 1; i >= 0; i-- {
			if items[i].Type == state.ItemUser {
				seq, at = items[i].Seq, items[i].CreatedAt
				break
			}
		}
		content, _ := json.Marshal(daemonlink.ModsNotice{Text: text})
		it := state.Item{ID: "auto-window-notice-" + sid, SessionID: sid, Type: itemModNotice, Content: content, Seq: seq, CreatedAt: at}
		m.tr.Sync(m.s, m.s.PutLocalItem(&it))
		return m.setPref(lowerAutoWindowToldTo, []string{"sxh"})
	})
}
