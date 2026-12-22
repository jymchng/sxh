package history_test

import (
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/history"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

// D353-39: what an idle compaction cannot free (the system prompt, the
// tools, the instruction files; what the last idle compaction left)
// does not count towards it: the rest must reach half the minimum.
func TestIdleWorthwhile(t *testing.T) {
	const min = 200000
	for _, tc := range []struct {
		name               string
		real, fixed, floor int64
		want               bool
	}{
		{"a plain session at the minimum", 200000, 25000, 0, true},
		{"many tools, a long conversation", 300000, 150000, 0, true},
		{"many tools, a short conversation", 220000, 150000, 0, false},
		{"just after an idle compaction", 205000, 30000, 203000, false},
		{"the conversation grew again", 310000, 30000, 203000, true},
		{"the estimate of the fixed part is the larger", 260000, 180000, 150000, false},
		{"exactly half the minimum can be freed", 250000, 150000, 0, true},
	} {
		if got := history.IdleWorthwhile(tc.real, tc.fixed, tc.floor, min); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// D353-39 (Claude Code 2.1.353): idle compaction does not repeat after
// every pause in a session whose requests stay large after a compaction
// (many tools, large instruction files): the timer is armed again only
// once the conversation has grown by a worthwhile amount.
func TestL3IdleCompactionDoesNotRepeat(t *testing.T) {
	type armed struct {
		d  time.Duration
		fn func()
	}
	var mu sync.Mutex
	var timers []armed
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	restore := history.SetIdleClock(
		func() time.Time { mu.Lock(); defer mu.Unlock(); return now },
		func(d time.Duration, fn func()) *time.Timer {
			mu.Lock()
			timers = append(timers, armed{d, fn})
			mu.Unlock()
			return time.NewTimer(time.Hour)
		},
		func(providers.Provider) (time.Duration, bool) { return time.Hour, true },
	)
	t.Cleanup(restore)
	take := func() []armed {
		mu.Lock()
		defer mu.Unlock()
		out := timers
		timers = nil
		return out
	}
	advance := func(d time.Duration) { mu.Lock(); now = now.Add(d); mu.Unlock() }

	e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
		c.History.DefaultContextWindow = 1000000
	}})
	var s client.Session
	if err := e.c.Do(ctx(t), "session.create", map[string]any{"name": "idle", "workspace_path": e.ws, "interactive": true}, &s); err != nil {
		t.Fatal(err)
	}
	e.sid = s.ID
	e.attach(t)
	// The provider's counts: the session's fixed part alone is over the
	// idle minimum, so a request stays large after a compaction.
	e.d.Fake().SetScript(summaryScript("<summary>IDLE-SUMMARY</summary>", map[string]int64{
		"first question": 250000, "after the pause": 245000, "a little more": 260000, "much more work": 350000,
	}))
	take()

	e.run(t, "first question")
	got := take()
	if len(got) != 1 || got[0].d != 54*time.Minute {
		t.Fatalf("armed timers = %+v, want one at 54m", got)
	}
	advance(54 * time.Minute)
	got[0].fn()
	deadline := time.Now().Add(10 * time.Second)
	for len(e.compacted(t)) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if c := e.compacted(t); len(c) != 1 || c[0]["trigger"] != history.TriggerIdle {
		t.Fatalf("session.compacted = %v", c)
	}
	// The event comes before its turn ends: a prompt sent in between is
	// refused (the session is busy).
	waitIdle(t, e, e.sid)
	take()
	// The next request is nearly as large as before: the compaction
	// freed almost nothing, and another one would free nothing more.
	e.run(t, "after the pause")
	if got := take(); len(got) != 0 {
		t.Fatalf("armed again right after an idle compaction that freed almost nothing: %+v", got)
	}
	e.run(t, "a little more")
	if got := take(); len(got) != 0 {
		t.Fatalf("armed again after 15000 more tokens: %+v", got)
	}
	// The conversation grew by more than half the minimum: worth it again.
	e.run(t, "much more work")
	if got := take(); len(got) != 1 {
		t.Fatalf("not armed after the conversation grew by 105000 tokens: %+v", got)
	}
	if c := e.compacted(t); len(c) != 1 {
		t.Fatalf("compactions = %d, want the first one only", len(c))
	}
}
