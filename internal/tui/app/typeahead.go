package app

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
)

// Type-ahead protection (side-by-side 2026-12-03 §3 B1). A permission,
// plan or question prompt that opens while the user is typing must not
// be answered by that typing: Claude Code arms an input grace on its
// dialogs and keeps the typed text in the composer.
//
// A "typing burst" is under way when the prompt opens within
// typeaheadIdle of the last character typed into the composer, or when
// a letter arrives within typeaheadGrace of the prompt opening (nobody
// reads and answers a prompt that fast). During a burst:
//
//   - printable keys, Space and Backspace edit the composer draft, so
//     `j`, `k`, `y`, digits and the rest never move or decide;
//   - Enter decides nothing: the first Enter after type-ahead is
//     swallowed and says where the text went;
//   - an arrow key, Tab or Esc is a deliberate answer to the prompt and
//     ends the burst, as does typeaheadIdle without a key (Enter stays
//     guarded once after an idle end).
const (
	typeaheadGrace = 500 * time.Millisecond
	typeaheadIdle  = time.Second

	typeaheadToast = "Your text is kept in the composer · answer the prompt first"
)

type typeahead struct {
	typedAt time.Time // last character typed into the composer
	dlgID   string    // the guarded prompt on top ("" = none)
	shownAt time.Time
	burst   bool // typed characters go to the draft
	guard   bool // the next Enter is swallowed
	// engaged: the user answered this prompt with a deliberate key (an
	// arrow, Tab, Esc, a digit), so later letters are theirs for the
	// prompt (a feedback note) and the grace no longer applies.
	engaged bool
}

func init() {
	// Notice a prompt the moment it becomes the top dialog.
	RegisterUpdateHook(func(m *Model, _ tea.Msg) tea.Cmd {
		ta := feature[typeahead](m, "typeahead")
		id := guardedPrompt(m.dlg.Top())
		if id == ta.dlgID {
			return nil
		}
		ta.dlgID, ta.shownAt, ta.engaged = id, m.now, false
		ta.burst = id != "" && !ta.typedAt.IsZero() && m.now.Sub(ta.typedAt) < typeaheadIdle
		ta.guard = ta.burst
		return nil
	})
}

// guardedPrompt is the dialog's id when it is a daemon-raised prompt a
// stray key could answer (permission, plan approval, question, MCP
// elicitation form).
func guardedPrompt(d dialogs.Dialog) string {
	if d == nil || !d.Modal() {
		return ""
	}
	if f, ok := d.(interface{ InTextField() bool }); ok && f.InTextField() {
		// The user opened a field of the prompt (ctrl+e edit, Tab
		// comment): keys are its text, never type-ahead.
		return ""
	}
	id := d.ID()
	// An MCP server's form too (Claude Code 2.1.346: "Fixed the cursor
	// jumping out of the prompt while you type when an MCP server's form
	// is waiting").
	for _, p := range []string{"permission:", "plan:", "question:", "elicitation:"} {
		if strings.HasPrefix(id, p) {
			return id
		}
	}
	return ""
}

// noteTyped records composer typing (the start of a possible burst).
// Enter ends it: a prompt raised by the turn just submitted is not
// type-ahead.
func (m *Model) noteTyped(msg tea.KeyPressMsg) {
	ta := feature[typeahead](m, "typeahead")
	switch {
	case msg.String() == "enter":
		ta.typedAt = time.Time{}
	case msg.Text != "":
		ta.typedAt = m.now
	}
}

// typeaheadKey takes a key meant for the composer away from the prompt
// on top; true = handled here.
func (m *Model) typeaheadKey(d dialogs.Dialog, msg tea.KeyPressMsg) bool {
	ta := feature[typeahead](m, "typeahead")
	if id := guardedPrompt(d); id == "" || id != ta.dlgID || !m.o.Role.CanSubmit() {
		return false
	}
	inGrace := m.now.Sub(ta.shownAt) < typeaheadGrace
	if ta.burst && !inGrace && m.now.Sub(ta.typedAt) >= typeaheadIdle {
		ta.burst = false // the burst ran out; Enter stays guarded once
	}
	key := msg.String()
	switch key {
	case "up", "down", "left", "right", "tab", "shift+tab", "esc", "pgup", "pgdown", "home", "end":
		ta.burst, ta.guard, ta.engaged = false, false, true
		return false
	case "enter":
		if !ta.guard {
			return false
		}
		ta.burst, ta.guard = false, inGrace
		m.toasts.Show(typeaheadToast, m.now, 4*time.Second)
		return true
	case "backspace", "space":
		if !ta.burst {
			return false
		}
		ta.typedAt = m.now
		m.comp.HandleKey(msg)
		return true
	}
	if msg.Text == "" || msg.Mod&(tea.ModCtrl|tea.ModAlt) != 0 {
		return false
	}
	if !ta.burst {
		// A letter right after the prompt appeared starts a burst; a
		// digit there is a deliberate choice (PERM-20: digits and arrow
		// keys always answer outside a burst).
		if !inGrace || ta.engaged || (len(key) == 1 && key[0] >= '0' && key[0] <= '9') {
			ta.engaged = true
			return false
		}
		ta.burst, ta.guard = true, true
	}
	ta.typedAt = m.now
	m.comp.HandleKey(msg)
	return true
}

// typeaheadPaste keeps a paste made during a burst in the draft.
func (m *Model) typeaheadPaste(d dialogs.Dialog, text string) bool {
	ta := feature[typeahead](m, "typeahead")
	if id := guardedPrompt(d); id == "" || id != ta.dlgID || !ta.burst {
		return false
	}
	ta.typedAt = m.now
	m.comp.HandlePaste(text)
	return true
}
