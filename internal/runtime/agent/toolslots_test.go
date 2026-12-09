package agent

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestToolConcurrency(t *testing.T) {
	for in, want := range map[string]int{"": 10, "3": 3, " 1 ": 1, "10": 10, "0": 10, "-2": 10, "64": 10, "x": 10} {
		if got := toolConcurrency(in); got != want {
			t.Errorf("toolConcurrency(%q) = %d, want %d", in, got, want)
		}
	}
}

// Calls of one turn that run at the same time never exceed the limit;
// a nested turn has slots of its own.
func TestToolSlotsLimitATurn(t *testing.T) {
	t.Setenv("SXH_MAX_TOOL_USE_CONCURRENCY", "2")
	ctx := withToolSlots(context.Background())
	var running, peak atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			release := takeToolSlot(ctx)
			defer release()
			n := running.Add(1)
			for {
				p := peak.Load()
				if n <= p || peak.CompareAndSwap(p, n) {
					break
				}
			}
			time.Sleep(20 * time.Millisecond)
			running.Add(-1)
		}()
	}
	wg.Wait()
	if peak.Load() != 2 {
		t.Fatalf("%d calls ran at the same time, want 2", peak.Load())
	}
	// A subagent's turn inside a call that holds the parent's last slot.
	r1, r2 := takeToolSlot(ctx), takeToolSlot(ctx)
	done := make(chan struct{})
	go func() {
		takeToolSlot(withToolSlots(ctx))()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a nested turn waited for its parent's slots")
	}
	r1()
	r2()
	// A turn without slots (tests that call runTool directly) never waits.
	takeToolSlot(context.Background())()
}
