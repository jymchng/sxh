package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// OWN-122, COMPACT-30 (Claude Code 2.1.358, live, terminal probes t1 to
// t5 of 2026-12-29): a failed automatic compaction shows nothing, in the
// conversation or under the prompt, until compaction is given up at the
// third failure in a row; then the conversation has one row,
// "∷ Could not compact · <why>", after the group of calls it happened
// in. A window raised for the load has its row the same way.
func TestCompactionRows(t *testing.T) {
	f := contextFixture(t)
	seq := int64(100)
	put := func(id, typ string, content map[string]any) {
		seq++
		ev := f.ev("message.created", map[string]any{"item_id": id, "turn_id": "turn-9", "type": typ})
		ev.Item = item(id, "turn-9", typ, seq, content)
		f.emit(ev)
	}
	call := func(n int) {
		id := fmt.Sprintf("c%d", n)
		put(id+"-c", state.ItemToolCall, map[string]any{"call_id": id, "name": "Bash", "arguments": map[string]any{"command": fmt.Sprintf("echo %d", n)}})
		put(id+"-r", state.ItemToolResult, map[string]any{"call_id": id, "output": fmt.Sprint(n), "is_error": false, "exit_code": 0})
	}
	failed := func(n int, code string) {
		p := map[string]any{"session_id": "ses-1", "turn_id": "turn-9", "automatic": true, "phase": "failed",
			"error": "history: the model returned an empty summary", "error_code": code, "failures": n}
		f.emit(f.ev("session.compaction_failed", p))
		p["stored"] = true
		f.emit(f.eph("session.compacting", p))
	}
	const row = "∷ Could not compact · summarization produced empty response"
	f.emit(f.ev("turn.started", map[string]any{"turn_id": "turn-9"}))
	put("u9", state.ItemUser, map[string]any{"text": "five commands"})
	call(1)
	failed(1, "too_few_groups")
	call(2)
	failed(2, "summarization produced empty response")
	f.lacks("Could not compact")
	call(3)
	failed(3, "summarization produced empty response")
	call(4)
	f.emit(f.ev("session.context_window_raised", map[string]any{"session_id": "ses-1", "turn_id": "turn-9", "from_window": 400000, "to_window": 631700}))
	call(5)
	put("a9", state.ItemAssistant, map[string]any{"text": "all five ran"})
	f.emit(f.ev("turn.completed", map[string]any{"turn_id": "turn-9"}))
	const raised = "∷ Raised this conversation's auto-compact window from 400k to 631.7k tokens ·"
	f.mustContain("  Ran 5 shell commands\n\n" + row + "\n\n" + raised + "\n  /context to see why\n\n● all five ran")
	scr := f.screen()
	if strings.Count(scr, "Could not compact") != 1 || strings.Contains(scr, "too_few_groups") || strings.Contains(scr, "Auto-compaction failed") {
		t.Fatalf("one row for the three failures, and no line under the prompt:\n%s", scr)
	}
	if g, a := strings.Index(scr, raised), strings.Index(scr, "● all five ran"); g > a {
		t.Fatalf("the rows stand before the answer:\n%s", scr)
	}
}

// OWN-122: a daemon that stores the failure without its count of
// failures in a row ("failures"): the terminal counts them itself, so
// that giving up is told there too. An event read back again counts
// once, another turn's failures and those before a compaction that
// worked do not.
func TestCompactionRowsWithoutTheCount(t *testing.T) {
	f := contextFixture(t)
	f.emit(f.ev("turn.started", map[string]any{"turn_id": "turn-9"}))
	failed := func(turn string) state.Event {
		f.clock.Advance(time.Second)
		p := map[string]any{"session_id": "ses-1", "turn_id": turn, "automatic": true, "phase": "failed",
			"error": "history: the model returned an empty summary", "error_code": "summarization produced empty response"}
		ev := f.ev("session.compaction_failed", p)
		f.emit(ev)
		p["stored"] = true
		f.emit(f.eph("session.compacting", p))
		return ev
	}
	const row = "∷ Could not compact · summarization produced empty response"
	// A refused request's failure has no count from any daemon.
	for range 3 {
		f.emit(f.ev("session.compaction_failed", map[string]any{"session_id": "ses-1", "turn_id": "turn-9", "automatic": true, "phase": "failed",
			"reactive": true, "error": "exhausted", "error_code": "exhausted"}))
	}
	failed("turn-8")
	failed("turn-9")
	again := failed("turn-9")
	f.emit(again)
	f.lacks("Could not compact")
	f.clock.Advance(time.Second)
	ok := f.ev("message.created", map[string]any{"item_id": "cp", "turn_id": "turn-9", "type": "compaction"})
	ok.Item = item("cp", "turn-9", "compaction", 150, map[string]any{"summary": "s", "automatic": true})
	ok.Item.CreatedAt = f.clock.Now()
	f.emit(ok)
	failed("turn-9")
	failed("turn-9")
	f.lacks("Could not compact")
	failed("turn-9")
	f.mustContain(row)
	if n := strings.Count(f.screen(), "Could not compact"); n != 1 {
		t.Fatalf("%d rows", n)
	}
}
