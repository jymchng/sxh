package extmodule

import (
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/mcp"
)

func TestSessionMCPLimits(t *testing.T) {
	for _, c := range []struct {
		env           map[string]string
		startup, call time.Duration
	}{
		{nil, 0, 0},
		{map[string]string{"MCP_TIMEOUT": "2000", "MCP_TOOL_TIMEOUT": "1500"}, 2 * time.Second, 1500 * time.Millisecond},
		{map[string]string{"MCP_TOOL_TIMEOUT": "200"}, 0, time.Second}, // at least a second
		{map[string]string{"MCP_TIMEOUT": "x", "MCP_TOOL_TIMEOUT": "-5"}, 0, 0},
		{map[string]string{"MCP_TIMEOUT": "0"}, 0, 0},
	} {
		if s, k := sessionMCPLimits(c.env); s != c.startup || k != c.call {
			t.Errorf("%v: %s, %s", c.env, s, k)
		}
	}
}

// TestServerOrder: Claude Code's order of the servers (2.1.358, live,
// case in1): user, project, local, --mcp-config, each as written.
func TestServerOrder(t *testing.T) {
	defs, _ := mcp.ParseServers([]byte(`{"mcpServers":{"zl":{"command":"x"},"al":{"command":"x"}}}`), mcp.ScopeLocal, "f")
	seq := map[string]int{}
	for _, d := range defs {
		seq[d.Name] = d.Seq
	}
	if seq["zl"] != 0 || seq["al"] != 1 {
		t.Fatalf("places as written = %v", seq)
	}
	list := []mcp.ServerConfig{
		{Name: "ad", Scope: mcp.ScopeDynamic, Seq: 1}, {Name: "al", Scope: mcp.ScopeLocal, Seq: 1},
		{Name: "ap", Scope: mcp.ScopeProject, Seq: 1}, {Name: "au", Scope: mcp.ScopeUser, Seq: 1},
		{Name: "pl", Scope: mcp.ScopePlugin}, {Name: "zd", Scope: mcp.ScopeDynamic},
		{Name: "zl", Scope: mcp.ScopeLocal}, {Name: "zp", Scope: mcp.ScopeProject}, {Name: "zu", Scope: mcp.ScopeUser},
	}
	sort.SliceStable(list, func(i, j int) bool { return serverOrder(list[i]) < serverOrder(list[j]) })
	var got []string
	for _, c := range list {
		got = append(got, c.Name)
	}
	if strings.Join(got, " ") != "zu au zp ap zl al zd ad pl" {
		t.Fatalf("order = %v", got)
	}
}
