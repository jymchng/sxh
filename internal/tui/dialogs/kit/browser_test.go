package kit

import (
	"fmt"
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

func plain(lines []string) string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = strings.TrimRight(term.StripANSI(l), " ")
	}
	return strings.Join(out, "\n")
}

type chosen struct{ key, value string }

func testBrowser(rows int, got *[]chosen) *Browser {
	return &Browser{
		PaneID:  "t",
		Heading: func() string { return "Things" },
		Rows: func(dialogs.Env) []Row {
			out := []Row{{Text: "Group A"}}
			for i := 0; i < rows; i++ {
				if i == rows/2 {
					out = append(out, Row{Text: "Group B"})
				}
				out = append(out, Row{Key: fmt.Sprint("k", i), Text: fmt.Sprint("row ", i), Detail: "detail"})
			}
			return out
		},
		Detail: func(env dialogs.Env, w int, key string) (Doc, bool) {
			var head []string
			for i := 0; i < 20; i++ {
				head = append(head, fmt.Sprint("  head ", i))
			}
			return Doc{Title: key, Head: head, Top: key == "k1",
				Actions: []dialogs.Option{{Label: "Do", Value: "do"}, {Label: "Off", Value: "off", Disabled: true}, Back("Back")},
				Tail:    []string{"  tail 0", "  tail 1", "  tail 2"}}, true
		},
		Choose: func(key string, o dialogs.Option) tea.Cmd {
			*got = append(*got, chosen{key, o.Value})
			return nil
		},
	}
}

func TestBrowserListWindowsAndFitsEverySize(t *testing.T) {
	var got []chosen
	b := testBrowser(30, &got)
	env := testEnv()
	for _, sz := range [][2]int{{120, 40}, {80, 20}, {60, 12}, {40, 8}} {
		for i := 0; i < 30; i++ {
			lines := b.View(env, sz[0], sz[1])
			if len(lines) > sz[1] {
				t.Fatalf("%v: %d lines", sz, len(lines))
			}
			for _, l := range lines {
				if term.Width(l) > sz[0] {
					t.Fatalf("%v: line too wide: %q", sz, term.StripANSI(l))
				}
			}
			if !strings.Contains(plain(lines), fmt.Sprint("❯ row ", b.cur)) {
				t.Fatalf("%v: focused row %d not visible:\n%s", sz, b.cur, plain(lines))
			}
			b.HandleAction(env, keymap.SelectNext, "down")
		}
		for i := 0; i < 30; i++ {
			b.HandleAction(env, keymap.SelectPrev, "up")
		}
		if b.cur != 0 {
			t.Fatalf("cursor %d after going back up", b.cur)
		}
	}
	if s := plain(b.View(env, 40, 8)); !strings.Contains(s, "more") {
		t.Fatalf("no more-indicator in a windowed list:\n%s", s)
	}
}

func TestBrowserDetailScrollsAndNeverChoosesOffScreen(t *testing.T) {
	var got []chosen
	b := testBrowser(4, &got)
	env := testEnv()
	b.View(env, 60, 12)
	b.HandleAction(env, keymap.SelectAccept, "enter") // open k0: opens at the actions
	s := plain(b.View(env, 60, 12))
	if !strings.Contains(s, "❯ 1. Do") || !strings.Contains(s, "more") {
		t.Fatalf("detail does not open at its actions:\n%s", s)
	}
	// Up on the first action scrolls towards the head.
	for i := 0; i < 30; i++ {
		b.HandleAction(env, keymap.SelectPrev, "up")
		b.View(env, 60, 12)
	}
	s = plain(b.View(env, 60, 12))
	if !strings.Contains(s, "head 0") || strings.Contains(s, "1. Do") {
		t.Fatalf("not scrolled to the top:\n%s", s)
	}
	// Enter and digits only reveal an action that is off screen.
	b.HandleAction(env, keymap.SelectAccept, "enter")
	if len(got) != 0 {
		t.Fatalf("chose off screen: %v", got)
	}
	if s = plain(b.View(env, 60, 12)); !strings.Contains(s, "❯ 1. Do") {
		t.Fatalf("Enter did not reveal the action:\n%s", s)
	}
	b.HandleAction(env, keymap.SelectChoose, "2") // disabled
	b.HandleAction(env, keymap.SelectChoose, "9") // out of range
	if len(got) != 0 {
		t.Fatalf("disabled or missing option chosen: %v", got)
	}
	b.HandleAction(env, keymap.SelectAccept, "enter")
	if len(got) != 1 || got[0] != (chosen{"k0", "do"}) {
		t.Fatalf("got %v", got)
	}
	// Down skips the disabled action, then scrolls to the tail.
	b.HandleAction(env, keymap.SelectNext, "down")
	if s = plain(b.View(env, 60, 12)); !strings.Contains(s, "❯ 3. Back") {
		t.Fatalf("disabled action not skipped:\n%s", s)
	}
	for i := 0; i < 10; i++ {
		b.HandleAction(env, keymap.SelectNext, "down")
		b.View(env, 60, 12)
	}
	if s = plain(b.View(env, 60, 12)); !strings.Contains(s, "tail 2") {
		t.Fatalf("not scrolled to the tail:\n%s", s)
	}
	b.HandleAction(env, keymap.ScrollHalfPageUp, "pgup")
	b.HandleAction(env, keymap.ScrollHalfPageDown, "pgdown")
	b.View(env, 60, 12)
	b.HandleAction(env, keymap.SelectChoose, "3") // Back
	if b.Opened() != "" {
		t.Fatal("Back did not return to the list")
	}
	// A Top document opens at its first line.
	b.HandleAction(env, keymap.SelectNext, "down")
	b.HandleAction(env, keymap.SelectAccept, "enter")
	if s = plain(b.View(env, 60, 12)); !strings.Contains(s, "head 0") {
		t.Fatalf("Top document not at the top:\n%s", s)
	}
	_, cmd := b.HandleAction(env, keymap.SelectCancel, "esc")
	if cmd != nil || b.Opened() != "" {
		t.Fatal("Esc in the detail must return to the list")
	}
	if _, cmd = b.HandleAction(env, keymap.SelectCancel, "esc"); cmd == nil {
		t.Fatal("Esc in the list must close the pane")
	}
}

func TestBrowserDocOnlyAndFlash(t *testing.T) {
	b := &Browser{PaneID: "d", DocOnly: true, Detail: func(dialogs.Env, int, string) (Doc, bool) {
		return Doc{Title: "T", Head: []string{"  x"}, Actions: []dialogs.Option{Back("Close")}}, true
	}}
	b.Open("x")
	env := testEnv()
	b.Flash("it \x1b[31mfailed", theme.Error)
	s := plain(b.View(env, 40, 10))
	if !strings.Contains(s, "failed") || strings.Contains(s, "\x1b") {
		t.Fatalf("flash missing or unsanitised:\n%q", s)
	}
	if b.Height(env, 40) != len(b.View(env, 40, 100)) {
		t.Fatal("Height disagrees with View")
	}
	if _, cmd := b.HandleAction(env, keymap.SelectAccept, "enter"); cmd == nil {
		t.Fatal("Close in a DocOnly pane must close it")
	}
	if strings.Contains(plain(b.View(env, 40, 10)), "failed") {
		t.Fatal("flash survives a key")
	}
}

func TestStateNotesAndHelpers(t *testing.T) {
	env := testEnv()
	if n := StateNotes(env, 80, State{Trusted: true}, "project x", ""); len(n) != 0 {
		t.Fatalf("notes for a loaded, non-empty list: %v", n)
	}
	if s := plain(StateNotes(env, 80, State{Off: true}, "project x", "none")); !strings.Contains(s, "off for this session") || strings.Contains(s, "none") {
		t.Fatalf("off: %q", s)
	}
	if s := plain(StateNotes(env, 80, State{}, "project x", "none")); !strings.Contains(s, "not trusted: project x are not loaded") || !strings.Contains(s, "none") {
		t.Fatalf("untrusted: %q", s)
	}
	if Plural(1, "tool") != "1 tool" || Plural(0, "tool") != "0 tools" || Join("a", "", "b") != "a · b" {
		t.Fatal("Plural/Join")
	}
	if ProblemsRow(env, nil) != nil || len(ProblemsRow(env, []Problem{{Path: "p", Message: "m"}})) != 2 {
		t.Fatal("ProblemsRow")
	}
}
