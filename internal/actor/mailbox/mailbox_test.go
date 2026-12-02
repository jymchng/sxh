package mailbox

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/actor/message"
)

type numMsg struct{ N int }

func (numMsg) Type() string { return "num" }

func TestFIFOOrdering(t *testing.T) {
	m := New(8, PolicyBlock, nil)
	for i := 0; i < 8; i++ {
		if err := m.Enqueue(context.Background(), numMsg{N: i}); err != nil {
			t.Fatalf("enqueue %d: %v", i, err)
		}
	}
	for i := 0; i < 8; i++ {
		msg, ok := m.Dequeue(context.Background())
		if !ok {
			t.Fatalf("dequeue %d: not ok", i)
		}
		if msg.(numMsg).N != i {
			t.Fatalf("FIFO violated: got %d want %d", msg.(numMsg).N, i)
		}
	}
}

func TestFailPolicyFull(t *testing.T) {
	m := New(1, PolicyFail, nil)
	if err := m.Enqueue(context.Background(), numMsg{N: 1}); err != nil {
		t.Fatalf("first enqueue: %v", err)
	}
	err := m.Enqueue(context.Background(), numMsg{N: 2})
	if !errors.Is(err, ErrFull) {
		t.Fatalf("want ErrFull, got %v", err)
	}
	st := m.Stats()
	if st.Rejected != 1 || st.Depth != 1 || st.Capacity != 1 {
		t.Fatalf("stats wrong: %+v", st)
	}
}

func TestDropPolicy(t *testing.T) {
	var dropped []int
	m := New(1, PolicyDrop, func(msg message.Message) {
		dropped = append(dropped, msg.(numMsg).N)
	})
	_ = m.Enqueue(context.Background(), numMsg{N: 1})
	if err := m.Enqueue(context.Background(), numMsg{N: 2}); err != nil {
		t.Fatalf("drop policy must report success: %v", err)
	}
	if len(dropped) != 1 || dropped[0] != 2 {
		t.Fatalf("drop hook not invoked correctly: %v", dropped)
	}
	if m.Stats().Dropped != 1 {
		t.Fatalf("dropped counter = %d", m.Stats().Dropped)
	}
}

func TestBlockPolicyContextCancel(t *testing.T) {
	m := New(1, PolicyBlock, nil)
	_ = m.Enqueue(context.Background(), numMsg{N: 1})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err := m.Enqueue(ctx, numMsg{N: 2})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("want DeadlineExceeded, got %v", err)
	}
	if m.Stats().Rejected != 1 {
		t.Fatalf("rejected counter = %d", m.Stats().Rejected)
	}
}

func TestBlockPolicyUnblocksOnClose(t *testing.T) {
	m := New(1, PolicyBlock, nil)
	_ = m.Enqueue(context.Background(), numMsg{N: 1})
	done := make(chan error, 1)
	go func() {
		done <- m.Enqueue(context.Background(), numMsg{N: 2})
	}()
	time.Sleep(20 * time.Millisecond)
	m.Close()
	select {
	case err := <-done:
		if !errors.Is(err, ErrClosed) {
			t.Fatalf("want ErrClosed, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("blocked producer not released by Close")
	}
}

func TestCloseDrainsBuffered(t *testing.T) {
	m := New(4, PolicyBlock, nil)
	for i := 0; i < 4; i++ {
		_ = m.Enqueue(context.Background(), numMsg{N: i})
	}
	m.Close()
	if err := m.Enqueue(context.Background(), numMsg{N: 99}); !errors.Is(err, ErrClosed) {
		t.Fatalf("enqueue after close = %v", err)
	}
	for i := 0; i < 4; i++ {
		msg, ok := m.Dequeue(context.Background())
		if !ok || msg.(numMsg).N != i {
			t.Fatalf("buffered message %d lost after close", i)
		}
	}
	if _, ok := m.Dequeue(context.Background()); ok {
		t.Fatal("expected drained channel")
	}
	m.Close() // idempotent
}

func TestConcurrentProducers(t *testing.T) {
	const producers, per = 8, 200
	m := New(producers*per, PolicyBlock, nil)
	var wg sync.WaitGroup
	for p := 0; p < producers; p++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < per; i++ {
				if err := m.Enqueue(context.Background(), numMsg{N: i}); err != nil {
					t.Errorf("enqueue: %v", err)
					return
				}
			}
		}()
	}
	wg.Wait()
	if got := m.Stats().Enqueued; got != producers*per {
		t.Fatalf("enqueued = %d, want %d", got, producers*per)
	}
	// Dequeue blocks on an open, empty mailbox by contract, so close the
	// mailbox to make the drain loop terminate at the empty queue.
	m.Close()
	seen := 0
	for {
		_, ok := m.Dequeue(context.Background())
		if !ok {
			break
		}
		seen++
	}
	if seen != producers*per {
		t.Fatalf("received = %d, want %d", seen, producers*per)
	}
}

func TestDequeueContextCancel(t *testing.T) {
	m := New(1, PolicyBlock, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, ok := m.Dequeue(ctx); ok {
		t.Fatal("dequeue must fail on cancelled ctx")
	}
}

func TestParsePolicy(t *testing.T) {
	for in, want := range map[string]Policy{"block": PolicyBlock, "fail": PolicyFail, "drop": PolicyDrop} {
		got, err := ParsePolicy(in)
		if err != nil || got != want {
			t.Fatalf("ParsePolicy(%q) = %v, %v", in, got, err)
		}
	}
	if _, err := ParsePolicy("nope"); err == nil {
		t.Fatal("expected error")
	}
	if PolicyBlock.String() != "block" || PolicyFail.String() != "fail" || PolicyDrop.String() != "drop" {
		t.Fatal("policy string rendering wrong")
	}
}

func TestMinimumCapacity(t *testing.T) {
	m := New(0, PolicyFail, nil)
	if m.Stats().Capacity != 1 {
		t.Fatalf("capacity = %d, want 1", m.Stats().Capacity)
	}
}
