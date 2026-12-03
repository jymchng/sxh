package app

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

func (f *fixture) spin(w int) string { return ansi.Strip(f.m.spinnerRow(w)) }

// REND-14: the activity row's `↓ N tokens` is the daemon's figure: the
// turn's recorded output plus the daemon's estimate of the call streaming
// now. It is hidden until output arrives and when the row is too narrow.
func TestSpinnerLiveTokenEstimate(t *testing.T) {
	f := newFixture(t, daemonlink.RoleController)
	f.turnStarted("turn-1", "go")
	f.advance(2 * time.Second)
	if row := f.spin(80); strings.Contains(row, "tokens") {
		t.Fatalf("tokens before any output: %q", row)
	}
	f.emit(f.eph("usage.estimated", map[string]any{"turn_id": "turn-1", "output_tokens": 40, "approximate": true}))
	if row := f.spin(80); !strings.Contains(row, "(2s · ↓ 40 tokens)") {
		t.Fatalf("live estimate: %q", row)
	}
	f.emit(f.eph("usage.estimated", map[string]any{"turn_id": "turn-1", "output_tokens": 1250, "approximate": true}))
	if row := f.spin(80); !strings.Contains(row, "↓ 1.2k tokens") && !strings.Contains(row, "↓ 1.3k tokens") {
		t.Fatalf("growing estimate: %q", row)
	}
	// usage.recorded replaces the estimate of its call; the next call's
	// estimate adds to the recorded total.
	f.emit(f.ev("usage.recorded", map[string]any{"turn_id": "turn-1", "input_tokens": 900, "output_tokens": 60}))
	if row := f.spin(80); !strings.Contains(row, "↓ 60 tokens") {
		t.Fatalf("recorded usage: %q", row)
	}
	f.emit(f.eph("usage.estimated", map[string]any{"turn_id": "turn-1", "output_tokens": 15, "approximate": true}))
	if row := f.spin(80); !strings.Contains(row, "↓ 75 tokens") {
		t.Fatalf("recorded plus estimate: %q", row)
	}
	// Too narrow for the count: it is dropped whole, never cut.
	narrow := f.spin(22)
	if strings.Contains(narrow, "↓") || strings.Contains(narrow, "token") || !strings.Contains(narrow, "(2s)") {
		t.Fatalf("narrow row: %q", narrow)
	}
	if w := ansi.StringWidth(narrow); w > 22 {
		t.Fatalf("narrow row is %d cells", w)
	}
	// A new turn starts from nothing.
	done := f.ev("turn.completed", map[string]any{"turn_id": "turn-1", "status": state.TurnCompleted})
	f.emit(done)
	f.turnStarted("turn-2", "again")
	if row := f.spin(80); strings.Contains(row, "tokens") {
		t.Fatalf("tokens carried into the next turn: %q", row)
	}
}

// REND-17: a retry of the model call shows in the activity row with the
// attempt and the limit, until the next attempt produces output.
func TestSpinnerRetryPhrase(t *testing.T) {
	f := newFixture(t, daemonlink.RoleController)
	f.turnStarted("turn-1", "go")
	f.emit(f.eph("usage.estimated", map[string]any{"turn_id": "turn-1", "output_tokens": 40}))
	f.emit(f.eph("provider.retrying", map[string]any{"turn_id": "turn-1", "attempt": 2, "max_attempts": 3, "delay_ms": 300, "kind": "rate_limit", "error": "429"}))
	row := f.spin(100)
	if !strings.Contains(row, "rate limited · retrying (attempt 2/3)") {
		t.Fatalf("retry phrase: %q", row)
	}
	if strings.Contains(row, "tokens") {
		t.Fatalf("the failed attempt's estimate must be dropped: %q", row)
	}
	f.emit(f.eph("provider.retrying", map[string]any{"turn_id": "turn-1", "attempt": 3, "max_attempts": 3, "kind": "overloaded"}))
	if row := f.spin(100); !strings.Contains(row, "provider overloaded · retrying (attempt 3/3)") {
		t.Fatalf("second retry: %q", row)
	}
	f.emit(f.eph("message.delta", map[string]any{"turn_id": "turn-1", "delta": "hello"}))
	if row := f.spin(100); strings.Contains(row, "retrying") {
		t.Fatalf("retry phrase after output: %q", row)
	}
}

// REND-14: nothing spins while the turn waits on a person; the elapsed
// time still counts.
func TestSpinnerStillWhileWaitingOnAPerson(t *testing.T) {
	f := newFixture(t, daemonlink.RoleObserver)
	f.turnStarted("turn-1", "go")
	glyphs := func() map[string]bool {
		seen := map[string]bool{}
		for i := 0; i < 24; i++ {
			f.advance(100 * time.Millisecond)
			seen[strings.SplitN(f.spin(80), " ", 2)[0]] = true
		}
		return seen
	}
	if n := len(glyphs()); n < 3 {
		t.Fatalf("a running turn spins: saw %d glyphs", n)
	}
	f.emit(f.ev("turn.status_changed", map[string]any{"turn_id": "turn-1", "status": state.TurnWaitingForApproval}))
	if f.m.s.Turn("turn-1").Status != state.TurnWaitingForApproval {
		t.Fatal("the turn did not move to WAITING_FOR_APPROVAL")
	}
	before := f.spin(80)
	if !strings.Contains(before, "waiting for approval") {
		t.Fatalf("waiting row: %q", before)
	}
	if seen := glyphs(); len(seen) != 1 {
		t.Fatalf("the glyph moved while waiting for approval: %v", seen)
	}
	if after := f.spin(80); after == before {
		t.Fatalf("the elapsed time must still count: %q", after)
	}
}
