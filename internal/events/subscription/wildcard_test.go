package subscription

import (
	"context"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/events"
)

func TestSubscribeAllReceivesEverySession(t *testing.T) {
	bus := NewBus()
	defer bus.Close()
	all := bus.SubscribeAll(Durable, 16)
	one := bus.Subscribe("ses_a", All, 16)

	bus.Publish("ses_a", All, events.Envelope{Type: event.TurnStarted, SessionID: "ses_a", Sequence: 1})
	bus.Publish("ses_b", All, events.Envelope{Type: event.TurnStarted, SessionID: "ses_b", Sequence: 1})
	bus.Publish("ses_a", Ephemeral, events.Envelope{Type: event.MessageDelta, SessionID: "ses_a"})
	bus.Publish("ses_a", All, events.Envelope{Type: event.TurnCompleted, SessionID: "ses_a", Sequence: 2})

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var got []string
	for i := 0; i < 3; i++ {
		env, ok := all.Next(ctx)
		if !ok {
			t.Fatalf("tap closed after %d events", i)
		}
		got = append(got, env.SessionID+":"+env.Type)
	}
	want := []string{"ses_a:turn.started", "ses_b:turn.started", "ses_a:turn.completed"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("tap events = %v, want %v (the durable tap must skip ephemeral events)", got, want)
		}
	}
	select {
	case env := <-all.C:
		t.Fatalf("unexpected extra event %+v", env)
	default:
	}
	// The per-session subscriber is unaffected and sees only its session.
	n := 0
	for {
		select {
		case env := <-one.C:
			if env.SessionID != "ses_a" {
				t.Fatalf("cross-session leak: %+v", env)
			}
			n++
			continue
		default:
		}
		break
	}
	if n != 3 {
		t.Fatalf("session subscriber got %d events, want 3", n)
	}

	all.Unsubscribe()
	bus.Publish("ses_a", All, events.Envelope{Type: event.TurnStarted, SessionID: "ses_a", Sequence: 3})
	if _, ok := all.Next(ctx); ok {
		t.Fatal("event delivered after Unsubscribe")
	}
}

func TestSubscribeAllOverflowDropsOnlyForTheTap(t *testing.T) {
	bus := NewBus()
	defer bus.Close()
	tap := bus.SubscribeAll(All, 1)
	sub := bus.Subscribe("ses_a", All, 8)
	for i := 1; i <= 3; i++ {
		bus.Publish("ses_a", All, events.Envelope{Type: event.TurnStarted, SessionID: "ses_a", Sequence: int64(i)})
	}
	if tap.Dropped() != 2 {
		t.Fatalf("tap dropped = %d, want 2", tap.Dropped())
	}
	if len(sub.C) != 3 || sub.Dropped() != 0 {
		t.Fatalf("session subscriber lost events: len=%d dropped=%d", len(sub.C), sub.Dropped())
	}
}
