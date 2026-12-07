package app

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// Wake-ups and the interrupt keys as Claude Code 2.1.337 (BG-32;
// docs/cc-parity/goal-deferral.md "Wake-ups, check-ins and the
// interrupt").

func wakeupFixture(t *testing.T) *fixture {
	t.Helper()
	f := tui5Fixture(t, append([]string{"wakeup_interrupt"}, tui5Features...)...)
	f.route(router{"schedule.wakeups.cancel": okv(map[string]any{"cancelled": 1})})
	return f
}

// pendingWakeup: the agent set a wake-up that has not fired.
func pendingWakeup(f *fixture, id string) {
	f.emit(f.ev("schedule.created", map[string]any{"schedule_id": id, "schedule": map[string]any{
		"id": id, "session_id": "ses-1", "prompt": "Check the log", "kind": "once", "created_by": "agent", "enabled": true}}))
}

// wakeupsCancelled is what the daemon sends for a cancel.
func wakeupsCancelled(f *fixture, ids ...string) {
	evs := []state.Event{}
	for _, id := range ids {
		evs = append(evs, f.ev("schedule.ended", map[string]any{"schedule_id": id, "reason": "cancelled", "detail": "interrupt"}))
	}
	evs = append(evs, f.eph("schedule.wakeups_cancelled", map[string]any{"session_id": "ses-1", "cancelled": len(ids), "schedule_ids": ids, "reason": "interrupt"}))
	f.emit(evs...)
}

func (f *fixture) wakeupCancels() int { return len(f.link.CallsTo("schedule.wakeups.cancel")) }

func TestEscOnIdleCancelsPendingWakeup(t *testing.T) {
	f := wakeupFixture(t)
	pendingWakeup(f, "sch_1")
	f.advance(2 * time.Second)
	f.key("esc")
	if p := f.lastCall("schedule.wakeups.cancel"); p["session_id"] != "ses-1" {
		t.Fatalf("schedule.wakeups.cancel %+v", p)
	}
	wakeupsCancelled(f, "sch_1")
	if got := f.toast(); got != "Pending wakeup cancelled" {
		t.Fatalf("notice %q", got)
	}
	if row := f.noticeRow(); !strings.HasSuffix(strings.TrimRight(row, " "), "Pending wakeup cancelled") {
		t.Fatalf("notifications row %q", row)
	}
	// 8 s, as Claude Code.
	f.advance(7900 * time.Millisecond)
	if f.toast() == "" {
		t.Fatal("the notice left before 8 s")
	}
	f.advance(200 * time.Millisecond)
	if got := f.toast(); got != "" {
		t.Fatalf("notice after 8 s: %q", got)
	}
	// Nothing is pending now: Esc does not call again.
	f.key("esc")
	if n := f.wakeupCancels(); n != 1 {
		t.Fatalf("%d cancel calls, want 1", n)
	}
}

// With a draft Esc belongs to the draft and the wake-up is kept; the
// Esc right after the one that cleared the draft is a repeat and keeps
// it too, with the notice; after a pause Esc cancels it.
func TestEscWithADraftKeepsTheWakeup(t *testing.T) {
	f := wakeupFixture(t)
	pendingWakeup(f, "sch_1")
	f.advance(2 * time.Second)
	f.typeText("x")
	f.key("esc")
	f.advance(250 * time.Millisecond)
	f.key("esc")
	if !f.m.comp.Empty() || f.wakeupCancels() != 0 {
		t.Fatalf("after Esc Esc on a draft: empty=%v, %d cancel calls", f.m.comp.Empty(), f.wakeupCancels())
	}
	f.advance(300 * time.Millisecond)
	f.key("esc")
	if got := f.toast(); got != "/loop kept · pause, then Esc to stop it" || f.wakeupCancels() != 0 {
		t.Fatalf("repeated Esc: notice %q, %d cancel calls", got, f.wakeupCancels())
	}
	// 3 s.
	f.advance(3100 * time.Millisecond)
	if got := f.toast(); got != "" {
		t.Fatalf("kept notice after 3 s: %q", got)
	}
	f.key("esc")
	if f.wakeupCancels() != 1 {
		t.Fatal("Esc after a pause did not cancel the wake-up")
	}
}

// Ctrl+C on the idle session cancels the wake-up first: the draft stays
// and exit is not armed.
func TestCtrlCOnIdleCancelsPendingWakeup(t *testing.T) {
	f := wakeupFixture(t)
	pendingWakeup(f, "sch_1")
	f.advance(2 * time.Second)
	f.typeText("draft")
	f.key("ctrl+c")
	if f.wakeupCancels() != 1 || f.m.comp.Empty() {
		t.Fatalf("Ctrl+C with a draft: %d cancel calls, empty=%v", f.wakeupCancels(), f.m.comp.Empty())
	}
	if got := f.toast(); strings.Contains(got, "again to exit") || f.m.quiting {
		t.Fatalf("Ctrl+C armed exit: %q", got)
	}
	wakeupsCancelled(f, "sch_1")
	if got := f.toast(); got != "Pending wakeup cancelled" {
		t.Fatalf("notice %q", got)
	}
	// Without a wake-up Ctrl+C is the draft's again.
	f.advance(2 * time.Second)
	f.key("ctrl+c")
	if !f.m.comp.Empty() || f.wakeupCancels() != 1 {
		t.Fatalf("second Ctrl+C: empty=%v, %d cancel calls", f.m.comp.Empty(), f.wakeupCancels())
	}
}

// Esc on a running turn is turn.cancel (the daemon cancels the wake-ups
// with it and says so); schedules that are not wake-ups are never
// cancelled by Esc, nor anything on a daemon without the feature.
func TestEscWakeupScope(t *testing.T) {
	f := wakeupFixture(t)
	pendingWakeup(f, "sch_1")
	startTurn(f, "t1", "work", 1)
	f.advance(2 * time.Second)
	f.key("esc")
	if len(f.link.CallsTo("turn.cancel")) != 1 || f.wakeupCancels() != 0 {
		t.Fatalf("Esc on a running turn: calls %+v", f.link.Calls())
	}
	wakeupsCancelled(f, "sch_1")
	if got := f.toast(); got != "Pending wakeup cancelled" {
		t.Fatalf("notice %q", got)
	}

	g := wakeupFixture(t)
	g.emit(g.ev("schedule.created", map[string]any{"schedule_id": "sch_2", "schedule": map[string]any{
		"id": "sch_2", "prompt": "check CI", "kind": "recurring", "interval_ms": 300000, "created_by": "user", "enabled": true}}))
	g.emit(g.ev("schedule.created", map[string]any{"schedule_id": "sch_3", "schedule": map[string]any{
		"id": "sch_3", "prompt": "once", "kind": "once", "created_by": "user", "enabled": true}}))
	g.advance(2 * time.Second)
	g.key("esc")
	g.key("ctrl+c")
	if g.wakeupCancels() != 0 {
		t.Fatal("a schedule that is not a wake-up was cancelled")
	}

	h := tui5Fixture(t) // no wakeup_interrupt feature
	pendingWakeup(h, "sch_1")
	h.advance(2 * time.Second)
	h.key("esc")
	if len(h.link.CallsTo("schedule.wakeups.cancel")) != 0 {
		t.Fatal("schedule.wakeups.cancel called on a daemon without the feature")
	}
}
