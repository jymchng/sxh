// Package themepick is the /theme picker (capture claude-code/15,
// requirements CMD-31, CFG-03, CFG-04): the built-in themes, the custom
// theme files and `New custom theme…`, over a live preview (a small diff
// and a styled sample) drawn in the highlighted theme.
//
// The picker does no I/O. The app resolves every theme before it opens
// the picker, applies the highlighted one to the whole screen (Preview),
// saves the chosen one (Chosen), restores the previous one on Esc
// (Cancelled) and writes the template file (NewCustom).
package themepick

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// ID is the dialog id.
const ID = "theme"

// Entry is one selectable theme.
type Entry struct {
	Name  string // the value saved as the theme setting ("auto", "dark", a file name)
	Label string
	Theme *theme.Theme // resolved; never nil
	// Problem is a diagnostic of a custom theme file (shown dim).
	Problem string
	Custom  bool
}

// Builtins are the built-in rows in display order: setting name and
// label.
var Builtins = [][2]string{
	{"auto", "Auto (match terminal)"},
	{"dark", "Dark mode"},
	{"light", "Light mode"},
	{"dark-daltonized", "Dark mode (colorblind-friendly)"},
	{"light-daltonized", "Light mode (colorblind-friendly)"},
	{"dark-ansi", "Dark mode (ANSI colors only)"},
	{"light-ansi", "Light mode (ANSI colors only)"},
}

// Label names a theme for messages: the built-in label, else the name.
func Label(name string) string {
	for _, b := range Builtins {
		if b[0] == name {
			return b[1]
		}
	}
	return name
}

// Preview asks the app to show the screen in the highlighted theme.
type Preview struct{ Name string }

// Chosen asks the app to keep and save the theme.
type Chosen struct{ Name string }

// Cancelled asks the app to restore the theme in use before the picker.
type Cancelled struct{}

// NewCustom asks the app to open the custom theme editor.
type NewCustom struct{}

// ToggleSyntax asks the app to turn code highlighting on or off (Ctrl+T,
// REND-04); the app saves it and calls SetSyntax.
type ToggleSyntax struct{}

// Picker is the theme picker pane.
type Picker struct {
	entries   []Entry
	cur       int
	current   string // name in use when the picker opened
	canCreate bool   // show `New custom theme…`
	syntaxOff bool   // code highlighting is off (the preview's code is plain)
	syntaxEnv string // the environment setting that turned it off ("" = none)
	offset    int
	// syntaxName is Claude Code's syntax theme of the theme in use
	// (SyntaxThemeName).
	syntaxName string
	// safeExit is set in safe mode: how to leave it ("restart without
	// --safe-mode"); the picker then says custom themes are disabled.
	safeExit string
	// onboarding: the first-run chooser (LAUNCH-16).
	onboarding bool
}

// SetOnboarding makes the picker the first-run chooser (LAUNCH-16,
// Claude Code 2.1.339's onboarding step):
//
//	Let's get started.
//
//	Choose the text style that looks best with your terminal   (bold)
//	To change this later, run /theme                           (dim)
//
// then the list, the preview and the syntax theme line; no title, no
// hint row, and no `New custom theme…` row.
func (p *Picker) SetOnboarding() { p.onboarding, p.canCreate = true, false }

// SetSafeMode marks a safe-mode session: Claude Code's line "Custom
// themes are disabled in safe mode — <exit> to create or edit them".
func (p *Picker) SetSafeMode(exit string) { p.safeExit = exit }

// SyntaxThemeName is Claude Code's syntax theme for a theme (Le): "ansi"
// for the ANSI themes, "Monokai Extended" for the dark ones, else
// "GitHub".
func SyntaxThemeName(t *theme.Theme) string {
	switch {
	case t == nil:
		return "Monokai Extended"
	case t.ANSI16 || strings.Contains(t.Name, "ansi"):
		return "ansi"
	case t.Dark:
		return "Monokai Extended"
	}
	return "GitHub"
}

// SetSyntaxTheme names the syntax theme of the theme in use.
func (p *Picker) SetSyntaxTheme(name string) { p.syntaxName = name }

// New builds the picker with the highlight on current. canCreate adds the
// `New custom theme…` row (it needs a config directory).
func New(entries []Entry, current string, canCreate bool) *Picker {
	p := &Picker{entries: entries, current: current, canCreate: canCreate}
	for i, e := range entries {
		if e.Name == current {
			p.cur = i
		}
	}
	return p
}

// SetSyntax tells the picker whether code highlighting is on.
func (p *Picker) SetSyntax(on bool) { p.syntaxOff = !on }

// SetSyntaxEnv names the environment setting that turned highlighting
// off ("CLAUDE_CODE_SYNTAX_HIGHLIGHT=0"): the syntax row then reads
// `Syntax highlighting disabled (via CLAUDE_CODE_SYNTAX_HIGHLIGHT=0)`,
// with no ctrl+t hint (Claude Code 2.1.341, capture
// cc-2.1.341/syntax-env).
func (p *Picker) SetSyntaxEnv(setting string) { p.syntaxEnv = setting }

func (p *Picker) rows() int {
	if p.canCreate {
		return len(p.entries) + 1
	}
	return len(p.entries)
}

// onNew reports the highlight on `New custom theme…`.
func (p *Picker) onNew() bool { return p.canCreate && p.cur == len(p.entries) }

// Highlighted returns the highlighted entry (false on the New row).
func (p *Picker) Highlighted() (Entry, bool) {
	if p.cur < 0 || p.cur >= len(p.entries) {
		return Entry{}, false
	}
	return p.entries[p.cur], true
}

func (p *Picker) ID() string                   { return ID }
func (p *Picker) Placement() dialogs.Placement { return dialogs.Pane }
func (p *Picker) Modal() bool                  { return true }
func (p *Picker) Contexts() []keymap.Context {
	return []keymap.Context{keymap.ThemePicker, keymap.Select}
}

// preview is the intent for the highlighted row: its theme, or the theme
// in use while `New custom theme…` is highlighted.
func (p *Picker) preview() tea.Cmd {
	name := p.current
	if e, ok := p.Highlighted(); ok {
		name = e.Name
	}
	return func() tea.Msg { return Preview{Name: name} }
}

func (p *Picker) accept() tea.Cmd {
	var msg tea.Msg = NewCustom{}
	if e, ok := p.Highlighted(); ok {
		msg = Chosen{Name: e.Name}
	}
	return tea.Batch(dialogs.Close(ID, ""), func() tea.Msg { return msg })
}

// editCustom is ctrl+e on a custom theme (Claude Code's
// theme:editCustom).
func (p *Picker) editCustom() tea.Cmd {
	e, ok := p.Highlighted()
	if !ok || !e.Custom {
		return nil
	}
	return tea.Batch(dialogs.Close(ID, ""), func() tea.Msg { return EditCustom{Name: e.Name} })
}

func (p *Picker) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	switch a {
	case keymap.ThemeToggleSyntax:
		return true, func() tea.Msg { return ToggleSyntax{} }
	case keymap.ThemeEditCustom:
		return true, p.editCustom()
	}
	n := p.rows()
	switch a {
	case keymap.SelectPrev:
		if n > 0 {
			p.cur = (p.cur - 1 + n) % n
			return true, p.preview()
		}
	case keymap.SelectNext:
		if n > 0 {
			p.cur = (p.cur + 1) % n
			return true, p.preview()
		}
	case keymap.SelectChoose:
		var i int
		if _, err := fmt.Sscanf(key, "%d", &i); err == nil && i >= 1 && i <= n {
			p.cur = i - 1
			return true, p.accept()
		}
	case keymap.SelectAccept:
		if n > 0 {
			return true, p.accept()
		}
	case keymap.SelectCancel, keymap.AppEscape:
		return true, tea.Batch(dialogs.Close(ID, ""), func() tea.Msg { return Cancelled{} })
	}
	return true, nil
}

func (p *Picker) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	return true, nil
}
func (p *Picker) Sync(env dialogs.Env, ch state.Change) tea.Cmd { return nil }

// shown is the theme the preview is drawn in.
func (p *Picker) shown(env dialogs.Env) *theme.Theme {
	if e, ok := p.Highlighted(); ok && e.Theme != nil {
		return e.Theme
	}
	return env.Theme
}

func (p *Picker) listRows(env dialogs.Env, w int) []string {
	th, g := env.Theme, env.Glyphs
	var out []string
	for i := 0; i < p.rows(); i++ {
		marker := "  "
		if i == p.cur {
			marker = th.Render(theme.Suggestion, g.Prompt) + " "
		}
		check := strings.Repeat(" ", term.Width(g.Check))
		label, problem := "New custom theme"+g.Ellipsis, ""
		if i < len(p.entries) {
			e := p.entries[i]
			label, problem = kit.Clean(e.Label), e.Problem
			if e.Name == p.current {
				check = th.Render(theme.Success, g.Check)
			}
		}
		if i == p.cur {
			label = th.Render(theme.Suggestion, label)
		}
		row := "  " + marker + check + " " + label
		if problem != "" {
			if avail := w - term.Width(row) - 3; avail > 8 {
				row += th.Render(theme.Subtle, " · "+term.Truncate(kit.Clean(problem), avail))
			}
		}
		out = append(out, term.Truncate(row, w))
	}
	return out
}

// diffSample is the preview diff: number, marker and text.
var diffSample = []struct {
	num    string
	marker byte
	text   string
	word   string // the changed word, emphasised
}{
	{"1", ' ', "function greet() {", ""},
	{"2", '-', `  console.log("Hello, World!");`, "World"},
	{"2", '+', `  console.log("Hello, sxh!");`, "sxh"},
	{"3", ' ', "}", ""},
}

// previewRows draws the diff between dashed rules, in theme t, as Claude
// Code 2.1.341 (live): a dim " 1 " gutter and the code on context rows;
// " 2 -" / " 2 +" on the row colour, the removed text plain, the added
// text highlighted with its changed word emphasised.
func previewRows(env dialogs.Env, t *theme.Theme, w int, syntax bool) []string {
	inner := max(w-4, 8)
	rule := "  " + t.Render(theme.RuleDashed, strings.Repeat(env.Glyphs.Dashed, inner))
	out := []string{rule}
	hl := func(text string, base theme.Spec) string {
		if !syntax {
			return base.Render(text)
		}
		var b strings.Builder
		for _, sg := range transcript.HighlightLine(text, "sample.js", t) {
			b.WriteString(base.Merge(sg.Spec).Render(sg.Text))
		}
		return b.String()
	}
	for _, l := range diffSample {
		var bg, mk, wd theme.Token
		switch l.marker {
		case '+':
			bg, mk, wd = theme.DiffAddedBg, theme.DiffAddedMarker, theme.DiffAddedWord
		case '-':
			bg, mk, wd = theme.DiffRemovedBg, theme.DiffRemovedMarker, theme.DiffRemovedWord
		default:
			head := " " + l.num + " "
			text := term.Truncate(l.text, max(inner-term.Width(head)-1, 1))
			out = append(out, "  "+t.Render(theme.DiffContext, head)+" "+hl(text, theme.Spec{}))
			continue
		}
		head := " " + l.num + " " + string(l.marker)
		text := term.Truncate(l.text, max(inner-term.Width(head), 1))
		pad := strings.Repeat(" ", max(inner-term.Width(head)-term.Width(text), 0))
		base := t.Spec(bg).Merge(t.Spec(theme.Text))
		row := t.RenderMerged(head, bg, mk)
		if l.marker == '+' {
			if i := strings.Index(text, l.word); l.word != "" && i >= 0 {
				word := base.Merge(t.Spec(wd))
				if syntax {
					word = word.Merge(t.Spec(theme.CodeString)) // the word is inside the string
				}
				row += hl(text[:i], base) + word.Render(l.word) + hl(text[i+len(l.word):], base)
			} else {
				row += hl(text, base)
			}
		} else {
			row += base.Render(text)
		}
		out = append(out, "  "+row+t.Render(bg, pad))
	}
	return append(out, rule)
}

// body builds the pane at a detail level: 0 everything, 1 without the
// subtitle, 2 the list scrolls, 3 the list only.
func (p *Picker) body(env dialogs.Env, w, level int) (head, list, tail []string) {
	if p.onboarding {
		head = []string{" Let's get started.", ""}
		for _, l := range term.Wrap("Choose the text style that looks best with your terminal", max(w-1, 1)) {
			head = append(head, " "+env.Theme.Spec(theme.Text).Merge(theme.Spec{Bold: true}).Render(l))
		}
		for _, l := range term.Wrap("To change this later, run /theme", max(w-1, 1)) {
			head = append(head, " "+env.Theme.Render(theme.Subtle, l))
		}
		head = append(head, "")
		if level >= 1 {
			head = head[2:]
		}
	} else {
		head = []string{kit.Title(env, "Theme"), ""}
	}
	if level < 1 && !p.onboarding {
		head = append(head, kit.Para(env, "Choose the text style that looks best with your terminal", w, 2, theme.Subtle)...)
		if p.safeExit != "" {
			head = append(head, kit.Para(env, "Custom themes are disabled in safe mode — "+p.safeExit+" to create or edit them", w, 2, theme.Subtle)...)
		}
		head = append(head, "")
	}
	if e, ok := p.Highlighted(); ok && e.Custom {
		// Claude Code's hint row on a custom theme: "ctrl+e to edit".
		head = append(head, "  "+env.Theme.Render(theme.Subtle, "ctrl+e to edit"), "")
	}
	list = p.listRows(env, w)
	if level < 3 {
		t := p.shown(env)
		tail = append(tail, "")
		tail = append(tail, previewRows(env, t, w, !p.syntaxOff)...)
		// Claude Code: "Syntax theme: <name> (ctrl+t to disable)".
		name := p.syntaxName
		if name == "" {
			name = SyntaxThemeName(env.Theme)
		}
		syn := "Syntax theme: " + name + " (ctrl+t to disable)"
		if p.syntaxOff {
			syn = "Syntax highlighting disabled (ctrl+t to enable)"
			if p.syntaxEnv != "" {
				syn = "Syntax highlighting disabled (via " + term.Sanitize(p.syntaxEnv, term.Inline) + ")"
			}
		}
		tail = append(tail, "   "+t.Render(theme.Subtle, term.Truncate(syn, max(w-3, 1))))
	}
	return head, list, tail
}

// minListRows is how much of the list stays visible next to the preview.
const minListRows = 5

func (p *Picker) hint(w int) string {
	if w < 50 {
		return "enter to select · esc to cancel"
	}
	return "↑/↓ to navigate · enter to select · esc to cancel"
}

func (p *Picker) Height(env dialogs.Env, w int) int {
	h, l, t := p.body(env, w, 0)
	return dialogs.Frame{Hint: p.hint(w)}.Height(len(h) + len(l) + len(t))
}

func (p *Picker) View(env dialogs.Env, w, h int) []string {
	if p.onboarding {
		// The chooser is the whole screen: no frame, no hint row.
		var head, list, tail []string
		for level := 0; level <= 3; level++ {
			head, list, tail = p.body(env, w, level)
			if len(head)+len(list)+len(tail) <= h {
				break
			}
		}
		out := append([]string(nil), head...)
		for _, l := range append(list, tail...) {
			// Claude Code's first-run screen has a margin of one column.
			out = append(out, strings.TrimPrefix(l, " "))
		}
		if len(out) > h && h > 0 {
			out = out[:h]
		}
		return out
	}
	f := dialogs.Frame{RuleTok: theme.Rule, Margin: 2, Hint: p.hint(w)}
	var head, list, tail []string
	for level := 0; level <= 3; level++ {
		head, list, tail = p.body(env, w, level)
		need := f.Height(len(head) + len(list) + len(tail))
		// The preview is worth more than a full list: from level 2 on
		// the list scrolls, as long as minListRows of it stay visible.
		if level == 2 {
			need = f.Height(len(head) + min(len(list), minListRows) + len(tail))
		}
		if need <= h {
			break
		}
	}
	if room := h - f.Height(len(head)+len(tail)); room < len(list) {
		// Scroll the list around the highlight; one row says how many
		// more there are.
		rows := max(room-1, 1)
		p.offset = kit.Window(len(list), p.cur, p.offset, rows)
		end := min(p.offset+rows, len(list))
		cut := append([]string(nil), list[p.offset:end]...)
		switch rest := len(list) - end; {
		case room < 2:
		case rest > 0:
			cut = append(cut, kit.More(env, false, rest, 6))
		case p.offset > 0:
			cut = append(cut, kit.More(env, true, p.offset, 6))
		}
		list = cut
	}
	body := append(append(head, list...), tail...)
	return f.Render(env, body, w, h)
}
