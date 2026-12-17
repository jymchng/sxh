package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// askShell submits the prompt whose script calls Bash (an "ask"
// tool) and waits for the permission prompt.
func askShell(t *testing.T, term *harness.Term) harness.Screen {
	t.Helper()
	submit(term, "e2e shell")
	term.WaitFor(permissionQuestion)
	s := term.WaitFor(harness.All(optionYes, optionNo))
	// The prompt shows what would run.
	if !s.ContainsFlat("echo sxh-e2e-shell-ok") {
		t.Fatalf("permission prompt does not show the command:\n%s", s.Framed())
	}
	return s
}

// Scenario 3a: a tool row with an approval prompt, approved.
func TestToolApprovalApprove(t *testing.T) {
	atSizes(t, allSizes, func(t *testing.T, sz size) {
		f := newFixture(t)
		term := f.start(sz)
		askShell(t, term)
		term.Checkpoint("permission-prompt")
		id := f.sessionID()
		f.pendingApproval(id)

		// "1. Yes" is preselected: Enter approves.
		term.Send(harness.KeyEnter)
		term.WaitFlat("Approved-follow-up-marker.")
		s := waitIdle(term)
		term.Checkpoint("approved")

		if s.Contains(permissionQuestion) {
			t.Fatalf("permission prompt still open after approval:\n%s", s.Framed())
		}
		// At the smallest size the tool row may have scrolled away; the
		// follow-up text above proves the tool ran.
		if sz.rows >= 20 {
			// The finished command folds into a group (REND-24); transcript
			// mode (ctrl+o) shows the call and its output.
			if !s.Contains("Ran 1 shell command") {
				t.Errorf("no shell command group:\n%s", s.Framed())
			}
			term.Send(harness.Ctrl('o'))
			// Wait for the expanded row itself: the answer above already
			// holds the marker text.
			term.WaitFor(func(s harness.Screen) bool { return shellToolRow.MatchString(s.String()) })
			s = term.WaitStable(300 * time.Millisecond)
			term.Checkpoint("approved-expanded")
			if !shellToolRow.MatchString(s.String()) || !s.Contains(resultGlyph) {
				t.Errorf("no shell tool row with a result line:\n%s", s.Framed())
			}
			// The command's output is shown under the tool row (the
			// command line itself also contains the text, hence two).
			if s.Count("sxh-e2e-shell-ok") < 2 {
				t.Errorf("tool output not shown:\n%s", s.Framed())
			}
		}
		f.waitApprovalState(id, "APPROVED")
		eventually(t, "the turn to complete", func() bool {
			st := f.turnStatuses(id)
			return len(st) == 1 && st[0] == "COMPLETED"
		})
	})
}

// Scenario 3a': "Yes, and don't ask again for: …" (Claude Code's second
// answer of a shell prompt) writes the rule to the project's
// .sxh/settings.local.json, and the same command then runs without a
// prompt.
func TestToolApprovalDontAskAgain(t *testing.T) {
	atSizes(t, []size{normal}, func(t *testing.T, sz size) {
		f := newFixture(t)
		// The local settings file counts in a trusted folder only, and
		// the answer is offered only where it would count.
		f.do("workspace.trust.set", map[string]any{"path": f.workspace, "trusted": true})
		term := f.start(sz)
		askShell(t, term)
		id := f.sessionID()
		f.pendingApproval(id)

		term.Send(harness.KeyDown)
		term.WaitFor(regexp.MustCompile(`❯ 2\. Yes, and don.t ask again for: env echo`))
		term.Checkpoint("dont-ask-again")
		term.Send(harness.KeyEnter)
		term.WaitFlat("Approved-follow-up-marker.")
		waitIdle(term)
		f.waitApprovalState(id, "APPROVED")

		local := filepath.Join(f.workspace, ".sxh", "settings.local.json")
		eventually(t, "the rule in "+local, func() bool {
			b, err := os.ReadFile(local)
			return err == nil && strings.Contains(string(b), `"Bash(env echo`)
		})

		// The same command again: no prompt, the turn completes.
		submit(term, "e2e shell")
		eventually(t, "the second turn to complete without a prompt", func() bool {
			st := f.turnStatuses(id)
			return len(st) == 2 && st[1] == "COMPLETED"
		})
		if n := len(f.approvals(id, "")); n != 1 {
			t.Fatalf("approval requests = %d, want the first one only", n)
		}
		if s := waitIdle(term); s.Contains(permissionQuestion) {
			t.Fatalf("the command asked again:\n%s", s.Framed())
		}
	})
}

// selectNo moves the focus down to the "No" option. The daemon's grant
// options ("Yes, and don't ask again …", BE-A grant_options) come
// between "1. Yes" and "No", so their number depends on the request.
func selectNo(t *testing.T, term *harness.Term) {
	t.Helper()
	for n := 2; n <= 9; n++ {
		term.Send(harness.KeyDown)
		s := term.WaitFor(regexp.MustCompile(fmt.Sprintf(`❯ %d\.`, n)))
		if regexp.MustCompile(fmt.Sprintf(`❯ %d\. No`, n)).MatchString(s.String()) {
			return
		}
	}
	t.Fatalf("no \"No\" option in the permission prompt:\n%s", term.Screen().Framed())
}

// askDeny submits the prompt whose script calls Bash for the
// deny scenarios and waits for the permission prompt.
func askDeny(t *testing.T, term *harness.Term) {
	t.Helper()
	submit(term, "e2e deny")
	term.WaitFor(harness.All(permissionQuestion, optionYes, optionNo))
	term.WaitFlat("echo sxh-e2e-deny-ok")
}

// Scenario 3b: the approval prompt, denied. "No" without a note denies
// the call and interrupts the turn (Claude Code's "No, and tell Claude
// what to do differently"); "No" with a note (Tab) denies it and lets
// the model continue with the note.
func TestToolApprovalDeny(t *testing.T) {
	atSizes(t, []size{normal, small, tiny}, func(t *testing.T, sz size) {
		f := newFixture(t)
		term := f.start(sz)
		askDeny(t, term)
		id := f.sessionID()
		f.pendingApproval(id)

		// Move to "No" and confirm.
		selectNo(t, term)
		term.Checkpoint("no-selected")
		term.Send(harness.KeyEnter)

		// The tool row says it did not run and the turn is cancelled; the
		// scripted follow-up is parked on a gate, so the cancel always
		// wins and the model never answers.
		term.WaitFor(toolRejected)
		f.waitApprovalState(id, "DENIED")
		eventually(t, "the turn to be cancelled in the daemon", func() bool {
			st := f.turnStatuses(id)
			return len(st) == 1 && (st[0] == "CANCELLED" || st[0] == "INTERRUPTED")
		})
		s := waitIdle(term)
		// "⎿  Interrupted · What should sxh do instead?" closes the
		// turn (design §2.3).
		s = term.WaitFor(turnInterrupted)
		term.Checkpoint("denied")
		// As Claude Code 2.1.337 (BG-32, W10): the call did not run and
		// reads as interrupted, under the group row with its command;
		// no rejected row and no notice row.
		for _, want := range []string{"Did not run 1 call", "⎿ $ env echo sxh-e2e-deny-ok", "⎿ Interrupted · What should sxh do instead?"} {
			if !s.ContainsFlat(want) {
				t.Errorf("row %q missing after a plain denial:\n%s", want, s.Framed())
			}
		}
		if s.ContainsFlat("rejected") || s.Contains("∷") || s.Count("Interrupted") != 1 {
			t.Errorf("rows besides the interrupted call after a plain denial:\n%s", s.Framed())
		}
		// Opening the gate now must not revive the cancelled turn.
		f.d.Release("deny-follow-up")
		if s := term.WaitStable(); s.ContainsFlat("Denied-without-note-chunk") || s.ContainsFlat("Deny-rule-approved-marker") {
			t.Fatalf("the model continued after a plain denial:\n%s", s.Framed())
		}
		// Nothing ran: the command's output is only in the command line.
		if n := s.Count("sxh-e2e-deny-ok"); n > 1 {
			t.Errorf("the denied command's output is on screen (%d occurrences):\n%s", n, s.Framed())
		}
	})
}

// Scenario 3b (amend): "No" with a note tells the model what to do
// instead; the turn continues.
func TestToolApprovalDenyWithNote(t *testing.T) {
	atSizes(t, []size{normal, small}, func(t *testing.T, sz size) {
		f := newFixture(t)
		term := f.start(sz)
		askDeny(t, term)
		id := f.sessionID()
		f.pendingApproval(id)

		selectNo(t, term)
		// Tab opens the feedback field on the selected option.
		term.Send(harness.KeyTab)
		term.WaitFor(regexp.MustCompile(`No, `))
		term.Type("deny-note-marker")
		term.WaitFor("deny-note-marker")
		term.Checkpoint("note-typed")
		term.Send(harness.KeyEnter)

		// The note reached the model (the script's guard matches it in the
		// tool result) and the turn completes normally.
		term.WaitFlat("Note-follow-up-marker.")
		s := waitIdle(term)
		term.Checkpoint("denied-with-note")
		if !toolRejected.MatchString(s.String()) {
			t.Errorf("the tool row does not say it was not run:\n%s", s.Framed())
		}
		// As Claude Code 2.1.337 (BG-32, W10): the group row, the
		// command, `Not run · rejected`; the note went to the model and
		// is not on the row.
		for _, want := range []string{"Did not run 1 call", "⎿ $ env echo sxh-e2e-deny-ok", "⎿ Not run · rejected"} {
			if !s.ContainsFlat(want) {
				t.Errorf("row %q missing after a denial with a note:\n%s", want, s.Framed())
			}
		}
		if s.ContainsFlat("rejected · deny-note-marker") {
			t.Errorf("the note is on the rejected row:\n%s", s.Framed())
		}
		if turnInterrupted.MatchString(s.String()) {
			t.Errorf("a denial with a note interrupted the turn:\n%s", s.Framed())
		}
		f.waitApprovalState(id, "DENIED")
		eventually(t, "the turn to complete", func() bool {
			st := f.turnStatuses(id)
			return len(st) == 1 && st[0] == "COMPLETED"
		})
	})
}

// PERM-05 ("Yes" with a note): Tab on "Yes" takes a note, the call runs,
// and the note reaches the model after the call's result (the script's
// "note:" guard matches it there) and shows as the user's prompt, as in
// Claude Code 2.1.351 (captures cc-2.1.351/r3-tui 05-07: "❯ and be
// careful").
func TestToolApprovalAllowWithNote(t *testing.T) {
	atSizes(t, []size{normal, small}, func(t *testing.T, sz size) {
		f := newFixture(t)
		term := f.start(sz)
		askDeny(t, term)
		id := f.sessionID()
		f.pendingApproval(id)

		// "Yes" is selected: Tab opens the note field on it.
		term.Send(harness.KeyTab)
		term.WaitFor(regexp.MustCompile(`Yes, `))
		term.Type("yes-note-marker")
		term.WaitFor("yes-note-marker")
		term.Checkpoint("note-typed")
		term.Send(harness.KeyEnter)

		term.WaitFlat("Yes-note-follow-up-marker.")
		s := waitIdle(term)
		term.Checkpoint("approved-with-note")
		row := s.Row("❯ yes-note-marker")
		if row < 0 || row >= s.Row("Yes-note-follow-up-marker") {
			t.Errorf("the note is not a prompt row between the call and the reply:\n%s", s.Framed())
		}
		f.waitApprovalState(id, "APPROVED")
		eventually(t, "the turn to complete", func() bool {
			st := f.turnStatuses(id)
			return len(st) == 1 && st[0] == "COMPLETED"
		})
	})
}

// Scenario 14: two TUIs on one session; the approval is decided by the
// other client.
func TestTwoClientsApprovalDecidedByOther(t *testing.T) {
	f := newFixture(t)
	first := f.openLabelled("first", normal)
	f.ready(first)
	id := f.sessionID()

	second := f.openLabelled("second", classic, resumeArgs(id)...)
	f.ready(second)
	if n := len(f.sessions()); n != 1 {
		t.Fatalf("attaching a second TUI created a session: %d sessions", n)
	}

	// The first client asks; both show the prompt.
	askShell(t, first)
	second.WaitFor(permissionQuestion)
	second.WaitFlat("echo sxh-e2e-shell-ok")
	first.Checkpoint("prompt")
	second.Checkpoint("prompt")

	// The second client approves; the first one's prompt closes by itself.
	second.Send(harness.KeyEnter)
	first.WaitGone(permissionQuestion)
	second.WaitGone(permissionQuestion)
	for _, term := range []*harness.Term{first, second} {
		term.WaitFlat("Approved-follow-up-marker.")
		waitIdle(term)
	}
	s := first.Checkpoint("decided-elsewhere")
	second.Checkpoint("decided-here")
	// "⎿  Approved by <client> · 12:03 PM" on the client that did not
	// decide (design §2.3).
	if !approvedByPeer.MatchString(s.String()) {
		t.Errorf("the first client does not say who approved:\n%s", s.Framed())
	}
	f.waitApprovalState(id, "APPROVED")
	if n := len(f.approvals(id, "")); n != 1 {
		t.Fatalf("%d approvals recorded, want exactly one decision", n)
	}
}

// Scenario 3c: an SDK approver decides while the TUI's prompt is open.
func TestApprovalDecidedBySDKClient(t *testing.T) {
	for _, decision := range []string{"approve", "deny"} {
		t.Run(decision, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			term := f.start(normal)
			askShell(t, term)
			id := f.sessionID()
			approval := f.pendingApproval(id)

			c := f.d.Dial("approver-2")
			ctx, cancel := context.WithTimeout(context.Background(), harness.DefaultTimeout())
			defer cancel()
			if _, err := c.SessionAttach(ctx, id, "approver"); err != nil {
				t.Fatalf("session.attach as approver: %v", err)
			}
			var err error
			if decision == "approve" {
				_, err = c.Approve(ctx, approval, "looks fine")
			} else {
				_, err = c.Deny(ctx, approval, "not on my watch")
			}
			if err != nil {
				t.Fatalf("permission.%s: %v", decision, err)
			}

			// The open prompt closes without a key press.
			term.WaitGone(permissionQuestion)
			if decision == "approve" {
				term.WaitFlat("Approved-follow-up-marker.")
				if s := waitIdle(term); !approvedByPeer.MatchString(s.String()) {
					t.Errorf("no trace of who approved:\n%s", s.Framed())
				}
			} else {
				term.WaitFlat("Denied-follow-up-marker.")
				if s := waitIdle(term); !toolRejected.MatchString(s.String()) {
					t.Errorf("no trace of the denial:\n%s", s.Framed())
				}
			}
			term.Checkpoint("decided-by-" + decision)
			// A late key press must not decide anything a second time.
			term.Send(harness.KeyEnter)
			if n := len(f.approvals(id, "")); n != 1 {
				t.Fatalf("%d approvals, want one", n)
			}
		})
	}
}
