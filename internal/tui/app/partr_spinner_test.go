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

// REND-17: the retry phrase counts the delay down and drops it once the
// next attempt is due.
func TestSpinnerRetryDelayCountsDown(t *testing.T) {
	f := newFixture(t, daemonlink.RoleController)
	f.turnStarted("turn-1", "go")
	f.emit(f.eph("provider.retrying", map[string]any{"turn_id": "turn-1", "attempt": 2, "max_attempts": 4, "delay_ms": 5000, "kind": "rate_limit"}))
	if row := f.spin(100); !strings.Contains(row, "rate limited · retrying in 5s (attempt 2/4)") {
		t.Fatalf("delay: %q", row)
	}
	f.advance(3 * time.Second)
	if row := f.spin(100); !strings.Contains(row, "retrying in 2s (attempt 2/4)") {
		t.Fatalf("countdown: %q", row)
	}
	f.advance(3 * time.Second)
	if row := f.spin(100); !strings.Contains(row, "rate limited · retrying (attempt 2/4)") {
		t.Fatalf("due: %q", row)
	}
}

// REND-14: with spinnerVerbs "plain" the row carries a literal label for
// what the turn is doing instead of a whimsical verb.
func TestSpinnerPlainLabels(t *testing.T) {
	f := newFixture(t, daemonlink.RoleController)
	f.m.o.PlainVerbs = true
	f.turnStarted("turn-1", "go")
	label := func() string {
		row := f.spin(100)
		return strings.SplitN(strings.SplitN(row, " ", 2)[1], "…", 2)[0]
	}
	if l := label(); l != "Waiting for model" {
		t.Fatalf("before output: %q", l)
	}
	f.emit(f.eph("message.delta", map[string]any{"turn_id": "turn-1", "kind": "thinking", "delta": "hmm"}))
	if l := label(); l != "Reasoning" {
		t.Fatalf("reasoning: %q", l)
	}
	f.emit(f.eph("message.delta", map[string]any{"turn_id": "turn-1", "delta": "I'll look."}))
	if l := label(); l != "Responding" {
		t.Fatalf("responding: %q", l)
	}
	call := f.ev("message.created", map[string]any{"item_id": "it-2", "turn_id": "turn-1", "type": state.ItemToolCall})
	call.Item = item("it-2", "turn-1", state.ItemToolCall, 2, map[string]any{"call_id": "call-1", "name": "Bash", "arguments": map[string]any{"command": "ls"}})
	f.emit(call, f.ev("tool.execution.started", map[string]any{"tool": "Bash", "turn_id": "turn-1", "call_id": "call-1"}))
	if l := label(); l != "Running Bash" {
		t.Fatalf("tool: %q", l)
	}
	if row := f.spin(100); strings.Contains(row, "running Bash") {
		t.Fatalf("the phase repeats the label: %q", row)
	}
	f.emit(f.ev("tool.execution.completed", map[string]any{"tool": "Bash", "turn_id": "turn-1", "call_id": "call-1"}))
	if l := label(); l != "Waiting for model" {
		t.Fatalf("after the tool: %q", l)
	}
	f.emit(f.eph("session.compacting", map[string]any{"turn_id": "turn-1", "automatic": true, "phase": "started"}))
	if l := label(); l != "Compacting conversation" {
		t.Fatalf("compacting: %q", l)
	}
}

// REND-14: the token count starts again after a compaction in the turn.
func TestSpinnerTokensResetAfterCompaction(t *testing.T) {
	f := newFixture(t, daemonlink.RoleController)
	f.turnStarted("turn-1", "go")
	f.emit(f.ev("usage.recorded", map[string]any{"turn_id": "turn-1", "input_tokens": 900, "output_tokens": 500}))
	if row := f.spin(100); !strings.Contains(row, "↓ 500 tokens") {
		t.Fatalf("before: %q", row)
	}
	f.emit(f.ev("session.compacted", map[string]any{"turn_id": "turn-1"}))
	if row := f.spin(100); strings.Contains(row, "tokens") {
		t.Fatalf("after compaction: %q", row)
	}
	f.emit(f.ev("usage.recorded", map[string]any{"turn_id": "turn-1", "input_tokens": 300, "output_tokens": 70}))
	if row := f.spin(100); !strings.Contains(row, "↓ 70 tokens") {
		t.Fatalf("new output: %q", row)
	}
}

// REND-18: a live tool end starts the completion flash; a replayed one
// does not.
func TestCompletionFlashOnLiveEndsOnly(t *testing.T) {
	for _, replay := range []bool{false, true} {
		f := newFixture(t, daemonlink.RoleController)
		f.turnStarted("turn-1", "go")
		call := f.ev("message.created", map[string]any{"item_id": "it-2", "turn_id": "turn-1", "type": state.ItemToolCall})
		call.Item = item("it-2", "turn-1", state.ItemToolCall, 2, map[string]any{"call_id": "call-1", "name": "Bash", "arguments": map[string]any{"command": "true"}})
		res := f.ev("message.created", map[string]any{"item_id": "it-3", "turn_id": "turn-1", "type": state.ItemToolResult})
		res.Item = item("it-3", "turn-1", state.ItemToolResult, 3, map[string]any{"call_id": "call-1", "output": "", "is_error": false})
		evs := []state.Event{call, f.ev("tool.execution.started", map[string]any{"tool": "Bash", "turn_id": "turn-1", "call_id": "call-1"}),
			res, f.ev("tool.execution.completed", map[string]any{"tool": "Bash", "turn_id": "turn-1", "call_id": "call-1"})}
		f.send(daemonlink.EventsMsg{SessionID: "ses-1", Events: evs, Replay: replay})
		f.screen()
		if got := f.m.tr.Animating(f.m.s, f.m.trOptions()); got == replay {
			t.Fatalf("replay=%v: flashing=%v", replay, got)
		}
	}
}

// REND-14: a foreground child's output counts in the turn's `↓ N
// tokens`, as in Claude Code; a child moved to the background leaves it.
func TestSpinnerCountsForegroundChildOutput(t *testing.T) {
	f := newFixture(t, daemonlink.RoleController)
	f.turnStarted("turn-1", "go")
	f.advance(2 * time.Second)
	f.emit(f.ev("usage.recorded", map[string]any{"turn_id": "turn-1", "input_tokens": 900, "output_tokens": 60}))
	f.emit(f.ev("subagent.started", map[string]any{"child_session_id": "c1", "call_id": "t1", "turn_id": "turn-1", "description": "dig"}))
	f.emit(f.eph("subagent.progress", map[string]any{"child_session_id": "c1", "activity": "responding", "phase": "responding", "output_tokens": 140}))
	if row := f.spin(80); !strings.Contains(row, "↓ 200 tokens") {
		t.Fatalf("with the child's output: %q", row)
	}
	// Its run's usage replaces the estimate.
	f.emit(f.ev("subagent.completed", map[string]any{"child_session_id": "c1", "call_id": "t1", "status": "completed",
		"usage": map[string]any{"input_tokens": 500, "output_tokens": 150}}))
	if row := f.spin(80); !strings.Contains(row, "↓ 210 tokens") {
		t.Fatalf("after the child ended: %q", row)
	}
	// A background child is not the turn's output.
	f.emit(f.ev("subagent.started", map[string]any{"child_session_id": "c2", "call_id": "t2", "turn_id": "turn-1", "description": "bg", "background": true}))
	f.emit(f.eph("subagent.progress", map[string]any{"child_session_id": "c2", "activity": "responding", "output_tokens": 999}))
	if row := f.spin(80); !strings.Contains(row, "↓ 210 tokens") {
		t.Fatalf("background child counted: %q", row)
	}
}
