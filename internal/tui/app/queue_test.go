package app

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// A prompt typed before the first connection waits in the local queue and
// is sent on the first transition to connected, not only on a reconnect.
func TestQueueDrainsOnFirstConnect(t *testing.T) {
	f := newFixtureWith(t, fixtureOpts{noConnect: true})
	f.typeText("hello before connect")
	f.key("enter")
	if n := len(f.link.CallsTo("turn.submit")); n != 0 {
		t.Fatalf("submitted while connecting: %d", n)
	}
	if scr := f.screen(); !strings.Contains(scr, "Queued") {
		t.Fatalf("prompt not shown as queued:\n%s", scr)
	}
	f.send(daemonlink.ConnMsg{SessionID: "ses-1", State: state.ConnConnected})
	calls := f.link.CallsTo("turn.submit")
	if len(calls) != 1 || calls[0].Args[1] != "hello before connect" {
		t.Fatalf("turn.submit after first connect = %+v", calls)
	}
}

// `sxh-tui "<prompt>"` (LAUNCH-01): the launch prompt waits for the
// connection and is submitted exactly once, also after a reconnect.
func TestLaunchPromptSubmittedAfterAttach(t *testing.T) {
	f := newFixtureWith(t, fixtureOpts{noConnect: true, opts: func(o *Options) { o.Prompt = "  e2e hello  " }})
	if n := len(f.link.CallsTo("turn.submit")); n != 0 {
		t.Fatalf("submitted before the connection: %d", n)
	}
	f.send(daemonlink.ConnMsg{SessionID: "ses-1", State: state.ConnConnected})
	calls := f.link.CallsTo("turn.submit")
	if len(calls) != 1 || calls[0].Args[1] != "e2e hello" {
		t.Fatalf("launch prompt submit = %+v", calls)
	}
	f.send(daemonlink.ConnMsg{SessionID: "ses-1", State: state.ConnReconnecting})
	f.send(daemonlink.ConnMsg{SessionID: "ses-1", State: state.ConnConnected})
	if n := len(f.link.CallsTo("turn.submit")); n != 1 {
		t.Fatalf("launch prompt sent %d times", n)
	}
	// It is in history like a typed prompt.
	f.key("up")
	if v := f.m.comp.Value(); v != "e2e hello" {
		t.Fatalf("history after launch prompt = %q", v)
	}
	// Observers cannot submit: the launch prompt is dropped.
	o := newFixtureWith(t, fixtureOpts{role: daemonlink.RoleObserver, opts: func(o *Options) { o.Prompt = "x" }})
	if n := len(o.link.CallsTo("turn.submit")); n != 0 {
		t.Fatalf("observer submitted the launch prompt")
	}
}

// While a turn runs the footer says `esc to interrupt` and never the idle
// `? for shortcuts` hint (COMP-35).
func TestFooterWhileBusy(t *testing.T) {
	f := newFixtureWith(t, fixtureOpts{})
	if foot := lastLine(f.screen()); !strings.Contains(foot, "? for shortcuts") {
		t.Fatalf("idle footer = %q", foot)
	}
	f.turnStarted("turn-1", "work")
	scr := f.screen()
	if foot := lastLine(scr); !strings.Contains(foot, "esc to interrupt") || strings.Contains(scr, "? for shortcuts") {
		t.Fatalf("busy footer = %q:\n%s", foot, scr)
	}
	if strings.Contains(scr, "· esc to interrupt)") {
		t.Fatalf("interrupt hint duplicated in the spinner row:\n%s", scr)
	}
	// Observers cannot interrupt: no hint.
	o := newFixtureWith(t, fixtureOpts{role: daemonlink.RoleObserver})
	o.turnStarted("turn-1", "work")
	if strings.Contains(o.screen(), "esc to interrupt") {
		t.Fatalf("observer sees the interrupt hint:\n%s", o.screen())
	}
}
