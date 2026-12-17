package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// CONF-144: --forward-subagent-text writes the subagent's messages to
// stream-json with the parent_tool_use_id of the task call.
func TestForwardSubagentText(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	args, _ := json.Marshal(map[string]any{"description": "look", "prompt": "CHILD look it up", "run_in_background": false})
	d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^delegate$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "call_9", Name: "Agent", Args: args}}},
			{Text: []string{"parent done"}},
		}},
		{Name: "child", Match: "^CHILD", Steps: []fake.ScriptStep{{Text: []string{"child says FORTY-TWO"}}}},
	}})
	ctx := context.Background()
	link, err := daemonlink.Dial(ctx, daemonlink.Options{Socket: d.Socket, ClientID: "fwd", Heartbeat: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = link.Close() })
	ws := filepath.Join(d.Dir, "ws")
	_ = os.MkdirAll(ws, 0o755)
	info, err := link.CreateSession(ctx, "fwd", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	r := headlessRun{link: link, sid: info.ID, out: &out, errw: &bytes.Buffer{}, format: formatStreamJSON, forwardSub: true}
	if code := r.run(ctx, "delegate", make(chan os.Signal)); code != exitOK {
		t.Fatalf("exit %d: %s", code, out.String())
	}
	found := false
	for _, line := range strings.Split(out.String(), "\n") {
		if strings.Contains(line, `"parent_tool_use_id":"call_9"`) && strings.Contains(line, "FORTY-TWO") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no forwarded subagent text:\n%s", out.String())
	}
}

// D347-13 (Claude Code 2.1.351, live 2026-12-17, capture
// cc-2.1.351/r2-probe-dmn/webfetch-agent.txt): a call of a subagent that
// print mode refused is listed in the result's permission_denials and
// gets its permission_denied line, with the subagent's agent_id, before
// its result.
func TestStreamJSONSubagentDenial(t *testing.T) {
	// What -p's flag settings say (launchflags.go): nobody is asked.
	user := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(user, []byte(`{"permissions":{"denyInsteadOfPrompting":true}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(settings.EnvUserFile, user)
	d := daemontest.Start(t, daemontest.Options{})
	args, _ := json.Marshal(map[string]any{"description": "look", "prompt": "CHILD deploy", "run_in_background": false})
	d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^delegate$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "call_9", Name: "Agent", Args: args}}},
			{Text: []string{"parent done"}},
		}},
		{Name: "child", Match: "^CHILD", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "kid_1", Name: "Bash", Args: json.RawMessage(`{"command":"make deploy"}`)}}},
			{Text: []string{"child could not"}},
		}},
	}})
	ctx := context.Background()
	link, err := daemonlink.Dial(ctx, daemonlink.Options{Socket: d.Socket, ClientID: "fwd", Heartbeat: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = link.Close() })
	ws := filepath.Join(d.Dir, "ws")
	_ = os.MkdirAll(ws, 0o755)
	var info struct {
		ID string `json:"id"`
	}
	if err := link.Call(ctx, "session.create", map[string]any{"name": "fwd", "workspace_path": ws, "allow_untrusted": true,
		"config": map[string]string{"entrypoint": "sdk-cli", "mcp_non_interactive": "true"}}, &info); err != nil {
		t.Fatal(err)
	}
	if err := link.Call(ctx, "session.attach", map[string]any{"session_id": info.ID, "client_id": link.ClientID(), "role": string(daemonlink.RoleController)}, nil); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	r := headlessRun{link: link, sid: info.ID, out: &out, errw: &bytes.Buffer{}, format: formatStreamJSON, cc: newCCOut(info.ID), waitBackground: true, denyPrompts: true}
	if code := r.run(ctx, "delegate", make(chan os.Signal)); code != exitOK {
		t.Fatalf("exit %d: %s", code, out.String())
	}
	var denied, result bool
	for _, line := range strings.Split(out.String(), "\n") {
		if strings.Contains(line, `"subtype":"permission_denied"`) && strings.Contains(line, `"tool_use_id":"kid_1"`) && strings.Contains(line, `"agent_id":"ses_`) {
			denied = true
		}
		if strings.Contains(line, `"type":"result"`) && strings.Contains(line, `"permission_denials":[{"tool_name":"Bash","tool_use_id":"kid_1"`) {
			result = true
		}
	}
	if !denied || !result {
		t.Fatalf("denied line %v, result entry %v:\n%s", denied, result, out.String())
	}
}
