package main

import (
	"fmt"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// --mcp-config gives the session servers the daemon starts, which
// sxh-daemon lets an approver do: the launch sends it as one (the
// client's role unless --role lowered it). An interactive
// `sxh --mcp-config <file>` sent it as a controller and ended with
// `sxh: --mcp-config: denied`, while `-p` worked (its
// mcp_non_interactive key already chose the approver role). A lower
// role is refused by the daemon, and the error says why.
func TestLaunchConfigRole(t *testing.T) {
	for _, c := range []struct {
		role    string
		changes map[string]any
		want    daemonlink.Role
		kept    bool // mcp_non_interactive stays
	}{
		{"approver", map[string]any{"mcp_config": "{}"}, daemonlink.RoleApprover, false},
		{"approver", map[string]any{"mcp_config": "{}", "mcp_non_interactive": "true"}, daemonlink.RoleApprover, true},
		{"approver", map[string]any{"mcp_non_interactive": "true"}, daemonlink.RoleApprover, true},
		{"approver", map[string]any{"tools": "Bash"}, daemonlink.RoleController, false},
		{"controller", map[string]any{"mcp_config": "{}", "mcp_non_interactive": "true"}, daemonlink.RoleController, false},
	} {
		o := &options{}
		o.role = c.role
		got := launchConfigRole(o, c.changes)
		_, kept := c.changes["mcp_non_interactive"]
		if got != c.want || kept != c.kept {
			t.Errorf("role %s, %v: sent as %s (mcp_non_interactive kept: %v), want %s (%v)", c.role, c.changes, got, kept, c.want, c.kept)
		}
	}
	denied := &daemonlink.RPCError{Method: "session.configure", Code: -32003, Message: "denied", Data: "approver role required to give a session MCP servers"}
	if got := withDetail(fmt.Errorf("wrapped: %w", denied)); got != "denied: approver role required to give a session MCP servers" {
		t.Errorf("withDetail = %q", got)
	}
	if got := withDetail(&daemonlink.RPCError{Code: -32003, Message: "denied"}); got != "denied" {
		t.Errorf("withDetail without data = %q", got)
	}
}
