package sandbox

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestValidDomain(t *testing.T) {
	for _, ok := range []string{"github.com", "*.npmjs.org", "api.example.com:443", "localhost", "127.0.0.1", "[::1]:8080"} {
		if err := ValidDomain(ok, false); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "*", "https://github.com", "git*hub.com", "github.com:99999", ".com", "a b"} {
		if err := ValidDomain(bad, false); err == nil {
			t.Errorf("%q accepted in an allow list", bad)
		}
	}
	if err := ValidDomain("*", true); err != nil {
		t.Errorf("bare * refused in a deny list: %v", err)
	}
}

func TestMatchDomain(t *testing.T) {
	cases := []struct {
		pattern, host string
		port          int
		want          bool
	}{
		{"github.com", "github.com", 443, true},
		{"github.com", "GitHub.com.", 443, true},
		{"github.com", "api.github.com", 443, false},
		{"*.npmjs.org", "registry.npmjs.org", 443, true},
		{"*.npmjs.org", "npmjs.org", 443, false},
		{"*.npmjs.org", "evilnpmjs.org", 443, false},
		{"db.example.com:5432", "db.example.com", 5432, true},
		{"db.example.com:5432", "db.example.com", 443, false},
		{"*", "anything", 1, true},
	}
	for _, c := range cases {
		if got := MatchDomain(c.pattern, c.host, c.port); got != c.want {
			t.Errorf("MatchDomain(%q, %q, %d) = %v", c.pattern, c.host, c.port, got)
		}
	}
}

// proxyClient sends requests through the proxy at addr.
func proxyClient(addr string) *http.Client {
	u, _ := url.Parse("http://" + addr)
	return &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(u)}}
}

func TestProxyAllowsOnlyListedHosts(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "hello")
	}))
	defer upstream.Close()
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(upstream.URL, "http://"))

	allowed := []string{"127.0.0.1"}
	denied := []string{}
	p := NewProxy(func() ([]string, []string) { return allowed, denied })
	defer p.Close()
	pp, err := p.ListenTCP()
	if err != nil {
		t.Fatal(err)
	}
	c := proxyClient("127.0.0.1:" + strconv.Itoa(pp))
	since := time.Now()

	resp, err := c.Get("http://127.0.0.1:" + port + "/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != "hello" {
		t.Fatalf("allowed host: %d %q", resp.StatusCode, body)
	}

	// Not on the list: 403 and recorded.
	resp, err = c.Get("http://localhost:" + port + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("unlisted host: status %d", resp.StatusCode)
	}
	if got := p.ViolationsSince(since); len(got) != 1 || !strings.HasPrefix(got[0], "deny network-outbound localhost:"+port+" ") {
		t.Fatalf("blocked = %v", got)
	}

	// A deny entry wins over an allow entry.
	denied = []string{"127.0.0.1"}
	resp, err = c.Get("http://127.0.0.1:" + port + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("denied host: status %d", resp.StatusCode)
	}

	// A wildcard entry never reaches a loopback address: an allowed
	// domain must not become a way into the machine's own services.
	allowed, denied = []string{"*.localtest.invalid", "*"}, nil
	if _, _, reason, _ := p.check("", "127.0.0.1", 80); reason != "" {
		t.Fatalf("check refused a matching host: %s", reason)
	}
	resp, err = c.Get("http://127.0.0.1:" + port + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("loopback through a wildcard: status %d, want 502", resp.StatusCode)
	}
}

// TestProxyBodies: a refused request and an unreachable destination read
// as Claude Code 2.1.351's sandbox proxy answers them (live: curl prints
// "Connection blocked by network allowlist" and "Bad Gateway";
// docs/cc-parity/captures/cc-2.1.351/sandbox/print/runs.txt).
func TestProxyBodies(t *testing.T) {
	allowed := []string{"127.0.0.1"}
	p := NewProxy(func() ([]string, []string) { return allowed, nil })
	defer p.Close()
	pp, err := p.ListenTCP()
	if err != nil {
		t.Fatal(err)
	}
	c := proxyClient("127.0.0.1:" + strconv.Itoa(pp))
	get := func(u string) (int, string) {
		t.Helper()
		resp, err := c.Get(u)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, strings.TrimRight(string(body), "\n")
	}
	if code, body := get("http://refused.invalid/"); code != http.StatusForbidden || body != "Connection blocked by network allowlist" {
		t.Fatalf("refused host: %d %q", code, body)
	}
	// An allowed address nothing listens on.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dead := l.Addr().String()
	l.Close()
	if code, body := get("http://" + dead + "/"); code != http.StatusBadGateway || body != "Bad Gateway" {
		t.Fatalf("unreachable host: %d %q", code, body)
	}
}
