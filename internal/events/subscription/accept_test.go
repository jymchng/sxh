package subscription

import (
	"testing"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/events"
)

// PERF-WIRE-15: an optional event reaches only the subscriptions of its
// session that accepted it; Wants follows the live subscriptions.
func TestOptionalEventReachesOnlyAcceptingSubscriptions(t *testing.T) {
	b := NewBus()
	plain := b.Subscribe("s", Ephemeral, 8)
	wants := b.Subscribe("s", Ephemeral, 8)
	other := b.Subscribe("o", Ephemeral, 8)
	tap := b.Subscribe(AllSessions, All, 8)
	other.Accept(event.ContextChanged)
	if b.Wants("s", event.ContextChanged) {
		t.Fatal("Wants before any subscription of s accepted")
	}
	wants.Accept(event.ContextChanged, event.ContextChanged, "")
	if !b.Wants("s", event.ContextChanged) || b.Wants("s", "other.event") {
		t.Fatal("Wants does not follow Accept")
	}
	b.PublishAccepted("s", event.ContextChanged, events.Envelope{Type: event.ContextChanged, SessionID: "s"})
	if len(wants.C) != 1 {
		t.Fatalf("the accepting subscription got %d events", len(wants.C))
	}
	for name, s := range map[string]*Subscription{"plain": plain, "other session": other, "cross-session tap": tap} {
		if len(s.C) != 0 {
			t.Errorf("%s subscription got the optional event", name)
		}
	}
	wants.Unsubscribe()
	if b.Wants("s", event.ContextChanged) {
		t.Fatal("Wants after the accepting subscription ended")
	}
}
