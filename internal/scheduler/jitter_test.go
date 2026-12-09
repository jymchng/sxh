package scheduler

import (
	"context"
	"math"
	"testing"
	"time"
)

// Claude Code 2.1.337's fraction of a job id (the bundle's I).
func TestJitterFrac(t *testing.T) {
	for id, want := range map[string]float64{
		"00000000": 0, "80000000": 0.5, "ffffffff": 4294967295.0 / 4294967296, "40000000ab": 0.25,
		"sch_1": 0, "ab_zzzzz": float64(0xab) / 4294967296, "": 0,
	} {
		if got := JitterFrac(id); math.Abs(got-want) > 1e-12 {
			t.Errorf("JitterFrac(%q) = %v, want %v", id, got, want)
		}
	}
}

// BG-22: a job of the cron tools runs with Claude Code's per-job
// offset: a recurring job up to half its period late (at most 30
// minutes), a one-shot on :00 or :30 up to 90 seconds early, a
// 5-minute job 15 seconds before its period ends.
func TestCronJitter(t *testing.T) {
	h := newHarness(t, nil) // now = 10:00:30 UTC
	ctx := context.Background()
	now := h.now
	mk := func(id, cron, by string, maxRuns int) *Schedule {
		t.Helper()
		sch, err := h.svc.Create(ctx, CreateSpec{SessionID: "ses_1", Prompt: "p", Cron: cron, CreatedBy: by, MaxRuns: maxRuns, ID: id})
		if err != nil {
			t.Fatal(err)
		}
		if sch.ID != id {
			t.Fatalf("id = %s, want %s", sch.ID, id)
		}
		return sch
	}
	base := now.In(time.Local)
	next := func(min int) time.Time { // the next hh:min after now, local
		n := time.Date(base.Year(), base.Month(), base.Day(), base.Hour(), min, 0, 0, time.Local)
		if !n.After(base) {
			n = n.Add(time.Hour)
		}
		return n.UTC()
	}
	// Hourly, fraction 0.5: 0.5 * 0.5 * 60 min = 15 minutes late.
	if got, want := *mk("80000000", "7 * * * *", CreatedByAgent, 0).NextRunAt, next(7).Add(15*time.Minute); !got.Equal(want) {
		t.Errorf("hourly: next run %s, want %s", got, want)
	}
	// Daily, fraction ~1: capped at 30 minutes.
	d := mk("ffffffff", "7 * * * 1-5", CreatedByAgentDurable, 0)
	if shift := d.NextRunAt.Sub(d.NextRunAt.Truncate(time.Hour)) - 7*time.Minute; shift < 29*time.Minute || shift > 30*time.Minute {
		t.Errorf("capped: shift %s", shift)
	}
	// Every 5 minutes: 4m45s after the creation, then after each run.
	five := mk("00000000", "*/5 * * * *", CreatedByAgent, 0)
	if want := now.Add(5*time.Minute - 15*time.Second); !five.NextRunAt.Equal(want) {
		t.Errorf("5 minutes: next run %s, want %s", five.NextRunAt, want)
	}
	// One-shot on :30, fraction 0.5: 45 seconds early.
	if got, want := *mk("80000001", "30 * * * *", CreatedByAgent, 1).NextRunAt, next(30).Add(-45*time.Second); got.Sub(want).Abs() > time.Millisecond {
		t.Errorf("one-shot :30: next run %s, want %s", got, want)
	}
	// One-shot off the half hour: exact.
	if got, want := *mk("80000002", "17 * * * *", CreatedByAgent, 1).NextRunAt, next(17); !got.Equal(want) {
		t.Errorf("one-shot :17: next run %s, want %s", got, want)
	}
	// A schedule made through the protocol runs at its exact time.
	if got, want := *mk("80000003", "7 * * * *", CreatedByUser, 0).NextRunAt, next(7); !got.Equal(want) {
		t.Errorf("user schedule: next run %s, want %s", got, want)
	}
	// A taken id is refused.
	if _, err := h.svc.Create(ctx, CreateSpec{SessionID: "ses_1", Prompt: "p", Cron: "7 * * * *", ID: "80000000"}); err == nil {
		t.Error("a second schedule with the same id was created")
	}
}

// CLAUDE_CODE_DISABLE_CRON: nothing of the session fires while it is
// set; the schedule stays and fires once it is cleared.
func TestSchedulesDisabled(t *testing.T) {
	h := newHarness(t, nil)
	off := true
	h.svc.deps.Disabled = func(_ context.Context, sessionID string) bool { return off && sessionID == "ses_1" }
	ctx := context.Background()
	sch, err := h.svc.Create(ctx, CreateSpec{SessionID: "ses_1", Prompt: "p", IntervalMS: 60000})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.Create(ctx, CreateSpec{SessionID: "ses_2", Prompt: "q", IntervalMS: 60000}); err != nil {
		t.Fatal(err)
	}
	h.advance(61 * time.Second)
	if n := h.firedCount(); n != 1 || h.fired[0].session != "ses_2" {
		t.Fatalf("fired %d (%+v), want only ses_2", n, h.fired)
	}
	if got := h.get(sch.ID); got.Ended() || got.RunCount != 0 {
		t.Fatalf("disabled schedule: %+v", got)
	}
	off = false
	h.advance(time.Second)
	if got := h.get(sch.ID); got.RunCount != 1 {
		t.Fatalf("after the switch is cleared: run_count %d, want 1", got.RunCount)
	}
}

// A recurring job of the cron tools that reached its age limit runs one
// last time at its next due time, with Claude Code's note, and ends.
func TestCronFinalRun(t *testing.T) {
	h := newHarness(t, func(c *Config) { c.DefaultExpiry = 90 * time.Minute })
	ctx := context.Background()
	sch, err := h.svc.Create(ctx, CreateSpec{SessionID: "ses_1", Prompt: "check", Cron: "*/30 * * * *", CreatedBy: CreatedByAgent, ID: "00000000"})
	if err != nil {
		t.Fatal(err)
	}
	// Created 10:00:30, expires 11:30:30.
	h.advance(89 * time.Minute) // 11:29:30: a run, not the last
	before := h.firedCount()
	if got := h.get(sch.ID); before != 1 || got.Ended() {
		t.Fatalf("before the expiry: fired %d, %+v", before, got)
	}
	h.advance(time.Minute) // 11:30:30: due and aged out, the last run
	got := h.get(sch.ID)
	if !got.Ended() || got.EndReason != EndExpired || got.EndDetail != DetailFinalRun {
		t.Fatalf("after the last run: %+v", got)
	}
	if n := h.firedCount(); n != before+2 {
		t.Fatalf("the last run delivered %d inputs, want the prompt and the note", n-before)
	}
	want := "Recurring job 00000000 (cron */30 * * * *) has had its last run, just now, and is deleted: a recurring job ends 90m after it is created. Tell the user that it has ended, and that they can ask you to create it again. Do not create it again unless they ask."
	if h.fired[before].input != "check" || h.fired[before+1].input != want {
		t.Fatalf("last run inputs:\n%q\n%q", h.fired[before].input, h.fired[before+1].input)
	}
	// A schedule made through the protocol still ends at its expiry.
	u, _ := h.svc.Create(ctx, CreateSpec{SessionID: "ses_1", Prompt: "p", Cron: "*/30 * * * *"})
	h.advance(91 * time.Minute)
	if got := h.get(u.ID); !got.Ended() || got.EndDetail != "" {
		t.Fatalf("user schedule after its expiry: %+v", got)
	}
}
