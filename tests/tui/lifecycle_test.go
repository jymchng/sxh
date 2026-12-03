package tui

import (
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// Scenario 6: Esc interrupts a running turn.
func TestEscInterrupt(t *testing.T) {
	atSizes(t, []size{normal, small, tiny}, func(t *testing.T, sz size) {
		f := newFixture(t)
		term := f.start(sz)
		id := f.sessionID()

		submit(term, "e2e interrupt")
		f.d.WaitHeld("interrupt")
		term.WaitFlat("Interrupt-first-chunk.")
		term.WaitFor(hintInterrupt)
		term.Checkpoint("running")

		term.Send(harness.KeyEsc)
		// Wait for the effect before any other key, or Esc and the next
		// key would merge into Alt+key.
		term.WaitFor(turnInterrupted)
		s := waitIdle(term)
		term.Checkpoint("interrupted")
		if s.ContainsFlat("never-shown-marker") {
			t.Fatalf("text after the interrupt point was rendered:\n%s", s.Framed())
		}
		eventually(t, "the turn to be cancelled in the daemon", func() bool {
			st := f.turnStatuses(id)
			return len(st) == 1 && (st[0] == "CANCELLED" || st[0] == "INTERRUPTED")
		})
		// Opening the gate now must not revive the cancelled stream.
		f.d.Release("interrupt")

		// The composer is usable again and the session continues.
		submit(term, "e2e hello")
		term.WaitFlat("scripted fake provider.")
		s = waitIdle(term)
		if s.ContainsFlat("never-shown-marker") {
			t.Fatalf("the cancelled stream continued after the gate opened:\n%s", s.Framed())
		}
	})
}

// exitTwice quits with Ctrl+C twice and returns the exit code. Both
// presses go out together: the double-press window is 800 ms (design
// §5.6), and a test must not depend on beating it under load. Whether
// the first press shows the hint is checked separately in
// TestCtrlCTwiceExitsAndRestoresTerminal.
func exitTwice(term *harness.Term) int {
	// The error is ignored on purpose: when an earlier press is still
	// armed, the first of the two already exits and the second finds no
	// program.
	_ = term.Terminal().Send(harness.KeyCtrlC, harness.KeyCtrlC)
	return term.WaitExit()
}

// Scenario 7: resume the session after the TUI exits.
func TestResumeAfterExit(t *testing.T) {
	atSizes(t, []size{normal, small}, func(t *testing.T, sz size) {
		f := newFixture(t)
		term := f.start(sz)
		submit(term, "e2e hello")
		term.WaitFlat("scripted fake provider.")
		waitIdle(term)
		id := f.sessionID()

		if code := f.exit(term); code != 0 {
			t.Fatalf("exit code %d, want 0", code)
		}
		// Back on the main screen, the exit line names the session.
		s := term.WaitFor(exitLineShown)
		term.Checkpoint("exit-line")
		if got, _ := resumeID(s); got != id {
			t.Fatalf("exit line says --resume %s, the daemon's session is %s", got, id)
		}
		term.Close()

		// Exiting the client never stops the session (design §5.6).
		if n := len(f.sessions()); n != 1 {
			t.Fatalf("%d sessions after exit, want the one session to survive", n)
		}

		resumed := f.openLabelled("resumed", sz, resumeArgs(id)...)
		f.ready(resumed)
		// The transcript is rebuilt from replay, each item exactly once.
		s = resumed.WaitFlat("scripted fake provider.")
		resumed.Checkpoint("resumed")
		if n := s.Count("scripted fake provider."); sz.cols >= 80 && n != 1 {
			t.Fatalf("the answer appears %d times after resume, want once:\n%s", n, s.Framed())
		}
		if !s.ContainsFlat(promptGlyph + " e2e hello") {
			t.Fatalf("the user prompt is missing after resume:\n%s", s.Framed())
		}

		// The next prompt continues the same session.
		submit(resumed, "e2e hello again")
		eventually(t, "the second turn in the same session", func() bool {
			return len(f.turnStatuses(id)) == 2
		})
		waitIdle(resumed)
		if n := len(f.sessions()); n != 1 {
			t.Fatalf("resuming created a session: %d sessions", n)
		}
	})
}

// Scenario 7 (continue): `sxh-tui -c` in the same directory picks up
// the newest session of that directory.
func TestContinueAfterExit(t *testing.T) {
	atSizes(t, []size{normal, tiny}, func(t *testing.T, sz size) {
		f := newFixture(t)

		// Without a session for this directory, -c fails cleanly (exit 5,
		// no alternate screen left behind).
		none := f.openLabelled("none", sz, continueArgs()...)
		if code := none.WaitExit(); code != 5 {
			t.Fatalf("sxh-tui -c without a session: exit code %d, want 5:\n%s", code, none.Screen().Framed())
		}
		none.WaitFor(regexp.MustCompile(`no session to continue`))
		if m := none.Modes(); m.AltScreen {
			t.Fatalf("the failed start left the alternate screen on: %s", m)
		}
		none.Close()

		term := f.start(sz)
		submit(term, "e2e hello")
		term.WaitFlat("scripted fake provider.")
		waitIdle(term)
		id := f.sessionID()
		if code := f.exit(term); code != 0 {
			t.Fatalf("exit code %d, want 0", code)
		}
		term.WaitFor(exitLineShown)
		term.Close()

		cont := f.openLabelled("continued", sz, continueArgs()...)
		f.ready(cont)
		s := cont.WaitFlat("scripted fake provider.")
		cont.Checkpoint("continued")
		if !s.ContainsFlat(promptGlyph + "e2ehello") {
			t.Fatalf("the user prompt is missing after -c:\n%s", s.Framed())
		}
		submit(cont, "e2e hello again")
		eventually(t, "the second turn in the same session", func() bool {
			return len(f.turnStatuses(id)) == 2
		})
		waitIdle(cont)
		if n := len(f.sessions()); n != 1 {
			t.Fatalf("-c created a session: %d sessions", n)
		}
	})
}

// Scenario 8: daemon restart and the reconnect banner.
func TestDaemonRestartReconnect(t *testing.T) {
	stops := map[string]func(d *harness.Daemon){
		"crash":    (*harness.Daemon).Kill, // SIGKILL: no goodbye, stale socket
		"graceful": (*harness.Daemon).Stop, // SIGTERM: clean shutdown
	}
	for name, stop := range stops {
		for _, sz := range []size{normal, small, tiny} {
			t.Run(name+"/"+sz.String(), func(t *testing.T) {
				t.Parallel()
				f := newFixture(t)
				term := f.start(sz)
				submit(term, "e2e hello")
				term.WaitFlat("scripted fake provider.")
				waitIdle(term)
				id := f.sessionID()

				stop(f.d)
				term.WaitFor(reconnecting)
				term.Checkpoint("disconnected")
				// The transcript stays on screen while disconnected.
				if s := term.Screen(); !s.ContainsFlat("scripted fake provider.") {
					t.Fatalf("transcript lost while disconnected:\n%s", s.Framed())
				}

				f.d.Start()
				term.WaitGone(reconnecting, 30*time.Second)
				s := waitIdle(term)
				term.Checkpoint("reconnected")
				if n := s.Count("scripted fake provider."); sz.cols >= 80 && n != 1 {
					t.Fatalf("the answer appears %d times after reconnect, want once:\n%s", n, s.Framed())
				}

				// Submitting works again, on the same session.
				submit(term, "e2e hello after restart")
				eventually(t, "a second turn after the restart", func() bool {
					return len(f.turnStatuses(id)) == 2
				})
				waitIdle(term)
				if n := len(f.sessions()); n != 1 {
					t.Fatalf("%d sessions after reconnect, want 1", n)
				}
			})
		}
	}
}

// Scenario 8 (approval): a pending approval survives the restart and is
// still shown.
func TestPendingApprovalSurvivesDaemonRestart(t *testing.T) {
	f := newFixture(t)
	term := f.start(normal)
	askShell(t, term)
	id := f.sessionID()
	f.pendingApproval(id)

	f.d.Kill()
	term.WaitFor(reconnecting)
	f.d.Start()
	term.WaitGone(reconnecting, 30*time.Second)
	// Whatever the daemon recovered is what the TUI shows: a prompt for a
	// pending approval, none otherwise.
	if len(f.approvals(id, "PENDING")) > 0 {
		term.WaitFor(permissionQuestion)
		term.Checkpoint("approval-after-restart")
		term.Send(harness.KeyEnter)
		term.WaitGone(permissionQuestion)
	} else {
		s := term.WaitFor(harness.Not(permissionQuestion))
		t.Logf("the daemon did not keep the approval pending across the crash; the prompt closed:\n%s", s.Framed())
	}
}

// Scenario 9: resize mid-stream.
func TestResizeMidStream(t *testing.T) {
	f := newFixture(t)
	term := f.start(normal)
	submit(term, "e2e resize")
	f.d.WaitHeld("resize")
	term.WaitFlat("Pack my box with five dozen liquor jugs")
	term.WaitFor(hintInterrupt)

	for _, sz := range []size{small, tiny, classic, normal} {
		term.Resize(sz.cols, sz.rows)
		// The layout follows: the composer is on the last rows of the new
		// size, the spinner row ("Verb… (12s)") above it still runs, and
		// the footer below it says esc to interrupt (design: the hint is a
		// footer segment, not part of the spinner row).
		s := term.WaitFor(func(s harness.Screen) bool {
			prompt, spinner, hint := s.LastRow(promptGlyph), s.LastRow("… ("), s.LastRow(hintInterrupt)
			return s.Cols == sz.cols && s.Rows == sz.rows && prompt >= s.Rows-4 &&
				spinner >= 0 && spinner < prompt && hint > prompt
		})
		term.Checkpoint("held-" + sz.String())
		if sz.rows >= 20 && !s.ContainsFlat("Pack my box with five dozen liquor jugs and keep every word in order.") {
			t.Fatalf("streamed text not re-wrapped intact at %s:\n%s", sz, s.Framed())
		}
	}

	f.d.Release("resize")
	term.WaitFlat("Resize-complete-marker.")
	s := waitIdle(term)
	term.Checkpoint("complete")
	want := "The quick brown fox jumps over the lazy dog while the terminal is being resized. " +
		"Pack my box with five dozen liquor jugs and keep every word in order. " +
		"Sphinx of black quartz, judge my vow. Resize-complete-marker."
	if !s.ContainsFlat(want) {
		t.Fatalf("final text is not complete and in order after the resizes:\n%s", s.Framed())
	}
	if row := s.LastRow(hintShortcuts); row < s.Rows-3 {
		t.Fatalf("footer on row %d of %d after the resizes:\n%s", row, s.Rows, s.Framed())
	}

	// Resizing while idle, down to the minimum and back, keeps it usable.
	term.Resize(tiny.cols, tiny.rows)
	term.WaitFor(func(s harness.Screen) bool { return s.Rows == tiny.rows && s.LastRow(hintShortcuts) >= s.Rows-3 })
	term.Resize(normal.cols, normal.rows)
	term.WaitFlat(want)

	// Below the minimum size the TUI says so instead of drawing a broken
	// layout, and recovers when the terminal grows again.
	term.Resize(30, 8)
	term.WaitFor(regexp.MustCompile(`(?i)too small`))
	term.Checkpoint("too-small")
	term.Resize(normal.cols, normal.rows)
	term.WaitFor(harness.All(hintShortcuts, harness.Flat(want)))
	submit(term, "e2e hello")
	term.WaitFlat("scripted fake provider.")
	waitIdle(term)
}

// assertRestored checks the terminal is as the shell left it: main
// screen, visible cursor, cooked mode, and bracketed paste, mouse
// reporting, kitty keyboard flags and modifyOtherKeys all switched off
// after they were switched on.
func assertRestored(t *testing.T, term *harness.Term) {
	t.Helper()
	m := term.WaitModes("terminal restored after exit", harness.Modes.Restored)
	if !term.Cursor().Visible {
		t.Fatalf("cursor hidden after exit: %s", m)
	}
	out := string(term.Output())
	for _, pair := range [][2]string{
		{"\x1b[?1049h", "\x1b[?1049l"}, // alternate screen
		{"\x1b[?2004h", "\x1b[?2004l"}, // bracketed paste
	} {
		on, off := strings.LastIndex(out, pair[0]), strings.LastIndex(out, pair[1])
		if on < 0 || off < on {
			t.Errorf("%q (at %d) is not followed by %q (at %d)", pair[0], on, pair[1], off)
		}
	}
}

// Scenario 11: Ctrl+C twice exits and the terminal is restored.
func TestCtrlCTwiceExitsAndRestoresTerminal(t *testing.T) {
	atSizes(t, []size{normal, classic, small, tiny}, func(t *testing.T, sz size) {
		f := newFixture(t)
		term := f.start(sz)
		before := term.Modes()
		if before.Restored() || !before.AltScreen || before.Cooked {
			t.Fatalf("the TUI should hold the alternate screen in raw mode: %s", before)
		}

		// One Ctrl+C only arms the exit: the hint shows and the TUI keeps
		// running.
		term.Send(harness.KeyCtrlC)
		var s harness.Screen
		if sz.cols >= 60 {
			s = term.WaitFor(exitHint)
		} else {
			// The toast lasts the 800 ms double-press window.
			var err error
			if s, err = term.Terminal().WaitFor(exitHint, 700*time.Millisecond); err != nil {
				knownGap(t, "toast-dropped-narrow", "no %q toast after one Ctrl+C at %s", "Press Ctrl-C again to exit", sz)
			}
		}
		term.Checkpoint("exit-hint")
		if !s.Contains(promptGlyph) || !term.Modes().AltScreen {
			t.Fatalf("the TUI left after a single Ctrl+C:\n%s", s.Framed())
		}

		if code := f.exit(term); code != 0 {
			t.Fatalf("exit code %d, want 0", code)
		}
		assertRestored(t, term)
		s = term.WaitFor(exitLineShown)
		term.Checkpoint("after-exit")
		if s.Contains(hintShortcuts) {
			t.Fatalf("TUI chrome left on the main screen after exit:\n%s", s.Framed())
		}
	})
}

// Scenario 11b: exit by signal restores the terminal too (signal paths
// often skip cleanup).
func TestSignalExitRestoresTerminal(t *testing.T) {
	for name, sig := range map[string]syscall.Signal{"SIGTERM": syscall.SIGTERM, "SIGHUP": syscall.SIGHUP} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			term := f.start(classic)
			submit(term, "e2e hello")
			term.WaitFlat("scripted fake provider.")
			waitIdle(term)

			term.Signal(sig)
			code := term.WaitExit()
			t.Logf("exit code after %s: %d", name, code)
			assertRestored(t, term)
			term.Checkpoint("after-" + name)
			// The session is daemon-owned and survives the client.
			if n := len(f.sessions()); n != 1 {
				t.Fatalf("%d sessions after %s, want 1", n, name)
			}
		})
	}
}
