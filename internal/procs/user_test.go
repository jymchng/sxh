package procs

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestStopByUserHoldsNoticeForAgentProcess(t *testing.T) {
	h := newHarness(t, nil)
	agent := h.start("sleep 30", nil)
	user := h.start("sleep 30", func(s *StartSpec) { s.StartedBy, s.NotifyOnExit = StartedByUser, false })
	ctx := context.Background()
	for _, id := range []string{agent.ID, user.ID} {
		rec, err := h.m.StopByUser(ctx, id, "")
		if err != nil || rec.Status != StatusKilled || rec.Detail != "stopped by user" {
			t.Fatalf("stop %s: %+v %v", id, rec, err)
		}
	}
	// Stopping again changes nothing and holds no second notice.
	if _, err := h.m.StopByUser(ctx, agent.ID, ""); err != nil {
		t.Fatal(err)
	}
	held, _ := h.store.TakeNotices(ctx, "ses_1")
	if len(held) != 1 || !strings.Contains(held[0], agent.ID) || !strings.HasPrefix(held[0], NoticeStopped+":") {
		t.Fatalf("held notices: %q", held)
	}
	time.Sleep(100 * time.Millisecond)
	if d := h.delivered(); len(d) != 0 {
		t.Fatalf("a user stop must not start a turn: %+v", d)
	}
}

func TestStopMonitorByUserHoldsNotice(t *testing.T) {
	h := newHarness(t, nil)
	mon := h.monitor(MonitorSpec{SessionID: "ses_1", Command: "sleep 30", Description: "watch"})
	rec, err := h.m.StopMonitorByUser(context.Background(), mon.ID)
	if err != nil || rec.State != MonitorStopped {
		t.Fatalf("stop: %+v %v", rec, err)
	}
	held, _ := h.store.TakeNotices(context.Background(), "ses_1")
	if len(held) != 1 || !strings.Contains(held[0], mon.ID) {
		t.Fatalf("held notices: %q", held)
	}
	time.Sleep(100 * time.Millisecond)
	if d := h.delivered(); len(d) != 0 {
		t.Fatalf("a user stop must not start a turn: %+v", d)
	}
}

func TestBackgroundAtTimeoutInsteadOfKill(t *testing.T) {
	h := newHarness(t, nil)
	res, err := h.m.RunForeground(context.Background(), ForegroundSpec{
		SessionID: "ses_1", CallID: "call_t", Command: "echo early; sleep 30", Cwd: h.dir,
		Timeout: 200 * time.Millisecond, AutoBackgroundAfter: time.Hour,
	})
	if err != nil || res.Backgrounded == nil || !res.Auto || res.TimedOut {
		t.Fatalf("want a promotion at the timeout: %+v %v", res, err)
	}
	if _, err := h.m.Stop(context.Background(), res.Backgrounded.ID, "KILL", ""); err != nil {
		t.Fatal(err)
	}
	h.waitStatus(res.Backgrounded.ID, StatusKilled)
}

func TestLogsNeverSplitARune(t *testing.T) {
	h := newHarness(t, nil)
	rec := h.start(`printf 'aé'; sleep 30`, nil) // 'é' is two bytes: offsets 1-2
	eventually(t, "output", func() bool {
		p, _ := h.m.Get(context.Background(), rec.ID)
		return p.OutputBytes == 3
	})
	c, eof, err := h.m.Logs(context.Background(), rec.ID, LogsRequest{MaxBytes: 2})
	if err != nil || eof || string(c.Chunk) != "a" || c.NextOffset != 1 {
		t.Fatalf("first read: %q next=%d eof=%v %v", c.Chunk, c.NextOffset, eof, err)
	}
	c, _, _ = h.m.Logs(context.Background(), rec.ID, LogsRequest{Offset: 1, MaxBytes: 2})
	if string(c.Chunk) != "é" || c.NextOffset != 3 {
		t.Fatalf("second read: %q next=%d", c.Chunk, c.NextOffset)
	}
	_, _ = h.m.Stop(context.Background(), rec.ID, "KILL", "")
}
