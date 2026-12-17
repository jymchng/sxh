package app

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/statusline"
)

// TestContextChangedPushReplacesRead (PERF-WIRE-15): with a daemon that
// pushes the context level (feature context_changed_event) a model
// call's usage reads nothing, the pushed level is applied as a
// session.context answer was, and an answer to a read sent before the
// latest push is dropped (it is older).
func TestContextChangedPushReplacesRead(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("session.context", map[string]any{"level": "ok", "percent_left": 90, "auto_compact": true, "enforced": true})
	}, "context", gateContextChanged)
	base := len(f.link.CallsTo("session.context"))
	reads := func() int { return len(f.link.CallsTo("session.context")) - base }
	level := func() statusline.ContextPressure {
		p, _ := f.m.s.Ext(statusline.ExtContextPressure).(statusline.ContextPressure)
		return p
	}
	push := func(left int) {
		f.emit(f.eph("context.changed", map[string]any{"session_id": "ses-1", "level": "warn", "percent_left": left,
			"auto_compact": true, "enforced": true, "context_tokens": 150000, "effective_window": 180000}))
	}

	f.emit(f.ev("turn.started", map[string]any{"turn_id": "t1"}))
	f.emit(f.ev("usage.recorded", map[string]any{"turn_id": "t1", "provider": "gateway", "model": "gpt-6-luna", "input_tokens": 150000}))
	f.advance(contextRefreshDebounce)
	f.advance(contextRefreshDebounce)
	if n := reads(); n != 0 {
		t.Fatalf("session.context read %d times after a model call, want 0 (the daemon pushes the level)", n)
	}
	push(12)
	if p := level(); p.Level != "warn" || p.PercentLeft != 12 || p.Tokens != 150000 || !p.AutoCompact {
		t.Fatalf("pushed level not applied: %+v", p)
	}
	if got := f.screen(); !strings.Contains(got, "12% until auto-compact") {
		t.Fatalf("the context warning does not show the pushed level:\n%s", got)
	}

	// A read sent before a push answers older state: dropped.
	cmd := f.m.contextPressureRefresh()
	push(10)
	f.run(cmd, 0)
	if p := level(); p.PercentLeft != 10 {
		t.Fatalf("a read answered after a push replaced it: %+v", p)
	}
	// A read with no push since applies.
	f.run(f.m.contextPressureRefresh(), 0)
	if p := level(); p.Level != "ok" || p.PercentLeft != 90 {
		t.Fatalf("a read with no push since was dropped: %+v", p)
	}
}
