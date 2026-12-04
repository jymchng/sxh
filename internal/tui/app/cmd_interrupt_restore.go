package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// COMP-32: interrupting a user's turn that has produced nothing yet puts its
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
	if t == nil || !t.FromUser() || !turnProducedNothing(m.s, t.ID) {
		// Only the user's own prompt comes back: a notice the daemon
		// started a turn with (a background command's exit, a monitor
		// event, a subagent's completion) is not theirs to edit, and
		// restoring it put the notice text into the composer, from where
		// Enter sent it back as a queued "user" prompt (owner report
		// 2026-12-04). Claude Code: task notifications are not editable
		// (composer-keys.md §8).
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
