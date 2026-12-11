package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// /help as Claude Code 2.1.337 (docs/cc-parity/commands-audit.md, /help).

// `/help <command>` keeps the command's usage as a display-only record:
// "/name <hint>", the description, "Also: /alias" and the docs line.
func TestHelpCommandUsageRecord(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(nil), append(recFeatures, "local_command_display_only")...)
	f.command("/help quit")
	want := "/exit\nExit the REPL\nAlso: /quit\nDocs: https://github.com/jymchng/sxh/blob/main/docs/tui/README.md"
	var p recParams
	lastParams(t, f.link, "session.record_local_command", &p)
	if p.Command != "help" || p.Args != "quit" || p.Display != "displayOnly" || !strings.HasPrefix(p.out(), "/exit") {
		t.Fatalf("record %+v %q", p, p.out())
	}
	if !strings.Contains(p.out(), "\nAlso: /quit\nDocs: ") {
		t.Fatalf("usage %q; want like %q", p.out(), want)
	}
	if f.topID() == "help" {
		t.Fatal("/help <command> opened the dialog")
	}
	// An unknown name opens the dialog.
	f.command("/help nosuchcommand")
	if f.topID() != "help" {
		t.Fatalf("top %q", f.topID())
	}
}

// The Commands tab opens in search mode: typing filters by name, rows
// are "/name  description", no match reads `No commands match "<q>"`,
// Esc clears the query first. The Custom tab without commands shows
// Claude Code's empty text.
func TestHelpCommandsTabSearch(t *testing.T) {
	f := newTUI4Fixture(t, nil)
	f.send(tea.WindowSizeMsg{Width: 100, Height: 40})
	f.command("/help")
	f.mustContain("sxh understands your codebase, makes edits with your permission, and runs commands — right from", "Shortcuts", "For more help: ")
	if strings.Contains(f.screen(), "New here?") {
		t.Fatalf("the /powerup line shows below 44 rows:\n%s", f.screen())
	}
	f.key("right")
	// Claude Code 2.1.341: the tabs keep the focus until ↓ moves it to
	// the search line.
	f.mustContain("⌕ type to search", "↓ to navigate · ←/→ to switch · esc to close")
	f.key("down")
	f.mustContain("esc to go back")
	f.typeText("exi")
	s := f.screen()
	if !strings.Contains(s, "/exit") || strings.Contains(s, "/model ") {
		t.Fatalf("filter:\n%s", s)
	}
	f.mustContain("esc to clear")
	f.typeText("zzz")
	f.mustContain(`No commands match "exizzz"`)
	f.key("esc")
	if f.topID() != "help" || strings.Contains(f.screen(), "exizzz") {
		t.Fatalf("esc did not clear:\n%s", f.screen())
	}
	f.key("right")
	f.mustContain("No custom commands yet", "Add a command as a SKILL.md file in .sxh/skills/<name>/")
	f.key("esc")
	if f.topID() == "help" {
		t.Fatal("esc did not close")
	}
}

// With at least 44 rows the General tab shows the /powerup line and the
// footer the /feedback line.
func TestHelpTallLines(t *testing.T) {
	f := newTUI4Fixture(t, nil)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 50})
	f.command("/help")
	f.mustContain("New here? Run /powerup to learn the features most people miss.",
		"Something else? Use /feedback to report bugs or request features.")
}
