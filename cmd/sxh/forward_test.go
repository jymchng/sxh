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
