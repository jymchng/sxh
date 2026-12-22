package main

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// OWN-105: stream-json says once per hook that a PreToolUse hook did not
// check its call (Claude Code 2.1.354, captures/cc-2.1.354/
// mcp-hook-reconnect).
func TestHookNoVerdictLine(t *testing.T) {
	var out bytes.Buffer
	r := headlessRun{sid: "ses_1", out: &out, errw: &bytes.Buffer{}, format: formatStreamJSON, cc: newCCOut("ses_1")}
	send := func(p map[string]any) {
		b, _ := json.Marshal(p)
		r.ccHook(state.Event{Type: "hook.executed", Payload: b})
	}
	guard := map[string]any{"event": "PreToolUse", "matcher": "Bash", "hook": "hk/check", "no_verdict": true, "call_id": "c1", "tool": "Bash"}
	send(guard)
	send(guard)
	send(map[string]any{"event": "PreToolUse", "matcher": "Bash", "hook": "slow.sh", "no_verdict": true, "timed_out": true, "call_id": "c2", "tool": "Bash"})
	send(map[string]any{"event": "PreToolUse", "matcher": "Bash", "command": "ok.sh", "exit_code": 1, "call_id": "c3", "tool": "Bash"})
	lines := ndjson(t, out.String())
	if len(lines) != 2 {
		t.Fatalf("%d lines, want 2:\n%s", len(lines), out.String())
	}
	for i, want := range []struct {
		text, call string
		timedOut   bool
	}{
		{"A hook gave no usable answer, so it didn't check this action.", "c1", false},
		{"A hook didn't answer in time, so it didn't check this action.", "c2", true},
	} {
		l := lines[i]
		d, _ := l["hook_no_verdict"].(map[string]any)
		if l["type"] != "system" || l["subtype"] != "informational" || l["level"] != "warning" || l["tag"] != "hook_no_verdict" || l["content"] != want.text ||
			d["hook_event"] != "PreToolUse" || d["tool_use_id"] != want.call || d["timed_out"] != want.timedOut {
			t.Errorf("line %d = %v", i, l)
		}
	}
}
