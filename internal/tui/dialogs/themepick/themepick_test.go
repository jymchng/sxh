package themepick

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

func env() dialogs.Env {
	return dialogs.Env{Theme: theme.Default(), Glyphs: term.Unicode, Keys: keymap.Default()}
}

func entries(t *testing.T) []Entry {
	t.Helper()
	var out []Entry
	for _, b := range Builtins {
		th, ok := theme.Builtin(b[0])
		if !ok {
			t.Fatalf("built-in row %q is not a built-in theme", b[0])
		}
		out = append(out, Entry{Name: b[0], Label: b[1], Theme: th})
	}
	return out
}

// msgs runs a command (and one level of batch) and returns its messages.
func msgs(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	switch m := cmd().(type) {
	case tea.BatchMsg:
		var out []tea.Msg
		for _, c := range m {
			out = append(out, msgs(c)...)
		}
		return out
	case nil:
		return nil
	default:
		return []tea.Msg{m}
	}
}

func has[T any](ms []tea.Msg) (T, bool) {
	for _, m := range ms {
		if v, ok := m.(T); ok {
			return v, true
		}
	}
	var zero T
	return zero, false
}

func TestEveryBuiltinRowResolves(t *testing.T) {
	es := entries(t)
	if len(es) != 7 || Label("dark") != "Dark mode" || Label("solar") != "solar" {
		t.Fatalf("%d rows", len(es))
	}
}

func TestPickerIntents(t *testing.T) {
	e := env()
	p := New(entries(t), "dark", true)
	if h, _ := p.Highlighted(); h.Name != "dark" || p.ID() != ID || !p.Modal() || p.Contexts()[0] != keymap.ThemePicker || p.Contexts()[1] != keymap.Select {
		t.Fatalf("highlight %q", h.Name)
	}
	// Moving the highlight previews that theme.
	_, cmd := p.HandleAction(e, keymap.SelectNext, "")
	if pv, ok := has[Preview](msgs(cmd)); !ok || pv.Name != "light" {
		t.Fatalf("preview %v", msgs(cmd))
	}
	_, cmd = p.HandleAction(e, keymap.SelectPrev, "")
	_, cmd = p.HandleAction(e, keymap.SelectPrev, "")
	if pv, _ := has[Preview](msgs(cmd)); pv.Name != "auto" {
		t.Fatalf("preview %v", pv)
	}
	// Up from the first row wraps to `New custom theme…`, which previews
	// the theme in use.
	_, cmd = p.HandleAction(e, keymap.SelectPrev, "")
	if pv, _ := has[Preview](msgs(cmd)); pv.Name != "dark" || !p.onNew() {
		t.Fatalf("on the New row: preview %v", pv)
	}
	if _, ok := p.Highlighted(); ok {
		t.Fatal("the New row is not an entry")
	}
	_, cmd = p.HandleAction(e, keymap.SelectAccept, "")
	ms := msgs(cmd)
	if _, ok := has[NewCustom](ms); !ok {
		t.Fatalf("Enter on the New row: %v", ms)
	}
	if c, ok := has[dialogs.CloseMsg](ms); !ok || c.ID != ID {
		t.Fatal("Enter did not close")
	}
	// Enter on a theme chooses it; a digit chooses by number.
	p.HandleAction(e, keymap.SelectNext, "") // wraps to auto
	_, cmd = p.HandleAction(e, keymap.SelectAccept, "")
	if c, _ := has[Chosen](msgs(cmd)); c.Name != "auto" {
		t.Fatalf("chosen %v", c)
	}
	_, cmd = p.HandleAction(e, keymap.SelectChoose, "4")
	if c, _ := has[Chosen](msgs(cmd)); c.Name != "dark-daltonized" {
		t.Fatalf("digit chose %v", c)
	}
	if _, cmd = p.HandleAction(e, keymap.SelectChoose, "9"); cmd != nil {
		t.Fatal("a digit past the rows did something")
	}
	// Esc cancels.
	_, cmd = p.HandleAction(e, keymap.SelectCancel, "")
	if _, ok := has[Cancelled](msgs(cmd)); !ok {
		t.Fatal("Esc is not Cancelled")
	}
	if ok, _ := p.HandleKey(e, tea.KeyPressMsg{Code: 'x', Text: "x"}); !ok {
		t.Fatal("a key leaked through the modal picker")
	}
}

func TestPickerWithoutNewRowAndEmpty(t *testing.T) {
	e := env()
	p := New(entries(t), "light", false)
	if strings.Contains(ansi.Strip(strings.Join(p.View(e, 80, 40), "\n")), "New custom theme") {
		t.Fatal("New row shown")
	}
	for i := 0; i < 7; i++ {
		p.HandleAction(e, keymap.SelectNext, "")
	}
	if h, _ := p.Highlighted(); h.Name != "light" {
		t.Fatalf("7 steps over 7 rows ended on %q", h.Name)
	}
	empty := New(nil, "", false)
	for _, a := range []keymap.Action{keymap.SelectNext, keymap.SelectPrev, keymap.SelectAccept} {
		if _, cmd := empty.HandleAction(e, a, ""); cmd != nil {
			t.Fatalf("%s on an empty picker", a)
		}
	}
	empty.View(e, 40, 10)
}

func TestViewShowsThePreviewInTheHighlightedTheme(t *testing.T) {
	e := env()
	es := entries(t)
	es = append(es, Entry{Name: "solar", Label: "solar (custom)", Theme: es[2].Theme, Custom: true, Problem: `unknown token "nope"`})
	p := New(es, "dark", true)
	full := strings.Join(p.View(e, 100, 40), "\n")
	plain := ansi.Strip(full)
	for _, want := range []string{"Theme", "Choose the text style that looks best with your terminal", "❯ ✔ Dark mode", "Auto (match terminal)",
		`solar (custom) · unknown token "nope"`, "New custom theme…", ` 2 -  console.log("Hello, World!");`, ` 2 +  console.log("Hello, sxh!");`, " 1  function greet() {",
		"   Syntax theme: Monokai Extended (ctrl+t to disable)", "↑/↓ to navigate · enter to select · esc to cancel"} {
		if !strings.Contains(plain, want) {
			t.Errorf("view lacks %q:\n%s", want, plain)
		}
	}
	// The preview uses the highlighted theme's colours, not the app's.
	p.HandleAction(e, keymap.SelectNext, "") // light
	// The added band of the light theme, with the gutter's colour: the
	// rows are those of a diff in the conversation.
	seq := "\x1b[38;5;22;48;5;194m 2 +"
	if !strings.Contains(full, "\x1b[38;5;114;48;5;22m 2 +") || !strings.Contains(full, "\x1b[38;5;81mfunction") || !strings.Contains(full, "\x1b[38;5;231;48;5;28msxh") {
		t.Errorf("the dark preview is not a diff in the syntax theme:\n%q", full)
	}
	if after := strings.Join(p.View(e, 100, 40), "\n"); !strings.Contains(after, seq) || strings.Contains(full, seq) {
		t.Fatal("the preview did not switch to the highlighted theme")
	}
}

func TestViewFitsEverySize(t *testing.T) {
	e := env()
	es := entries(t)
	for i := 0; i < 6; i++ {
		es = append(es, Entry{Name: "c" + string(rune('a'+i)), Label: "custom " + string(rune('a'+i)), Theme: theme.Default(), Custom: true})
	}
	for _, size := range [][2]int{{120, 36}, {80, 20}, {60, 20}, {40, 12}, {40, 8}, {30, 5}, {20, 4}} {
		w, h := size[0], size[1]
		p := New(es, "dark", true)
		for i := 0; i < len(es)+1; i++ {
			lines := p.View(e, w, h)
			if len(lines) > h {
				t.Fatalf("%dx%d: %d lines", w, h, len(lines))
			}
			plain := ansi.Strip(strings.Join(lines, "\n"))
			for _, l := range lines {
				if ansi.StringWidth(l) > w {
					t.Fatalf("%dx%d: %q too wide", w, h, ansi.Strip(l))
				}
			}
			if h >= 8 && !strings.Contains(plain, "❯") {
				t.Fatalf("%dx%d step %d: the highlight is not visible:\n%s", w, h, i, plain)
			}
			p.HandleAction(e, keymap.SelectNext, "")
		}
	}
	// A roomy pane keeps the preview and scrolls the list instead.
	p := New(es, "dark", true)
	plain := ansi.Strip(strings.Join(p.View(e, 80, 20), "\n"))
	if !strings.Contains(plain, "console.log") || !strings.Contains(plain, "more") {
		t.Fatalf("80x20:\n%s", plain)
	}
	if p.Height(e, 80) < 20 {
		t.Fatal("natural height")
	}
}

// The editor as Claude Code 2.1.337: name step, colour list, colour step,
// with its texts; Done carries the theme.
func TestEditorSteps(t *testing.T) {
	e := env()
	ed := NewEditor(nil, "", "dark", "~/.sxh/themes", func(s string) bool { return s == "ocean" })
	plain := func() string { return ansi.Strip(strings.Join(ed.View(e, 80, 30), "\n")) }
	for _, want := range []string{"New custom theme", "Name: ▏my-theme", "based on dark · saved to ~/.sxh/themes/theme.json", "esc to cancel"} {
		if !strings.Contains(plain(), want) {
			t.Fatalf("name step lacks %q:\n%s", want, plain())
		}
	}
	for _, r := range "Ocean" {
		ed.HandleKey(e, tea.KeyPressMsg{Text: string(r)})
	}
	if !strings.Contains(plain(), "saved to ~/.sxh/themes/ocean-2.json") || !strings.Contains(plain(), "enter to continue · esc to cancel") {
		t.Fatalf("slug:\n%s", plain())
	}
	_, cmd := ed.HandleAction(e, keymap.SelectAccept, "enter")
	if sv, ok := has[Save](msgs(cmd)); !ok || sv.Theme.Slug != "ocean-2" || sv.Theme.Name != "Ocean" || sv.Theme.Base != "dark" {
		t.Fatalf("save %v", msgs(cmd))
	}
	for _, want := range []string{"Ocean · based on dark", "editing ocean-2.json", "Filter color tokens…", "accent", "current: ██ "} {
		if !strings.Contains(plain(), want) {
			t.Fatalf("colors step lacks %q:\n%s", want, plain())
		}
	}
	// k types into the filter.
	for _, k := range []string{"z", "z", "k"} {
		ed.HandleAction(e, keymap.SelectPrev, k)
	}
	if !strings.Contains(plain(), `No colors match "zzk"`) {
		t.Fatalf("filter:\n%s", plain())
	}
	ed.HandleAction(e, keymap.SelectCancel, "esc") // clears the filter
	for _, r := range "accent" {
		ed.HandleKey(e, tea.KeyPressMsg{Text: string(r)})
	}
	ed.HandleAction(e, keymap.SelectAccept, "enter")
	if !strings.Contains(plain(), "preset: ") || !strings.Contains(plain(), "Accepts rgb(r,g,b), #rrggbb, ansi256(n), or ansi:name") {
		t.Fatalf("color step:\n%s", plain())
	}
	for range 20 {
		ed.HandleKey(e, tea.KeyPressMsg{Code: tea.KeyBackspace})
	}
	for _, r := range "#ff00ff" {
		ed.HandleKey(e, tea.KeyPressMsg{Text: string(r)})
	}
	ed.HandleAction(e, keymap.SelectAccept, "enter")
	if !strings.Contains(plain(), "1 color customized · ocean-2.json") || !strings.Contains(plain(), "accent custom") {
		t.Fatalf("customized:\n%s", plain())
	}
	_, cmd = ed.HandleAction(e, keymap.SelectCancel, "esc") // filter "accent" cleared
	_, cmd = ed.HandleAction(e, keymap.SelectCancel, "esc")
	if d, ok := has[Done](msgs(cmd)); !ok || d.Theme.Overrides["accent"] != "#ff00ff" {
		t.Fatalf("done %v", msgs(cmd))
	}
}

func TestFormatColor(t *testing.T) {
	for in, want := range map[string]string{"#AF87FF": "#af87ff", "ansi256(42)": "ansi256(42)", "ansi:brightRed": "ansi:brightRed"} {
		c, err := theme.ParseColor(in)
		if err != nil || FormatColor(c) != want {
			t.Fatalf("%s: %v %q", in, err, FormatColor(c))
		}
	}
}
