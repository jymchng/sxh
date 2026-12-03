package app

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// Side-by-side 2026-12-03 B2 / CMD-49: an unknown /command answers with
// Claude Code's `● Unknown command: /x` line, visible on the screen
// (the old footer toast was hidden by the suggestion row), leaves the
// composer empty and makes no daemon call.
func TestUnknownCommandNotice(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	before := len(f.link.Calls())
	f.typeText("/nosuchcommand")
	if !strings.Contains(f.screen(), `No commands match "/nosuchcommand"`) {
		t.Fatalf("no live hint while typing:\n%s", f.screen())
	}
	f.key("enter")
	scr := f.screen()
	if !strings.Contains(scr, "● Unknown command: /nosuchcommand\n") {
		t.Fatalf("no `● Unknown command` line:\n%s", scr)
	}
	if !f.m.comp.Empty() || strings.Contains(scr, "No commands match") {
		t.Fatalf("the composer keeps the command:\n%s", scr)
	}
	if calls := f.link.Calls()[before:]; len(calls) != 0 {
		t.Fatalf("an unknown command reached the daemon: %v", methodNames(f.link)[before:])
	}
	// A second Enter changes nothing and still shows the line.
	f.key("enter")
	if !strings.Contains(f.screen(), "● Unknown command: /nosuchcommand") {
		t.Fatalf("the notice went away on Enter:\n%s", f.screen())
	}
	// Up recalls the text.
	f.key("up")
	if got := f.m.comp.Value(); got != "/nosuchcommand" {
		t.Fatalf("Up recalled %q", got)
	}
}

// Claude Code's suggestion wording: `Unknown command: /x. Did you mean /y?`.
func TestUnknownCommandSuggestion(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.typeText("/hlep")
	f.m.comp.CloseMenu()
	f.key("enter")
	if !strings.Contains(f.screen(), "● Unknown command: /hlep. Did you mean /help?") {
		t.Fatalf("no suggestion:\n%s", f.screen())
	}
}

// Side-by-side 2026-12-03 B6 / COMP-08, COMP-33: the double-press window
// is Claude Code's 800 ms for Esc, Ctrl+C and Ctrl+D alike, the hint is
// visible for exactly that long, and other messages arriving in between
// (frames, events) do not shorten it.
func TestDoublePressWindow(t *testing.T) {
	if doublePress != 800*time.Millisecond {
		t.Fatalf("doublePress = %v, Claude Code 2.1.335 uses 800 ms", doublePress)
	}
	for _, tc := range []struct{ key, hint string }{
		{"ctrl+c", "Press Ctrl-C again to exit"},
		{"ctrl+d", "Press Ctrl-D again to exit"},
	} {
		// A second press after the window only re-arms.
		f := newFixture(t, daemonlink.RoleApprover)
		f.key(tc.key)
		f.advance(790 * time.Millisecond)
		if !strings.Contains(f.screen(), tc.hint) {
			t.Fatalf("%s: hint gone before 800 ms:\n%s", tc.key, f.screen())
		}
		f.advance(20 * time.Millisecond)
		if strings.Contains(f.screen(), tc.hint) {
			t.Fatalf("%s: hint still shown after 800 ms:\n%s", tc.key, f.screen())
		}
		f.key(tc.key)
		if f.m.quiting {
			t.Fatalf("%s: a press after the window exited", tc.key)
		}
		// A second press 600 ms later exits (detaches).
		f.advance(600 * time.Millisecond)
		f.key(tc.key)
		if !f.m.quiting {
			t.Fatalf("%s: a second press after 600 ms did not exit", tc.key)
		}
	}

	f := newFixture(t, daemonlink.RoleApprover)
	f.typeText("draft")
	f.key("esc")
	f.advance(600 * time.Millisecond)
	if !strings.Contains(f.screen(), "esc again to clear") {
		t.Fatalf("esc hint gone after 600 ms:\n%s", f.screen())
	}
	f.key("esc")
	if !f.m.comp.Empty() {
		t.Fatalf("Esc Esc 600 ms apart did not clear: %q", f.m.comp.Value())
	}
	f.typeText("draft")
	f.key("esc")
	f.advance(900 * time.Millisecond)
	f.key("esc")
	if f.m.comp.Value() != "draft" {
		t.Fatalf("Esc Esc 900 ms apart cleared the draft")
	}
}

// CMD-03, LAUNCH-13: /exit and /quit quit the TUI (the session is only
// detached: Run sends session.detach after the program ends).
func TestExitAndQuitCommands(t *testing.T) {
	for _, cmd := range []string{"/exit", "/quit"} {
		f := newFixture(t, daemonlink.RoleApprover)
		f.typeText(cmd)
		f.m.comp.CloseMenu()
		f.key("enter")
		if !f.m.quiting {
			t.Fatalf("%s did not quit", cmd)
		}
		if n := len(f.link.CallsTo("session.cancel")) + len(f.link.CallsTo("turn.cancel")); n != 0 {
			t.Fatalf("%s stopped work (%d calls)", cmd, n)
		}
	}
}

// COMP-33, LAUNCH-13: Ctrl+D on an empty composer arms the exit and a
// second press quits; with text it deletes the character under the
// cursor and never arms the exit.
func TestCtrlDRouting(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.typeText("abc")
	f.key("left")
	f.key("ctrl+d")
	if got := f.m.comp.Value(); got != "ab" || strings.Contains(f.screen(), "Press Ctrl-D again to exit") {
		t.Fatalf("ctrl+d with text: draft %q\n%s", got, f.screen())
	}
	f.key("ctrl+d") // at the end of the draft: nothing to delete, no exit
	if f.m.quiting || f.m.comp.Value() != "ab" {
		t.Fatalf("ctrl+d at the end: quitting %v draft %q", f.m.quiting, f.m.comp.Value())
	}

	f = newFixture(t, daemonlink.RoleApprover)
	f.key("ctrl+d")
	if !strings.Contains(f.screen(), "Press Ctrl-D again to exit") || f.m.quiting {
		t.Fatalf("first ctrl+d:\n%s", f.screen())
	}
	f.advance(300 * time.Millisecond)
	f.key("ctrl+d")
	if !f.m.quiting {
		t.Fatal("ctrl+d twice did not quit")
	}
}

// LAUNCH-14: the exit information counts the background work that
// keeps running in sxh-daemon.
func TestExitInfoCountsBackgroundWork(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	runningTurn(f)
	f.emit(f.ev("process.started", map[string]any{"process_id": "prc_1", "session_id": "ses-1", "command": "make slow", "call_id": "c1", "started_by": "agent", "pid": 4242}))
	f.emit(f.ev("subagent.started", map[string]any{"child_session_id": "ses-c1", "call_id": "c3", "turn_id": "turn-1", "description": "Inspect", "subagent_type": "Explore", "background": true, "depth": 1, "run": 1}))
	info := f.m.Exit()
	if info.SessionID != "ses-1" || !info.Active || info.Shells != 1 || info.Agents != 1 || info.Monitors != 0 {
		t.Fatalf("exit info %+v", info)
	}
}

// An expired toast does not keep the frame clock running (it re-armed
// a frame every 50 ms at idle: found while timing B6).
func TestExpiredToastStopsFrames(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	var next time.Duration
	sched := func(d time.Duration, _ func(time.Time) tea.Msg) tea.Cmd { next = d; return nil }
	f.typeText("draft")
	f.key("esc")
	f.m.ticker = anim.Ticker{Schedule: sched}
	if f.m.arm(); next != doublePress {
		t.Fatalf("the hint arms a frame in %v, want %v", next, doublePress)
	}
	f.advance(time.Second)
	f.m.ticker = anim.Ticker{Schedule: sched}
	if f.m.arm(); f.m.ticker.Pending() && next <= time.Second {
		t.Fatalf("a frame is armed %v ahead at idle after the hint expired", next)
	}
}
