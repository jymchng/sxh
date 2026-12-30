package history_test

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/history"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

// contextReport is the part of session.context these tests read.
type contextReport struct {
	ContextWindow           int64   `json:"context_window"`
	Threshold               int64   `json:"threshold"`
	AutoCompact             bool    `json:"auto_compact"`
	AutoCompactRatio        float64 `json:"auto_compact_ratio"`
	AutoCompactWindow       int64   `json:"auto_compact_window"`
	AutoCompactWindowSource string  `json:"auto_compact_window_source"`
	EffectiveWindow         int64   `json:"effective_window"`
}

func (e *env) context(t *testing.T) contextReport {
	t.Helper()
	var rep contextReport
	if err := e.c.Do(ctx(t), "session.context", map[string]any{"session_id": e.sid}, &rep); err != nil {
		t.Fatal(err)
	}
	return rep
}

func (e *env) compacted(t *testing.T) []map[string]any {
	t.Helper()
	evs, err := e.d.App.EventsReplay(context.Background(), e.sid, 0, 0, []string{"session.compacted"})
	if err != nil {
		t.Fatal(err)
	}
	out := make([]map[string]any, 0, len(evs))
	for _, ev := range evs {
		var p map[string]any
		_ = json.Unmarshal(ev.Payload, &p)
		out = append(out, p)
	}
	return out
}

// Claude Code's threshold: the window (lowered to autoCompactWindow, or
// to CLAUDE_CODE_AUTO_COMPACT_WINDOW / SXH_AUTO_COMPACT_WINDOW which
// wins) minus 20000 tokens for the answer minus a 13000-token buffer.
func TestL3AutoCompactWindowSettings(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
		c.History.DefaultContextWindow = 1000000
		c.SystemSettings = []byte(`{"autoCompactWindow": 200000}`)
	}})
	rep := e.context(t)
	if rep.ContextWindow != 1000000 || rep.AutoCompactWindow != 200000 || rep.AutoCompactWindowSource != "settings" ||
		rep.EffectiveWindow != 180000 || rep.Threshold != 167000 || !rep.AutoCompact || rep.AutoCompactRatio != 0 {
		t.Fatalf("session.context = %+v", rep)
	}
	f := e.d.Fake()
	f.SetSteps(
		fake.TextStep{Chunks: []string{"first answer"}, Usage: providers.Usage{InputTokens: 1000}},
		fake.TextStep{Chunks: []string{"second answer"}, Usage: providers.Usage{InputTokens: 170000, OutputTokens: 10}},
		fake.TextStep{Chunks: []string{"<summary>WINDOW-SUMMARY</summary>"}},
		fake.TextStep{Chunks: []string{"third answer"}},
	)
	e.run(t, "first question")
	e.run(t, "second question")
	e.run(t, "third question")
	if n := len(f.Requests()); n != 4 {
		t.Fatalf("requests = %d, want the summary call between the turns", n)
	}
	if text := requestText(lastRequest(t, f)); strings.Contains(text, "first question") || !strings.Contains(text, "WINDOW-SUMMARY") {
		t.Fatalf("after compaction:\n%s", text)
	}

	t.Setenv("SXH_AUTO_COMPACT_WINDOW", "300k")
	if rep := e.context(t); rep.AutoCompactWindow != 300000 || rep.AutoCompactWindowSource != "env" || rep.Threshold != 267000 {
		t.Fatalf("with SXH_AUTO_COMPACT_WINDOW: %+v", rep)
	}
}

// autoCompactEnabled false: no automatic compaction; /compact still works.
func TestL3AutoCompactEnabledSetting(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
		c.History.DefaultContextWindow = 50000
		c.SystemSettings = []byte(`{"autoCompactEnabled": false}`)
	}})
	if rep := e.context(t); rep.AutoCompact {
		t.Fatalf("session.context = %+v", rep)
	}
	f := e.d.Fake()
	f.SetSteps(
		// Over the threshold (17000), under the blocking limit (27000:
		// with auto-compact off a request at that limit is not sent).
		fake.TextStep{Chunks: []string{"first answer"}, Usage: providers.Usage{InputTokens: 24000}},
		fake.TextStep{Chunks: []string{"second answer"}},
		fake.TextStep{Chunks: []string{"<summary>MANUAL-SUMMARY</summary>"}},
	)
	e.run(t, "first question")
	e.run(t, "second question")
	if n := len(f.Requests()); n != 2 || len(e.compacted(t)) != 0 {
		t.Fatalf("requests = %d, compactions = %d: automatic compaction should be off", n, len(e.compacted(t)))
	}
	ct, err := e.c.SessionCompact(ctx(t), e.sid, client.CompactOptions{})
	if err != nil {
		t.Fatal(err)
	}
	e.wait(t, ct.ID, "COMPLETED")
	if c := e.compacted(t); len(c) != 1 || c[0]["automatic"] != false {
		t.Fatalf("manual compaction: %v", c)
	}
}

// summaryScript answers summary calls with summary and the turns by their
// input.
func summaryScript(summary string, turns map[string]int64) *fake.Script {
	s := &fake.Script{Rules: []fake.Rule{{
		Name: "summary", MatchSystem: "^You compact conversations",
		Steps: []fake.ScriptStep{{Text: []string{summary}}}, Then: "repeat_last",
	}, {
		// A compaction of the whole conversation forks it (Claude Code's
		// /compact): the conversation's system prompt, the instructions
		// in a last user message.
		Name: "fork summary", Match: "^" + regexp.QuoteMeta(history.ForkSummaryMarker),
		Steps: []fake.ScriptStep{{Text: []string{summary}}}, Then: "repeat_last",
	}}}
	for input, tokens := range turns {
		s.Rules = append(s.Rules, fake.Rule{
			Name: input, Match: "^" + input + "$",
			Steps: []fake.ScriptStep{{Text: []string{"answer to " + input}, Usage: &fake.UsageSpec{Input: tokens}}},
		})
	}
	return s
}

// isSummary reports whether r is a compaction summary call, standalone
// or forking the conversation.
func isSummary(r providers.Request) bool {
	if strings.HasPrefix(r.System, "You compact conversations") {
		return true
	}
	n := len(r.Messages)
	return n > 0 && strings.HasPrefix(r.Messages[n-1].Text(), history.ForkSummaryMarker)
}

func summaryCalls(f *fake.Fake) int {
	n := 0
	for _, r := range f.Requests() {
		if isSummary(r) {
			n++
		}
	}
	return n
}

// precomputeCompactionEnabled: once the context reaches 80% of the
// effective window the summary is written in the background; the
// compaction at the threshold uses it (precomputed: true) and keeps
// what came after it. Off, and when the settings do not say (Claude
// Code 2.1.358 starts none, live; COMPACT-30), the summary is written
// at the threshold and covers everything before the running turn.
func TestL3PrecomputedCompaction(t *testing.T) {
	for _, name := range []string{"on", "off", "unset"} {
		on := name == "on"
		t.Run(name, func(t *testing.T) {
			settings := `{"autoCompactWindow": 250000}`
			switch name {
			case "on":
				settings = `{"autoCompactWindow": 250000, "precomputeCompactionEnabled": true}`
			case "off":
				settings = `{"autoCompactWindow": 250000, "precomputeCompactionEnabled": false}`
			}
			e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
				c.History.DefaultContextWindow = 1000000
				c.SystemSettings = []byte(settings)
			}})
			// Effective window 230000: background summary from 184000,
			// compaction at 217000.
			if rep := e.context(t); rep.Threshold != 217000 {
				t.Fatalf("session.context = %+v", rep)
			}
			f := e.d.Fake()
			f.SetScript(summaryScript("<summary>PRE-SUMMARY</summary>", map[string]int64{
				"opening question": 1000, "first question": 190000, "second question": 220000, "third question": 1000,
			}))
			// The prompt before the first answer is nothing to summarize
			// by itself (Claude Code 2.1.358, probe g3).
			e.run(t, "opening question")
			e.run(t, "first question")
			e.run(t, "second question")
			if on {
				deadline := time.Now().Add(10 * time.Second)
				for summaryCalls(f) == 0 && time.Now().Before(deadline) {
					time.Sleep(10 * time.Millisecond)
				}
				if summaryCalls(f) != 1 {
					t.Fatal("no background summary after the context reached 80% of the window")
				}
				for _, r := range f.Requests() {
					if text := requestText(r); isSummary(r) &&
						(!strings.Contains(text, "first question") || strings.Contains(text, "second question")) {
						t.Fatalf("background summary input:\n%s", text)
					}
				}
			} else if summaryCalls(f) != 0 {
				t.Fatal("background summary written with precomputeCompactionEnabled false")
			}
			e.run(t, "third question")
			if n := summaryCalls(f); n != 1 {
				t.Fatalf("summary calls = %d, want 1", n)
			}
			var main providers.Request
			for _, r := range f.Requests() {
				if !isSummary(r) {
					main = r
				}
			}
			text := requestText(main)
			if hasLine(text, "first question") || !strings.Contains(text, "PRE-SUMMARY") || !hasLine(text, "third question") {
				t.Fatalf("after compaction:\n%s", text)
			}
			// On, the background summary covered the first round: the
			// rest is kept. Off, the compaction at the threshold keeps
			// the last round only (the second answer and the third
			// question), as Claude Code's.
			if kept := hasLine(text, "second question"); kept != on {
				t.Fatalf("second question kept = %v, want %v:\n%s", kept, on, text)
			}
			c := e.compacted(t)
			if len(c) != 1 || c[0]["automatic"] != true || (c[0]["precomputed"] == true) != on {
				t.Fatalf("session.compacted = %v", c)
			}
		})
	}
}

// idleCompaction: when a turn of an interactive session whose cache
// lives one hour ends, a timer is armed at 90% of the hour after the
// last request; when it fires the conversation is compacted (trigger
// "idle", Claude Code's notice). With idleCompaction false, a small
// conversation, a newer request or a late timer, nothing happens.
func TestL3IdleCompaction(t *testing.T) {
	type armed struct {
		d  time.Duration
		fn func()
	}
	var mu sync.Mutex
	var timers []armed
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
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

	start := func(t *testing.T, settings string) *env {
		e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
			c.History.DefaultContextWindow = 1000000
			c.SystemSettings = []byte(settings)
		}})
		var s client.Session
		if err := e.c.Do(ctx(t), "session.create", map[string]any{"name": "idle", "workspace_path": e.ws, "interactive": true}, &s); err != nil {
			t.Fatal(err)
		}
		e.sid = s.ID
		e.attach(t)
		e.d.Fake().SetScript(summaryScript("<summary>IDLE-SUMMARY</summary>", map[string]int64{
			"big question": 250000, "small question": 1000,
		}))
		take()
		return e
	}

	t.Run("compacts", func(t *testing.T) {
		e := start(t, `{}`)
		e.run(t, "big question")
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
		c := e.compacted(t)
		if len(c) != 1 || c[0]["trigger"] != history.TriggerIdle || c[0]["notice"] != history.IdleNotice || c[0]["automatic"] != true {
			t.Fatalf("session.compacted = %v", c)
		}
		if history.IdleNotice != "Compacted while idle, before the prompt cache expired ·\u00a0turn off with \"idleCompaction\": false in settings.json" {
			t.Fatalf("notice %q", history.IdleNotice)
		}
	})
	t.Run("late or newer request", func(t *testing.T) {
		e := start(t, `{}`)
		e.run(t, "big question")
		got := take()
		if len(got) != 1 {
			t.Fatalf("armed timers = %d", len(got))
		}
		advance(56 * time.Minute) // fired two minutes late: the machine slept
		got[0].fn()
		time.Sleep(200 * time.Millisecond)
		if c := e.compacted(t); len(c) != 0 {
			t.Fatalf("late timer compacted: %v", c)
		}
	})
	t.Run("off", func(t *testing.T) {
		e := start(t, `{"idleCompaction": false}`)
		e.run(t, "big question")
		if got := take(); len(got) != 0 {
			t.Fatalf("armed with idleCompaction false: %+v", got)
		}
		e2 := start(t, `{"autoCompactEnabled": false}`)
		e2.run(t, "big question")
		if got := take(); len(got) != 0 {
			t.Fatalf("armed with autoCompactEnabled false: %+v", got)
		}
	})
	t.Run("small", func(t *testing.T) {
		e := start(t, `{}`)
		e.run(t, "small question")
		if got := take(); len(got) != 0 {
			t.Fatalf("armed for a small conversation: %+v", got)
		}
	})
}
