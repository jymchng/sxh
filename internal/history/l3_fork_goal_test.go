package history_test

import (
	"testing"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

// D349-24 (Claude Code 2.1.349): a --fork-session copy of a session whose
// /goal is open does not work on that goal: the goal stays with the
// original, a turn of the copy is not checked against it, and the copy
// can set a goal of its own.
func TestL3ForkLeavesGoalWithOriginal(t *testing.T) {
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	f.SetSteps(
		fake.TextStep{Chunks: []string{"hello"}},
		fake.ScriptStep{Hold: "g1", Text: []string{"working on the goal"}},
		fake.TextStep{Chunks: []string{"copy answer"}},
		fake.TextStep{Chunks: []string{`{"met": true, "reason": "done"}`}},
	)
	e.run(t, "hello")
	orig := e.sid
	g, err := e.c.GoalSet(ctx(t), orig, "the word done is printed", 0)
	if err != nil || g == nil {
		t.Fatalf("goal set: %v", err)
	}
	if err := f.WaitHeld(ctx(t), "g1"); err != nil {
		t.Fatal(err)
	}
	fork, err := e.c.SessionFork(ctx(t), orig, client.ForkOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := e.c.GoalGet(ctx(t), fork.ID); err != nil || got != nil {
		t.Fatalf("the copy has a goal: %+v %v", got, err)
	}
	if got, err := e.c.GoalGet(ctx(t), orig); err != nil || got == nil {
		t.Fatalf("the original lost its goal: %v", err)
	}
	// A turn of the copy runs, and is not checked against the original's
	// goal (no evaluator call follows it).
	e.sid = fork.ID
	e.attach(t)
	e.run(t, "go on")
	if n := len(f.Requests()); n != 3 {
		t.Fatalf("requests after the copy's turn = %d, want 3 (hello, goal turn, copy turn)", n)
	}
	// The original's goal turn ends and its goal is checked there.
	f.Release("g1")
	e.sid = orig
	deadline := ctx(t)
	for {
		got, err := e.c.GoalGet(deadline, orig)
		if err != nil {
			t.Fatal(err)
		}
		if got == nil {
			break
		}
		select {
		case <-deadline.Done():
			t.Fatal("the original's goal was never checked")
		default:
		}
	}
	if n := len(f.Requests()); n != 4 {
		t.Fatalf("requests = %d, want 4", n)
	}
}
