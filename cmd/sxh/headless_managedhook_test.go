package main

import (
	"encoding/json"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// D348-04: print mode names on stderr, once, a managed hook that could
// not run, timed out or answered invalid JSON while the run went on;
// other scopes and blocking hooks are not named.
func TestManagedHookWarning(t *testing.T) {
	ev := func(p map[string]any) state.Event {
		b, _ := json.Marshal(p)
		return state.Event{Type: "hook.executed", Payload: b}
	}
	seen := map[string]bool{}
	cases := []struct {
		p    map[string]any
		want string
	}{
		{map[string]any{"event": "SessionStart", "command": "/opt/slow.sh", "scope": "managed", "timed_out": true}, "Warning: a managed SessionStart hook (/opt/slow.sh) timed out; continuing without it."},
		{map[string]any{"event": "SessionStart", "command": "/opt/slow.sh", "scope": "managed", "timed_out": true}, ""},
		{map[string]any{"event": "Stop", "command": "/opt/x.sh", "scope": "managed", "failed": true}, "Warning: a managed Stop hook (/opt/x.sh) could not run; continuing without it."},
		{map[string]any{"event": "UserPromptSubmit", "command": "/opt/bad.sh", "scope": "managed", "invalid_json": true}, "Warning: a managed UserPromptSubmit hook (/opt/bad.sh) returned invalid JSON; continuing without it."},
		{map[string]any{"event": "Stop", "command": "/opt/missing.sh", "scope": "managed", "exit_code": 127}, "Warning: a managed Stop hook (/opt/missing.sh) could not run; continuing without it."},
		{map[string]any{"event": "Stop", "command": "/u/x.sh", "scope": "user", "failed": true}, ""},
		{map[string]any{"event": "Stop", "command": "/opt/y.sh", "scope": "managed", "failed": true, "blocked": true}, ""},
		{map[string]any{"event": "Stop", "command": "/opt/ok.sh", "scope": "managed"}, ""},
	}
	for i, c := range cases {
		if got := managedHookWarning(ev(c.p), seen); got != c.want {
			t.Errorf("%d: got %q, want %q", i, got, c.want)
		}
	}
}
