package netx

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// recordingProxy is a forward proxy for plain-HTTP requests that answers
// itself with its name, counting what it saw.
func recordingProxy(t *testing.T, name string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		_, _ = io.WriteString(w, name+" "+r.URL.String())
	}))
	t.Cleanup(srv.Close)
	return srv, &n
}

func noEnv(string) (string, bool) { return "", false }

// NET-23: two sessions whose project settings name different proxies
// each go through their own proxy; the daemon's environment is not
// changed.
func TestEnvsPerProjectProxy(t *testing.T) {
	pa, na := recordingProxy(t, "A")
	pb, nb := recordingProxy(t, "B")
	def := New(Settings{})
	envs := NewEnvs(Config{}, noEnv, func() *Network { return def })

	ea, w := envs.For([]EnvLayer{{Label: "project", Values: map[string]string{"HTTP_PROXY": pa.URL}}})
	if len(w) > 0 {
		t.Fatal(w)
	}
	eb, _ := envs.For([]EnvLayer{{Label: "project", Values: map[string]string{"http_proxy": pb.URL}}})
	if ea.Network() == eb.Network() || ea.Network() == def {
		t.Fatal("sessions with different proxies share a network")
	}
	for _, c := range []struct {
		env  *Env
		want string
	}{{ea, "A"}, {eb, "B"}} {
		ctx := WithEnv(context.Background(), c.env)
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://model.invalid/v1/models", nil)
		resp, err := ClientFor(ctx, 5*time.Second).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if string(body) != c.want+" http://model.invalid/v1/models" {
			t.Fatalf("session %s went through %q", c.want, body)
		}
	}
	if na.Load() != 1 || nb.Load() != 1 {
		t.Fatalf("proxy counts A=%d B=%d, want 1 and 1", na.Load(), nb.Load())
	}
	if _, set := os.LookupEnv("HTTP_PROXY"); set && os.Getenv("HTTP_PROXY") == pa.URL {
		t.Fatal("process environment changed")
	}

	// Same settings again: the cached network is reused.
	ea2, _ := envs.For([]EnvLayer{{Label: "local", Values: map[string]string{"HTTP_PROXY": pa.URL, "FOO": "x"}}})
	if ea2.Network() != ea.Network() {
		t.Fatal("equal network settings built a second transport")
	}
	if envs.Networks() != 2 {
		t.Fatalf("%d networks cached, want 2", envs.Networks())
	}
	// No settings layer, or none that changes the network: the daemon's.
	if e, _ := envs.For(nil); e.Network() != def || e.Key() != "" {
		t.Fatal("empty overlay does not use the daemon network")
	}
	if e, _ := envs.For([]EnvLayer{{Values: map[string]string{"FOO": "1"}}}); e.Network() != def || e.Key() == "" {
		t.Fatal("non-network overlay does not use the daemon network")
	}
	// Without an environment in the context: the default network.
	if NetworkFor(context.Background()) != Default() {
		t.Fatal("NetworkFor without env")
	}
}

// NET-23: layers apply lowest first; Claude Code's project file gives
// network variables only and is re-read when it changes; a pair resolves
// per layer.
func TestEnvsLayersAndFiles(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "settings.json")
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"env":{"HTTPS_PROXY":"http://claude-project:1","CLAUDE_CODE_MAX_RETRIES":"4","PATH":"/evil"}}`)
	base := func(k string) (string, bool) {
		switch k {
		case "SXH_MAX_RETRIES":
			return "1", true
		case "HTTPS_PROXY":
			return "http://process:1", true
		}
		return "", false
	}
	envs := NewEnvs(Config{}, base, func() *Network { return New(Settings{}) })
	layers := []EnvLayer{
		{Label: "user", Values: map[string]string{"HTTPS_PROXY": "http://user:1"}},
		{Label: "claude-project", Path: file},
		{Label: "project", Values: map[string]string{"NO_PROXY": "internal.example"}},
	}
	e, w := envs.For(layers)
	if len(w) > 0 {
		t.Fatal(w)
	}
	get := func(k string) string { v, _ := e.Lookup()(k); return v }
	if got := get("HTTPS_PROXY"); got != "http://claude-project:1" {
		t.Fatalf("HTTPS_PROXY = %q", got)
	}
	// CLAUDE_CODE_MAX_RETRIES of the project overrides the process's
	// SXH_MAX_RETRIES, under either name.
	if get("SXH_MAX_RETRIES") != "4" || get("CLAUDE_CODE_MAX_RETRIES") != "4" {
		t.Fatalf("retries = %q", get("SXH_MAX_RETRIES"))
	}
	if get("PATH") == "/evil" {
		t.Fatal("a non-network variable of Claude Code's file was taken")
	}
	if p := e.Network().Settings().Proxy; p == nil || p.Host != "claude-project:1" {
		t.Fatalf("proxy %v", p)
	}
	if _, from := e.Overlay(); from["HTTPS_PROXY"] != "claude-project" || from["NO_PROXY"] != "project" {
		t.Fatalf("origins %v", from)
	}

	// The file changes: the next environment sees it.
	time.Sleep(10 * time.Millisecond)
	write(`{"env":{"HTTPS_PROXY":"http://claude-project-2:1"}}`)
	_ = os.Chtimes(file, time.Now().Add(time.Second), time.Now().Add(time.Second))
	e2, _ := envs.For(layers)
	if p := e2.Network().Settings().Proxy; p == nil || p.Host != "claude-project-2:1" {
		t.Fatalf("proxy after change %v", p)
	}
	if e2.Key() == e.Key() {
		t.Fatal("key unchanged after a settings change")
	}
	// A file that does not parse is a warning, not a failure.
	write(`{"env":`)
	_ = os.Chtimes(file, time.Now().Add(2*time.Second), time.Now().Add(2*time.Second))
	if _, w := envs.For(layers); len(w) == 0 {
		t.Fatal("no warning for a broken file")
	}
}

// NET-23: an unusable proxy in a project's settings fails that project's
// requests with the variable's name instead of bypassing the proxy.
func TestEnvsBadProxyFails(t *testing.T) {
	envs := NewEnvs(Config{}, noEnv, func() *Network { return New(Settings{}) })
	e, w := envs.For([]EnvLayer{{Label: "project", Values: map[string]string{"HTTPS_PROXY": "socks5://127.0.0.1:1"}}})
	if e.Err() != nil || len(w) == 0 {
		t.Fatalf("a SOCKS proxy: err %v, warnings %q (refused per request, fact 01:36)", e.Err(), w)
	}
	ctx := WithEnv(context.Background(), e)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:1/", nil)
	if _, err := ClientFor(ctx, time.Second).Do(req); err == nil {
		t.Fatal("request through a failing environment succeeded")
	}
}

// Fact 09:93 (Claude Code 2.1.346): CLAUDE_CODE_EXTRA_BODY from a
// settings layer is ignored whole when it names a use case or replaces
// the system text; the launch environment may still do both.
func TestEnvsSettingsExtraBodyRule(t *testing.T) {
	base := func(k string) (string, bool) {
		if k == "CLAUDE_CODE_EXTRA_BODY" {
			return `{"system":"from the launch environment"}`, true
		}
		return "", false
	}
	envs := NewEnvs(Config{}, base, func() *Network { return New(Settings{}) })
	for _, c := range []struct {
		name, value string
		dropped     bool
	}{
		{"CLAUDE_CODE_EXTRA_BODY", `{"top_k":3,"system":"x"}`, true},
		{"SXH_EXTRA_BODY", `{"program_use_case_id":"abc"}`, true},
		{"CLAUDE_CODE_EXTRA_BODY", `{"top_k":3}`, false},
		{"CLAUDE_CODE_EXTRA_BODY", `not json`, false},
	} {
		vals := map[string]string{c.name: c.value, "OTHER": "1"}
		e, w := envs.For([]EnvLayer{{Label: "project", Values: vals}})
		got, _ := e.Lookup()("CLAUDE_CODE_EXTRA_BODY")
		if c.dropped {
			want := c.name + " in settings is ignored, all of it: it names a use case or replaces the system text, which only the environment sxh is started with can do."
			if len(w) != 1 || w[0] != want {
				t.Errorf("%s=%s: warnings %q", c.name, c.value, w)
			}
			if got != `{"system":"from the launch environment"}` {
				t.Errorf("%s=%s: lookup = %q, want the launch value", c.name, c.value, got)
			}
			if vals[c.name] != c.value {
				t.Errorf("the layer's map was changed")
			}
		} else if len(w) != 0 || got != c.value {
			t.Errorf("%s=%s: lookup = %q, warnings %q", c.name, c.value, got, w)
		}
		if v, _ := e.Lookup()("OTHER"); v != "1" {
			t.Errorf("OTHER lost")
		}
	}
}
