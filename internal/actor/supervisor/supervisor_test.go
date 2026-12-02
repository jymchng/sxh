package supervisor

import (
	"errors"
	"sync"
	"testing"
	"time"
)

func TestPolicyDecide(t *testing.T) {
	p := Policy{MaxRestarts: 2, Window: time.Minute, BackoffInitial: 10 * time.Millisecond, BackoffMax: 100 * time.Millisecond}
	now := time.Now()
	history := []time.Time{now.Add(-30 * time.Second)}

	if got := p.Decide(history, now); got != Restart {
		t.Fatalf("first decision = %s", got)
	}
	if got := p.Decide(append(history, now.Add(-20*time.Second)), now); got != Stop {
		t.Fatalf("second decision must stop (budget exhausted): %s", got)
	}
	// Old failures fall out of the window.
	old := []time.Time{now.Add(-2 * time.Minute), now.Add(-3 * time.Minute)}
	if got := p.Decide(old, now); got != Restart {
		t.Fatalf("stale history must not count: %s", got)
	}
}

func TestPolicyBackoff(t *testing.T) {
	p := Policy{BackoffInitial: 5 * time.Millisecond, BackoffMax: 20 * time.Millisecond}
	cases := map[int]time.Duration{0: 5 * time.Millisecond, 1: 5 * time.Millisecond, 2: 10 * time.Millisecond, 3: 20 * time.Millisecond, 8: 20 * time.Millisecond}
	for n, want := range cases {
		if got := p.Backoff(n); got != want {
			t.Fatalf("Backoff(%d) = %v, want %v", n, got, want)
		}
	}
}

func TestTrackerRecordsAndDecides(t *testing.T) {
	tr := NewTracker(Policy{MaxRestarts: 1, Window: time.Minute, BackoffInitial: time.Millisecond, BackoffMax: time.Millisecond})
	now := time.Now()
	if got := tr.RecordFailure("a", "boom", now); got != Restart {
		t.Fatalf("first = %s", got)
	}
	if got := tr.RecordFailure("a", "boom again", now.Add(time.Second)); got != Stop {
		t.Fatalf("second = %s", got)
	}
	h := tr.History("a")
	if len(h) != 1 { // second failure must not extend a stopped actor's budget
		t.Fatalf("history = %v", h)
	}
	last, ok := tr.LastFailure("a")
	if !ok || last.Err != "boom again" || errors.New("x") == nil {
		t.Fatalf("last failure = %+v ok=%v", last, ok)
	}
	if _, ok := tr.LastFailure("ghost"); ok {
		t.Fatal("unknown actor must have no failure")
	}
	if Decision(0).String() != "restart" || Decision(1).String() != "stop" {
		t.Fatal("decision rendering wrong")
	}
}

func TestTrackerConcurrent(t *testing.T) {
	tr := NewTracker(Policy{MaxRestarts: 1000, Window: time.Minute, BackoffInitial: time.Millisecond, BackoffMax: time.Millisecond})
	now := time.Now()
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			id := string(rune('a' + n%4))
			for j := 0; j < 50; j++ {
				tr.RecordFailure(id, "x", now.Add(time.Duration(j)*time.Millisecond))
				tr.History(id)
			}
		}(i)
	}
	wg.Wait()
}
