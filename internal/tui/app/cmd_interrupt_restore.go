package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// COMP-32: interrupting a turn that has produced nothing yet puts its
// prompt back into the composer (Claude Code restores the message for
// editing). The daemon keeps the turn and its user item; only the draft
// comes back, and only into an empty composer.

type interruptRestore struct {
	turnID, input string
}

func init() {
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		switch ev.Type {
		case "turn.cancelled", "turn.interrupted":
		default:
			return nil
		}
		st := feature[interruptRestore](m, "interrupt.restore")
		if st.turnID == "" {
			return nil
		}
		var p struct {
			TurnID string `json:"turn_id"`
		}
		_ = ev.Decode(&p)
		if p.TurnID != "" && p.TurnID != st.turnID {
			return nil
		}
		tid, input := st.turnID, st.input
		*st = interruptRestore{}
		if !turnProducedNothing(m.s, tid) || !m.comp.Empty() || strings.TrimSpace(input) == "" {
			return nil
		}
		m.comp.SetValue(input)
		return nil
	})
}

// noteInterrupt remembers a user interrupt of a turn that has produced
// nothing so far.
func (m *Model) noteInterrupt(t *state.Turn) {
	st := feature[interruptRestore](m, "interrupt.restore")
	*st = interruptRestore{}
	if t == nil || !turnProducedNothing(m.s, t.ID) {
		return
	}
	if sm := m.s.Stream(t.ID); sm != nil && (sm.Text != "" || sm.Thinking != "") {
		return
	}
	st.turnID, st.input = t.ID, t.Input
}

// turnProducedNothing: the turn has no item besides its user message.
func turnProducedNothing(s *state.Session, turnID string) bool {
	for _, it := range s.Items() {
		if it.TurnID == turnID && it.Type != state.ItemUser {
			return false
		}
	}
	return true
}
