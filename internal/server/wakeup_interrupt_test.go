package server_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/events/subscription"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// Wake-ups and the user's interrupt (BG-32; Claude Code 2.1.337,
// docs/cc-parity/goal-deferral.md "Wake-ups, check-ins and the
// interrupt"). Owner report 2026-12-07: after Esc on a shell call the
// scheduled wake-ups still started turns, one after the other.

// wakeupThenHold scripts a turn that sets a wake-up (1 s) and then waits
// on gate in its next model call.
func wakeupThenHold(gate string) *fake.Script {
	return &fake.Script{Rules: []fake.Rule{{
		Name: "work", Match: "^work",
		Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{toolCall("call_w1", "schedule_wakeup", map[string]any{"delay_seconds": 1, "prompt": "wake-check"})}},
			{Hold: gate, Text: []string{"never"}},
		},
	}, {
		Name: "wake", Match: "wake-check", Steps: []fake.ScriptStep{{Text: []string{"checked"}}},
	}}}
}

func (e *e1) liveWakeups() []client.Schedule {
	e.t.Helper()
	list, err := e.c.ScheduleList(context.Background(), e.sid, false)
	if err != nil {
		e.t.Fatal(err)
	}
	var out []client.Schedule
	for _, s := range list {
		if s.Kind == "once" && s.CreatedBy == "agent" {
			out = append(out, s)
		}
	}
	return out
}

// A wake-up that comes due while a turn runs is held (not queued), and
// the user's interrupt of that turn cancels it: no wake-up turn starts.
func TestWakeupInterruptCancelsPendingWakeups(t *testing.T) {
	e := startE1(t, nil)
	f := e.d.Fake()
	f.SetScript(wakeupThenHold("g1"))
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	tr, err := e.c.TurnSubmitWith(ctx, e.sid, "work", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.WaitHeld(ctx, "g1"); err != nil {
		t.Fatal(err)
	}
	// The wake-up is due after 1 s; the turn still runs.
	time.Sleep(1500 * time.Millisecond)
	if got := e.turnsFrom("schedule"); len(got) != 0 {
		t.Fatalf("a wake-up fired while the turn ran: %+v", got[0])
	}
	if live := e.liveWakeups(); len(live) != 1 {
		t.Fatalf("pending wake-ups while the turn runs: %+v", live)
	}
	// The clients are told once (their notice "Pending wakeup cancelled").
	sub := e.d.App.Bus().Subscribe(e.sid, subscription.Ephemeral, 64)
	defer sub.Unsubscribe()
	if _, err := e.c.TurnCancel(ctx, e.sid, tr.ID); err != nil {
		t.Fatal(err)
	}
	e.waitTurn(tr.ID, "CANCELLED")
	told := 0
	for {
		sctx, stop := context.WithTimeout(ctx, 700*time.Millisecond)
		env, ok := sub.Next(sctx)
		stop()
		if !ok {
			break
		}
		if env.Type != "schedule.wakeups_cancelled" {
			continue
		}
		told++
		var n struct {
			Cancelled   int      `json:"cancelled"`
			ScheduleIDs []string `json:"schedule_ids"`
			Reason      string   `json:"reason"`
		}
		if json.Unmarshal(env.Payload, &n) != nil || n.Cancelled != 1 || len(n.ScheduleIDs) != 1 || n.Reason != "interrupt" {
			t.Fatalf("schedule.wakeups_cancelled: %s", env.Payload)
		}
	}
	if told != 1 {
		t.Fatalf("%d schedule.wakeups_cancelled events, want 1", told)
	}
	e.assertQuiet(700*time.Millisecond, "interrupted session with a cancelled wake-up")
	if got := e.turnsFrom("schedule"); len(got) != 0 {
		t.Fatalf("a wake-up turn started after the interrupt: %+v", got[0])
	}
	list, err := e.c.ScheduleList(ctx, e.sid, true)
	if err != nil || len(list) != 1 || list[0].EndReason != "cancelled" || list[0].EndDetail != "interrupt" || list[0].RunCount != 0 {
		t.Fatalf("the wake-up after the interrupt: %+v %v", list, err)
	}
	evs, err := e.d.App.EventsReplay(ctx, e.sid, 0, 1000, []string{"schedule.ended"})
	if err != nil || len(evs) != 1 {
		t.Fatalf("schedule.ended events: %d %v", len(evs), err)
	}
	var p struct {
		Reason string `json:"reason"`
		Detail string `json:"detail"`
	}
	if json.Unmarshal(evs[0].Payload, &p) != nil || p.Reason != "cancelled" || p.Detail != "interrupt" {
		t.Fatalf("schedule.ended: %s", evs[0].Payload)
	}
}

// Held while the turn runs, the wake-up fires once the session is idle.
func TestWakeupHeldWhileTheTurnRunsFiresWhenIdle(t *testing.T) {
	e := startE1(t, nil)
	f := e.d.Fake()
	f.SetScript(wakeupThenHold("g1"))
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	tr, err := e.c.TurnSubmitWith(ctx, e.sid, "work", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.WaitHeld(ctx, "g1"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond)
	if got := e.turnsFrom("schedule"); len(got) != 0 {
		t.Fatalf("a wake-up fired while the turn ran: %+v", got[0])
	}
	f.Release("g1")
	e.waitTurn(tr.ID, "COMPLETED")
	w := e.waitSourceTurn("schedule", "wake-check")
	if w.Metadata["trigger"] != "schedule_wakeup" {
		t.Fatalf("wake-up turn metadata: %v", w.Metadata)
	}
	e.waitTurn(w.ID, "COMPLETED")
}

// schedule.wakeups.cancel is the interrupt of an idle session; schedules
// that are not wake-ups stay, and so does a goal.
func TestWakeupsCancelOnAnIdleSession(t *testing.T) {
	e := startE1(t, nil)
	f := e.d.Fake()
	f.SetScript(toolScript("wake", "^remind me", toolCall("call_w1", "schedule_wakeup", map[string]any{
		"delay_seconds": 2, "prompt": "wake-check",
	})))
	ctx := context.Background()
	tr := e.submit("remind me")
	e.waitTurn(tr.ID, "COMPLETED")
	loop, err := e.c.ScheduleCreate(ctx, e.sid, "loop-check", client.ScheduleCreateOptions{IntervalMS: 60_000})
	if err != nil {
		t.Fatal(err)
	}
	once, err := e.c.ScheduleCreate(ctx, e.sid, "user-once", client.ScheduleCreateOptions{DelayMS: 60_000})
	if err != nil {
		t.Fatal(err)
	}
	got, err := e.c.ScheduleWakeupsCancel(ctx, e.sid)
	if err != nil || len(got) != 1 || got[0].EndReason != "cancelled" || got[0].Prompt != "wake-check" {
		t.Fatalf("schedule.wakeups.cancel: %+v %v", got, err)
	}
	// Nothing is left to cancel the second time.
	if again, err := e.c.ScheduleWakeupsCancel(ctx, e.sid); err != nil || len(again) != 0 {
		t.Fatalf("second schedule.wakeups.cancel: %+v %v", again, err)
	}
	time.Sleep(2500 * time.Millisecond)
	if got := e.turnsFrom("schedule"); len(got) != 0 {
		t.Fatalf("the cancelled wake-up fired: %+v", got[0])
	}
	for _, id := range []string{loop.ID, once.ID} {
		s, err := e.c.ScheduleGet(ctx, id)
		if err != nil || s.EndReason != "" {
			t.Fatalf("schedule %s after the interrupt: %+v %v", id, s, err)
		}
	}
}

// The interrupt of the wake-up's own turn cancels the wake-up that turn
// set for later (the loop ends).
func TestWakeupInterruptDuringAWakeupTurn(t *testing.T) {
	e := startE1(t, nil)
	f := e.d.Fake()
	f.SetScript(&fake.Script{Rules: []fake.Rule{{
		Name: "start", Match: "^start",
		Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{toolCall("call_w1", "schedule_wakeup", map[string]any{"delay_seconds": 1, "prompt": "tick-check"})}},
			{Text: []string{"armed"}},
		},
	}, {
		Name: "tick", Match: "tick-check",
		Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{toolCall("call_w2", "schedule_wakeup", map[string]any{"delay_seconds": 1, "prompt": "tick-check"})}},
			{Hold: "g2", Text: []string{"never"}},
		},
	}}})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	e.submit("start")
	if err := f.WaitHeld(ctx, "g2"); err != nil {
		t.Fatal(err)
	}
	ticks := e.turnsFrom("schedule")
	if len(ticks) != 1 {
		t.Fatalf("%d wake-up turns, want 1", len(ticks))
	}
	w := ticks[0]
	if _, err := e.c.TurnCancel(ctx, e.sid, w.ID); err != nil {
		t.Fatal(err)
	}
	e.waitTurn(w.ID, "CANCELLED")
	time.Sleep(1500 * time.Millisecond)
	if got := e.turnsFrom("schedule"); len(got) != 1 {
		t.Fatalf("%d wake-up turns, want the interrupted one only", len(got))
	}
	if live := e.liveWakeups(); len(live) != 0 {
		t.Fatalf("pending wake-ups after the interrupt: %+v", live)
	}
}

// Cancelling a turn that only waits in the queue interrupts nothing: the
// pending wake-up stays.
func TestWakeupKeptWhenAQueuedTurnIsCancelled(t *testing.T) {
	e := startE1(t, nil)
	f := e.d.Fake()
	f.SetScript(&fake.Script{Rules: []fake.Rule{{
		Name: "work", Match: "^work",
		Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{toolCall("call_w1", "schedule_wakeup", map[string]any{"delay_seconds": 600, "prompt": "wake-check"})}},
			{Hold: "g1", Text: []string{"done"}},
		},
	}, {
		Name: "later", Match: "^later", Steps: []fake.ScriptStep{{Text: []string{"ok"}}},
	}}})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	tr, err := e.c.TurnSubmitWith(ctx, e.sid, "work", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.WaitHeld(ctx, "g1"); err != nil {
		t.Fatal(err)
	}
	q, err := e.c.TurnSubmitWith(ctx, e.sid, "later", client.SubmitOptions{Queue: true, Delivery: "turn_end"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.TurnCancel(ctx, e.sid, q.ID); err != nil {
		t.Fatal(err)
	}
	e.waitTurn(q.ID, "CANCELLED")
	if live := e.liveWakeups(); len(live) != 1 {
		t.Fatalf("pending wake-ups after a queued turn was cancelled: %+v", live)
	}
	f.Release("g1")
	e.waitTurn(tr.ID, "COMPLETED")
	if live := e.liveWakeups(); len(live) != 1 {
		t.Fatalf("pending wake-ups after the turn completed: %+v", live)
	}
}
