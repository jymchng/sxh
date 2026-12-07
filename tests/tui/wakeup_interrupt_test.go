package tui

import (
	"regexp"
	"testing"
	"time"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

const wakeupScript = "testdata/scripts/wakeup.json"

var wakeupRow = regexp.MustCompile(`(?m)^∷ Agent resuming /loop wakeup \([A-Z][a-z]{2} \d{1,2} \d{1,2}:\d{2}[ap]m\)`)

func wakeupFixture(t *testing.T) (*fixture, *harness.Term) {
	t.Helper()
	if !harness.FakeScriptsSupported() {
		t.Skip("this checkout's fake provider has no JSON scripts")
	}
	f := newFixture(t, harness.DaemonOptions{
		Provider: harness.FakeScript(wakeupScript),
		Rules:    []harness.Rule{harness.Allow("execute_shell"), harness.Allow("schedule_wakeup")},
	})
	return f, f.start(classic)
}

// BG-32, the owner's report of 2026-12-07: Esc on a shell call while a
// wake-up is pending. The wake-up comes due while the shell runs and is
// held; Esc interrupts the shell and cancels the wake-up with the
// notice `Pending wakeup cancelled`; no automatic turn starts after.
func TestWakeupCancelledByEsc(t *testing.T) {
	f, term := wakeupFixture(t)
	id := f.sessionID()
	submit(term, "e2e wakeup interrupt")
	term.WaitFlat("sleep 60")
	term.WaitFor(hintInterrupt)
	// The wake-up (2 s) comes due while the shell runs.
	time.Sleep(3500 * time.Millisecond)
	if s := term.Screen(); wakeupRow.MatchString(s.String()) || s.ContainsFlat("Wakeup-fired-marker") {
		t.Fatalf("the wake-up fired while the turn ran:\n%s", s.Framed())
	}
	term.Checkpoint("due-while-running")
	term.Send(harness.KeyEsc)
	term.WaitFor(turnInterrupted)
	s := term.WaitFlat("Pending wakeup cancelled")
	term.Checkpoint("interrupted")
	// On the notifications row, right above the composer's top rule.
	if row, prompt := s.LastRow("Pending wakeup cancelled"), s.LastRow("❯"); row != prompt-2 {
		t.Errorf("notice on row %d, prompt on row %d:\n%s", row, prompt, s.Framed())
	}
	waitIdle(term)
	// Nothing comes back by itself.
	time.Sleep(2500 * time.Millisecond)
	s = term.Screen()
	for _, not := range []string{"Wakeup-fired-marker", "resuming /loop wakeup", "Scheduled wake-up", "ScheduleWakeup", "prc_e2e", "Wakeup-never-shown-marker"} {
		if s.ContainsFlat(not) {
			t.Fatalf("%q on screen after the interrupt:\n%s", not, s.Framed())
		}
	}
	if st := f.turnStatuses(id); len(st) != 1 {
		t.Fatalf("turns after the interrupt: %v, want the interrupted one only", st)
	}
}

// A wake-up on the idle session starts its turn under Claude Code's row
// `∷ … resuming /loop wakeup (Dec 7 10:34am)`; neither the tool call nor
// the prompt the model wrote for itself is drawn.
func TestWakeupTurnRow(t *testing.T) {
	_, term := wakeupFixture(t)
	submit(term, "e2e wakeup fire")
	term.WaitFlat("Wakeup-set-marker.")
	term.WaitFlat("Wakeup-fired-marker.")
	s := waitIdle(term)
	term.Checkpoint("wakeup-turn")
	if !wakeupRow.MatchString(s.String()) {
		t.Fatalf("wake-up row missing:\n%s", s.Framed())
	}
	for _, not := range []string{"Scheduled wake-up", "ScheduleWakeup", "prc_e2e", "scheduled wake-up you set earlier"} {
		if s.ContainsFlat(not) {
			t.Fatalf("%q on screen:\n%s", not, s.Framed())
		}
	}
}

// Esc on the idle session with an empty composer cancels the pending
// wake-up.
func TestWakeupCancelledByEscWhenIdle(t *testing.T) {
	f, term := wakeupFixture(t)
	id := f.sessionID()
	submit(term, "e2e wakeup idle")
	term.WaitFlat("Wakeup-later-marker.")
	waitIdle(term)
	time.Sleep(1200 * time.Millisecond) // not a repeat of an earlier key
	term.Send(harness.KeyEsc)
	term.WaitFlat("Pending wakeup cancelled")
	term.Checkpoint("idle-cancelled")
	if st := f.turnStatuses(id); len(st) != 1 {
		t.Fatalf("turns: %v", st)
	}
}
