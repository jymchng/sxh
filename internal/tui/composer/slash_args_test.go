package composer

import (
	"strings"
	"testing"
)

// A path in a slash command's arguments is not a command: "/add-dir
// /tmp/x" opens no command menu, and a command whose argument has its
// own completions (ArgList.Own, the directories of /add-dir) never does.
// Other commands get the mid-input menu in their arguments, with no row
// selected, so Enter still runs them as typed (Claude Code 2.1.341,
// COMP-15).
func TestSlashCommandArgumentAndMidInputMenu(t *testing.T) {
	m := menuModel(t)
	typeText(m, "/add-dir /tmp/hel")
	if m.MenuOpen() {
		t.Fatal("command menu opened on a path")
	}
	m.SetValue("")
	m.SetCommandArgs(func(draft string) ArgList { return ArgList{Own: strings.HasPrefix(draft, "/add-dir ")} })
	typeText(m, "/add-dir /hel")
	if m.MenuOpen() {
		t.Fatal("command menu opened on a directory argument")
	}
	m.SetValue("")
	typeText(m, "/model /hel")
	if !m.MenuOpen() {
		t.Fatal("the mid-input menu should open after a leading command")
	}
	if r := m.Do(ActionSubmit); r.Submit == nil || r.Submit.Text != "/model /hel" {
		t.Fatalf("Enter: %+v, want the command as typed", r.Submit)
	}
	m.SetValue("")
	typeText(m, "please /hel")
	if !m.MenuOpen() {
		t.Fatal("the mid-input menu should open in a prompt")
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
