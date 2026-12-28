package app

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
)

// dialogAgain is the first Ctrl+C or Ctrl+D on an open dialog (Claude
// Code 2.1.358, live: dialogs/again.go): which dialog, which key, when.
type dialogAgain struct {
	id, key string
	at      time.Time
}

// againDialog reports a dialog the rule applies to: a pane or a screen
// (not the focused footer, which is a panel) that has no Ctrl+C of its
// own (the hub, the /btw pane, transcript mode).
func againDialog(d dialogs.Dialog) bool {
	if _, own := d.(interface {
		Interrupt(env dialogs.Env) (bool, tea.Cmd)
	}); own {
		return false
	}
	return d.Placement() == dialogs.Pane || d.Placement() == dialogs.Screen
}

// dialogTyping reports a dialog whose caret is in a text field of its
// own (the question's "Type something else"): Ctrl+D deletes forward
// there (Claude Code 2.1.358, live), while in Settings' search field
// it arms the close.
func (m *Model) dialogTyping(d dialogs.Dialog) bool {
	c, ok := d.(interface {
		Cursor(env dialogs.Env, w, h int) (x, y int, ok bool)
	})
	if !ok {
		return false
	}
	_, _, on := c.Cursor(m.env(), m.w, m.h)
	return on
}

// againArmed reports the key whose second press closes the dialog id
// ("" when none is armed).
func (m *Model) againArmed(id string) string {
	a := feature[dialogAgain](m, "dialog_again")
	if a.id != id || a.at.IsZero() || m.now.Sub(a.at) >= doublePress {
		return ""
	}
	return a.key
}

// againDeadline is when the armed row goes back to the dialog's key row
// (zero: nothing is armed).
func (m *Model) againDeadline() time.Time {
	a := feature[dialogAgain](m, "dialog_again")
	if a.at.IsZero() || m.now.Sub(a.at) >= doublePress {
		return time.Time{}
	}
	return a.at.Add(doublePress)
}

// dialogAgainKey is Ctrl+C or Ctrl+D ("ctrl+c", "ctrl+d") on the modal
// dialog d: the first press arms, the second within the double-press
// window does what Esc does there, and closes the dialog whole where
// Esc would only clear a field.
func (m *Model) dialogAgainKey(d dialogs.Dialog, key string) tea.Cmd {
	a := feature[dialogAgain](m, "dialog_again")
	if m.againArmed(d.ID()) != key {
		*a = dialogAgain{id: d.ID(), key: key, at: m.now}
		return m.arm()
	}
	*a = dialogAgain{}
	how := dialogs.AgainOf(d, d.View(m.env(), m.w, m.h))
	esc := tea.KeyPressMsg{Code: tea.KeyEscape}
	cmd := m.handleKey(esc)
	if how.Whole {
		// Esc cleared the field; the next ones close the dialog.
		for i := 0; i < 3 && cmd == nil && m.dlg.Top() == d; i++ {
			cmd = m.handleKey(esc)
		}
	}
	return cmd
}

// againRows is the dialog's view with the armed row in place of its key
// row.
func (m *Model) againRows(d dialogs.Dialog, lines []string) []string {
	key := m.againArmed(d.ID())
	if key == "" {
		return lines
	}
	return dialogs.AgainRows(m.env(), d, lines, key)
}
