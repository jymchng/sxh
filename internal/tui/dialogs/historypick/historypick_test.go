package historypick

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The testdata/cc-*.txt files are Claude Code 2.1.339 screens (tmux
// capture-pane, from the picker's top rule down) of an isolated run
// whose history held the prompts below (docs/cc-parity/research/
// history-picker.md). Ages differ between captures, so they are masked.

var t0 = time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

type entry struct {
	text, project string
	ago           time.Duration
}

var history = []entry{ // newest first
	{"long line number 1 …", "alpha", 0}, // only in cc-120-long
	{"Reply with the word cherry only", "alpha", 25 * time.Second},
	{"Reply with the word banana only", "alpha", 25 * time.Second},
	{"Reply with the word apple only", "alpha", 70 * time.Second},
	{"rename the helper to parseConfig", "alpha", 40 * time.Minute},
	{"line one of a multi-line prompt\nline two\nline three", "beta", 5 * time.Hour},
	{"/model", "alpha", 25 * time.Hour},
	{"what does alpha/main.go do?", "alpha", 26 * time.Hour},
	{"fix the flaky test in parser_test.go", "beta", 2*24*time.Hour + 100*time.Second},
	{"Explain the build system of this repository in detail, including how the Makefile targets relate to the CI jobs and which ones run on every push", "beta", 3 * 24 * time.Hour},
}

func longPrompt() string {
	var b []string
	for i := 1; i <= 10; i++ {
		b = append(b, "long line number "+string(rune('0'+i%10))+" with some words to wrap around the preview box width nicely and more text here")
	}
	b[9] = strings.Replace(b[9], "number 0", "number 10", 1)
	return strings.Join(b, "\n")
}

func loader(withLong bool) Loader {
	return func(scope string) ([]Item, bool) {
		var out []Item
		for i, e := range history {
			text := e.text
			if i == 0 {
				if !withLong {
					continue
				}
				text = longPrompt()
			}
			if scope == "session" || (scope == "project" && e.project != "alpha") {
				continue
			}
			out = append(out, Item{Display: text, Expanded: text, TS: t0.Add(-e.ago), Ref: i})
		}
		return out, false
	}
}

func env() dialogs.Env {
	return dialogs.Env{Theme: theme.Default(), Glyphs: term.Unicode, Keys: keymap.Default(), Now: t0}
}

var ageRe = regexp.MustCompile(`\d+(?:s|m|h|d|w|mo|y) ago`)

func mask(s string) string {
	return ageRe.ReplaceAllStringFunc(s, func(a string) string { return strings.Repeat("#", len(a)) })
}

func want(t *testing.T, name string) []string {
	t.Helper()
	b, err := os.ReadFile("testdata/cc-" + name + ".txt")
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimRight(string(b), "\n"), "\n")
}

func render(p *Picker, w, h int) []string {
	var out []string
	for _, l := range p.View(env(), w, h) {
		out = append(out, strings.TrimRight(ansi.Strip(l), " "))
	}
	return out
}

// check compares the picker with a capture, ages masked; the age column
// keeps its width, so a mask of another length is padded the same.
func check(t *testing.T, p *Picker, name string, w, rows int) {
	t.Helper()
	got := render(p, w, rows-3)
	exp := want(t, name)
	g, e := strings.Join(got, "\n"), strings.Join(exp, "\n")
	norm := func(s string) string {
		return regexp.MustCompile(`#+ +`).ReplaceAllStringFunc(mask(s), func(m string) string { return strings.Repeat("#", len(m)) })
	}
	if norm(g) != norm(e) {
		t.Errorf("%s (%dx%d):\n--- sxh\n%s\n--- Claude Code\n%s", name, w, rows, g, e)
	}
}

func press(p *Picker, keys ...string) {
	for _, k := range keys {
		var msg tea.KeyPressMsg
		switch k {
		case "up":
			msg = tea.KeyPressMsg{Code: tea.KeyUp}
		case "down":
			msg = tea.KeyPressMsg{Code: tea.KeyDown}
		case "backspace":
			msg = tea.KeyPressMsg{Code: tea.KeyBackspace}
		case "ctrl+s":
			p.HandleAction(env(), keymap.HistorySearchScope, k)
			continue
		default:
			for _, r := range k {
				p.HandleKey(env(), tea.KeyPressMsg{Code: r, Text: string(r)})
			}
			continue
		}
		p.HandleKey(env(), msg)
	}
}

func TestPickerMatchesClaudeCodeScreens(t *testing.T) {
	p := New(loader(false), "", false)
	check(t, p, "120-open", 120, 40)
	press(p, "up")
	check(t, p, "120-up1", 120, 40)
	press(p, "up", "up", "up", "up", "up", "up")
	check(t, p, "120-uptop", 120, 40)
	press(p, "up")
	check(t, p, "120-top", 120, 40)
	press(p, "up", "down", "down", "down", "down")
	check(t, p, "120-multiline", 120, 40)
	press(p, "the")
	check(t, p, "120-type-the", 120, 40)
	press(p, "zzqx")
	check(t, p, "120-nomatch", 120, 40)
	press(p, "backspace", "backspace", "backspace", "backspace", "backspace", "backspace", "backspace", "ctrl+s")
	check(t, p, "120-session", 120, 40)
	press(p, "ctrl+s")
	check(t, p, "120-project", 120, 40)

	for _, c := range []struct {
		name string
		w, h int
	}{{"80x24-open", 80, 24}, {"60x20-open", 60, 20}, {"120x14-open", 120, 14}, {"120x10-open", 120, 10}, {"100x30-open", 100, 30}, {"99x30-open", 99, 30}} {
		check(t, New(loader(false), "", false), c.name, c.w, c.h)
	}
	check(t, New(loader(false), "rename the helper to parseConfig", false), "120-reopen-with-text", 120, 40)
	check(t, New(loader(true), "", false), "120-long", 120, 40)
}

func TestPickerKeys(t *testing.T) {
	p := New(loader(false), "", false)
	p.View(env(), 120, 37)
	pick := func(cmd tea.Cmd) any {
		t.Helper()
		if cmd == nil {
			t.Fatal("no command")
		}
		for _, c := range cmd().(tea.BatchMsg) {
			if m, ok := c().(PickMsg); ok {
				return m.Ref
			}
		}
		t.Fatal("no PickMsg")
		return nil
	}
	press(p, "up", "up", "up")
	if _, cmd := p.HandleKey(env(), tea.KeyPressMsg{Code: tea.KeyEnter}); pick(cmd) != 4 {
		t.Fatal("Enter did not pick the 4th newest prompt")
	}
	if _, cmd := p.HandleKey(env(), tea.KeyPressMsg{Code: tea.KeyTab}); pick(cmd) != 4 {
		t.Fatal("Tab did not pick")
	}
	if ok, _ := p.HandleAction(env(), keymap.HistorySearchNext, "ctrl+r"); !ok || p.focus != 4 {
		t.Fatalf("ctrl+r: focus %d", p.focus)
	}
	_, cmd := p.HandleKey(env(), tea.KeyPressMsg{Code: tea.KeyEscape})
	if c, ok := cmd().(dialogs.CloseMsg); !ok || c.ID != ID {
		t.Fatalf("esc: %#v", cmd())
	}
	if _, cmd := p.Interrupt(env()); cmd == nil {
		t.Fatal("ctrl+c does not close")
	}
	// Ctrl+U clears a pre-filled query; a click picks the row.
	p = New(loader(false), "apple", false)
	if len(p.matches) != 2 { // the substring match, then the fuzzy one
		t.Fatalf("apple: %d matches", len(p.matches))
	}
	p.HandleKey(env(), tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	if p.Query() != "" || len(p.matches) != 9 {
		t.Fatalf("ctrl+u: %q %d", p.Query(), len(p.matches))
	}
	p.View(env(), 120, 37)
	if ref := pick(p.Click(6, 9)); ref != 1 { // the bottom list row: the newest
		t.Fatalf("click picked %v", ref)
	}
	p.Wheel(true)
	if p.window != 1 {
		t.Fatalf("wheel: window %d", p.window)
	}
}

func TestPickerFailedAndAge(t *testing.T) {
	p := New(func(string) ([]Item, bool) { return nil, true }, "", false)
	if got := render(p, 120, 37); got[2] != "  Couldn't read prompt history" {
		t.Fatalf("%q", got[2])
	}
	for d, want := range map[time.Duration]string{0: "0s ago", 59 * time.Second: "59s ago", time.Hour: "1h ago", 8 * 24 * time.Hour: "1w ago", 40 * 24 * time.Hour: "1mo ago", 400 * 24 * time.Hour: "1y ago"} {
		if got := Age(t0, t0.Add(-d)); got != want {
			t.Errorf("Age(%v) = %q, want %q", d, got, want)
		}
	}
}
