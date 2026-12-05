package server_test

// BG-29: every background completion reaches its session exactly once,
// as Claude Code's priority "next" task notification: taken by a running
// turn at its next tool round, several queued at once run as one turn, a
// cancelled turn does not take them down, and a session that cannot take
// one now gets it held for its next user turn.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

func bgWriteArgs(name string) []byte {
	return []byte(`{"path":"` + name + `","content":"x"}`)
}

// systemTurns lists the session's process-exit turns.
func (e *e1) exitTurns() []*turn.Turn {
	var out []*turn.Turn
	for _, tr := range e.turnsFrom("system") {
		if tr.Metadata["trigger"] == "process_exit" {
			out = append(out, tr)
		}
	}
	return out
}

func (e *e1) startNotifying(cmd string) string {
	e.t.Helper()
	p, err := e.c.ProcessStart(context.Background(), e.sid, cmd, client.ProcessStartOptions{NotifyOnExit: true})
	if err != nil {
		e.t.Fatal(err)
	}
	return p.ID
}

func (e *e1) waitQueuedExits(n int) {
	e.t.Helper()
	waitUntil(e.t, 10*time.Second, "queued exit notices", func() bool {
		q := 0
		for _, tr := range e.exitTurns() {
			if tr.Status == turn.Queued {
				q++
			}
		}
		return q == n
	})
}

func TestBGExitNoticeTakenAtTheNextToolRound(t *testing.T) {
	e := startE1(t, nil)
	f := e.d.Fake()
	f.SetSteps(
		fake.ScriptStep{Hold: "g1", ToolCalls: []fake.ToolCall{{ID: "c1", Name: "write_file", Args: bgWriteArgs("a.txt")}}},
		fake.ScriptStep{ToolCalls: []fake.ToolCall{{ID: "c2", Name: "write_file", Args: bgWriteArgs("b.txt")}}},
		fake.TextStep{Chunks: []string{"all done"}},
	)
	tr, err := e.c.TurnSubmitWith(context.Background(), e.sid, "work", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := f.WaitHeld(ctx, "g1"); err != nil {
		t.Fatal(err)
	}
	pid := e.startNotifying("echo fold-xyz")
	e.waitQueuedExits(1)
	f.Release("g1")
	e.waitTurn(tr.ID, "COMPLETED")
	e.waitIdle()

	reqs := f.Requests()
	if len(reqs) != 3 {
		t.Fatalf("requests = %d, want 3: the notice must join the running turn, not run as its own", len(reqs))
	}
	second := requestText(reqs[1])
	if !strings.Contains(second, "fold-xyz") || !strings.Contains(second, pid) {
		t.Fatalf("the notice is not in the request after the tool round:\n%s", second)
	}
	if strings.Contains(second, "The user sent a new message") {
		t.Fatalf("a task notification must not be framed as a message from the user:\n%s", second)
	}
	if n := strings.Count(requestText(reqs[2]), `Background command "echo fold-xyz" completed (exit code 0)`); n != 1 {
		t.Fatalf("the notice is in the next request %d times, want 1", n)
	}
	exits := e.exitTurns()
	if len(exits) != 1 || exits[0].Status != turn.Cancelled || exits[0].Error != application.ErrDeliveredMidTurn ||
		exits[0].Metadata["delivered_to"] != tr.ID {
		t.Fatalf("exit turns = %+v", exits)
	}
	// History rebuilt from storage keeps it unwrapped and once.
	f.SetSteps(fake.TextStep{Chunks: []string{"later"}})
	e.submit("later")
	last := e.lastRequest()
	if strings.Count(last, `Background command "echo fold-xyz" completed`) != 1 || strings.Contains(last, "The user sent a new message") {
		t.Fatalf("rebuilt history:\n%s", last)
	}
}

func TestBGSeveralNoticesQueuedRunAsOneTurn(t *testing.T) {
	e := startE1(t, nil)
	f := e.d.Fake()
	f.SetSteps(
		fake.ScriptStep{Hold: "g1", Text: []string{"just text"}},
		fake.TextStep{Chunks: []string{"acknowledged"}},
	)
	tr, err := e.c.TurnSubmitWith(context.Background(), e.sid, "hello", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := f.WaitHeld(ctx, "g1"); err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{"batch-one", "batch-two", "batch-three"} {
		e.startNotifying("echo " + m)
	}
	e.waitQueuedExits(3)
	f.Release("g1")
	e.waitTurn(tr.ID, "COMPLETED")
	e.waitIdle()

	reqs := f.Requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2 (three notices, one turn)", len(reqs))
	}
	for _, m := range []string{"batch-one", "batch-two", "batch-three"} {
		if strings.Count(requestText(reqs[1]), `Background command "echo `+m+`" completed`) != 1 {
			t.Fatalf("%s not once in the notice turn:\n%s", m, requestText(reqs[1]))
		}
	}
	ran, folded := "", 0
	for _, x := range e.exitTurns() {
		switch {
		case x.Status == turn.Completed:
			if ran != "" {
				t.Fatalf("two notice turns ran")
			}
			ran = x.ID
		case x.Error == application.ErrDeliveredMidTurn:
			folded++
		default:
			t.Fatalf("exit turn %+v", x)
		}
	}
	for _, x := range e.exitTurns() {
		if x.Error == application.ErrDeliveredMidTurn && x.Metadata["delivered_to"] != ran {
			t.Fatalf("folded into %s, want %s", x.Metadata["delivered_to"], ran)
		}
	}
	if ran == "" || folded != 2 {
		t.Fatalf("ran %q, folded %d", ran, folded)
	}
}

func TestBGNoticeSurvivesACancelledTurn(t *testing.T) {
	e := startE1(t, nil)
	f := e.d.Fake()
	f.SetSteps(
		fake.ScriptStep{Hold: "g1", Text: []string{"never"}},
		fake.TextStep{Chunks: []string{"noted the exit"}},
	)
	tr, err := e.c.TurnSubmitWith(context.Background(), e.sid, "slow", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := f.WaitHeld(ctx, "g1"); err != nil {
		t.Fatal(err)
	}
	e.startNotifying("echo survive-xyz")
	e.waitQueuedExits(1)
	if _, err := e.c.TurnCancel(context.Background(), e.sid, tr.ID); err != nil {
		t.Fatal(err)
	}
	e.waitTurn(tr.ID, "CANCELLED")
	n := e.waitSourceTurn("system", "survive-xyz")
	e.waitIdle()
	if exits := e.exitTurns(); len(exits) != 1 || exits[0].ID != n.ID {
		t.Fatalf("exit turns = %+v", exits)
	}
}

func TestBGNoticeHeldWhileThePausedSessionCannotTakeIt(t *testing.T) {
	e := startE1(t, nil)
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"hi"}})
	e.submit("first")
	if _, err := e.d.App.SessionPause(context.Background(), e.sid, false); err != nil {
		t.Fatal(err)
	}
	e.startNotifying("echo held-xyz")
	time.Sleep(500 * time.Millisecond)
	if len(e.exitTurns()) != 0 {
		t.Fatalf("a paused session got a turn: %+v", e.exitTurns())
	}
	if _, err := e.d.App.SessionPause(context.Background(), e.sid, true); err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	e.submit("what happened?")
	if last := e.lastRequest(); strings.Count(last, `Background command "echo held-xyz" completed (exit code 0)`) != 1 {
		t.Fatalf("the held notice did not reach the next user turn once:\n%s", last)
	}
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	e.submit("and now?")
	if last := e.lastRequest(); strings.Count(last, `Background command "echo held-xyz" completed (exit code 0)`) != 1 {
		t.Fatalf("the held notice was delivered again:\n%s", last)
	}
}

// waitNotice waits for an automatic input of source whose input contains
// every part and that reached the model: it ran as its own turn, or a
// running turn took it (BG-29).
func (e *e1) waitNotice(source string, parts ...string) *turn.Turn {
	e.t.Helper()
	var hit *turn.Turn
	waitUntil(e.t, 10*time.Second, source+" notice with "+strings.Join(parts, ", "), func() bool {
		for _, tr := range e.turnsFrom(source) {
			ok := tr.Status == turn.Completed || tr.Error == application.ErrDeliveredMidTurn
			for _, p := range parts {
				ok = ok && strings.Contains(tr.Input, p)
			}
			if ok {
				hit = tr
				return true
			}
		}
		return false
	})
	return hit
}
