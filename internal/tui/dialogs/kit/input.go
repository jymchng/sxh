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
	// Caption is a line right above the field (Claude Code's text field
	// label, e.g. "Directory path").
	Caption string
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
	// EmptyErr, when set, is the error Enter on an empty field shows
	// (Claude Code's /add-dir "Give a directory path."); otherwise Enter
	// on an empty field does nothing.
	EmptyErr string
	// Suggest, when set, lists completions of the typed value (Claude
	// Code's /add-dir directory suggestions): shown under the field,
	// Up/Down move, Tab puts the selected one in the field.
	Suggest func(value string) []Suggestion
	// Prompt draws Claude Code's bare text field ("> " and the text,
	// the caret in reverse video) instead of a box (/add-dir).
	Prompt bool
	sugg   []Suggestion
	sel    int
}

// Suggestion is one completion of an Input: Value replaces the field on
// Tab, Display is listed.
type Suggestion struct{ Value, Display string }

func (d *Input) refresh() {
	d.sugg, d.sel = nil, 0
	if d.Suggest != nil && d.Field != "" {
		d.sugg = d.Suggest(d.Field)
	}
}

func (d *Input) ID() string                   { return d.InputID }
func (d *Input) Placement() dialogs.Placement { return dialogs.Pane }
func (d *Input) Modal() bool                  { return true }
func (d *Input) Contexts() []keymap.Context   { return []keymap.Context{InputContext} }

func (d *Input) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	switch a {
	case keymap.SelectAccept:
		v := strings.TrimSpace(d.Field)
		if v == "" && d.EmptyErr != "" {
			d.Err = d.EmptyErr
			return true, nil
		}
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
	if len(d.sugg) > 0 {
		ctrl := msg.Mod&tea.ModCtrl != 0
		switch {
		case msg.Code == tea.KeyTab && msg.Mod == 0:
			d.Field = d.sugg[d.sel].Value
			d.Err = ""
			d.refresh()
			return true, nil
		case msg.Code == tea.KeyUp || (ctrl && msg.Code == 'p'):
			d.sel = (d.sel - 1 + len(d.sugg)) % len(d.sugg)
			return true, nil
		case msg.Code == tea.KeyDown || (ctrl && msg.Code == 'n'):
			d.sel = (d.sel + 1) % len(d.sugg)
			return true, nil
		}
	}
	defer d.refresh()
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
	d.refresh()
	return true
}

func (d *Input) Sync(env dialogs.Env, ch state.Change) tea.Cmd { return nil }

func (d *Input) body(env dialogs.Env, w int) []string {
	out := []string{Title(env, d.Heading)}
	out = append(out, d.Help...)
	out = append(out, "")
	if d.Caption != "" {
		out = append(out, "  "+d.Caption)
	}
	if d.Prompt {
		caret := theme.Spec{Reverse: true}
		field := d.Field + caret.Render(" ")
		if d.Field == "" && d.Placeholder != "" {
			r := []rune(d.Placeholder)
			field = caret.Render(string(r[0])) + Dim(env, string(r[1:]))
		}
		out = append(out, "  "+Dim(env, ">")+" "+d.Label+field)
	} else {
		field := d.Label + d.Field + "▏"
		if d.Field == "" && d.Placeholder != "" {
			field = d.Label + "▏" + Dim(env, d.Placeholder)
		}
		for _, l := range Box(env, []string{field}, max(w-2, 6), false) {
			out = append(out, "  "+l)
		}
	}
	if d.Err != "" {
		for _, l := range term.Wrap(d.Err, max(w-4, 10)) {
			out = append(out, "  "+env.Theme.Render(theme.Error, l))
		}
	}
	for i, sg := range d.sugg {
		line := "  " + term.Truncate(sg.Display, max(w-6, 10)) + "  " + Dim(env, "directory")
		if i == d.sel {
			line = env.Theme.Render(theme.Suggestion, "❯ "+term.Truncate(sg.Display, max(w-6, 10))) + "  " + Dim(env, "directory")
		}
		out = append(out, "  "+line)
	}
	return out
}

func (d *Input) hint() string {
	if len(d.sugg) > 0 {
		return "↑/↓ to navigate · tab to complete · " + d.baseHint()
	}
	return d.baseHint()
}

func (d *Input) baseHint() string {
	if d.Hint != "" {
		return d.Hint
	}
	return "enter to save · esc to cancel"
}

func (d *Input) Height(env dialogs.Env, w int) int {
	return dialogs.Frame{Hint: d.hint()}.Height(len(d.body(env, w)))
}

func (d *Input) View(env dialogs.Env, w, h int) []string {
	return dialogs.Frame{RuleTok: theme.Rule, Margin: 2, Hint: d.hint()}.Render(env, d.body(env, w), w, h)
}
