// Package idepick holds /ide's dialogs (Claude Code 2.1.337): the list
// pickers "Connect to an IDE" and "Open the project in an IDE" (a title,
// rows with a ✓ on the current one and a dim description, an empty
// state, dim notes) and the two auto-connect questions.
package idepick

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/ccdlg"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// ID is the dialog id.
const ID = "ide"

// Item is one row.
type Item struct {
	Key     string
	Label   string
	Desc    string
	Current bool
}

// Note is a line under the list (Info: Claude Code's info status line,
// else dim).
type Note struct {
	Text string
	Info bool
}

// Options build a dialog.
type Options struct {
	// Tag names the dialog in its Done.
	Tag   string
	Title string
	Items []Item
	// Start is the key selected first.
	Start string
	// EmptyMsg and EmptyDetail: shown when Items is empty.
	EmptyMsg, EmptyDetail string
	Notes                 []Note
	// Body is a dim paragraph under the rows (the questions).
	Body string
	// Esc is the hint's Esc action ("cancel", "close").
	Esc string
}

// Done is the outcome: the key chosen, or Cancelled.
type Done struct {
	Tag       string
	Key       string
	Cancelled bool
}

// Dialog is an /ide dialog.
type Dialog struct {
	o    Options
	sel  *dialogs.Select
	sent bool
}

// New builds the dialog.
func New(o Options) *Dialog {
	opts := make([]dialogs.Option, len(o.Items))
	for i, it := range o.Items {
		opts[i] = dialogs.Option{Label: it.Label, Value: it.Key}
	}
	d := &Dialog{o: o, sel: dialogs.NewSelect(opts)}
	d.sel.HideIndexes = true
	for i, it := range o.Items {
		if it.Key == o.Start {
			d.sel.Cursor = i
		}
	}
	return d
}

// Options is the dialog's build (tests).
func (d *Dialog) Options() Options { return d.o }

func (d *Dialog) ID() string                   { return ID }
func (d *Dialog) Placement() dialogs.Placement { return dialogs.Pane }
func (d *Dialog) Modal() bool                  { return true }
func (d *Dialog) Contexts() []keymap.Context   { return []keymap.Context{keymap.Select} }

func (d *Dialog) finish(out Done) tea.Cmd {
	d.sent = true
	out.Tag = d.o.Tag
	return tea.Batch(dialogs.Close(ID, ""), func() tea.Msg { return out })
}

// HandleAction implements dialogs.Dialog.
func (d *Dialog) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if d.sent {
		return true, nil
	}
	if a == keymap.AppEscape {
		return true, d.finish(Done{Cancelled: true})
	}
	if len(d.o.Items) == 0 {
		if a == keymap.SelectCancel || a == keymap.SelectAccept {
			return true, d.finish(Done{Cancelled: true})
		}
		return true, nil
	}
	switch d.sel.Action(a, key) {
	case dialogs.SelectChosen:
		if o, ok := d.sel.Current(); ok {
			return true, d.finish(Done{Key: o.Value})
		}
	case dialogs.SelectCancel:
		return true, d.finish(Done{Cancelled: true})
	}
	return true, nil
}

func (d *Dialog) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) { return true, nil }
func (d *Dialog) Sync(env dialogs.Env, ch state.Change) tea.Cmd                  { return nil }

func (d *Dialog) hint() string {
	esc := d.o.Esc
	if esc == "" {
		esc = "cancel"
	}
	if len(d.o.Items) == 0 {
		return "esc to " + esc
	}
	return "enter to select · esc to " + esc
}

func (d *Dialog) body(env dialogs.Env, w int) []string {
	th, g := env.Theme, env.Glyphs
	var out []string
	if len(d.o.Items) == 0 {
		out = append(out, kit.Margin(ccdlg.Margin)+th.Render(theme.Text, d.o.EmptyMsg))
		if d.o.EmptyDetail != "" {
			out = append(out, kit.Para(env, d.o.EmptyDetail, w, ccdlg.Margin, theme.Subtle)...)
		}
	}
	for i, it := range d.o.Items {
		lead := "  "
		tok := theme.Text
		if i == d.sel.Cursor {
			lead = g.Prompt + " "
			tok = theme.Suggestion
		}
		row := kit.Margin(ccdlg.Margin) + th.Render(tok, lead+kit.Clean(it.Label))
		if it.Current {
			row += " " + th.Render(theme.Success, g.Check)
		}
		if it.Desc != "" {
			row += th.Render(theme.Subtle, "  "+kit.Clean(it.Desc))
		}
		out = append(out, term.Truncate(row, w))
	}
	if d.o.Body != "" {
		out = append(out, "")
		out = append(out, kit.Para(env, d.o.Body, w, ccdlg.Margin, theme.Subtle)...)
	}
	if len(d.o.Notes) > 0 {
		out = append(out, "")
	}
	for _, n := range d.o.Notes {
		if n.Info {
			out = append(out, kit.Para(env, "ℹ "+n.Text, w, ccdlg.Margin, theme.Text)...)
		} else {
			out = append(out, kit.Para(env, n.Text, w, ccdlg.Margin, theme.Subtle)...)
		}
	}
	return out
}

func (d *Dialog) Height(env dialogs.Env, w int) int {
	return ccdlg.Height(env, "", d.body(env, w), d.hint(), w)
}

func (d *Dialog) View(env dialogs.Env, w, h int) []string {
	return ccdlg.Frame(env, d.o.Title, "", d.body(env, w), d.hint(), w, h)
}
