package homestore_test

import (
	"encoding/json"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// Claude Code 2.1.354 writes the permission mode on the row of the
// prompt that starts a turn, and on no tool result.
func TestTranscriptPermissionMode(t *testing.T) {
	e := setup(t, nil)
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "r1", Tool: "Glob", Args: json.RawMessage(`{"pattern":"*"}`), Usage: providers.Usage{InputTokens: 1}},
		fake.TextStep{Chunks: []string{"one"}},
		fake.TextStep{Chunks: []string{"two"}},
	)
	e.turn(t, "first")
	mode := "plan"
	if _, err := e.c.SessionConfigure(ctx(t), e.sid, client.ConfigureOptions{PermissionMode: &mode}); err != nil {
		t.Fatal(err)
	}
	e.turn(t, "second")
	got := map[string]any{}
	for _, r := range readRows(t, e.status(t).Session.TranscriptPath) {
		if r["type"] == "permission-mode" {
			continue
		}
		mode, has := r["permissionMode"]
		msg, _ := r["message"].(map[string]any)
		if text, ok := msg["content"].(string); ok && r["type"] == "user" {
			got[text] = mode
		} else if has {
			t.Errorf("a %v row has the mode: %v", r["type"], r)
		}
	}
	if got["first"] != "default" || got["second"] != "plan" {
		t.Fatalf("modes = %v", got)
	}
}
