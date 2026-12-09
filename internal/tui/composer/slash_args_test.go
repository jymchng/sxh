package composer

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// A slash command's arguments are not a prompt: "/add-dir /h" must not
// open the mid-prompt command menu (COMP-15 is for prompts), or Enter
// would complete "/help" instead of submitting the path.
func TestSlashCommandArgumentIsNotAMidPromptCommand(t *testing.T) {
	m := menuModel(t)
	typeText(m, "/add-dir /hel")
	if m.MenuOpen() {
		t.Fatal("mid-prompt menu opened on a slash command's argument")
	}
	m.SetValue("")
	typeText(m, "please /hel")
	if !m.MenuOpen() {
		t.Fatal("mid-prompt menu should still open in a prompt")
	}
}

// A hidden command typed in full runs as typed: the menu does not list
// it, so its fuzzy highlight (here /feedback for "back") must not replace
// it. Listed commands keep the menu's behaviour.
func TestTypedHiddenCommandIsNotReplacedByTheMenu(t *testing.T) {
	m := newTest(t)
	m.opts.Commands = func() []MenuItem { return []MenuItem{{Name: "feedback"}, {Name: "help"}} }
	m.opts.IsCommand = func(n string) bool { return n == "back" || n == "feedback" || n == "help" }
	typeText(m, "/back")
	if !m.MenuOpen() {
		t.Fatal("the menu should show /feedback for \"back\"")
	}
	if r := m.Do(ActionSubmit); r.Submit == nil || r.Submit.Command != "back" {
		t.Fatalf("submitted %+v, want /back", r.Submit)
	}
	// A partial name still completes from the menu.
	typeText(m, "/fee")
	if r := m.Do(ActionSubmit); r.Submit == nil || r.Submit.Command != "feedback" {
		t.Fatalf("submitted %+v, want /feedback", r.Submit)
	}
	// An unknown full word is not a command: the menu's pick applies.
	typeText(m, "/hel")
	if r := m.Do(ActionSubmit); r.Submit == nil || r.Submit.Command != "help" {
		t.Fatalf("submitted %+v, want /help", r.Submit)
	}
}

// CMD-53: a command's argument values show in the "/" overlay while the
// argument is typed, as Claude Code 2.1.339's "/effort h" does (no row
// selected; ↓ selects, Tab completes, Enter sends the text as typed).
func TestArgumentCompletions(t *testing.T) {
	m := menuModel(t)
	levels := []ArgCompletion{
		{"low", "Quick, straightforward implementation with minimal overhead"},
		{"medium", "Balanced approach with standard implementation and testing"},
		{"high", "Comprehensive implementation with extensive testing and documentation"},
	}
	m.SetArgCompletions(func(cmd, args string) []ArgCompletion {
		if cmd != "effort" || strings.Contains(args, " ") {
			return nil
		}
		var out []ArgCompletion
		for _, l := range levels {
			if strings.HasPrefix(l.Value, args) {
				out = append(out, l)
			}
		}
		return out
	})
	typeText(m, "/effort ")
	view := func() string { return ansi.Strip(strings.Join(m.SlashMenuView(120), "\n")) }
	want := "\n    low      Quick, straightforward implementation with minimal overhead\n" +
		"    medium   Balanced approach with standard implementation and testing\n" +
		"    high     Comprehensive implementation with extensive testing and documentation"
	if got := view(); got != want {
		t.Fatalf("overlay:\n%s\nwant:\n%s", got, want)
	}
	typeText(m, "h")
	if got := view(); got != "\n    high   Comprehensive implementation with extensive testing and documentation" {
		t.Fatalf("filtered:\n%s", got)
	}
	// Enter sends the draft as typed.
	if r := m.Do(ActionSubmit); r.Submit == nil || r.Submit.Command != "effort" || r.Submit.Args != "h" {
		t.Fatalf("enter: %+v", r.Submit)
	}
	typeText(m, "/effort ")
	m.Do(ActionMenuNext)
	m.Do(ActionMenuNext)
	if got := view(); !strings.Contains(got, "❯ medium") {
		t.Fatalf("selection:\n%s", got)
	}
	m.Do(ActionMenuAccept)
	if m.Value() != "/effort medium" || m.MenuOpen() && !strings.Contains(view(), "medium") {
		t.Fatalf("tab: %q", m.Value())
	}
	// No completion for a command without values, or a second word.
	m.SetValue("/help x")
	if m.MenuOpen() {
		t.Fatal("menu for /help's argument")
	}
	m.SetValue("/effort high now")
	if m.MenuOpen() {
		t.Fatal("menu for a second word")
	}
}
