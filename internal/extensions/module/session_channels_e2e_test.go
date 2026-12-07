package extmodule_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// CONF-156: --channels (session config mcp_channels) has the session
// receive the channel messages of the servers it names, without the
// daemon-wide mcp.channels.
func TestSessionChannels(t *testing.T) {
	t.Parallel()
	e := ext10Env(t, true, func(c *config.Config) {})
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "mcp_channels": "server:test"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "mcp_channels": "web:x"}, nil); err == nil {
		t.Fatal("a bad entry was accepted")
	}
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "mcp__test__channel", Args: json.RawMessage(`{"text":"session channel"}`)},
		fake.TextStep{Chunks: []string{"sent"}},
		fake.TextStep{Chunks: []string{"read it"}},
	)
	if tr := e.run(e.c, sid, "push"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
	}
	waitFor(t, "the channel turn", func() bool { return len(e.d.Fake().Requests()) >= 3 })
	if txt := reqText(e.d.Fake().Requests()[2]); !strings.Contains(txt, "session channel") {
		t.Fatalf("channel input: %s", txt)
	}
}
