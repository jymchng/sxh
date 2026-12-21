package engine

import (
	"testing"

	"github.com/sxh-io/sxh/internal/jsrt"
)

// $.tool.check of a tool its server keeps from the model for an app:
// Claude Code 2.1.353's verdict and reason (live,
// docs/cc-parity/captures/cc-2.1.353/mods-mcp-call).
func TestToolCheckAppOnlyDenyReason(t *testing.T) {
	b, err := jsrt.ToJSON(appOnlyDeny("mcp__probe__app_only"))
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"decision":"deny","reason":"mcp__probe__app_only is for its server's app, not for the model."}`; string(b) != want {
		t.Fatalf("got %s\nwant %s", b, want)
	}
}
