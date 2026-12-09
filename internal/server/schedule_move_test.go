package server_test

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/scheduler"
)

// /loop is Claude Code's skill: the model makes the job with CronCreate,
// so the loop carries Claude Code's cron jitter. schedule.move (what the
// TUI's /clear uses) hands the job to the new session with its id, so
// the jitter stays, as Claude Code's loops survive /clear unchanged.
func TestLoopJobIsJitteredAndKeepsItAcrossMove(t *testing.T) {
	e := startE1(t, nil)
	ctx := context.Background()
	r, err := e.c.CommandsRender(ctx, e.sid, "loop", "10m check the build")
	if err != nil || !strings.Contains(r.Prompt, "CronCreate") {
		t.Fatalf("render loop = %+v %v", r, err)
	}
	e.d.Fake().SetScript(toolScript("loop", "schedule a recurring or self-paced prompt", toolCall("call_cron", "CronCreate", map[string]any{
		"cron": "*/10 * * * *", "prompt": "check the build", "recurring": true,
	})))
	e.submit(r.Prompt)
	e.waitIdle()
	list, err := e.c.ScheduleList(ctx, e.sid, false)
	if err != nil || len(list) != 1 {
		t.Fatalf("schedules = %+v, %v", list, err)
	}
	job := list[0]
	if !regexp.MustCompile(`^[0-9a-f]{8}$`).MatchString(job.ID) || job.CreatedBy != scheduler.CreatedByAgent || job.NextRunAt == nil {
		t.Fatalf("job = %+v", job)
	}
	// Every 10 minutes: up to half the period late, by the id's fraction.
	next := job.NextRunAt.In(time.Local)
	boundary := next.Truncate(10 * time.Minute)
	if _, off := next.Zone(); off%600 != 0 {
		t.Skip("local time zone not aligned to 10 minutes")
	}
	shift := next.Sub(boundary)
	want := time.Duration(scheduler.JitterFrac(job.ID) * 0.5 * float64(10*time.Minute))
	if (shift - want).Abs() > time.Second {
		t.Fatalf("shift %s, want %s (id %s)", shift, want, job.ID)
	}

	// /clear: the job moves to the new session unchanged.
	to := e.newSession("cleared")
	moved, err := e.c.ScheduleMove(ctx, job.ID, to)
	if err != nil || moved.ID != job.ID || moved.SessionID != to || !moved.NextRunAt.Equal(*job.NextRunAt) ||
		moved.CreatedBy != scheduler.CreatedByAgent || moved.Cron != job.Cron {
		t.Fatalf("moved = %+v, %v (was %+v)", moved, err, job)
	}
	if l, _ := e.c.ScheduleList(ctx, e.sid, false); len(l) != 0 {
		t.Fatalf("the old session still has %+v", l)
	}
	if l, _ := e.c.ScheduleList(ctx, to, false); len(l) != 1 || l[0].ID != job.ID {
		t.Fatalf("the new session has %+v", l)
	}

	// A client that does not control the job's session cannot take it.
	other := e.d.Client(t)
	created, err := other.SessionCreate(ctx, "other", e.ws, "")
	if err != nil {
		t.Fatal(err)
	}
	mine := created["id"].(string)
	if _, err := other.SessionAttach(ctx, mine, "controller"); err != nil {
		t.Fatal(err)
	}
	if _, err := other.ScheduleMove(ctx, job.ID, mine); err == nil {
		t.Fatal("a client moved a schedule of a session it does not control")
	}
}
