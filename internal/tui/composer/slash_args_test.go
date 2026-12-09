package composer

import (
	"testing"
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
