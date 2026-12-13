package extmodule_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/mcp/mcptest"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// TestChannelPermissionRelay (knowledge 08-mcp, owner decision
// OWN-029): a channel server that declares claude/channel/permission is
// sent each permission prompt (notifications/claude/channel/
// permission_request) and may answer it (notifications/claude/channel/
// permission): allow runs the call, deny refuses it with "Denied via
// channel <server>" and the turn goes on; an answer's id is read
// without its case. A prompt the server leaves alone stays for the
// client, and a tool that needs the user is not relayed. The relay runs
// only with daemon.mcp.channelPermissionRelay (owner decision OWN-042).
func TestChannelPermissionRelay(t *testing.T) {
	t.Parallel()
	e := ext10Env(t, true, func(c *config.Config) {
		srv := c.MCP.Servers["test"]
		srv.Env[mcptest.EnvVar] += ",channelperm"
		c.MCP.Servers["test"] = srv
		c.MCP.Channels = []string{"test"}
		c.MCP.ChannelPermissionRelay = true
	})
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	e.d.Fake().SetSteps(
		// Connects the server before the first prompt.
		fake.ToolCallStep{CallID: "c0", Tool: "mcp__test__echo", Args: json.RawMessage(`{"text":"warm"}`)},
		fake.ToolCallStep{CallID: "c1", Tool: "Bash", Args: json.RawMessage(`{"command":"env echo RELAY-ALLOWED upper"}`)},
		fake.ToolCallStep{CallID: "c2", Tool: "Bash", Args: json.RawMessage(`{"command":"env echo deny-this"}`)},
		fake.ToolCallStep{CallID: "c3", Tool: "Bash", Args: json.RawMessage(`{"command":"env echo silent-one"}`)},
		fake.ToolCallStep{CallID: "c4", Tool: "mcp__test__interactive", Args: json.RawMessage(`{}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	tr := e.submit(sid, "go")
	// The server allowed c1 and denied c2 by itself; c3 waits.
	var ap client.Approval
	waitFor(t, "the prompt the server leaves alone", func() bool {
		ap = pendingApproval(t, e, sid)
		return ap.Tool == "Bash" && strings.Contains(string(ap.Input), "silent-one")
	})
	if _, err := e.c.PermissionDecide(ctx, ap.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	var next string
	waitFor(t, "the interactive tool's prompt", func() bool {
		a := pendingApproval(t, e, sid)
		next = a.ID
		return a.Tool == "mcp__test__interactive"
	})
	if _, err := e.c.PermissionDecide(ctx, next, true, ""); err != nil {
		t.Fatal(err)
	}
	if got := e.waitTurn(sid, tr.ID); got.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", got.Status, got.Error)
	}
	reqs := e.d.Fake().Requests()
	all := reqText(reqs[len(reqs)-1])
	for _, want := range []string{
		"RELAY-ALLOWED",
		"The user doesn't want to proceed with this tool use. The tool use was rejected (eg. if it was a file edit, the new_string was NOT written to the file). To tell you how to proceed, the user said:\\nDenied via channel test",
		"silent-one", "interactive ran",
	} {
		if !strings.Contains(all, want) {
			t.Fatalf("model input lacks %q:\n%s", want, all)
		}
	}
	// Who decided is recorded.
	l, err := e.c.PermissionList(ctx, client.ApprovalListOptions{SessionID: sid})
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]int{}
	for _, a := range l {
		by[a.ResolvedBy]++
	}
	if by["channel:test"] != 2 {
		t.Fatalf("decided by: %v", by)
	}
}

// TestChannelPermissionRelayOffByDefault (owner decision OWN-042): the
// relay is off unless daemon.mcp.channelPermissionRelay is true, as
// Claude Code holds it behind tengu_harbor_permissions (default false).
// With it off the server, which would allow the call by itself, is sent
// nothing: the prompt waits for the client, and the client decides it.
func TestChannelPermissionRelayOffByDefault(t *testing.T) {
	t.Parallel()
	e := ext10Env(t, true, func(c *config.Config) {
		srv := c.MCP.Servers["test"]
		srv.Env[mcptest.EnvVar] += ",channelperm"
		c.MCP.Servers["test"] = srv
		c.MCP.Channels = []string{"test"}
	})
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c0", Tool: "mcp__test__echo", Args: json.RawMessage(`{"text":"warm"}`)},
		fake.ToolCallStep{CallID: "c1", Tool: "Bash", Args: json.RawMessage(`{"command":"env echo RELAY-ALLOWED upper"}`)},
		fake.ToolCallStep{CallID: "c2", Tool: "Bash", Args: json.RawMessage(`{"command":"env echo deny-this"}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	tr := e.submit(sid, "go")
	for _, want := range []string{"RELAY-ALLOWED", "deny-this"} {
		var ap client.Approval
		waitFor(t, "the prompt for "+want+" waits for the client", func() bool {
			ap = pendingApproval(t, e, sid)
			return ap.Tool == "Bash" && strings.Contains(string(ap.Input), want)
		})
		if _, err := e.c.PermissionDecide(ctx, ap.ID, true, ""); err != nil {
			t.Fatal(err)
		}
	}
	if got := e.waitTurn(sid, tr.ID); got.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", got.Status, got.Error)
	}
	l, err := e.c.PermissionList(ctx, client.ApprovalListOptions{SessionID: sid})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range l {
		if strings.HasPrefix(a.ResolvedBy, "channel:") {
			t.Fatalf("approval %s (%s) was decided by %s with the relay off", a.ID, a.Tool, a.ResolvedBy)
		}
	}
}
