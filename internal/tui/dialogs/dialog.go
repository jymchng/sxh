// Package dialogs holds the shared dialog machinery (design §2.4): the
// Dialog contract, the dialog stack, the pane frame, Select and Tabs, and
// the dialogs TUI-1 ships (permission prompt, /help, the ? shortcuts
// panel, /status). Feature dialogs (model picker, resume, tasks, plan,
// question …) are added by later implementers as new files or
// subpackages implementing Dialog.
//
// Dialogs never call the daemon. They return intents (tea.Msg values such
// as DecideIntent) that the app turns into daemonlink RPCs; their effects
// arrive back as events (design §7.2).
package dialogs

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Placement says where the app draws a dialog.
type Placement uint8

const (
	// Pane replaces the composer, its rules and the footer (modal).
	Pane Placement = iota
	// Panel sits above the composer (non-modal).
	Panel
	// Below sits under the footer (the ? panel, menus).
	Below
	// Screen takes the whole screen (transcript mode, hub).
	Screen
)

// Env is everything a dialog view needs besides its own state. Views are
// pure: time comes from Now.
type Env struct {
	Theme  *theme.Theme
	Glyphs *term.GlyphSet
	Keys   *keymap.Keymap
	Now    time.Time
	// Session is the read-only mirror (nil before attach).
	Session *state.Session
	// Gate reports daemon feature gates (nil = all closed).
	Gate func(name string) bool
	// Clock is how times are shown (timeFormat, timeZone).
	Clock anim.TimeFormat
	// NoSyntax: syntax highlighting is off (the /theme toggle).
	NoSyntax bool
	// Hyperlinks: OSC 8 links are emitted (a link's text is shown
	// either way).
	Hyperlinks bool
	// Rows is the screen's height (0 = not known).
	Rows int
	// ShiftEnter: the terminal sends Shift+Enter by itself, so the
	// shortcuts name it for a new line (see newlineHint).
	ShiftEnter bool
}

// HasGate is a nil-safe Gate call.
func (e Env) HasGate(name string) bool { return e.Gate != nil && e.Gate(name) }

// Dialog is one entry on the dialog stack.
type Dialog interface {
	// ID identifies the dialog (e.g. "permission:<approval id>", "help").
	ID() string
	Placement() Placement
	// Modal dialogs receive every key except the global ones the app
	// reserves (ctrl+c, ctrl+l, ctrl+z).
	Modal() bool
	// Contexts are the keymap contexts (innermost first) consulted while
	// the dialog is on top, before Global.
	Contexts() []keymap.Context
	// HandleAction handles a resolved keymap action (key is the
	// normalised keystroke, e.g. "3" for select:choose).
	HandleAction(env Env, a keymap.Action, key string) (handled bool, cmd tea.Cmd)
	// HandleKey handles keys no action matched (text input in fields).
	HandleKey(env Env, msg tea.KeyPressMsg) (handled bool, cmd tea.Cmd)
	// Sync is called after every state change; a dialog may close itself
	// (e.g. the approval was decided elsewhere) by returning Close(...).
	Sync(env Env, ch state.Change) tea.Cmd
	// View renders at most h lines, each <= w cells.
	View(env Env, w, h int) []string
	// Height is the natural height at width w.
	Height(env Env, w int) int
}

// CloseMsg asks the app to pop dialog ID; Toast (optional) is shown in the
// footer (D17: dismissals leave no transcript line).
type CloseMsg struct {
	ID    string
	Toast string
	// Done marks a dialog that closed with an outcome (blocked calls
	// approved in /permissions): no dismissal text is shown for it.
	Done bool
}

// TypedCloser is a dialog that typed text closes; the text goes to the
// prompt (Claude Code 2.1.349's rewind menu, D349-14). The app closes it
// and handles the key in one step: a key handed back in a message of its
// own could be overtaken by the next one, and a burst of text reached
// the prompt with its letters in another order.
type TypedCloser interface {
	// ClosesOnTyping reports whether the key closes the dialog, and the
	// text that goes to the prompt before the key's own.
	ClosesOnTyping(msg tea.KeyPressMsg) (before string, ok bool)
}

// TypedText reports a key that types text.
func TypedText(msg tea.KeyPressMsg) bool {
	return msg.Text != "" && msg.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModSuper) == 0
}

// Close returns a command producing CloseMsg.
func Close(id, toast string) tea.Cmd {
	return func() tea.Msg { return CloseMsg{ID: id, Toast: toast} }
}

// CloseDone closes a dialog that ends with an outcome of its own
// (CloseMsg.Done): Claude Code 2.1.341 shows no "… dialog dismissed"
// text for it, even mid-turn.
func CloseDone(id string) tea.Cmd {
	return func() tea.Msg { return CloseMsg{ID: id, Done: true} }
}

// Stack is the dialog stack; the top dialog owns keys.
type Stack struct{ items []Dialog }

// Push adds d on top, replacing an existing dialog with the same ID. A
// top dialog that stays on top (the /btw pane) keeps its place: d goes
// right under it and waits until it closes.
func (s *Stack) Push(d Dialog) {
	s.Remove(d.ID())
	n := len(s.items)
	if n > 0 {
		if t, ok := s.items[n-1].(interface{ StaysOnTop() bool }); ok && t.StaysOnTop() {
			s.items = append(s.items[:n-1], d, s.items[n-1])
			return
		}
	}
	s.items = append(s.items, d)
}

// Remove drops the dialog with id; it reports whether one was removed.
func (s *Stack) Remove(id string) bool {
	for i, d := range s.items {
		if d.ID() == id {
			s.items = append(s.items[:i], s.items[i+1:]...)
			return true
		}
	}
	return false
}

// Top returns the top dialog or nil.
func (s *Stack) Top() Dialog {
	if len(s.items) == 0 {
		return nil
	}
	return s.items[len(s.items)-1]
}

// TopAt returns the top-most dialog with placement p, or nil.
func (s *Stack) TopAt(p Placement) Dialog {
	for i := len(s.items) - 1; i >= 0; i-- {
		if s.items[i].Placement() == p {
			return s.items[i]
		}
	}
	return nil
}

// Get returns the dialog with id, or nil.
func (s *Stack) Get(id string) Dialog {
	for _, d := range s.items {
		if d.ID() == id {
			return d
		}
	}
	return nil
}

// Len is the stack depth.
func (s *Stack) Len() int { return len(s.items) }

// All returns the dialogs bottom to top.
func (s *Stack) All() []Dialog { return append([]Dialog(nil), s.items...) }
