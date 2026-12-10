package themepick

import (
	"fmt"
	"image/color"
	"sort"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The custom theme editor of Claude Code 2.1.337 (/theme, "New custom
// theme…" or ctrl+e on a custom theme). Three steps:
//
//   - name: "New custom theme" (or "Fork <name> to your themes" for a
//     plugin's theme), a Name field (placeholder "my-theme") with the hint
//     "based on <base> · saved to <dir>/<slug>.json"; Enter continues;
//   - colors: "<name> · based on <base>", a "Filter color tokens…" list
//     of the theme's colour tokens ("custom" on the changed ones), the
//     focused token's "current:" and "preset:" colours; Enter edits a
//     token, Tab resets it, Esc closes the editor (Done);
//   - color: the token with its preset, a Color field (placeholder
//     "#af87ff", hint "Accepts rgb(r,g,b), #rrggbb, ansi256(n), or
//     ansi:name"); Enter saves a valid colour, Esc goes back.
//
// The editor does no I/O: Save asks the app to write the file after each
// change, Done ends the editor, Back returns to the picker.

// EditorID is the dialog id of the editor.
const EditorID = "theme-editor"

// CustomTheme is a custom theme as the editor edits it.
type CustomTheme struct {
	// Slug is the file name without .json (the theme setting's value).
	Slug string
	Name string
	Base string
	// Overrides maps token names to colours.
	Overrides map[string]string
}

// Save asks the app to write the theme file and preview the theme.
type Save struct{ Theme CustomTheme }

// Done asks the app to write the theme and use it.
type Done struct{ Theme CustomTheme }

// Back asks the app to reopen the picker (the name step was cancelled).
type Back struct{}

// EditCustom asks the app to open the editor on a custom theme (ctrl+e).
type EditCustom struct{ Name string }

type editorStep uint8

const (
	stepName editorStep = iota
	stepColors
	stepColor
)

// Editor is the custom theme editor pane.
type Editor struct {
	step   editorStep
	fork   string // the plugin theme being forked
	dir    string // shown in the name step's hint
	taken  func(slug string) bool
	theme  CustomTheme
	preset *theme.Theme // the base theme
	tokens []string
	name   string // the Name field
	filter string
	cur    int
	offset int
	token  string // the token being edited
	field  string // the Color field
}

// NewEditor starts the editor. initial is nil for a new theme; fork names
// a plugin theme the new one starts from; dir is where themes are saved
// (as shown); taken reports a slug already in use.
func NewEditor(initial *CustomTheme, fork, base, dir string, taken func(string) bool) *Editor {
	e := &Editor{dir: dir, taken: taken, fork: fork}
	if initial != nil {
		e.theme = *initial
		if e.theme.Overrides == nil {
			e.theme.Overrides = map[string]string{}
		}
		e.name = initial.Name
		if fork == "" {
			e.step = stepColors
		} else {
			e.theme.Slug = ""
		}
	} else {
		e.theme = CustomTheme{Base: base, Overrides: map[string]string{}}
	}
	if e.theme.Base == "" {
		e.theme.Base = "dark"
	}
	e.preset, _ = theme.Builtin(e.theme.Base)
	if e.preset == nil {
		e.preset = theme.Default()
	}
	for i := 0; i < theme.NumTokens; i++ {
		e.tokens = append(e.tokens, theme.Token(i).String())
	}
	sort.Strings(e.tokens)
	return e
}

// Theme is the theme being edited.
func (e *Editor) Theme() CustomTheme { return e.theme }

func (e *Editor) ID() string                   { return EditorID }
func (e *Editor) Placement() dialogs.Placement { return dialogs.Pane }
func (e *Editor) Modal() bool                  { return true }
func (e *Editor) Contexts() []keymap.Context   { return []keymap.Context{keymap.Select} }
func (e *Editor) Sync(env dialogs.Env, ch state.Change) tea.Cmd {
	return nil
}

// slugify is Claude Code's slug of a theme name: lower case, runs of
// other characters as "-".
func slugify(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			dash = false
			continue
		}
		if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	s := strings.TrimSuffix(b.String(), "-")
	if s == "" {
		s = "theme"
	}
	return s
}

// slug is the file name the theme gets: its own, else the name's slug,
// numbered when taken ("my-theme-2").
func (e *Editor) slug() string {
	if e.theme.Slug != "" {
		return e.theme.Slug
	}
	s := slugify(e.name)
	if e.taken == nil || !e.taken(s) {
		return s
	}
	for i := 2; ; i++ {
		if c := fmt.Sprintf("%s-%d", s, i); !e.taken(c) {
			return c
		}
	}
}

// filtered are the tokens the filter matches.
func (e *Editor) filtered() []string {
	q := strings.ToLower(e.filter)
	if q == "" {
		return e.tokens
	}
	var out []string
	for _, t := range e.tokens {
		if strings.Contains(strings.ToLower(t), q) {
			out = append(out, t)
		}
	}
	return out
}

// presetOf is a token's colour in the base theme.
func (e *Editor) presetOf(tok string) string {
	t, ok := theme.ParseToken(tok)
	if !ok {
		return ""
	}
	sp := e.preset.Spec(t)
	if sp.FG != nil {
		return FormatColor(sp.FG)
	}
	if sp.BG != nil {
		return FormatColor(sp.BG)
	}
	return ""
}

// current is a token's colour: its override, else the preset.
func (e *Editor) current(tok string) string {
	if v, ok := e.theme.Overrides[tok]; ok {
		return v
	}
	return e.presetOf(tok)
}

func (e *Editor) save() tea.Cmd {
	t := e.copyTheme()
	return func() tea.Msg { return Save{Theme: t} }
}

func (e *Editor) copyTheme() CustomTheme {
	t := e.theme
	t.Overrides = map[string]string{}
	for k, v := range e.theme.Overrides {
		t.Overrides[k] = v
	}
	return t
}

func (e *Editor) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	// Printable keys bound to actions (j, k, digits) are typed into the
	// field or the filter.
	if key == "space" {
		key = " "
	}
	if r := []rune(key); len(r) == 1 && unicode.IsPrint(r[0]) {
		return e.HandleKey(env, tea.KeyPressMsg{Text: key})
	}
	switch e.step {
	case stepName:
		switch a {
		case keymap.SelectAccept:
			if strings.TrimSpace(e.name) == "" {
				return true, nil
			}
			e.theme.Name = strings.TrimSpace(e.name)
			e.theme.Slug = e.slug()
			e.step = stepColors
			return true, e.save()
		case keymap.SelectCancel, keymap.AppEscape:
			return true, tea.Batch(dialogs.Close(EditorID, ""), func() tea.Msg { return Back{} })
		}
		return true, nil
	case stepColor:
		switch a {
		case keymap.SelectAccept:
			if _, err := theme.ParseColor(e.field); err != nil || strings.TrimSpace(e.field) == "" {
				return true, nil
			}
			if strings.EqualFold(strings.TrimSpace(e.field), e.presetOf(e.token)) {
				delete(e.theme.Overrides, e.token)
			} else {
				e.theme.Overrides[e.token] = strings.TrimSpace(e.field)
			}
			e.step = stepColors
			return true, e.save()
		case keymap.SelectCancel, keymap.AppEscape:
			e.step = stepColors
			return true, e.save()
		}
		return true, nil
	}
	list := e.filtered()
	switch a {
	case keymap.SelectPrev:
		if len(list) > 0 {
			e.cur = (e.cur - 1 + len(list)) % len(list)
		}
	case keymap.SelectNext:
		if len(list) > 0 {
			e.cur = (e.cur + 1) % len(list)
		}
	case keymap.SelectAccept:
		if e.cur < len(list) {
			e.token = list[e.cur]
			e.field = e.current(e.token)
			e.step = stepColor
		}
	case keymap.SelectCancel, keymap.AppEscape:
		if e.filter != "" {
			e.filter, e.cur = "", 0
			return true, nil
		}
		t := e.copyTheme()
		return true, tea.Batch(dialogs.Close(EditorID, ""), func() tea.Msg { return Done{Theme: t} })
	default:
		if key == "tab" {
			return e.reset(list)
		}
	}
	return true, nil
}

// reset is Tab in the list: the focused token goes back to its preset.
func (e *Editor) reset(list []string) (bool, tea.Cmd) {
	if e.cur >= len(list) {
		return true, nil
	}
	if _, ok := e.theme.Overrides[list[e.cur]]; !ok {
		return true, nil
	}
	delete(e.theme.Overrides, list[e.cur])
	return true, e.save()
}

func (e *Editor) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	k := msg.String()
	text := msg.Text
	if k == "tab" && e.step == stepColors {
		return e.reset(e.filtered())
	}
	edit := func(s *string) {
		switch {
		case k == "backspace":
			if r := []rune(*s); len(r) > 0 {
				*s = string(r[:len(r)-1])
			}
		case text != "" && !strings.ContainsAny(text, "\r\n\t"):
			*s += text
		}
	}
	switch e.step {
	case stepName:
		edit(&e.name)
	case stepColor:
		edit(&e.field)
		if _, err := theme.ParseColor(e.field); err == nil {
			// Claude Code previews a valid colour as it is typed.
			t := e.copyTheme()
			t.Overrides[e.token] = strings.TrimSpace(e.field)
			return true, func() tea.Msg { return Save{Theme: t} }
		}
	case stepColors:
		edit(&e.filter)
		e.cur = 0
	}
	return true, nil
}

// swatch is Claude Code's two-cell colour sample.
func swatch(c string) string {
	col, err := theme.ParseColor(c)
	if err != nil {
		return "  "
	}
	return theme.Spec{FG: col}.Render("██")
}

// field is a labelled text field with a placeholder and a dim hint.
func field(env dialogs.Env, label, value, placeholder, hint string, w int) []string {
	th := env.Theme
	v := th.Render(theme.Text, kit.Clean(value)) + "▏"
	if value == "" {
		v = "▏" + th.Render(theme.Subtle, placeholder)
	}
	out := []string{"  " + label + ": " + v}
	for _, l := range term.Wrap(hint, max(w-4, 8)) {
		out = append(out, "  "+th.Render(theme.Subtle, l))
	}
	return out
}

func (e *Editor) body(env dialogs.Env, w, h int) []string {
	th := env.Theme
	switch e.step {
	case stepName:
		title := "New custom theme"
		if e.fork != "" {
			title = "Fork " + kit.Clean(e.fork) + " to your themes"
		}
		slug := slugify(e.name)
		if strings.TrimSpace(e.name) != "" {
			slug = e.slug()
		} else if e.taken != nil && e.taken("theme") {
			slug = "theme"
		}
		hint := "based on " + e.theme.Base + " · saved to " + e.dir + "/" + slug + ".json"
		return append([]string{kit.Title(env, title), ""}, field(env, "Name", e.name, "my-theme", hint, w)...)
	case stepColor:
		out := []string{kit.Title(env, kit.Clean(e.theme.Name)), ""}
		shown := e.presetOf(e.token)
		if _, err := theme.ParseColor(e.field); err == nil {
			shown = e.field
		}
		out = append(out, "  "+swatch(shown)+" "+th.Render(theme.TextStrong, e.token),
			"  "+th.Render(theme.Subtle, "preset: "+e.presetOf(e.token)), "")
		return append(out, field(env, "Color", e.field, "#af87ff", "Accepts rgb(r,g,b), #rrggbb, ansi256(n), or ansi:name", w)...)
	}
	out := []string{kit.Title(env, kit.Clean(e.theme.Name)+" · based on "+e.theme.Base)}
	n := len(e.theme.Overrides)
	label := "editing " + e.theme.Slug + ".json"
	if n > 0 {
		word := "colors"
		if n == 1 {
			word = "color"
		}
		label = fmt.Sprintf("%d %s customized · %s.json", n, word, e.theme.Slug)
	}
	out = append(out, "  "+th.Render(theme.Subtle, label), "")
	if e.filter == "" {
		out = append(out, "  ⌕ "+th.Render(theme.Subtle, "Filter color tokens…"))
	} else {
		out = append(out, "  ⌕ "+kit.Clean(e.filter)+"▏")
	}
	list := e.filtered()
	if len(list) == 0 {
		return append(out, "", "  "+th.Render(theme.Subtle, `No colors match "`+kit.Clean(e.filter)+`"`))
	}
	room := max(h-len(out)-6, 3)
	e.offset = kit.Window(len(list), e.cur, e.offset, room)
	end := min(e.offset+room, len(list))
	for i := e.offset; i < end; i++ {
		tok := list[i]
		marker := "  "
		name := tok
		if i == e.cur {
			marker = th.Render(theme.Suggestion, env.Glyphs.Prompt) + " "
			name = th.Render(theme.Suggestion, tok)
		}
		row := "  " + marker + swatch(e.current(tok)) + " " + name
		if _, ok := e.theme.Overrides[tok]; ok {
			row += th.Render(theme.Subtle, " custom")
		}
		out = append(out, term.Truncate(row, w))
	}
	if e.cur < len(list) {
		tok := list[e.cur]
		out = append(out, "", "  current: "+swatch(e.current(tok))+" "+e.current(tok))
		if _, ok := e.theme.Overrides[tok]; ok {
			out = append(out, "  "+th.Render(theme.Subtle, "preset: ")+swatch(e.presetOf(tok))+th.Render(theme.Subtle, " "+e.presetOf(tok)))
		}
	}
	return out
}

func (e *Editor) hint() string {
	switch e.step {
	case stepName:
		if strings.TrimSpace(e.name) == "" {
			return "esc to cancel"
		}
		return "enter to continue · esc to cancel"
	case stepColor:
		if _, err := theme.ParseColor(e.field); err == nil && strings.TrimSpace(e.field) != "" {
			return "enter to save · esc to go back"
		}
		return "esc to go back"
	}
	return "enter to edit · tab to reset · esc to close"
}

func (e *Editor) Height(env dialogs.Env, w int) int {
	return dialogs.Frame{Hint: e.hint()}.Height(len(e.body(env, w, 40)))
}

func (e *Editor) View(env dialogs.Env, w, h int) []string {
	return dialogs.Frame{RuleTok: theme.Rule, Margin: 2, Hint: e.hint()}.Render(env, e.body(env, w, h), w, h)
}

// ansiColorNames are the names of the 16 basic colours (ansi:<name>).
var ansiColorNames = []string{"black", "red", "green", "yellow", "blue", "magenta", "cyan", "white",
	"brightBlack", "brightRed", "brightGreen", "brightYellow", "brightBlue", "brightMagenta", "brightCyan", "brightWhite"}

// FormatColor writes a colour as theme files take it: ansi:<name>,
// ansi256(n) or #rrggbb.
func FormatColor(c color.Color) string {
	switch v := c.(type) {
	case ansi.BasicColor:
		if int(v) < len(ansiColorNames) {
			return "ansi:" + ansiColorNames[v]
		}
	case ansi.IndexedColor:
		return fmt.Sprintf("ansi256(%d)", uint8(v))
	}
	r, g, b, _ := c.RGBA()
	return fmt.Sprintf("#%02x%02x%02x", r>>8, g>>8, b>>8)
}
