package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// CONF-145: -p --json-schema --output-format json puts the
// StructuredOutput input in the result's structured_output.
func TestJSONSchemaResult(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{Match: "^compute$", Steps: []fake.ScriptStep{
		{ToolCalls: []fake.ToolCall{{ID: "s1", Name: "StructuredOutput", Args: json.RawMessage(`{"answer":42}`)}}},
		{Text: []string{"done"}},
	}}}})
	ctx := context.Background()
	link, err := daemonlink.Dial(ctx, daemonlink.Options{Socket: d.Socket, ClientID: "schema", Heartbeat: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = link.Close() })
	ws := filepath.Join(d.Dir, "ws")
	_ = os.MkdirAll(ws, 0o755)
	info, err := link.CreateSession(ctx, "schema", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := link.Attach(ctx, info.ID, daemonlink.RoleController); err != nil {
		t.Fatal(err)
	}
	if err := link.Call(ctx, "session.configure", map[string]any{"session_id": info.ID, "json_schema": `{"type":"object"}`}, nil); err != nil {
		t.Fatal(err)
	}
	_ = link.Detach(ctx, info.ID)
	var out bytes.Buffer
	r := headlessRun{link: link, sid: info.ID, out: &out, errw: &bytes.Buffer{}, format: formatJSON, schema: true}
	if code := r.run(ctx, "compute", make(chan os.Signal)); code != exitOK {
		t.Fatalf("exit %d: %s", code, out.String())
	}
	var res headlessResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.Subtype != "success" || string(res.StructuredOutput) != `{"answer":42}` {
		t.Fatalf("result %+v", res)
	}
}
