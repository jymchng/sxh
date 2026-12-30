package app

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

func lastRow(screen string) string {
	rows := strings.Split(strings.TrimRight(ansi.Strip(screen), "\n "), "\n")
	return strings.TrimSpace(rows[len(rows)-1])
}

// Claude Code 2.1.358, live (OWN-122): Ctrl+C on an open dialog puts
// "ctrl+c again to close" in place of its key row for 800 ms; a second
// press in that time closes it, a later one only shows the row again.
// Ctrl+D does the same with its own name. sxh armed its exit instead,
// unseen, and a second press left the program.
func TestCtrlCTwiceClosesADialog(t *testing.T) {
	for _, key := range []string{"ctrl+c", "ctrl+d"} {
		f := newFixture(t, daemonlink.RoleApprover)
		f.command("/help")
		if f.topID() != "help" {
			t.Fatalf("help not open: %q", f.topID())
		}
		before := lastRow(f.screen())
		if !strings.Contains(before, "esc to close") {
			t.Fatalf("key row: %q", before)
		}
		f.key(key)
		if got := lastRow(f.screen()); got != key+" again to close" {
			t.Fatalf("%s: row %q", key, got)
		}
		f.advance(790 * time.Millisecond)
		if got := lastRow(f.screen()); got != key+" again to close" {
			t.Fatalf("%s: row gone before 800 ms: %q", key, got)
		}
		f.advance(20 * time.Millisecond)
		if got := lastRow(f.screen()); got != before {
			t.Fatalf("%s: row after 800 ms: %q", key, got)
		}
		f.key(key) // too late: armed again
		if f.topID() != "help" || f.m.quiting {
			t.Fatalf("%s: a late second press closed the dialog (top %q, quit %v)", key, f.topID(), f.m.quiting)
		}
		f.advance(300 * time.Millisecond)
		f.key(key)
		if f.topID() == "help" || f.m.quiting {
			t.Fatalf("%s: second press: top %q, quit %v", key, f.topID(), f.m.quiting)
		}
		// The dialog is gone: the next press is the prompt's.
		f.key(key)
		if !strings.Contains(f.screen(), key+" again to exit") {
			t.Fatalf("%s: no exit row after the dialog closed:\n%s", key, f.screen())
		}
	}
}

// The other key does not close: Ctrl+C then Ctrl+D shows Ctrl+D's row.
func TestCtrlCThenCtrlDOnADialog(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.command("/help")
	f.key("ctrl+c")
	f.advance(100 * time.Millisecond)
	f.key("ctrl+d")
	if got := lastRow(f.screen()); got != "ctrl+d again to close" || f.topID() != "help" {
		t.Fatalf("row %q, top %q", got, f.topID())
	}
}

// A permission prompt is a dialog like the others (Claude Code 2.1.358,
// live): the first Ctrl+C reads "ctrl+c again to cancel" and decides
// nothing; the second does what Esc does. sxh stopped the turn at the
// first press.
func TestCtrlCTwiceCancelsAPermissionPrompt(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.turnStarted("turn-1", "go")
	perm := f.ev("permission.requested", map[string]any{"approval_id": "ap-1", "turn_id": "turn-1", "tool": "Bash", "operation": "execute", "state": "PENDING", "expires_at": f.clock.Now().Add(10 * time.Minute).UnixNano()})
	f.emit(perm)
	f.mustContain("tab to amend · esc to cancel")
	calls := len(f.link.Calls())
	f.key("ctrl+c")
	if got := lastRow(f.screen()); got != "ctrl+c again to cancel" {
		t.Fatalf("row %q", got)
	}
	if n := len(f.link.Calls()); n != calls {
		t.Fatalf("the first press called the daemon: %+v", f.link.Calls()[calls:])
	}
	f.advance(200 * time.Millisecond)
	f.key("ctrl+c")
	dec := f.link.CallsTo("permission.decide")
	if len(dec) != 1 || dec[0].Args[0] != "ap-1" || dec[0].Args[1].(daemonlink.Decision).Approve {
		t.Fatalf("decide calls = %+v", dec)
	}
}

// Settings' search field (Claude Code 2.1.358, live): "esc to go back"
// with the field empty and "esc to clear" with text in it both read
// "ctrl+c again to close", and the second press closes Settings whole.
// The model picker reads "esc to cancel" and "ctrl+c again to close".
func TestCtrlCTwiceClosesSettingsFromItsSearchField(t *testing.T) {
	for _, typed := range []string{"", "the"} {
		f := plainCfg(t)
		f.command("/config")
		f.typeText(typed)
		want := "esc to go back"
		if typed != "" {
			want = "esc to clear"
		}
		if got := lastRow(f.screen()); !strings.Contains(got, want) {
			t.Fatalf("%q: key row %q", typed, got)
		}
		f.key("ctrl+c")
		if got := lastRow(f.screen()); got != "ctrl+c again to close" {
			t.Fatalf("%q: row %q", typed, got)
		}
		f.key("ctrl+c")
		if id := f.topID(); id != "" {
			t.Fatalf("%q: still open: %q\n%s", typed, id, f.screen())
		}
	}
}

func TestCtrlCOnTheModelPickerReadsClose(t *testing.T) {
	f := cfgFixture(t, nil, withRecords(familyModels), append([]string{"model_switch", "turn_effort", "model_default_effort"}, recFeatures...)...)
	f.command("/model")
	if got := lastRow(f.screen()); !strings.Contains(got, "esc to cancel") {
		t.Fatalf("key row %q (top %q)", got, f.topID())
	}
	f.key("ctrl+c")
	if got := lastRow(f.screen()); got != "ctrl+c again to close" {
		t.Fatalf("row %q, top %T\n%s", got, f.m.dlg.Top(), f.screen())
	}
}

// Transcript mode (Claude Code 2.1.358, live): one Ctrl+C leaves it,
// and nothing is armed. sxh showed "ctrl+c again to exit" and stayed.
func TestCtrlCLeavesTranscriptMode(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	conversation(f, 2)
	f.key("ctrl+o")
	if !f.m.inTranscriptMode() {
		t.Fatal("ctrl+o opens transcript mode")
	}
	f.key("ctrl+c")
	if f.m.inTranscriptMode() || strings.Contains(f.screen(), "again to exit") {
		t.Fatalf("after ctrl+c:\n%s", f.screen())
	}
}

// The trust question at the start (Claude Code 2.1.358, live): the
// first Ctrl+C or Ctrl+D reads "ctrl+c again to exit" in place of the
// key row and the second ends the launch with status 1; "No, exit"
// ends it with 1 and Esc with 0. sxh left at the first Ctrl+C, with 0
// for all.
func TestTrustQuestionCtrlCAndStatus(t *testing.T) {
	newModel := func() *trustModel {
		return &trustModel{o: TrustOptions{Term: term.Caps{Glyphs: term.Unicode}, Theme: theme.Default(), Keys: keymap.Default()},
			d: dialogs.NewTrust(dialogs.TrustInfo{Path: "/w/calc", Required: true}, ""), w: 80, h: 24}
	}
	run := func(m *trustModel, cmd tea.Cmd) {
		for cmd != nil {
			msg := cmd()
			if _, ok := msg.(tea.QuitMsg); ok {
				return
			}
			_, cmd = m.Update(msg)
		}
	}
	for _, key := range []string{"ctrl+c", "ctrl+d"} {
		m := newModel()
		if got := lastRow(m.View().Content); got != "enter to confirm · esc to cancel" {
			t.Fatalf("key row %q", got)
		}
		m.Update(keyMsg(key))
		if got := lastRow(m.View().Content); got != key+" again to exit" || m.done {
			t.Fatalf("%s: row %q, done %v", key, got, m.done)
		}
		m.Update(trustAgainOverMsg{at: m.againAt})
		if got := lastRow(m.View().Content); got != "enter to confirm · esc to cancel" {
			t.Fatalf("%s: row after the window %q", key, got)
		}
		m.Update(keyMsg(key))
		m.Update(keyMsg(key))
		if !m.done || m.trusted || m.status != 1 {
			t.Fatalf("%s twice: done %v trusted %v status %d", key, m.done, m.trusted, m.status)
		}
	}
	m := newModel()
	_, cmd := m.Update(keyMsg("enter")) // No, exit
	run(m, cmd)
	if !m.done || m.trusted || m.status != 1 {
		t.Fatalf("No, exit: done %v trusted %v status %d", m.done, m.trusted, m.status)
	}
	m = newModel()
	_, cmd = m.Update(keyMsg("esc"))
	run(m, cmd)
	if !m.done || m.trusted || m.status != 0 {
		t.Fatalf("esc: done %v trusted %v status %d", m.done, m.trusted, m.status)
	}
}

// Claude Code 2.1.358, live (OWN-122): the detailed transcript's footer
// keeps `verbose` at its right while the effort notice is due; sxh put
// the notice there.
func TestTranscriptFooterKeepsVerboseOverTheEffortNotice(t *testing.T) {
	f := modelFixture(t)
	f.advance(0)
	if got := f.toastText(); got != "● high · /effort" {
		t.Fatalf("start notice %q", got)
	}
	f.key("ctrl+o")
	foot := lastRow(f.screen())
	if !strings.HasSuffix(foot, "verbose") || strings.Contains(foot, "/effort") {
		t.Fatalf("footer %q", foot)
	}
}

// Claude Code 2.1.358, live (OWN-122), the detailed transcript: one
// empty row stays above the footer's rule, a scrolled view shows no
// `Jump to bottom` label, the search field starts with `⌕ `, a search
// opens on its last match, and Esc leaves at once with a kept search.
func TestTranscriptModeRowsAndSearch(t *testing.T) {
	searchTakes(t, 0)
	f := newFixture(t, daemonlink.RoleApprover)
	conversation(f, 12)
	f.screen()
	f.key("ctrl+o")
	rows := strings.Split(f.screen(), "\n")
	n := len(rows)
	if !strings.HasPrefix(rows[n-2], "───") || strings.TrimSpace(rows[n-3]) != "" || strings.TrimSpace(rows[n-4]) == "" {
		t.Fatalf("one empty row above the rule:\n%s", f.screen())
	}
	f.key("pgup")
	if s := f.screen(); strings.Contains(s, "Jump to bottom") {
		t.Fatalf("a scrolled detailed transcript has no label:\n%s", s)
	}
	f.key("/")
	f.mustContain("  ⌕ Search transcript…")
	f.typeText("second")
	f.mustContain("  ⌕ second ")
	f.mustContain("12 of 12 · enter to keep · esc to cancel")
	f.key("enter")
	f.key("n")
	if cur, total := f.m.tr.Matches(); cur != 1 || total != 12 {
		t.Fatalf("n from the last match: %d of %d", cur, total)
	}
	f.key("esc")
	if f.m.inTranscriptMode() {
		t.Fatal("esc leaves the detailed transcript with a kept search")
	}
}
