package extmodule

import (
	"testing"
	"time"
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
