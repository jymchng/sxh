package mcp

import (
	"strings"
	"testing"
)

// NET-MCP-01: OAuth callback port from MCP_OAUTH_CALLBACK_PORT /
// SXH_MCP_OAUTH_CALLBACK_PORT; credentials only to https or loopback
// token endpoints (Claude Code's rule).
func TestMCPNetworkEnv(t *testing.T) {
	lk := func(m map[string]string) func(string) (string, bool) {
		return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
	}
	cases := []struct {
		env  map[string]string
		want int
	}{
		{nil, 0},
		{map[string]string{"MCP_OAUTH_CALLBACK_PORT": "8765"}, 8765},
		{map[string]string{"SXH_MCP_OAUTH_CALLBACK_PORT": "9000", "MCP_OAUTH_CALLBACK_PORT": "8765"}, 9000},
		{map[string]string{"MCP_OAUTH_CALLBACK_PORT": "70000"}, 0},
		{map[string]string{"MCP_OAUTH_CALLBACK_PORT": "x"}, 0},
	}
	for i, c := range cases {
		if got := CallbackPortFromEnv(lk(c.env)); got != c.want {
			t.Errorf("case %d: %d, want %d", i, got, c.want)
		}
	}
	for _, ok := range []string{"https://auth.example/token", "http://localhost:9/t", "http://127.0.0.1/t", "http://[::1]:8/t"} {
		if err := checkTokenEndpoint(ok); err != nil {
			t.Errorf("%s refused: %v", ok, err)
		}
	}
	for _, bad := range []string{"http://auth.example/token", "ftp://x/y", "http://10.0.0.1/t"} {
		if err := checkTokenEndpoint(bad); err == nil || !strings.Contains(err.Error(), "non-https") {
			t.Errorf("%s accepted: %v", bad, err)
		}
	}
}
