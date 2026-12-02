package workers

import (
	"context"
	"testing"
	"time"
)

// With one slot, a job that waits for another job deadlocks unless it
// yields its slot while waiting; after resume it holds a slot again.
func TestYieldLetsAWaitedJobRun(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MaxConcurrent = 1
	m, _, _ := newManager(t, cfg)

	childDone := make(chan struct{})
	parentDone := make(chan struct{})
	resumed := make(chan int, 1)
	parent := func(ctx context.Context, _ Lease) error {
		defer close(parentDone)
		resume := m.Yield(ctx)
		if err := m.Submit(context.Background(), "exe_child_yield", func(context.Context, Lease) error {
			close(childDone)
			return nil
		}); err != nil {
			t.Error(err)
		}
		select {
		case <-childDone:
		case <-time.After(5 * time.Second):
			t.Error("child never ran: the parent's slot was not given back")
		}
		resume()
		resumed <- len(m.sem)
		return nil
	}
	if err := m.Submit(context.Background(), "exe_parent_yield", parent); err != nil {
		t.Fatal(err)
	}
	select {
	case <-parentDone:
	case <-time.After(10 * time.Second):
		t.Fatal("parent did not finish")
	}
	if n := <-resumed; n != 1 {
		t.Fatalf("slots held after resume = %d, want 1", n)
	}
	deadline := time.Now().Add(3 * time.Second)
	for len(m.sem) != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if len(m.sem) != 0 {
		t.Fatalf("slots leaked: %d", len(m.sem))
	}
}

// A cancelled job's resume returns at once; the slot accounting is
// restored in the background.
func TestYieldResumeAfterCancelDoesNotBlock(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MaxConcurrent = 1
	m, _, _ := newManager(t, cfg)
	m.sem <- struct{}{} // the calling job's slot
	ctx, cancel := context.WithCancel(context.Background())
	resume := m.Yield(ctx)
	if len(m.sem) != 0 {
		t.Fatal("Yield did not give the slot back")
	}
	m.sem <- struct{}{} // another job takes the free slot
	cancel()
	done := make(chan struct{})
	go func() { resume(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("resume blocked after cancellation")
	}
	<-m.sem // the other job finishes
	deadline := time.Now().Add(2 * time.Second)
	for len(m.sem) != 1 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if len(m.sem) != 1 {
		t.Fatalf("background restore missing: %d", len(m.sem))
	}
	// A job cancelled before it got a slot gives nothing back.
	if r := m.Yield(ctx); len(m.sem) != 1 {
		t.Fatal("cancelled Yield released a slot")
	} else {
		r()
	}
}
