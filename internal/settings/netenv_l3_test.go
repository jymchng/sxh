package settings_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
)

// gatewayProxy is a forward proxy that answers model requests itself as
// an OpenAI-compatible endpoint, recording what it saw. While fail is
// set it answers 503.
type gatewayProxy struct {
	srv  *httptest.Server
	mu   sync.Mutex
	got  []seenRequest
	fail atomic.Bool
}

type seenRequest struct {
	URL, Auth, Custom string
}

func newGatewayProxy(t *testing.T) *gatewayProxy {
	g := &gatewayProxy{}
	g.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		g.mu.Lock()
		g.got = append(g.got, seenRequest{URL: r.URL.String(), Auth: r.Header.Get("Authorization"), Custom: r.Header.Get("X-Project")})
		g.mu.Unlock()
		if g.fail.Load() {
			http.Error(w, `{"error":{"message":"overloaded"}}`, http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"PONG\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(g.srv.Close)
	return g
}

func (g *gatewayProxy) seen() []seenRequest {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]seenRequest(nil), g.got...)
}

// NET-23: two sessions in two workspaces whose project settings name
// different proxies each send their model requests through their own
// proxy, with their project's key, headers and retry count; the
// daemon's environment is unchanged and a session without project
// settings goes direct.
func TestL3ProjectSettingsEnvReachesModelRequests(t *testing.T) {
	t.Setenv("SXH_TEST_GW_KEY", "sk-process")
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("http_proxy", "")
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")
	direct := newGatewayProxy(t) // the "gateway" itself, reached without a proxy
	e := start(t, func(c *config.Config) {
		c.Providers.Registry["gw"] = config.ProviderConfig{
			Type: "openai", Model: "gpt-6-luna", BaseURL: direct.srv.URL + "/v1", APIKeyEnv: "SXH_TEST_GW_KEY",
			HeaderEnv: map[string]string{"X-Project": "SXH_TEST_PROJECT_HEADER"},
			Timeout:   config.Duration(30 * time.Second),
		}
		c.Providers.Default = "gw"
	})
	ctx := context.Background()
	c := e.d.Client(t)
	pa, pb := newGatewayProxy(t), newGatewayProxy(t)

	wsA, wsB, wsC := filepath.Join(e.d.Dir, "wsA"), filepath.Join(e.d.Dir, "wsB"), filepath.Join(e.d.Dir, "wsC")
	// A: sxh's project file, every variable applies (key, header, retries).
	put(t, filepath.Join(wsA, ".sxh", "settings.json"), `{"env": {"HTTP_PROXY": "`+pa.srv.URL+`",
	  "SXH_TEST_GW_KEY": "sk-project-a", "SXH_TEST_PROJECT_HEADER": "a", "CLAUDE_CODE_MAX_RETRIES": "0"}}`)
	// B: Claude Code's project file, network variables only (its key is
	// not taken), under the SXH_ name of a Claude Code variable.
	put(t, filepath.Join(wsB, ".claude", "settings.json"), `{"env": {"http_proxy": "`+pb.srv.URL+`",
	  "SXH_TEST_GW_KEY": "sk-ignored", "SXH_MAX_RETRIES": "0"}}`)
	if err := os.MkdirAll(wsC, 0o755); err != nil {
		t.Fatal(err)
	}
	session := func(ws string) string {
		if _, err := c.WorkspaceTrustSet(ctx, ws, true); err != nil {
			t.Fatal(err)
		}
		created, err := c.SessionCreate(ctx, "s", ws, "")
		if err != nil {
			t.Fatal(err)
		}
		sid := created["id"].(string)
		if _, err := c.SessionAttach(ctx, sid, "admin"); err != nil {
			t.Fatal(err)
		}
		return sid
	}
	sa, sb, sc := session(wsA), session(wsB), session(wsC)

	e.run(t, c, sa, "hello from A", "COMPLETED")
	e.run(t, c, sb, "hello from B", "COMPLETED")
	e.run(t, c, sc, "hello from C", "COMPLETED")

	want := direct.srv.URL + "/v1/chat/completions"
	if got := pa.seen(); len(got) != 1 || got[0].URL != want || got[0].Auth != "Bearer sk-project-a" || got[0].Custom != "a" {
		t.Fatalf("proxy A saw %+v", got)
	}
	if got := pb.seen(); len(got) != 1 || got[0].URL != want || got[0].Auth != "Bearer sk-process" || got[0].Custom != "" {
		t.Fatalf("proxy B saw %+v", got)
	}
	if got := direct.seen(); len(got) != 1 || got[0].URL != "/v1/chat/completions" || got[0].Auth != "Bearer sk-process" {
		t.Fatalf("the gateway saw %+v directly", got)
	}
	if v := os.Getenv("SXH_TEST_GW_KEY"); v != "sk-process" {
		t.Fatalf("the daemon's environment changed: %q", v)
	}

	// Retries come from the project too: A allows none.
	pa.fail.Store(true)
	e.run(t, c, sa, "this one fails", "FAILED")
	if got := pa.seen(); len(got) != 2 {
		t.Fatalf("proxy A saw %d requests, want 2 (no retry)", len(got))
	}

	// A settings change applies from the next turn: A now uses B's proxy.
	put(t, filepath.Join(wsA, ".sxh", "settings.json"), `{"env": {"HTTP_PROXY": "`+pb.srv.URL+`"}}`)
	// The session reads the new files once its ConfigChange hooks have
	// let them through; the workspace's snapshot changes first.
	waitFor(t, "the changed project settings", func() bool {
		snap, err := e.d.App.SettingsForSession(ctx, sa)
		return err == nil && snap.Map("env")["HTTP_PROXY"] == pb.srv.URL
	})
	e.run(t, c, sa, "again from A", "COMPLETED")
	if got := pb.seen(); len(got) != 2 || got[1].Auth != "Bearer sk-process" {
		t.Fatalf("after the change proxy B saw %+v", got)
	}
}
