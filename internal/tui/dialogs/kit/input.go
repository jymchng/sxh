package kit

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// InputContext binds only Enter and Esc, so every other key types.
const InputContext keymap.Context = "tui4Input"

func init() {
	keymap.RegisterContext(InputContext, keymap.Global)
	keymap.RegisterBinding(keymap.Binding{Context: InputContext, Keys: "enter", Action: keymap.SelectAccept})
	keymap.RegisterBinding(keymap.Binding{Context: InputContext, Keys: "esc", Action: keymap.SelectCancel})
}

// Input is a one-field prompt pane (rename, export file name …).
type Input struct {
	InputID string
	Heading string
	Help    []string // pre-styled rows under the title
	Label   string   // e.g. "Name: "
	Field   string
	Hint    string
	Submit  func(value string) tea.Cmd
	// Cancel runs after Esc closes the field (nil: just close).
	Cancel func() tea.Cmd
	// Placeholder is shown dimmed while the field is empty.
	Placeholder string
	// Stay keeps the pane open on Enter: Submit closes it when the
	// value is accepted, or sets Err and leaves it open (Claude Code's
	// /add-dir dialog).
	Stay bool
	// Err is shown under the field until the next edit.
	Err string
}

func (d *Input) ID() string                   { return d.InputID }
func (d *Input) Placement() dialogs.Placement { return dialogs.Pane }
func (d *Input) Modal() bool                  { return true }
func (d *Input) Contexts() []keymap.Context   { return []keymap.Context{InputContext} }

func (d *Input) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	switch a {
	case keymap.SelectAccept:
		v := strings.TrimSpace(d.Field)
		if v == "" || d.Submit == nil {
			return true, nil
		}
		if d.Stay {
			return true, d.Submit(v)
		}
		return true, tea.Batch(dialogs.Close(d.InputID, ""), d.Submit(v))
	case keymap.SelectCancel, keymap.AppEscape:
		if d.Cancel != nil {
			return true, tea.Batch(dialogs.Close(d.InputID, ""), d.Cancel())
		}
		return true, dialogs.Close(d.InputID, "")
	}
	return false, nil
}

func (d *Input) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	d.Err = ""
	switch {
	case msg.Code == tea.KeyBackspace:
		if r := []rune(d.Field); len(r) > 0 {
			d.Field = string(r[:len(r)-1])
		}
	case msg.Code == tea.KeySpace:
		d.Field += " "
	case msg.Text != "" && msg.Mod&(tea.ModCtrl|tea.ModAlt) == 0:
		d.Field += term.Sanitize(msg.Text, term.Inline)
	}
	return true, nil
}

// Paste appends pasted text (one line).
func (d *Input) Paste(text string) bool {
	d.Err = ""
	d.Field += term.Sanitize(strings.ReplaceAll(text, "\n", " "), term.Inline)
	return true
}

func (d *Input) Sync(env dialogs.Env, ch state.Change) tea.Cmd { return nil }

func (d *Input) body(env dialogs.Env, w int) []string {
	out := []string{Title(env, d.Heading)}
	out = append(out, d.Help...)
	out = append(out, "")
	field := d.Label + d.Field + "▏"
	if d.Field == "" && d.Placeholder != "" {
		field = d.Label + "▏" + Dim(env, d.Placeholder)
	}
	for _, l := range Box(env, []string{field}, max(w-2, 6), false) {
		out = append(out, "  "+l)
	}
	if d.Err != "" {
		for _, l := range term.Wrap(d.Err, max(w-4, 10)) {
			out = append(out, "  "+env.Theme.Render(theme.Error, l))
		}
	}
	return out
}

func (d *Input) hint() string {
	if d.Hint != "" {
		return d.Hint
	}
	return "Enter to save · Esc to cancel"
}

func (d *Input) Height(env dialogs.Env, w int) int {
	return dialogs.Frame{Hint: d.hint()}.Height(len(d.body(env, w)))
}

func (d *Input) View(env dialogs.Env, w, h int) []string {
	return dialogs.Frame{RuleTok: theme.Rule, Margin: 2, Hint: d.hint()}.Render(env, d.body(env, w), w, h)
}
