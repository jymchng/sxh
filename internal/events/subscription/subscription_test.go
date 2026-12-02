package subscription

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/events"
)

func env(seq int64, durable bool) events.Envelope {
	typ := event.MessageDelta
	if durable {
		typ = event.TurnStarted
	}
	return events.Envelope{ID: fmt.Sprintf("e%d", seq), Type: typ, SessionID: "s1", Sequence: seq}
}

func TestPublishSubscribeKindFiltering(t *testing.T) {
	bus := NewBus()
	defer bus.Close()
	dur := bus.Subscribe("s1", Durable, 16)
	eph := bus.Subscribe("s1", Ephemeral, 16)
	all := bus.Subscribe("s1", All, 16)

	bus.Publish("s1", Durable, env(1, true))
	bus.Publish("s1", Ephemeral, env(2, false))

	ctx := context.Background()
	ev, ok := dur.Next(ctx)
	if !ok || ev.Kind() != events.KindDurable {
		t.Fatalf("durable subscriber got %v %v", ev, ok)
	}
	nctx, ncancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer ncancel()
	if ev, ok := dur.Next(nctx); ok {
		t.Fatalf("durable subscriber must not receive ephemeral: %v", ev)
	}
	ev2, ok2 := eph.Next(ctx)
	if !ok2 || ev2.Kind() != events.KindEphemeral {
		t.Fatalf("ephemeral subscriber got %v %v", ev2, ok2)
	}
	for i := 0; i < 2; i++ {
		if _, ok := all.Next(ctx); !ok {
			t.Fatal("all subscriber lost an event")
		}
	}
}

func TestSessionIsolation(t *testing.T) {
	bus := NewBus()
	defer bus.Close()
	a := bus.Subscribe("a", All, 8)
	b := bus.Subscribe("b", All, 8)
	bus.Publish("a", Durable, env(1, true))
	ctx := context.Background()
	if ev, ok := a.Next(ctx); !ok || ev.Sequence != 1 {
		t.Fatalf("a lost event: %v %v", ev, ok)
	}
	select {
	case ev := <-b.C:
		t.Fatalf("cross-session leakage: %v", ev)
	default:
	}
	sessions := bus.Sessions()
	sort.Strings(sessions)
	if len(sessions) != 2 || sessions[0] != "a" || sessions[1] != "b" {
		t.Fatalf("bus accounting wrong: %v", sessions)
	}
	if bus.SubscriberCount("b") != 1 || bus.TotalSubscribers() != 2 {
		t.Fatalf("bus accounting wrong: %v", sessions)
	}
}

func TestBackpressureDropsAndCounts(t *testing.T) {
	bus := NewBus()
	sub := bus.Subscribe("s", All, 2)
	for i := 1; i <= 10; i++ {
		bus.Publish("s", Durable, env(int64(i), true))
	}
	if got := sub.Dropped(); got != 8 {
		t.Fatalf("dropped = %d, want 8", got)
	}
	if got := bus.Dropped(); got != 8 {
		t.Fatalf("bus dropped = %d", got)
	}
	// Buffer still carries exactly the first two events.
	ctx := context.Background()
	for i := 1; i <= 2; i++ {
		ev, ok := sub.Next(ctx)
		if !ok || ev.Sequence != int64(i) {
			t.Fatalf("buffered event %d wrong: %v %v", i, ev, ok)
		}
	}
}

func TestUnsubscribeStopsDeliveryNoLeak(t *testing.T) {
	bus := NewBus()
	sub := bus.Subscribe("s", All, 4)
	sub.Unsubscribe()
	sub.Unsubscribe() // idempotent
	bus.Publish("s", Durable, env(9, true))
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, ok := sub.Next(ctx); ok {
		t.Fatal("unsubscribed subscriber must not receive events")
	}
	if bus.SubscriberCount("s") != 0 {
		t.Fatal("subscriber not removed")
	}
	bus.Publish("s", Durable, env(10, true)) // must not panic
}

func TestDrainAfterUnsubscribe(t *testing.T) {
	bus := NewBus()
	sub := bus.Subscribe("s", All, 4)
	bus.Publish("s", Durable, env(1, true))
	bus.Publish("s", Durable, env(2, true))
	sub.Unsubscribe()
	// Buffered events remain readable after unsubscribe.
	ctx := context.Background()
	for i := 1; i <= 2; i++ {
		ev, ok := sub.Next(ctx)
		if !ok || ev.Sequence != int64(i) {
			t.Fatalf("buffered event after unsubscribe lost: %d %v %v", i, ev, ok)
		}
	}
}

func TestBusCloseReleasesSubscribers(t *testing.T) {
	bus := NewBus()
	sub := bus.Subscribe("s", All, 4)
	bus.Close()
	bus.Close() // idempotent
	select {
	case <-sub.Done:
	case <-time.After(time.Second):
		t.Fatal("bus close must close subscription Done")
	}
	bus.Publish("s", Durable, env(1, true)) // no-op, no panic
}

func TestConcurrentPublishUnsubscribe(t *testing.T) {
	bus := NewBus()
	var wg sync.WaitGroup
	subs := make([]*Subscription, 4)
	for i := range subs {
		subs[i] = bus.Subscribe("s", All, 2048)
	}
	for p := 0; p < 4; p++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 500; i++ {
				bus.Publish("s", Durable, env(int64(i), true))
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 500; i++ {
			subs[i%len(subs)].Unsubscribe()
			subs[i%len(subs)] = bus.Subscribe("s", All, 64)
		}
	}()
	wg.Wait()
	for _, s := range subs {
		s.Unsubscribe()
	}
	bus.Close()
}
