package scheduler

import (
	"context"
	"testing"
	"time"
)

// Wake-ups and the interrupt (BG-32; Claude Code 2.1.337: no scheduled
// task fires while a turn runs, and a user abort cancels every pending
// dynamic /loop wake-up).

// A due wake-up waits while the session is busy and fires once it is
// idle; other schedules are not held.
func TestWakeupHeldWhileTheSessionIsBusy(t *testing.T) {
	h := newHarness(t, nil)
	busy := true
	h.svc.deps.SessionBusy = func(_ context.Context, sessionID string) bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return busy && sessionID == "ses_1"
	}
	ctx := context.Background()
	w, err := h.svc.Wakeup(ctx, "ses_1", 30*time.Second, "check the log")
	if err != nil {
		t.Fatal(err)
	}
	loop, err := h.svc.Create(ctx, CreateSpec{SessionID: "ses_1", Prompt: "loop", IntervalMS: 60_000})
	if err != nil {
		t.Fatal(err)
	}
	if n := h.advance(time.Minute); n != 1 || h.fired[0].input != "loop" {
		t.Fatalf("while busy: %d fired %+v, want the interval schedule only", n, h.fired)
	}
	if cur := h.get(w.ID); cur.Ended() || cur.RunCount != 0 || cur.NextRunAt == nil {
		t.Fatalf("held wake-up: %+v", cur)
	}
	if n := h.advance(5 * time.Second); n != 0 {
		t.Fatalf("held wake-up fired while busy: %d", n)
	}
	h.mu.Lock()
	busy = false
	h.mu.Unlock()
	if n := h.advance(time.Second); n != 1 {
		t.Fatalf("idle: %d fired, want the wake-up", n)
	}
	if f := h.fired[1]; f.meta[MetaKind] != KindWakeup || f.meta[MetaScheduleID] != w.ID {
		t.Fatalf("wake-up run: %+v", f)
	}
	if cur := h.get(w.ID); cur.EndReason != EndCompleted {
		t.Fatalf("wake-up after its run: %+v", cur)
	}
	_ = loop
}

// CancelWakeups ends the session's pending wake-ups only.
func TestCancelWakeups(t *testing.T) {
	h := newHarness(t, nil)
	ctx := context.Background()
	w1, _ := h.svc.Wakeup(ctx, "ses_1", time.Minute, "one")
	w2, _ := h.svc.Wakeup(ctx, "ses_1", 2*time.Minute, "two")
	other, _ := h.svc.Wakeup(ctx, "ses_2", time.Minute, "other session")
	loop, _ := h.svc.Create(ctx, CreateSpec{SessionID: "ses_1", Prompt: "loop", IntervalMS: 600_000})
	once, _ := h.svc.Create(ctx, CreateSpec{SessionID: "ses_1", Prompt: "user one-shot", DelayMS: 600_000})
	cronOnce, _ := h.svc.Create(ctx, CreateSpec{SessionID: "ses_1", Prompt: "agent cron", Cron: "0 9 * * *", MaxRuns: 1, CreatedBy: CreatedByAgent})
	got, err := h.svc.CancelWakeups(ctx, "ses_1")
	if err != nil || len(got) != 2 {
		t.Fatalf("CancelWakeups: %d %v", len(got), err)
	}
	for _, id := range []string{w1.ID, w2.ID} {
		if cur := h.get(id); cur.EndReason != EndCancelled || cur.EndDetail != DetailInterrupt || cur.NextRunAt != nil || cur.RunCount != 0 {
			t.Fatalf("cancelled wake-up: %+v", cur)
		}
	}
	for _, s := range []*Schedule{other, loop, once, cronOnce} {
		if cur := h.get(s.ID); cur.Ended() {
			t.Fatalf("%q was cancelled: %+v", s.Prompt, cur)
		}
	}
	ended := h.store.eventsOf(EventEnded)
	if len(ended) != 2 || ended[0].Payload["reason"] != EndCancelled || ended[0].Payload["detail"] != DetailInterrupt {
		t.Fatalf("schedule.ended events: %+v", ended)
	}
	if again, err := h.svc.CancelWakeups(ctx, "ses_1"); err != nil || len(again) != 0 {
		t.Fatalf("second CancelWakeups: %d %v", len(again), err)
	}
	// Nothing of ses_1's wake-ups fires afterwards.
	h.advance(3 * time.Minute)
	for _, f := range h.fired {
		if f.session == "ses_1" && f.meta[MetaKind] == KindWakeup {
			t.Fatalf("a cancelled wake-up fired: %+v", f)
		}
	}
	if cur := h.get(other.ID); cur.EndReason != EndCompleted {
		t.Fatalf("the other session's wake-up: %+v", cur)
	}
}
