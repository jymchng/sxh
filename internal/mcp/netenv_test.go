package mcp

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
)

// NET-15: OAuth callback port from MCP_OAUTH_CALLBACK_PORT /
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

type workspaceRoundTripper struct {
	ws  string
	mu  *sync.Mutex
	got map[string]int
}

func (w workspaceRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	w.mu.Lock()
	w.got[w.ws]++
	w.mu.Unlock()
	return nil, errors.New("refused by test transport")
}

// NET-23: remote servers of a workspace are reached with the client of
// that workspace's settings env (PoolOptions.ClientFor).
func TestPoolClientPerWorkspace(t *testing.T) {
	var mu sync.Mutex
	got := map[string]int{}
	p := NewPool(PoolOptions{
		StartupTimeout: 2 * time.Second,
		ClientFor: func(ws string) *http.Client {
			return &http.Client{Transport: workspaceRoundTripper{ws: ws, mu: &mu, got: got}}
		},
	})
	defer p.Close()
	for _, ws := range []string{"/wsA", "/wsB"} {
		p.Register(ws, ServerConfig{Name: "remote", MCPServer: config.MCPServer{Type: "http", URL: "http://mcp.invalid/mcp"}})
		_, _ = p.Ensure(context.Background(), ws, "remote")
	}
	mu.Lock()
	defer mu.Unlock()
	if got["/wsA"] == 0 || got["/wsB"] == 0 {
		t.Fatalf("per-workspace clients not used: %v", got)
	}
}
