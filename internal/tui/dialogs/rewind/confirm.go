package rewind

import (
	"path/filepath"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The action stage of /rewind, as Claude Code 2.1.337's MessageSelector
// once a message is picked: "Restore [the conversation ]to the point
// before you sent this message:", the message and its age, the options
// (the three restore options only when code changed since, else
// "Restore conversation"; "Summarize from here" and "Summarize up to
// here" with an "add context (optional)" field; "Never mind"), the
// focused option's description and the warning. Esc goes back to the
// list.

// ConfirmID is the action stage's dialog id.
const ConfirmID = "rewind-action"

// ConfirmContext is the action stage's key context: arrows move, Enter
// chooses, Esc goes back; letters type into a summarize field.
const ConfirmContext keymap.Context = "rewind-confirm"

func init() {
	keymap.RegisterContext(ConfirmContext, keymap.Global)
	for _, b := range []struct {
		keys string
		a    keymap.Action
	}{
		{"up", keymap.SelectPrev}, {"ctrl+p", keymap.SelectPrev},
		{"down", keymap.SelectNext}, {"ctrl+n", keymap.SelectNext},
		{"enter", keymap.SelectAccept}, {"esc", keymap.SelectCancel},
	} {
		keymap.RegisterBinding(keymap.Binding{Context: ConfirmContext, Keys: b.keys, Action: b.a})
	}
}

// Claude Code 2.1.337's texts.
const (
	// WarnRestoreWhole is gCl, shown when code can be restored.
	WarnRestoreWhole = "Restored files go back whole, losing later changes by anyone. Bash changes to other files are not undone."
	// WarnCommands is shown when files changed while commands ran.
	WarnCommands = "Files that changed while commands ran can't be restored."
	placeholder  = "add context (optional)"
)

// Action is the chosen option: Mode is "both", "conversation", "code",
// "summarize" or "summarize_up_to"; Context is the summarize field.
type Action struct {
	Index   int
	Point   Checkpoint
	Mode    string
	Context string
}

// Back returns to the checkpoint list.
type Back struct{}

// Confirm is the action stage.
type Confirm struct {
	Index   int
	Point   Checkpoint
	Files   []string // changed since the message (code options when any)
	Compact bool     // summarize options
	Warning string
	cur     int
	from    string
	upTo    string
}

type confOpt struct{ value, label string }

func (c *Confirm) opts() []confOpt {
	var out []confOpt
	if len(c.Files) > 0 {
		out = append(out, confOpt{"both", "Restore code and conversation"}, confOpt{"conversation", "Restore conversation"}, confOpt{"code", "Restore code"})
	} else {
		out = append(out, confOpt{"conversation", "Restore conversation"})
	}
	if c.Compact {
		out = append(out, confOpt{"summarize", "Summarize from here"}, confOpt{"summarize_up_to", "Summarize up to here"})
	}
	return append(out, confOpt{"nevermind", "Never mind"})
}

func (c *Confirm) focused() confOpt {
	o := c.opts()
	return o[min(max(c.cur, 0), len(o)-1)]
}

func (c *Confirm) field() *string {
	switch c.focused().value {
	case "summarize":
		return &c.from
	case "summarize_up_to":
		return &c.upTo
	}
	return nil
}

func (c *Confirm) ID() string                   { return ConfirmID }
func (c *Confirm) Placement() dialogs.Placement { return dialogs.Pane }
func (c *Confirm) Modal() bool                  { return true }
func (c *Confirm) Contexts() []keymap.Context   { return []keymap.Context{ConfirmContext} }

func (c *Confirm) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	switch a {
	case keymap.SelectPrev:
		c.cur = max(c.cur-1, 0)
	case keymap.SelectNext:
		c.cur = min(c.cur+1, len(c.opts())-1)
	case keymap.SelectAccept:
		o := c.focused()
		if o.value == "nevermind" {
			return true, dialogs.Close(ConfirmID, "")
		}
		act := Action{Index: c.Index, Point: c.Point, Mode: o.value}
		switch o.value {
		case "summarize":
			act.Context = strings.TrimSpace(c.from)
		case "summarize_up_to":
			act.Context = strings.TrimSpace(c.upTo)
		}
		return true, tea.Batch(dialogs.Close(ConfirmID, ""), func() tea.Msg { return act })
	case keymap.SelectCancel, keymap.AppEscape:
		return true, tea.Batch(dialogs.Close(ConfirmID, ""), func() tea.Msg { return Back{} })
	default:
		return false, nil
	}
	return true, nil
}

func (c *Confirm) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	f := c.field()
	if f == nil {
		// A number chooses that option.
		// A number chooses that option; a summarize option takes the
		// focus for its field.
		if n, err := strconv.Atoi(msg.Text); err == nil && n >= 1 && n <= len(c.opts()) {
			c.cur = n - 1
			if c.field() != nil {
				return true, nil
			}
			return c.HandleAction(env, keymap.SelectAccept, "")
		}
		return true, nil
	}
	switch {
	case msg.Code == tea.KeyBackspace:
		if r := []rune(*f); len(r) > 0 {
			*f = string(r[:len(r)-1])
		}
	case msg.Code == tea.KeySpace:
		*f += " "
	case msg.Text != "" && msg.Mod&(tea.ModCtrl|tea.ModAlt) == 0:
		*f += term.Sanitize(msg.Text, term.Inline)
	}
	return true, nil
}

// Paste types into a summarize field.
func (c *Confirm) Paste(text string) bool {
	if f := c.field(); f != nil {
		*f += term.Sanitize(strings.ReplaceAll(text, "\n", " "), term.Inline)
	}
	return true
}

func (c *Confirm) Sync(env dialogs.Env, ch state.Change) tea.Cmd { return nil }

// Description is Claude Code's text for an option (Ztt, then pve's code
// line).
func (c *Confirm) Description(mode string) []string {
	var out []string
	switch mode {
	case "summarize":
		out = append(out, "Messages after this point will be summarized.")
	case "summarize_up_to":
		out = append(out, "Earlier messages will be summarized. This message and later ones stay as they are.")
	case "both", "conversation":
		out = append(out, "The conversation goes back to before this message.")
	default:
		out = append(out, "The conversation will be unchanged.")
	}
	if mode == "summarize" || mode == "summarize_up_to" {
		return out
	}
	if len(c.Files) > 0 && (mode == "both" || mode == "code") {
		// Claude Code: `The code will be restored +A -R in <files>.`
		return append(out, "The code will be restored"+c.Point.Restore.Counts()+" in "+filesPhrase(c.Files)+".")
	}
	return append(out, "The code will be unchanged.")
}

// filesPhrase is mve's "a", "a and b", "a and N other files".
func filesPhrase(files []string) string {
	base := func(i int) string { return kit.Clean(filepath.Base(files[i])) }
	switch len(files) {
	case 1:
		return base(0)
	case 2:
		return base(0) + " and " + base(1)
	}
	return base(0) + " and " + strconv.Itoa(len(files)-1) + " other files"
}

const confirmHint = "esc to go back"

func (c *Confirm) lines(env dialogs.Env, w int) []string { return c.build(env, w, 0) }

// build lays the stage out; short screens drop, by level, the subtitle
// and the age (1), the warning (2), the description (3).
func (c *Confirm) build(env dialogs.Env, w int, level int) []string {
	compact := level >= 1
	th, g := env.Theme, env.Glyphs
	sub := "Restore the conversation to the point before…"
	lead := "Restore the conversation to the point before you sent this message:"
	if len(c.Files) > 0 {
		sub = "Restore the code and/or conversation to the point before…"
		lead = "Restore to the point before you sent this message:"
	}
	out := []string{kit.Title(env, "Rewind")}
	if !compact {
		out = append(out, kit.Para(env, sub, w, 2, theme.Subtle)...)
		out = append(out, "")
	}
	out = append(out, kit.Para(env, lead, w, 2, theme.Text)...)
	bar := kit.Dim(env, "│") + " "
	out = append(out, "  "+bar+term.Truncate(c.Point.Prompt(), max(w-6, 4)))
	if age := kit.Age(env.Now, c.Point.CreatedAt); age != "" && !compact {
		out = append(out, "  "+bar+kit.Dim(env, "("+age+")"))
	}
	if !compact {
		out = append(out, "")
	}
	for i, o := range c.opts() {
		label := o.label
		switch o.value {
		case "summarize", "summarize_up_to":
			v := c.from
			if o.value == "summarize_up_to" {
				v = c.upTo
			}
			if v == "" && i != c.cur {
				label += ": " + kit.Dim(env, placeholder)
			} else if v == "" {
				label += ": " + kit.Dim(env, placeholder) + "▏"
			} else {
				label += ": " + v
				if i == c.cur {
					label += "▏"
				}
			}
		}
		row := strconv.Itoa(i+1) + ". " + label
		if i == c.cur {
			out = append(out, "  "+th.Render(theme.Suggestion, g.Prompt+" "+row))
		} else {
			out = append(out, "    "+row)
		}
	}
	if level >= 3 {
		return out
	}
	out = append(out, "")
	for _, d := range c.Description(c.focused().value) {
		out = append(out, kit.Para(env, d, w, 2, theme.Subtle)...)
	}
	if c.Warning != "" && level < 2 {
		out = append(out, "")
		out = append(out, kit.Para(env, g.Warning+" "+c.Warning, w, 2, theme.Subtle)...)
	}
	return out
}

func (c *Confirm) Height(env dialogs.Env, w int) int {
	return dialogs.Frame{Hint: confirmHint}.Height(len(c.lines(env, w)))
}

func (c *Confirm) View(env dialogs.Env, w, h int) []string {
	f := dialogs.Frame{RuleTok: theme.Rule, Margin: 2, Hint: confirmHint}
	lines := c.lines(env, w)
	for level := 1; level <= 3 && f.Height(len(lines)) > h; level++ {
		lines = c.build(env, w, level)
	}
	return f.Render(env, lines, w, h)
}
