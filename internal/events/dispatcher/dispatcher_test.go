package dispatcher

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/events/outbox"
	"github.com/sxh-io/sxh/internal/events/subscription"
	"github.com/sxh-io/sxh/internal/observability"
)

// fakeOutbox is an in-memory outbox.Store.
type fakeOutbox struct {
	mu        sync.Mutex
	rows      []row
	delivered map[string]bool
	failed    map[string]string
	dead      map[string]string
	reset     int
}

type row struct {
	id       string
	attempts int
	nextAt   time.Time
	env      events.Envelope
}

func (f *fakeOutbox) add(env events.Envelope) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rows = append(f.rows, row{id: fmt.Sprintf("obx-%d", len(f.rows)+1), nextAt: time.Now().Add(-time.Second), env: env})
}

func (f *fakeOutbox) ClaimBatch(_ context.Context, limit int) ([]outbox.Delivery, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []outbox.Delivery
	now := time.Now()
	var kept []row
	for _, r := range f.rows {
		if len(out) < limit && !r.nextAt.After(now) {
			r.attempts++
			out = append(out, outbox.Delivery{OutboxID: r.id, Attempts: r.attempts, Envelope: r.env})
		} else {
			kept = append(kept, r)
		}
	}
	f.rows = kept
	return out, nil
}

func (f *fakeOutbox) MarkDelivered(_ context.Context, ids []string, _ time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.delivered == nil {
		f.delivered = map[string]bool{}
	}
	for _, id := range ids {
		f.delivered[id] = true
	}
	return nil
}

func (f *fakeOutbox) MarkFailed(_ context.Context, id string, next time.Time, lastErr string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failed == nil {
		f.failed = map[string]string{}
	}
	f.failed[id] = lastErr
	f.rows = append(f.rows, row{id: id, attempts: 1, nextAt: next, env: events.Envelope{}})
	return nil
}

func (f *fakeOutbox) MarkDead(_ context.Context, id string, lastErr string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.dead == nil {
		f.dead = map[string]string{}
	}
	f.dead[id] = lastErr
	return nil
}

func (f *fakeOutbox) ResetDelivering(_ context.Context) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reset++
	return 0, nil
}

func (f *fakeOutbox) Stats(_ context.Context) (outbox.Stats, error) {
	return outbox.Stats{Pending: int64(len(f.rows))}, nil
}

func runFor(t *testing.T, d *Dispatcher, dur time.Duration, cond func() bool, what string) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	go d.Run(ctx)
	deadline := time.Now().Add(dur)
	for time.Now().Before(deadline) {
		if cond() {
			cancel()
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	t.Fatalf("timeout: %s", what)
}

func TestDispatcherDeliversAndMarks(t *testing.T) {
	store := &fakeOutbox{}
	bus := subscription.NewBus()
	defer bus.Close()
	sub := bus.Subscribe("s1", subscription.Durable, 16)
	d := New(store, bus, Config{BatchSize: 8, Interval: 10 * time.Millisecond, MaxAttempts: 3, BackoffInitial: 10 * time.Millisecond, BackoffMax: 50 * time.Millisecond}, nil, observability.NewRegistry())
	store.add(events.Envelope{ID: "e1", Type: "turn.started", SessionID: "s1", Sequence: 1})

	runFor(t, d, 2*time.Second, func() bool {
		ev, ok := sub.Next(context.Background())
		return ok && ev.ID == "e1"
	}, "event delivery")
	waitCond(t, 2*time.Second, func() bool { return store.delivered["obx-1"] }, "mark delivered")
	if !d.Running() {
		t.Fatal("running flag")
	}
	d.Wake()
	<-d.Done()
}

func TestDispatcherRetriesThenDeadLetters(t *testing.T) {
	store := &fakeOutbox{}
	bus := subscription.NewBus()
	defer bus.Close()
	d := New(store, bus, Config{BatchSize: 8, Interval: 5 * time.Millisecond, MaxAttempts: 2, BackoffInitial: 10 * time.Millisecond, BackoffMax: 30 * time.Millisecond}, nil, nil)
	d.SetPublishFn(func(string, events.Envelope) error { return errors.New("publish exploded") })
	store.add(events.Envelope{ID: "e-bad", Type: "x", SessionID: "s1", Sequence: 1})

	runFor(t, d, 3*time.Second, func() bool {
		store.mu.Lock()
		defer store.mu.Unlock()
		return len(store.dead) == 1
	}, "dead letter after retries")
	if store.dead["obx-1"] != "publish exploded" {
		t.Fatalf("dead reason: %v", store.dead)
	}
	if len(store.failed) == 0 {
		t.Fatal("retry via MarkFailed expected before dead")
	}
}

func TestDispatcherBackoffBounds(t *testing.T) {
	d := New(nil, nil, Config{BackoffInitial: 100 * time.Millisecond, BackoffMax: 400 * time.Millisecond}, nil, nil)
	for i := 1; i <= 10; i++ {
		b := d.backoff(i)
		if b < 50*time.Millisecond || b > 450*time.Millisecond {
			t.Fatalf("backoff(%d) out of bounds: %v", i, b)
		}
	}
	if d.Done() == nil || d.Running() {
		t.Fatal("done channel pre-run")
	}
}

func waitCond(t *testing.T, timeout time.Duration, fn func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timeout: %s", what)
}
