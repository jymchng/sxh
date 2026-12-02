package replay

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/events/subscription"
)

// fakeStore is an in-memory store.Store for replay tests.
type fakeStore struct {
	mu     sync.Mutex
	events map[string][]events.Envelope
}

func (f *fakeStore) add(sessionID string, evs ...events.Envelope) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events[sessionID] = append(f.events[sessionID], evs...)
}

func (f *fakeStore) Replay(_ context.Context, sessionID string, afterSeq int64, _ int, _ []string) ([]events.Envelope, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []events.Envelope
	for _, ev := range f.events[sessionID] {
		if ev.Sequence > afterSeq {
			out = append(out, ev)
		}
	}
	return out, nil
}

func (f *fakeStore) Latest(_ context.Context, sessionID string) (int64, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	evs := f.events[sessionID]
	if len(evs) == 0 {
		return 0, false, nil
	}
	return evs[len(evs)-1].Sequence, true, nil
}

func mkEnv(seq int64) events.Envelope {
	return events.Envelope{ID: fmt.Sprintf("e%d", seq), Type: "turn.started", SessionID: "s1", Sequence: seq}
}

func TestReplayThenLiveNoLossNoDup(t *testing.T) {
	st := &fakeStore{events: map[string][]events.Envelope{}}
	bus := subscription.NewBus()
	defer bus.Close()
	st.add("s1", mkEnv(1), mkEnv(2), mkEnv(3))

	s, err := NewLiveStream(context.Background(), st, bus, "s1", 0, 64)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.HighWaterMark() != 3 {
		t.Fatalf("hwm = %d", s.HighWaterMark())
	}

	// Commit more events while the stream exists: they arrive live.
	st.add("s1", mkEnv(4))
	bus.Publish("s1", subscription.Durable, mkEnv(4))
	st.add("s1", mkEnv(5))
	bus.Publish("s1", subscription.Durable, mkEnv(5))

	ctx := context.Background()
	want := []int64{1, 2, 3, 4, 5}
	for _, w := range want {
		ev, err := s.Next(ctx)
		if err != nil {
			t.Fatalf("seq %d: %v", w, err)
		}
		if ev.Sequence != w {
			t.Fatalf("got %d want %d", ev.Sequence, w)
		}
	}
	if s.Cursor() != 5 || s.ExpectedNext() != 6 {
		t.Fatalf("cursor bookkeeping wrong: %d %d", s.Cursor(), s.ExpectedNext())
	}
}

func TestReplayFromCursor(t *testing.T) {
	st := &fakeStore{events: map[string][]events.Envelope{}}
	bus := subscription.NewBus()
	defer bus.Close()
	st.add("s1", mkEnv(1), mkEnv(2), mkEnv(3), mkEnv(4))

	s, err := NewLiveStream(context.Background(), st, bus, "s1", 2, 64)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	for _, w := range []int64{3, 4} {
		ev, err := s.Next(ctx)
		if err != nil || ev.Sequence != w {
			t.Fatalf("want %d got %v err %v", w, ev, err)
		}
	}
}

func TestConcurrentCommitDuringHandoff(t *testing.T) {
	st := &fakeStore{events: map[string][]events.Envelope{}}
	bus := subscription.NewBus()
	defer bus.Close()
	st.add("s1", mkEnv(1), mkEnv(2))

	s, err := NewLiveStream(context.Background(), st, bus, "s1", 0, 4096)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// Commit a burst while the stream exists. Commits hit the store
	// concurrently; publication to the bus is ordered by sequence, as the
	// single outbox dispatcher guarantees in production.
	var wg sync.WaitGroup
	for i := 3; i <= 200; i++ {
		wg.Add(1)
		go func(seq int64) {
			defer wg.Done()
			st.add("s1", mkEnv(seq))
		}(int64(i))
	}
	for i := 3; i <= 200; i++ {
		bus.Publish("s1", subscription.Durable, mkEnv(int64(i)))
	}
	wg.Wait()

	ctx := context.Background()
	next := int64(1)
	for next <= 200 {
		ev, err := s.Next(ctx)
		if err != nil {
			t.Fatalf("seq %d: %v", next, err)
		}
		if _, isGap := IsGap(err); isGap {
			t.Fatalf("unexpected gap: %v", err)
		}
		if ev.Sequence < next {
			continue // duplicate across handoff, must not surface twice
		}
		if ev.Sequence != next {
			t.Fatalf("ordering violated: got %d want %d", ev.Sequence, next)
		}
		next = ev.Sequence + 1
	}
}

// B13: when the bus drops the tail of a burst for a lagging subscriber,
// no later live event reveals the loss; the stream must catch up from
// the store (driven by the subscription's drop counter) instead of
// waiting forever.
func TestDroppedTailIsCaughtUpFromStore(t *testing.T) {
	st := &fakeStore{events: map[string][]events.Envelope{}}
	bus := subscription.NewBus()
	defer bus.Close()
	s, err := NewLiveStream(context.Background(), st, bus, "s1", 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// Commit 1..5 to the store and publish them live: with a buffer of
	// one, 2..5 are dropped for this subscriber.
	for seq := int64(1); seq <= 5; seq++ {
		st.add("s1", mkEnv(seq))
		bus.Publish("s1", subscription.Durable, mkEnv(seq))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for want := int64(1); want <= 5; want++ {
		ev, err := s.Next(ctx)
		if err != nil || ev.Sequence != want {
			t.Fatalf("want seq %d, got %d (%v)", want, ev.Sequence, err)
		}
	}
	if s.CatchUps() == 0 {
		t.Fatal("expected a store catch-up")
	}
	// Live delivery resumes afterwards without duplicates.
	st.add("s1", mkEnv(6))
	bus.Publish("s1", subscription.Durable, mkEnv(6))
	ev, err := s.Next(ctx)
	if err != nil || ev.Sequence != 6 {
		t.Fatalf("live after catch-up: %v %v", ev.Sequence, err)
	}
}

func TestGapDetection(t *testing.T) {
	st := &fakeStore{events: map[string][]events.Envelope{}}
	bus := subscription.NewBus()
	s, err := NewLiveStream(context.Background(), st, bus, "s1", 0, 64)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// Publish 1 normally, then skip 2 (simulating a subscriber-buffer
	// overflow that dropped it) and continue with 3.
	ctx := context.Background()
	bus.Publish("s1", subscription.Durable, mkEnv(1))
	ev, err := s.Next(ctx)
	if err != nil || ev.Sequence != 1 {
		t.Fatalf("first event: %v %v", ev, err)
	}
	bus.Publish("s1", subscription.Durable, mkEnv(3))
	ev, err = s.Next(ctx)
	var gap ErrGap
	if !errors.As(err, &gap) {
		t.Fatalf("expected ErrGap, got %v (%v)", err, ev)
	}
	if gap.Expected != 2 || gap.Got != 3 {
		t.Fatalf("gap wrong: %+v", gap)
	}
	if _, ok := IsGap(err); !ok {
		t.Fatal("IsGap must detect ErrGap")
	}
	// Stream continues from the observed sequence.
	bus.Publish("s1", subscription.Durable, mkEnv(4))
	ev, err = s.Next(ctx)
	if err != nil || ev.Sequence != 4 {
		t.Fatalf("post-gap continuation broken: %v %v", ev, err)
	}
}

func TestCancellationAndClose(t *testing.T) {
	st := &fakeStore{events: map[string][]events.Envelope{}}
	bus := subscription.NewBus()
	defer bus.Close()
	s, err := NewLiveStream(context.Background(), st, bus, "s1", 0, 8)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := s.Next(ctx); err == nil {
		t.Fatal("cancelled Next must return error")
	}
	s.Close()
	s.Close() // idempotent
	bus.Publish("s1", subscription.Durable, mkEnv(1))
}

func TestLatestErrorPropagates(t *testing.T) {
	bus := subscription.NewBus()
	defer bus.Close()
	st := errorStore{}
	if _, err := NewLiveStream(context.Background(), st, bus, "s1", 0, 8); err == nil {
		t.Fatal("store error must propagate")
	}
}

type errorStore struct{}

func (errorStore) Replay(context.Context, string, int64, int, []string) ([]events.Envelope, error) {
	return nil, errors.New("boom")
}
func (errorStore) Latest(context.Context, string) (int64, bool, error) {
	return 0, false, errors.New("boom")
}
