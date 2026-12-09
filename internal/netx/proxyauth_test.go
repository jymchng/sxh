package netx

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// proxyAuthHelper (best guess): with CLAUDE_CODE_ENABLE_PROXY_AUTH_HELPER
// its output is the Proxy-Authorization of CONNECT and of plain-HTTP
// requests through the proxy, kept for the TTL.
func TestProxyAuthHelper(t *testing.T) {
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "tls ok") }))
	defer target.Close()
	var mu sync.Mutex
	var seen []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Method+" "+r.Header.Get("Proxy-Authorization"))
		mu.Unlock()
		if r.Header.Get("Proxy-Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		if r.Method != http.MethodConnect {
			io.WriteString(w, "plain ok")
			return
		}
		up, err := net.Dial("tcp", r.Host)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusOK)
		conn, buf, err := w.(http.Hijacker).Hijack()
		if err != nil {
			up.Close()
			return
		}
		go func() { io.Copy(up, buf); up.Close() }()
		io.Copy(conn, up)
		conn.Close()
	}))
	defer proxy.Close()

	count := filepath.Join(t.TempDir(), "count")
	helper := "echo x >> '" + count + "'; echo 'Bearer tok'"
	env := map[string]string{"HTTPS_PROXY": proxy.URL, "HTTP_PROXY": proxy.URL, EnvEnableProxyAuthHelper: "1", "NODE_TLS_REJECT_UNAUTHORIZED": "0"}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	s, err := FromEnv(lookup, Config{ProxyAuthHelper: helper})
	if err != nil {
		t.Fatal(err)
	}
	if s.ProxyAuthHelper != helper || s.ProxyAuthTTL != DefaultProxyAuthTTL {
		t.Fatalf("settings %+v", s)
	}
	c := New(s).Client(10 * time.Second)
	for _, u := range []string{target.URL, "http://example.invalid/x", target.URL} {
		resp, err := c.Get(u)
		if err != nil {
			t.Fatalf("%s: %v", u, err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("%s: %d %s (proxy saw %v)", u, resp.StatusCode, b, seen)
		}
	}
	if b, _ := os.ReadFile(count); strings.Count(string(b), "x") != 1 {
		t.Fatalf("the helper ran %d times, want 1 within the TTL", strings.Count(string(b), "x"))
	}

	// Off without the switch, and refused for a proxy written host:port.
	delete(env, EnvEnableProxyAuthHelper)
	if s, _ := FromEnv(lookup, Config{ProxyAuthHelper: helper}); s.ProxyAuthHelper != "" {
		t.Fatal("the helper runs without CLAUDE_CODE_ENABLE_PROXY_AUTH_HELPER")
	}
	pu, _ := url.Parse(proxy.URL)
	env = map[string]string{"HTTPS_PROXY": pu.Host, EnvEnableProxyAuthHelper: "true"}
	s, _ = FromEnv(lookup, Config{ProxyAuthHelper: helper})
	if s.ProxyAuthHelper != "" || !strings.Contains(strings.Join(s.Warnings, "\n"), "proxyAuthHelper was not run") {
		t.Fatalf("host:port proxy: %+v", s)
	}
	env = map[string]string{"HTTPS_PROXY": proxy.URL, EnvEnableProxyAuthHelper: "1", "SXH_PROXY_AUTH_HELPER_TTL_MS": "1500"}
	if s, _ := FromEnv(lookup, Config{ProxyAuthHelper: helper}); s.ProxyAuthTTL != 1500*time.Millisecond {
		t.Fatalf("ttl %v", s.ProxyAuthTTL)
	}
}

func TestProxyAuthHelperValues(t *testing.T) {
	ctx := context.Background()
	for cmd, want := range map[string]string{
		"printf ''":            "empty value",
		"printf 'a\\nb'":       "single header line",
		"exit 3":               "exited with code 3",
		"echo '  Basic abc  '": "",
	} {
		v, err := runProxyAuthHelper(ctx, cmd)
		if want == "" {
			if err != nil || v != "Basic abc" {
				t.Errorf("%s: %q %v", cmd, v, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", cmd, err, want)
		}
	}
}
