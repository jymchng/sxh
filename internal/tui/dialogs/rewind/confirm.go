package rewind

import (
	"path/filepath"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/historypick"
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
	// WarnNoBackup follows a file whose backup failed when it was changed
	// (Claude Code 2.1.347; live 2.1.351, file-history unwritable:
	// "⚠ a.txt won't be changed: no backup from then.").
	WarnNoBackup = " won't be changed: no backup from then."
	// WarnBackupFailed follows a file a restore would put back or delete
	// whose backup can no longer be read (Claude Code 2.1.347).
	WarnBackupFailed = " won't be restored or deleted, because a backup failed."
	placeholder      = "add context (optional)"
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
type Back struct{ Index int }

// Confirm is the action stage.
type Confirm struct {
	Index   int
	Point   Checkpoint
	Files   []string // changed since the message (code options when any)
	Compact bool     // summarize options
	Warning string
	// NoBackup are files changed since the message whose backup failed
	// (one "⚠ <file> won't be changed: no backup from then." each).
	NoBackup []string
	// ConversationOnly: file checkpoints are off.
	ConversationOnly bool
	cur              int
	from             string
	upTo             string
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
		return true, tea.Batch(dialogs.Close(ConfirmID, ""), func() tea.Msg { return Back{c.Index} })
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

// confirmHint is the key row (Claude Code 2.1.351, live).
const confirmHint = "enter to confirm · esc to go back"

func (c *Confirm) lines(env dialogs.Env, w int) []string { return c.build(env, w, 0, -1) }

// warnings are the "⚠" rows under the options.
func (c *Confirm) warnings() []string {
	var out []string
	if c.Warning != "" {
		out = append(out, c.Warning)
	}
	for _, f := range c.NoBackup {
		out = append(out, kit.Clean(filepath.Base(f))+WarnNoBackup)
	}
	return out
}

// build lays the stage out as Claude Code 2.1.351 does (live, captures
// cc-2.1.351/tui/rewind-*): the title, the lead, the prompt and its age,
// the focused option's description, the options, the warnings. room
// limits the option rows shown (-1: all), with "↑"/"↓" at the cut;
// short screens then drop, by level, the age (1), the warnings (2), the
// description (3).
func (c *Confirm) build(env dialogs.Env, w int, level, room int) []string {
	th, g := env.Theme, env.Glyphs
	lead := "Restore to the point before you sent this message:"
	if c.ConversationOnly {
		lead = "Restore the conversation to the point before you sent this message:"
	}
	out := []string{kit.Title(env, "Rewind"), ""}
	out = append(out, kit.Para(env, lead, w, 2, theme.Text)...)
	out = append(out, "")
	bar := theme.Spec{Faint: true}.Style().Styled("│") + " "
	out = append(out, "  "+bar+th.Render(theme.Text, term.Truncate(c.Point.Prompt(), max(w-6, 4))))
	if t := c.Point.CreatedAt; !t.IsZero() && level < 1 {
		out = append(out, "  "+bar+kit.Dim(env, "("+historypick.Age(env.Now, t)+")"))
	}
	out = append(out, "")
	if level < 3 {
		for _, d := range c.Description(c.focused().value) {
			out = append(out, kit.Para(env, d, w, 2, theme.Subtle)...)
		}
		out = append(out, "")
	}
	opts := c.opts()
	first, last := 0, len(opts)
	if room >= 0 && room < len(opts) {
		room = max(room, 1)
		first = min(max(c.cur-room+1, 0), len(opts)-room)
		last = first + room
	}
	for i := first; i < last; i++ {
		o := opts[i]
		label := o.label
		focused := i == c.cur
		switch o.value {
		case "summarize", "summarize_up_to":
			v := c.from
			if o.value == "summarize_up_to" {
				v = c.upTo
			}
			// Claude Code 2.1.351: the field shows only on the focused
			// option, the cursor on its first cell.
			switch {
			case focused && v == "":
				ph := []rune(placeholder)
				label += ": " + "\x1b[7m" + string(ph[0]) + "\x1b[m" + kit.Dim(env, string(ph[1:]))
			case focused:
				label += ": " + v + "▏"
			case v != "":
				label += ": " + v
			}
		}
		num := kit.Dim(env, strconv.Itoa(i+1)+". ")
		mark := "  "
		switch {
		case focused:
			mark = th.Render(theme.Suggestion, g.Prompt) + " "
		case i == first && first > 0:
			mark = kit.Dim(env, "↑") + " "
		case i == last-1 && last < len(opts):
			mark = kit.Dim(env, "↓") + " "
		}
		if focused {
			if strings.Contains(label, "\x1b[") {
				head, rest, _ := strings.Cut(label, ": ")
				label = th.Render(theme.Suggestion, head+": ") + rest
			} else {
				label = th.Render(theme.Suggestion, label)
			}
		}
		out = append(out, "  "+mark+num+label)
	}
	if ws := c.warnings(); len(ws) > 0 && level < 2 {
		out = append(out, "")
		for _, wl := range ws {
			out = append(out, kit.Para(env, g.Warning+" "+wl, w, 2, theme.Subtle)...)
		}
	}
	return out
}

// hintRows is the key row, after an empty row when gap.
func (c *Confirm) hintRows(env dialogs.Env, w int, gap bool) []string {
	var out []string
	if gap {
		out = append(out, "")
	}
	for _, l := range term.WrapWords(confirmHint, max(w-4, 1)) {
		out = append(out, "  "+env.Theme.Render(theme.Subtle, l))
	}
	return out
}

func (c *Confirm) Height(env dialogs.Env, w int) int {
	return 1 + len(c.lines(env, w)) + len(c.hintRows(env, w, true))
}

// View fits the stage in h rows: first without the empty row above the
// key row, then with fewer option rows (live 2.1.351 at 80x24: five of
// six, "↓" on the last), then by dropping parts.
func (c *Confirm) View(env dialogs.Env, w, h int) []string {
	f := dialogs.Frame{RuleTok: theme.Rule, Margin: 2}
	render := func(body []string, gap bool) []string {
		return f.Render(env, append(append([]string{}, body...), c.hintRows(env, w, gap)...), w, -1)
	}
	fits := func(body []string, gap bool) bool { return 1+len(body)+len(c.hintRows(env, w, gap)) <= h }
	if h <= 0 {
		return render(c.lines(env, w), true)
	}
	body := c.lines(env, w)
	if fits(body, true) {
		return render(body, true)
	}
	if fits(body, false) {
		return render(body, false)
	}
	for room := len(c.opts()) - 1; room >= 3; room-- {
		if b := c.build(env, w, 0, room); fits(b, false) {
			return render(b, false)
		}
	}
	for level := 1; level <= 3; level++ {
		for room := len(c.opts()); room >= 1; room-- {
			if b := c.build(env, w, level, room); fits(b, false) || (level == 3 && room == 1) {
				out := render(b, false)
				if len(out) > h {
					out = out[:h]
				}
				return out
			}
		}
	}
	return render(body, false)[:h]
}
