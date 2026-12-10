package state

import (
	"testing"
	"time"
)

func TestPausedBetween(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	r1, r2 := at(30), at(25)
	s := New()
	s.approvals = map[string]*Approval{
		"a1": {ID: "a1", State: "APPROVED", CreatedAt: at(2), ResolvedAt: &r1},
		"a2": {ID: "a2", State: "DENIED", CreatedAt: at(20), ResolvedAt: &r2}, // inside a1
		"a3": {ID: "a3", State: ApprovalPending, CreatedAt: at(40)},           // still open
	}
	s.apprOrder = []string{"a1", "a2", "a3"}
	if got := s.PausedBetween(at(0), at(35)); got != 28*time.Second {
		t.Fatalf("closed waits: %v, want 28s", got)
	}
	if got := s.PausedBetween(at(0), at(45)); got != 33*time.Second {
		t.Fatalf("with an open wait: %v, want 33s", got)
	}
	if got := s.PausedBetween(at(31), at(39)); got != 0 {
		t.Fatalf("no wait in the window: %v", got)
	}
	var nilS *Session
	if nilS.PausedBetween(at(0), at(9)) != 0 {
		t.Fatal("nil session")
	}
}
