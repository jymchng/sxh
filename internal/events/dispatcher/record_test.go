package dispatcher

import (
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/events/outbox"
)

// An event whose outbox read comes before its commit's hand-off is
// delivered once, marked as read from the outbox; a handed-over event
// is not marked and keeps its record.
func TestDispatcherMarksOutboxReads(t *testing.T) {
	f, rec := newFake(), newRecorder()
	d := New(f, nil, testConfig(), nil, nil)
	d.SetPublishFn(rec.publish)
	got := make(chan events.Envelope, 4)
	d.SetAttachFn(func(env events.Envelope) events.Envelope { got <- env; return env })
	start(t, d)
	next := func() events.Envelope {
		t.Helper()
		select {
		case env := <-got:
			return env
		case <-time.After(5 * time.Second):
			t.Fatal("no delivery")
			return events.Envelope{}
		}
	}
	first := f.commit("s", "turn.queued")
	d.WakeSession("s") // the read comes between the commit and its hand-off
	if env := next(); !env.FromOutbox || env.Record != nil {
		t.Errorf("read from the outbox: FromOutbox %v, record %v", env.FromOutbox, env.Record)
	}
	first.Record = "late"
	d.Handoff("s", []events.Envelope{first})
	// No read may come between this commit and its hand-off: the lane can
	// still be finishing the first event, or look for new ones.
	second := f.commitThen("s", "turn.started", func(env events.Envelope) {
		env.Record = "turn"
		d.Handoff("s", []events.Envelope{env})
	})
	if env := next(); env.ID != second.ID || env.FromOutbox || env.Record != "turn" {
		t.Errorf("handed over: %+v", env)
	}
}

// A hand-off gives its record to the entry the outbox read left waiting.
func TestLaneTakesLateRecord(t *testing.T) {
	l := &lane{}
	l.insertLocked(outbox.Delivery{Envelope: events.Envelope{Sequence: 1, FromOutbox: true}, Attempts: 1})
	l.insertLocked(outbox.Delivery{Envelope: events.Envelope{Sequence: 1, Record: "turn"}})
	if len(l.mem) != 1 || l.mem[0].Envelope.Record != "turn" || l.mem[0].Attempts != 1 {
		t.Errorf("waiting entry: %+v", l.mem)
	}
	if l.mem[0].Envelope.FromOutbox {
		t.Error("a handed-over entry still counts as read from the outbox")
	}
	// The read that comes after the hand-off, with a retry time.
	l = &lane{}
	l.insertLocked(outbox.Delivery{Envelope: events.Envelope{Sequence: 1, Record: "turn"}})
	l.insertLocked(outbox.Delivery{Envelope: events.Envelope{Sequence: 1, FromOutbox: true}, NotBefore: time.Now()})
	if len(l.mem) != 1 || l.mem[0].Envelope.Record != "turn" || l.mem[0].Envelope.FromOutbox || l.mem[0].NotBefore.IsZero() {
		t.Errorf("a read after the hand-off: %+v", l.mem)
	}
}
