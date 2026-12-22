package sandbox

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A host that no allowed and no denied entry matches is put to the ask
// callback (Claude Code 2.1.337 `LA`): an approval lets the connection
// through, a refusal is a violation with the callback's reason, several
// connections to one host ask once, and a denied entry never asks.
func TestProxyAsksAboutUnlistedHost(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("hello")) }))
	defer upstream.Close()
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(upstream.URL, "http://"))

	var denied []string
	var mu sync.Mutex
	p := NewProxy(func() ([]string, []string) {
		mu.Lock()
		defer mu.Unlock()
		return nil, denied
	})
	var asked atomic.Int32
	answer := make(chan bool)
	p.SetAsk(func(_ context.Context, host string, _ int) (bool, string) {
		asked.Add(1)
		if host != "127.0.0.1" {
			t.Errorf("asked about %q", host)
		}
		if <-answer {
			return true, ""
		}
		return false, ""
	})
	var lines []string
	p.OnViolation(func(line, _ string) {
		mu.Lock()
		lines = append(lines, line)
		mu.Unlock()
	})
	pport, err := p.ListenTCP()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	pu, _ := url.Parse("http://127.0.0.1:" + itoa(pport))
	c := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(pu), DisableKeepAlives: true}}
	get := func() int {
		resp, err := c.Get("http://127.0.0.1:" + port + "/")
		if err != nil {
			t.Error(err)
			return 0
		}
		resp.Body.Close()
		return resp.StatusCode
	}

	// Two connections wait for one question; the user refuses.
	type res struct {
		ok  bool
		why string
	}
	first, second := make(chan res, 1), make(chan res, 1)
	go func() {
		ok, why := p.askHost(context.Background(), "127.0.0.1", 80)
		first <- res{ok, why}
	}()
	for deadline := time.Now().Add(10 * time.Second); asked.Load() == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the callback was not asked")
		}
	}
	go func() {
		ok, why := p.askHost(context.Background(), "127.0.0.1", 80)
		second <- res{ok, why}
	}()
	time.Sleep(100 * time.Millisecond) // the second caller reaches the open question
	answer <- false
	if r := <-first; r.ok || r.why != WhyUserDenied {
		t.Fatalf("first caller: %+v", r)
	}
	select {
	case r := <-second:
		if r.ok || r.why != WhyUserDenied {
			t.Fatalf("second caller: %+v", r)
		}
	case answer <- false:
		t.Fatal("the second connection asked again while the first question was open")
	}
	// A refusal over HTTP: 403 and a violation line.
	done := make(chan int, 1)
	go func() { done <- get() }()
	answer <- false
	if code := <-done; code != http.StatusForbidden {
		t.Fatalf("refused host: status %d", code)
	}
	mu.Lock()
	got := append([]string(nil), lines...)
	mu.Unlock()
	if len(got) != 1 || got[0] != "deny network-outbound 127.0.0.1:"+port+" (user denied)" {
		t.Fatalf("violations = %q", got)
	}

	// The user approves: the connection goes through (a host the user
	// named may be a local address).
	before := asked.Load()
	go func() { done <- get() }()
	answer <- true
	if code := <-done; code != http.StatusOK {
		t.Fatalf("approved host: status %d", code)
	}
	if asked.Load() != before+1 {
		t.Fatalf("asked %d times for one connection", asked.Load()-before)
	}

	// A denied entry refuses without a question.
	mu.Lock()
	denied = []string{"127.0.0.1"}
	lines = nil
	mu.Unlock()
	before = asked.Load()
	if code := get(); code != http.StatusForbidden {
		t.Fatalf("denied host: status %d", code)
	}
	if asked.Load() != before {
		t.Fatal("a denied host was asked about")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(lines) != 1 || lines[0] != "deny network-outbound 127.0.0.1:"+port+" (host is on the deny list)" {
		t.Fatalf("violations = %q", lines)
	}
}

func itoa(n int) string {
	const digits = "0123456789"
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{digits[n%10]}, b...)
	}
	return string(b)
}

// Without an ask callback a host off the allow list is refused with
// Claude Code's reason.
func TestProxyWithoutAskRefuses(t *testing.T) {
	p := NewProxy(func() ([]string, []string) { return []string{"example.com"}, nil })
	var line string
	p.OnViolation(func(l, _ string) { line = l })
	if ok, _, _ := p.decide(context.Background(), "other.example", 443); ok {
		t.Fatal("unlisted host allowed")
	}
	if line != "deny network-outbound other.example:443 (host is not on the allow list)" {
		t.Fatalf("violation = %q", line)
	}
	if got := p.ViolationsSince(time.Time{}); len(got) != 1 || got[0] != line {
		t.Fatalf("ViolationsSince = %q", got)
	}
}
