package turn

import "testing"

func TestTurnLifecycleHappyPath(t *testing.T) {
	tr := New("ses_"+filler(24), "fix the bug")
	if tr.Status != Pending {
		t.Fatalf("new turn status = %s", tr.Status)
	}
	if err := tr.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if err := tr.Transition(Running); err != nil {
		t.Fatal(err)
	}
	if tr.StartedAt == nil {
		t.Fatal("start timestamp not set")
	}
	if err := tr.Transition(WaitingForApproval); err != nil {
		t.Fatal(err)
	}
	if err := tr.Transition(Running); err != nil {
		t.Fatal(err)
	}
	if err := tr.Transition(Completed); err != nil {
		t.Fatal(err)
	}
	if tr.CompletedAt == nil || !tr.Status.Terminal() {
		t.Fatal("terminal bookkeeping missing")
	}
	if err := tr.Transition(Running); err == nil {
		t.Fatal("terminal turns must not transition")
	}
}

func TestTurnInvalidTransitions(t *testing.T) {
	cases := []struct{ from, to Status }{
		{Pending, WaitingForApproval}, {Pending, Completed}, {Pending, Interrupted},
		{Running, Pending}, {WaitingForApproval, Completed},
		{Interrupted, WaitingForApproval}, {Interrupted, Completed},
		{Queued, Pending}, {Queued, WaitingForApproval}, {Queued, Completed}, {Queued, Interrupted},
		{Running, Queued},
		{Completed, Running}, {Failed, Running}, {Cancelled, Running}, {Cancelled, Failed},
	}
	for _, c := range cases {
		tr := &Turn{ID: validTurnID(), SessionID: validSessionID(), Input: "x", Status: c.from}
		if err := tr.Transition(c.to); err == nil {
			t.Fatalf("%s -> %s must be invalid", c.from, c.to)
		}
	}
}

func TestTurnCancelAndFailPaths(t *testing.T) {
	for _, target := range []Status{Cancelled, Failed} {
		tr := New(validSessionID(), "task")
		if err := tr.Transition(Running); err != nil {
			t.Fatal(err)
		}
		if err := tr.Transition(target); err != nil {
			t.Fatalf("running -> %s: %v", target, err)
		}
		if !tr.Status.Terminal() {
			t.Fatal("must be terminal")
		}
	}
	// Pending turns can be cancelled directly.
	tr := New(validSessionID(), "task")
	if err := tr.Transition(Cancelled); err != nil {
		t.Fatalf("pending -> cancelled: %v", err)
	}
}

func TestTurnQueueAndRecoveryPaths(t *testing.T) {
	// PENDING -> QUEUED -> RUNNING (dequeue) and QUEUED -> CANCELLED (remove).
	tr := New(validSessionID(), "later")
	if err := tr.Transition(Queued); err != nil {
		t.Fatal(err)
	}
	if tr.StartedAt != nil || tr.Status.Active() || tr.Status.Terminal() {
		t.Fatal("queued turn must be neither started, active nor terminal")
	}
	if err := tr.Transition(Running); err != nil || tr.StartedAt == nil || !tr.Status.Active() {
		t.Fatalf("queued -> running: %v", err)
	}
	q := New(validSessionID(), "drop me")
	_ = q.Transition(Queued)
	if err := q.Transition(Cancelled); err != nil {
		t.Fatalf("queued -> cancelled: %v", err)
	}
	// A turn waiting for approval whose executor died is INTERRUPTED (B4)
	// and can then be cancelled.
	w := New(validSessionID(), "approve me")
	_ = w.Transition(Running)
	_ = w.Transition(WaitingForApproval)
	if err := w.Transition(Interrupted); err != nil {
		t.Fatalf("waiting -> interrupted: %v", err)
	}
	if w.Status.Active() {
		t.Fatal("INTERRUPTED must not occupy the session")
	}
	if err := w.Transition(Cancelled); err != nil {
		t.Fatalf("interrupted -> cancelled: %v", err)
	}
	for st, want := range map[Status]bool{Pending: true, Running: true, WaitingForApproval: true,
		Queued: false, Interrupted: false, Completed: false, Failed: false, Cancelled: false} {
		if st.Active() != want {
			t.Fatalf("%s.Active() = %v", st, st.Active())
		}
	}
}

func TestTurnValidation(t *testing.T) {
	bad := New(validSessionID(), "") // empty input
	if err := bad.Validate(); err == nil {
		t.Fatal("empty input must fail validation")
	}
	bad2 := New("ses_bogus", "task")
	if err := bad2.Validate(); err == nil {
		t.Fatal("malformed session id must fail validation")
	}
}

func TestParseTurnStatus(t *testing.T) {
	for _, st := range []Status{Pending, Queued, Running, WaitingForApproval, Completed, Failed, Cancelled, Interrupted} {
		got, err := ParseStatus(st.String())
		if err != nil || got != st {
			t.Fatalf("ParseStatus(%s) = %v, %v", st, got, err)
		}
	}
	if _, err := ParseStatus("bogus"); err == nil {
		t.Fatal("expected error")
	}
	_ = TransitionsFrom(Running)
	if Running.String() != "RUNNING" {
		t.Fatal("status rendering")
	}
}

func filler(n int) string {
	const hex = "0123456789abcdef"
	out := make([]byte, n)
	for i := range out {
		out[i] = hex[i%len(hex)]
	}
	return string(out)
}

func validSessionID() string { return "ses_" + filler(24) }
func validTurnID() string    { return "trn_" + filler(24) }
