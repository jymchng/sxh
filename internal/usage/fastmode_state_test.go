package usage_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// OWN-106: a print session is fast only when --settings (or the managed
// settings) say so; /fast cannot turn it on there, and /fast off takes
// the opt-in back. model.list tells the state and why
// (Claude Code 2.1.354, captures cc-2.1.354/print/fast-mode.txt).
func TestPrintSessionFastMode(t *testing.T) {
	e := start(t, fakeModels)
	ctx := context.Background()
	state := func() string {
		var list struct {
			Session map[string]any `json:"session"`
		}
		if err := e.c.Do(ctx, "model.list", map[string]any{"session_id": e.sid}, &list); err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal([]any{list.Session["fast_mode_state"], list.Session["fast_mode_disabled_reason"]})
		return string(b)
	}
	set := func(kv map[string]any) {
		kv["session_id"] = e.sid
		if err := e.c.Do(ctx, "session.configure", kv, nil); err != nil {
			t.Fatal(err)
		}
	}
	is := func(want string) {
		t.Helper()
		if got := state(); got != want {
			t.Errorf("state %s, want %s", got, want)
		}
	}
	is(`["off",null]`)
	set(map[string]any{"entrypoint": "sdk-cli"})
	is(`["off","sdk_opt_in_required"]`)
	if res := e.fast(t, "on"); res.Changed || res.Text != "Fast mode unavailable: Fast mode is not available in the Agent SDK" {
		t.Errorf("/fast on: %+v", res)
	}
	set(map[string]any{"settings": `{"fastMode":true}`})
	is(`["on",null]`)
	if res := e.fast(t, "on"); !res.Changed || !strings.Contains(res.Text, "Fast mode ON") {
		t.Errorf("/fast on with the opt-in: %+v", res)
	}
	e.fast(t, "off")
	is(`["off","sdk_opt_in_required"]`)
	if res := e.fast(t, ""); res.Changed {
		t.Errorf("/fast after /fast off: %+v", res)
	}
	t.Setenv("CLAUDE_CODE_DISABLE_FAST_MODE", "1")
	is(`["off","disabled_by_env"]`)
}
