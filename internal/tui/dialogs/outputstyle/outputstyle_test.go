package outputstyle

import (
	"encoding/json"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

func testEnv() dialogs.Env {
	return dialogs.Env{Theme: theme.Default(), Glyphs: term.Unicode, Keys: keymap.Default()}
}

func testList(t *testing.T) List {
	t.Helper()
	var l List
	if err := json.Unmarshal([]byte(`{"styles": [
	    {"name": "default", "description": "…", "source": "builtin"},
	    {"name": "explanatory", "description": "Explains", "source": "builtin"},
	    {"name": "Terse Mode", "description": "Short answers", "source": "user", "path": "/home/u/.config/sxh/output-styles/terse.md"}],
	  "current": "terse-mode",
	  "problems": [{"path": "/home/u/project/.sxh/output-styles/bad.md", "message": "no frontmatter"}]}`), &l); err != nil {
		t.Fatal(err)
	}
	return l
}

func TestNormalizeAndFind(t *testing.T) {
	for in, want := range map[string]string{"": "default", "  ": "default", "Terse Mode": "terse-mode", "terse-mode": "terse-mode", " A  b ": "a-b"} {
		if got := Normalize(in); got != want {
			t.Errorf("Normalize(%q) = %q, want %q", in, got, want)
		}
	}
	l := testList(t)
	if s, ok := l.Find("terse mode"); !ok || s.Name != "Terse Mode" {
		t.Fatalf("Find: %+v %v", s, ok)
	}
	if _, ok := l.Find("nope"); ok {
		t.Fatal("found a style that is not listed")
	}
}

func TestPickerMarksCurrentAndChooses(t *testing.T) {
	env := testEnv()
	d := New(testList(t))
	d.FocusCurrent(env)
	s := term.StripANSI(strings.Join(d.View(env, 100, 30), "\n"))
	for _, want := range []string{"Output style", "Built-in styles", "User styles", "❯ ✔ Terse Mode", "current · Short answers", "1 problem"} {
		if !strings.Contains(s, want) {
			t.Fatalf("lacks %q:\n%s", want, s)
		}
	}
	_, cmd := d.HandleAction(env, keymap.SelectPrev, "up")
	if cmd != nil {
		t.Fatal("moving must not choose")
	}
	_, cmd = d.HandleAction(env, keymap.SelectAccept, "enter")
	if cmd == nil {
		t.Fatal("Enter chose nothing")
	}
	// The command closes the pane and carries the choice.
	batch, ok := cmd().(tea.BatchMsg)
	if !ok {
		t.Fatalf("Enter returned %T, want a batch", cmd())
	}
	chosen, closed := false, false
	for _, c := range batch {
		switch m := c().(type) {
		case Chosen:
			chosen = m.Name == "explanatory"
		case dialogs.CloseMsg:
			closed = m.ID == ID
		}
	}
	if !chosen || !closed {
		t.Fatalf("chosen %v closed %v", chosen, closed)
	}
}

func TestMissingCurrentMarksNothing(t *testing.T) {
	env := testEnv()
	l := testList(t)
	l.Current, l.CurrentMissing = "gone", true
	d := New(l)
	d.FocusCurrent(env)
	s := term.StripANSI(strings.Join(d.View(env, 100, 30), "\n"))
	if strings.Contains(s, "✔") || !strings.Contains(s, `The configured style "gone" is missing`) {
		t.Fatalf("missing style:\n%s", s)
	}
	for _, sz := range [][2]int{{120, 40}, {80, 24}, {60, 20}, {40, 12}} {
		lines := d.View(env, sz[0], sz[1])
		if len(lines) > sz[1] {
			t.Fatalf("%dx%d: %d lines", sz[0], sz[1], len(lines))
		}
		for _, line := range lines {
			if term.Width(term.StripANSI(line)) > sz[0] {
				t.Fatalf("%dx%d: line too wide: %q", sz[0], sz[1], term.StripANSI(line))
			}
		}
	}
}
