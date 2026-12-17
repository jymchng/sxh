package server

import (
	"encoding/json"
	"testing"

	"github.com/sxh-io/sxh/internal/protocol/dto"
)

// PERF-BOOT-10 helpers: the session placeholder, stop_if and the values
// view of settings.get (PERF-BOOT-06). The route itself is tested end to
// end in internal/tui/daemonlink (TestOpen*).
func TestSessionOpenHelpers(t *testing.T) {
	got, err := withSession(json.RawMessage(`{"session_id":"$session","x":"$sessions","n":1}`), "ses_1")
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	_ = json.Unmarshal(got, &m)
	if m["session_id"] != "ses_1" || m["x"] != "$sessions" || m["n"] != float64(1) {
		t.Fatalf("withSession: %s", got)
	}
	if _, err := withSession(json.RawMessage(`{"session_id":"$session"}`), ""); err == nil {
		t.Fatal("a placeholder without a session was accepted")
	}
	if raw, _ := withSession(nil, ""); string(raw) != "{}" {
		t.Fatalf("empty params: %s", raw)
	}
	if !stopIf(map[string]any{"state": "opt_in"}, map[string]any{"state": "opt_in", "line": "x"}) ||
		stopIf(map[string]any{"state": "opt_in"}, map[string]any{"state": "on"}) || stopIf(nil, map[string]any{}) {
		t.Fatal("stopIf")
	}
	if createdSession("session.create", map[string]any{"id": "ses_2"}) != "ses_2" || createdSession("session.get", map[string]any{"id": "ses_2"}) != "" {
		t.Fatal("createdSession")
	}
	full := &dto.SettingsView{WorkspacePath: "/w", Precedence: []string{"user"}, Settings: []dto.SettingsEntry{
		{Key: "a", Type: "string", Description: "long text", Set: true, Value: "v", Scope: "user", ByScope: map[string]any{"user": "v"}},
		{Key: "b", Type: "bool", Description: "more text", ByScope: map[string]any{}},
	}}
	v := settingsValues(full)
	raw, _ := json.Marshal(v)
	want := `{"view":"values","workspace_path":"/w","trusted":false,"profile":"","sources":null,"precedence":["user"],"scopes":null,"settings":[{"key":"a","set":true,"value":"v","scope":"user","by_scope":{"user":"v"}},{"key":"b"}],"diagnostics":null,"validation_errors":null,"tool_aliases":null}`
	if string(raw) != want {
		t.Fatalf("values view:\n%s\nwant\n%s", raw, want)
	}
}
