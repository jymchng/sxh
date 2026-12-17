package composer

import (
	"strings"
	"testing"
	"time"
)

// COMP-05, the owner's report: Up through history stopped at a recalled
// "/effort" because its "/" menu opened and took the arrows. Claude Code
// suppresses every completion while an unedited history entry is shown
// (useTypeahead suppressSuggestions = historyIndex>0 && !historyEdited),
// so Up and Down walk past slash commands, commands with arguments and
// "!" shell commands alike.

// slashHistModel is a composer whose history holds, oldest first, plain
// prompts, slash commands with and without arguments and a shell
// command, with the menu, argument and mention sources installed after
// the prompts were sent.
func slashHistModel(t *testing.T) *Model {
	t.Helper()
	m := newTest(t)
	tick := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	m.opts.Now = func() time.Time { tick = tick.Add(time.Second); return tick }
	for _, s := range []string{"plain one", "/effort", "!ls -la", "/model x", "/compact ", "plain two"} {
		m.SetValue(s)
		m.Do(ActionSubmit)
	}
	m.SetShellCheck(func() string { return "" })
	m.AddMenuSource(func() []MenuItem {
		return append(commands(), MenuItem{Name: "effort", ArgHint: "[low|medium|high]", Description: "Set effort"})
	})
	m.SetCommandArgs(func(d string) ArgList {
		if strings.HasPrefix(d, "/model ") {
			return ArgList{Rows: []ArgRow{{Label: "x", Replacement: "/model x"}, {Label: "xy", Replacement: "/model xy"}}, Query: strings.TrimPrefix(d, "/model ")}
		}
		return ArgList{}
	})
	return m
}

func TestHistoryWalksPastSlashAndShellEntries(t *testing.T) {
	m := slashHistModel(t)
	m.SetValue("my /draft")
	m.cur = 4 // caret inside the draft: it must come back exactly
	want := []struct {
		text  string
		shell bool
	}{
		{"plain two", false},
		{"/compact ", false},
		{"/model x", false},
		{"ls -la", true},
		{"/effort", false},
		{"plain one", false},
	}
	for i, w := range want {
		if !m.UpEdge(key("up"), "") {
			t.Fatalf("step %d: Up is not at the edge on %q (menu open %v)", i, caret(m), m.MenuOpen())
		}
		press(m, "up")
		if m.Value() != w.text || m.shell != w.shell || m.Cursor() != len([]rune(w.text)) {
			t.Fatalf("step %d: got %q shell=%v, want %q shell=%v", i, caret(m), m.shell, w.text, w.shell)
		}
		if m.MenuOpen() || m.SlashMenuOpen() {
			t.Fatalf("step %d: a menu opened on the recalled %q", i, w.text)
		}
		if lines, _, _ := m.View(80, 10); strings.Contains(strings.Join(lines, "\n"), "[instructions]") {
			t.Fatalf("step %d: argument hint shown on the recalled %q: %q", i, w.text, lines)
		}
	}
	// The oldest entry: Up stays.
	press(m, "up")
	if m.Value() != "plain one" {
		t.Fatalf("past the oldest: %q", caret(m))
	}
	// Down walks back through each entry, menus still closed, to the
	// draft restored exactly.
	for i := len(want) - 2; i >= 0; i-- {
		if !m.DownEdge(key("down"), "") {
			t.Fatalf("down %d: not at the edge on %q", i, caret(m))
		}
		press(m, "down")
		if m.Value() != want[i].text || m.shell != want[i].shell || m.Cursor() != 0 || m.MenuOpen() {
			t.Fatalf("down %d: got %q shell=%v menu=%v, want %q", i, caret(m), m.shell, m.MenuOpen(), want[i].text)
		}
	}
	press(m, "down")
	if m.Value() != "my /draft" || m.Browsing() || m.shell {
		t.Fatalf("draft not restored: %q browsing=%v", caret(m), m.Browsing())
	}
}

// Editing a recalled entry brings the completions back (Claude Code's
// historyEdited), reverting the edit suppresses them again, and an edited
// entry shown again by Up/Down counts as unedited.
func TestHistoryEditedEntryCompletes(t *testing.T) {
	m := slashHistModel(t)
	press(m, "up", "up", "up", "up", "up") // "/effort"
	if m.Value() != "/effort" || m.MenuOpen() {
		t.Fatalf("recalled %q menu=%v", caret(m), m.MenuOpen())
	}
	press(m, "backspace")
	if m.Value() != "/effor" || !m.SlashMenuOpen() {
		t.Fatalf("edited %q: the menu must open (menu=%v)", caret(m), m.MenuOpen())
	}
	// The open menu owns the arrows again.
	if m.UpEdge(key("up"), "") {
		t.Fatal("an open menu on an edited entry must own Up")
	}
	typeText(m, "t")
	if m.Value() != "/effort" || m.MenuOpen() {
		t.Fatalf("edit reverted: %q menu=%v", caret(m), m.MenuOpen())
	}
	press(m, "backspace") // "/effor" again, menu open
	if !m.Escape() || m.MenuOpen() {
		t.Fatal("Esc did not close the menu")
	}
	press(m, "up", "down") // keep "/effor", walk away and back
	if m.Value() != "/effor" || m.MenuOpen() {
		t.Fatalf("kept edit shown again: %q menu=%v", caret(m), m.MenuOpen())
	}
	press(m, "up")
	if m.Value() != "plain one" {
		t.Fatalf("Up past the kept edit: %q", caret(m))
	}
}

// Tab on a recalled entry completes nothing, and Enter sends it as
// recalled.
func TestHistoryRecalledEntryTabAndEnter(t *testing.T) {
	m := slashHistModel(t)
	press(m, "up", "up", "up") // "/model x"
	if m.Value() != "/model x" {
		t.Fatalf("recalled %q", caret(m))
	}
	press(m, "tab")
	if m.Value() != "/model x" {
		t.Fatalf("Tab completed a recalled entry: %q", caret(m))
	}
	if r := m.Do(ActionSubmit); r.Submit == nil || r.Submit.Text != "/model x" {
		t.Fatalf("submit %+v", r.Submit)
	}
}
