package plugins

import (
	"fmt"
	"math"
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

// Claude Code 2.1.351's plugin options dialog (captures
// cc-2.1.351/r2-plugopts/tui-configure-*, tui-mbp-configure-*,
// tui-optp-enable-*): "Configure <plugin>" / "Plugin options" (an MCPB
// server's: "Configure <server>" / "Plugin: <plugin>"), one row per
// option, then Save. ↑/↓ move, Enter moves on (on Save: saves), ←/→
// change a boolean or a choice, Esc cancels. A saved secret shows
// "(unchanged)"; a typed secret is shown while its row has the focus and
// masked with "*" otherwise; an empty required option is "<Title>*"; the
// focused row's description is under the rows; Save names the first
// problem ("Save · It takes a number between 1 and 9.").

// ConfigureID is the dialog's id.
const ConfigureID = "plugin-configure"

// OptionField is one option of plugin.options.get.
type OptionField struct {
	Key         string   `json:"key"`
	Type        string   `json:"type"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Required    bool     `json:"required"`
	Sensitive   bool     `json:"sensitive"`
	Multiple    bool     `json:"multiple"`
	Default     any      `json:"default"`
	Min         *float64 `json:"min"`
	Max         *float64 `json:"max"`
	Options     []string `json:"options"`
	Value       string   `json:"value"`
	Saved       bool     `json:"saved"`
}

// Options is the plugin.options.get result.
type Options struct {
	Plugin  string        `json:"plugin"`
	Name    string        `json:"name"`
	Server  string        `json:"server"`
	Fields  []OptionField `json:"fields"`
	Missing []string      `json:"missing"`
	Warning string        `json:"warning"`
}

// Configure is the options dialog.
type Configure struct {
	Opts Options
	// Tabs, when set, is the /plugin header drawn above (the dialog
	// opened from the menu).
	Tabs *dialogs.Tabs
	// Save sends the values (plugin.options.set): by key, nil keeps a
	// saved secret. It answers with the daemon's refusal ("" = saved).
	Save func(values map[string]*string) tea.Cmd
	// Cancel runs after Esc closes the dialog (nil: just close).
	Cancel func() tea.Cmd
	// Err is the daemon's refusal of the last Save.
	Err string

	init  bool
	sel   int
	text  []string
	typed []bool // a secret was typed over
	// cur is the cursor of each text field, in runes from its start
	// (←/→, Home/End and a mouse click move it: Claude Code 2.1.352
	// fixed clicks that did not, D352-44).
	cur []int
	// rows and cols are where the last view drew each option: its row
	// in the body and the column of its value (mouse).
	rows, cols []int
}

// at returns the cursor of field i, within its text.
func (c *Configure) at(i int) int {
	return min(max(c.cur[i], 0), len([]rune(c.text[i])))
}

// Click moves the focus to the option drawn at row y of the pane, and
// in a text field the cursor to column x (past the text: its end).
func (c *Configure) Click(x, y int) tea.Cmd {
	c.setup()
	for i := range c.Opts.Fields {
		if i >= len(c.rows) || c.rows[i]+1 != y { // the pane's rule is row 0
			continue
		}
		c.sel = i
		if len(c.picker(i)) > 0 || c.keeps(i) {
			return nil
		}
		col, n := c.cols[i], 0
		for _, r := range []rune(kit.Clean(c.text[i])) {
			w := term.Width(string(r))
			if x < col+w {
				break
			}
			col, n = col+w, n+1
		}
		c.cur[i] = n
		return nil
	}
	return nil
}

func (c *Configure) setup() {
	if c.init {
		return
	}
	c.init = true
	c.text = make([]string, len(c.Opts.Fields))
	c.typed = make([]bool, len(c.Opts.Fields))
	c.cur = make([]int, len(c.Opts.Fields))
	defer func() {
		for i := range c.cur {
			c.cur[i] = len([]rune(c.text[i])) // at the end of a saved value
		}
	}()
	for i, f := range c.Opts.Fields {
		switch {
		case f.Sensitive:
		case f.Saved:
			c.text[i] = f.Value
		case f.Type == "boolean":
			c.text[i] = "false"
			if b, ok := f.Default.(bool); ok && b {
				c.text[i] = "true"
			}
		case len(f.Options) > 0:
			if s, ok := f.Default.(string); ok {
				c.text[i] = s
			}
		}
	}
}

func (c *Configure) picker(i int) []string {
	if i >= len(c.Opts.Fields) {
		return nil
	}
	f := c.Opts.Fields[i]
	if f.Type == "boolean" {
		return []string{"true", "false"}
	}
	return f.Options
}

// keeps reports a saved secret left as it is.
func (c *Configure) keeps(i int) bool {
	f := c.Opts.Fields[i]
	return f.Sensitive && f.Saved && !c.typed[i]
}

func (c *Configure) empty(i int) bool { return !c.keeps(i) && strings.TrimSpace(c.text[i]) == "" }

// numberHint is Claude Code's hint of a number field.
func numberHint(f OptionField) string {
	num := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	switch {
	case f.Min != nil && f.Max != nil:
		return fmt.Sprintf("It takes a number between %s and %s.", num(*f.Min), num(*f.Max))
	case f.Min != nil:
		return fmt.Sprintf("It takes a number of at least %s.", num(*f.Min))
	case f.Max != nil:
		return fmt.Sprintf("It takes a number of at most %s.", num(*f.Max))
	}
	return "It takes a number."
}

// problem is the first option that keeps Save from saving.
func (c *Configure) problem() string {
	for i, f := range c.Opts.Fields {
		if c.empty(i) {
			if f.Required {
				return f.Title + " is required"
			}
			continue
		}
		if f.Type == "number" && !c.keeps(i) {
			n, err := strconv.ParseFloat(strings.TrimSpace(c.text[i]), 64)
			if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || (f.Min != nil && n < *f.Min) || (f.Max != nil && n > *f.Max) {
				return numberHint(f)
			}
		}
	}
	return ""
}

// Values are what Save sends.
func (c *Configure) Values() map[string]*string {
	c.setup()
	out := map[string]*string{}
	for i, f := range c.Opts.Fields {
		if c.keeps(i) {
			continue
		}
		v := strings.TrimSpace(c.text[i])
		out[f.Key] = &v
	}
	return out
}

func (c *Configure) ID() string                   { return ConfigureID }
func (c *Configure) Placement() dialogs.Placement { return dialogs.Pane }
func (c *Configure) Modal() bool                  { return true }
func (c *Configure) Contexts() []keymap.Context   { return []keymap.Context{kit.InputContext} }

func (c *Configure) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	c.setup()
	switch a {
	case keymap.SelectAccept:
		if c.sel < len(c.Opts.Fields) {
			c.sel++
			return true, nil
		}
		if c.problem() != "" || c.Save == nil {
			return true, nil
		}
		return true, c.Save(c.Values())
	case keymap.SelectCancel, keymap.AppEscape:
		if c.Cancel != nil {
			return true, tea.Batch(dialogs.Close(ConfigureID, ""), c.Cancel())
		}
		return true, dialogs.Close(ConfigureID, "")
	}
	return false, nil
}

func (c *Configure) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	c.setup()
	n := len(c.Opts.Fields)
	ctrl := msg.Mod&tea.ModCtrl != 0
	switch {
	case msg.Code == tea.KeyUp || (ctrl && msg.Code == 'p'):
		c.sel = max(c.sel-1, 0)
		return true, nil
	case msg.Code == tea.KeyDown || (ctrl && msg.Code == 'n') || (msg.Code == tea.KeyTab && msg.Mod == 0):
		c.sel = min(c.sel+1, n)
		return true, nil
	}
	if c.sel >= n {
		return true, nil
	}
	if ch := c.picker(c.sel); len(ch) > 0 {
		step := 0
		switch msg.Code {
		case tea.KeyLeft:
			step = -1
		case tea.KeyRight, tea.KeySpace:
			step = 1
		}
		if step != 0 {
			at := -1
			for i, v := range ch {
				if strings.EqualFold(v, c.text[c.sel]) {
					at = i
				}
			}
			if at < 0 {
				at = 0
				if step < 0 {
					at = 1
				}
			}
			c.text[c.sel] = ch[(at+step+len(ch))%len(ch)]
			c.Err = ""
		}
		return true, nil
	}
	switch {
	case msg.Code == tea.KeyLeft, ctrl && msg.Code == 'b':
		c.cur[c.sel] = max(c.at(c.sel)-1, 0)
		return true, nil
	case msg.Code == tea.KeyRight, ctrl && msg.Code == 'f':
		c.cur[c.sel] = c.at(c.sel) + 1
		return true, nil
	case msg.Code == tea.KeyHome, ctrl && msg.Code == 'a':
		c.cur[c.sel] = 0
		return true, nil
	case msg.Code == tea.KeyEnd, ctrl && msg.Code == 'e':
		c.cur[c.sel] = len([]rune(c.text[c.sel]))
		return true, nil
	case msg.Code == tea.KeyBackspace:
		if c.keeps(c.sel) {
			return true, nil
		}
		if r, at := []rune(c.text[c.sel]), c.at(c.sel); at > 0 {
			c.text[c.sel] = string(r[:at-1]) + string(r[at:])
			c.cur[c.sel] = at - 1
		}
	case msg.Code == tea.KeySpace:
		c.typeText(" ")
	case msg.Text != "" && msg.Mod&(tea.ModCtrl|tea.ModAlt) == 0:
		c.typeText(term.Sanitize(msg.Text, term.Inline))
	default:
		return true, nil
	}
	c.Err = ""
	return true, nil
}

func (c *Configure) typeText(s string) {
	if c.keeps(c.sel) {
		c.text[c.sel], c.typed[c.sel] = "", true
	}
	r, at := []rune(c.text[c.sel]), c.at(c.sel)
	c.text[c.sel] = string(r[:at]) + s + string(r[at:])
	c.cur[c.sel] = at + len([]rune(s))
	if c.Opts.Fields[c.sel].Sensitive {
		c.typed[c.sel] = true
	}
}

// Paste types pasted text (one line) into the focused option.
func (c *Configure) Paste(text string) bool {
	c.setup()
	if c.sel >= len(c.Opts.Fields) || len(c.picker(c.sel)) > 0 {
		return true
	}
	c.typeText(term.Sanitize(strings.ReplaceAll(text, "\n", " "), term.Inline))
	c.Err = ""
	return true
}

func (c *Configure) Sync(env dialogs.Env, ch state.Change) tea.Cmd { return nil }

func (c *Configure) title() (string, string) {
	if c.Opts.Server != "" {
		return "Configure " + kit.Clean(c.Opts.Server), "Plugin: " + kit.Clean(c.Opts.Name)
	}
	return "Configure " + kit.Clean(c.Opts.Name), "Plugin options"
}

func (c *Configure) body(env dialogs.Env, w int) []string {
	c.setup()
	th := env.Theme
	var out []string
	if c.Tabs != nil {
		out = append(out, c.Tabs.View(th, w), "")
	}
	title, sub := c.title()
	out = append(out, kit.Title(env, title), "  "+kit.Dim(env, sub), "")
	width := 0
	for _, f := range c.Opts.Fields {
		width = max(width, term.Width(kit.Clean(f.Title)))
	}
	c.rows, c.cols = make([]int, len(c.Opts.Fields)), make([]int, len(c.Opts.Fields))
	caret := theme.Spec{Reverse: true}
	pointer := th.Render(theme.Suggestion, env.Glyphs.Prompt+" ")
	for i, f := range c.Opts.Fields {
		focus := i == c.sel
		label := kit.Clean(f.Title)
		star := ""
		if f.Required && c.empty(i) {
			star = th.Render(theme.Error, "*")
		}
		pad := strings.Repeat(" ", max(width+2-term.Width(label)-term.Width(term.StripANSI(star)), 1))
		var value string
		switch {
		case c.keeps(i) && focus:
			value = caret.Render("(") + kit.Dim(env, "unchanged)")
		case c.keeps(i):
			value = "(unchanged)"
		case len(c.picker(i)) > 0 && focus:
			value = kit.Dim(env, "◀ ") + kit.Clean(c.text[i]) + kit.Dim(env, " ▶")
		case f.Sensitive && !focus:
			value = strings.Repeat("*", len([]rune(c.text[i])))
		case focus:
			// The caret stands on the cursor's character, or past the
			// text at its end.
			r, at := []rune(kit.Clean(c.text[i])), 0
			at = min(c.at(i), len(r))
			if at == len(r) {
				value = string(r) + caret.Render(" ")
			} else {
				value = string(r[:at]) + caret.Render(string(r[at])) + string(r[at+1:])
			}
		default:
			value = kit.Clean(c.text[i])
		}
		var row string
		switch {
		case focus:
			row = "  " + pointer + label + star + pad + value
		case c.keeps(i):
			row = "    " + kit.Dim(env, label+pad+value)
		default:
			row = "    " + kit.Dim(env, label) + star + kit.Dim(env, pad) + value
		}
		c.rows[i], c.cols[i] = len(out), 4+term.Width(label)+term.Width(term.StripANSI(star))+len(pad)
		out = append(out, term.Truncate(row, w))
	}
	out = append(out, "")
	prob := c.Err
	if prob == "" {
		prob = c.problem()
	}
	save := "Save"
	switch {
	case c.sel == len(c.Opts.Fields) && prob != "":
		out = append(out, "  "+pointer+dialogs.TitleSpec.Render(kit.Dim(env, save))+th.Render(theme.Error, " · "+kit.Clean(prob)))
	case c.sel == len(c.Opts.Fields):
		out = append(out, "  "+pointer+dialogs.TitleSpec.Render(save))
	case prob != "":
		out = append(out, "    "+kit.Dim(env, save))
	default:
		out = append(out, "    "+save)
	}
	out = append(out, "")
	desc := ""
	if c.sel < len(c.Opts.Fields) {
		desc = c.Opts.Fields[c.sel].Description
	}
	if desc == "" {
		out = append(out, "")
	} else {
		for _, l := range term.Wrap(kit.Clean(desc), max(w-4, 10)) {
			out = append(out, "  "+kit.Dim(env, l))
		}
	}
	return out
}

func (c *Configure) hint() string {
	c.setup()
	if len(c.picker(c.sel)) > 0 {
		return "↑/↓ to move · ←/→ to change · enter to continue · esc to cancel"
	}
	return "↑/↓ to move · enter to continue · esc to cancel"
}

func (c *Configure) Height(env dialogs.Env, w int) int {
	return dialogs.Frame{Hint: c.hint()}.Height(len(c.body(env, w)))
}

func (c *Configure) View(env dialogs.Env, w, h int) []string {
	return dialogs.Frame{RuleTok: theme.Rule, Margin: 2, Hint: c.hint()}.Render(env, c.body(env, w), w, h)
}
