package themepick

import (
	"os"
	"path/filepath"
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
	if h, _ := p.Highlighted(); h.Name != "dark" || p.ID() != ID || !p.Modal() || p.Contexts()[0] != keymap.ThemePicker {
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
		`solar (custom) · unknown token "nope"`, "New custom theme…", ` 2 -   console.log("Hello, World!");`, ` 2 +   console.log("Hello, sxh!");`,
		"accent", "✔ success", "✘ error", "Enter to select and save · Esc to cancel"} {
		if !strings.Contains(plain, want) {
			t.Errorf("view lacks %q:\n%s", want, plain)
		}
	}
	// The preview uses the highlighted theme's colours, not the app's.
	p.HandleAction(e, keymap.SelectNext, "") // light
	light, _ := theme.Builtin("light")
	added := light.Render(theme.DiffAddedBg, "x")
	seq := added[:strings.Index(added, "x")]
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

func TestTemplateIsAValidThemeFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "custom.json")
	if err := os.WriteFile(path, []byte(Template), 0o644); err != nil {
		t.Fatal(err)
	}
	th, err := theme.Load(path)
	if err != nil || th == nil || th.Name != "custom" {
		t.Fatalf("template: %v", err)
	}
	dark, _ := theme.Builtin("dark")
	if th.Spec(theme.Accent) == dark.Spec(theme.Accent) && th.Spec(theme.Suggestion) == dark.Spec(theme.Suggestion) {
		t.Fatal("the template overrides nothing")
	}
}
