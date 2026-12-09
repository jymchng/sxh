package providers

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestResolveWatchdogs(t *testing.T) {
	env := map[string]string{}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	if w := ResolveWatchdogs(lookup); w != (Watchdogs{Byte: true}) {
		t.Fatalf("defaults %+v", w)
	}
	env = map[string]string{"SXH_STREAM_FIRST_BYTE_TIMEOUT_MS": "1500", "CLAUDE_SLOW_FIRST_BYTE_MS": "200",
		"CLAUDE_ENABLE_BYTE_WATCHDOG": "0", "CLAUDE_ENABLE_STREAM_WATCHDOG": "true"}
	if w := ResolveWatchdogs(lookup); w.FirstByte != 1500*time.Millisecond || w.Slow != 200*time.Millisecond || w.Byte || !w.Stream {
		t.Fatalf("set %+v", w)
	}
}

func get(t *testing.T, o HTTPOptions, url string) (*http.Response, error) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	return o.Send(req)
}

// CLAUDE_STREAM_FIRST_BYTE_TIMEOUT_MS shortens the wait for headers.
func TestFirstByteTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(600 * time.Millisecond)
	}))
	defer srv.Close()
	t.Setenv(EnvFirstByteTimeout, "150")
	_, err := get(t, HTTPOptions{HeaderTimeout: time.Minute}, srv.URL)
	var te *TimeoutError
	if !errors.As(err, &te) || !strings.Contains(te.Msg, "CLAUDE_STREAM_FIRST_BYTE_TIMEOUT_MS") {
		t.Fatalf("err %v", err)
	}
	t.Setenv(EnvFirstByteTimeout, "")
	resp, err := get(t, HTTPOptions{HeaderTimeout: time.Minute}, srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
}

// CLAUDE_ENABLE_STREAM_WATCHDOG: pings alone do not keep a stream open;
// without it they do (the byte watchdog sees bytes).
func TestStreamWatchdog(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fl := w.(http.Flusher)
		io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\"}\n\n")
		fl.Flush()
		for i := 0; i < 12; i++ {
			time.Sleep(100 * time.Millisecond)
			io.WriteString(w, "event: ping\ndata: {\"type\": \"ping\"}\n\n")
			fl.Flush()
		}
		io.WriteString(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	defer srv.Close()
	read := func() error {
		resp, err := get(t, HTTPOptions{IdleTimeout: 350 * time.Millisecond}, srv.URL)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		_, err = io.ReadAll(resp.Body)
		return err
	}
	if err := read(); err != nil {
		t.Fatalf("without the stream watchdog: %v", err)
	}
	t.Setenv(EnvStreamWatchdog, "1")
	// The byte watchdog off, so only the stream watchdog can fire (a
	// ping delayed on a loaded machine would trip the byte one).
	t.Setenv(EnvByteWatchdog, "0")
	err := read()
	var te *TimeoutError
	if !errors.As(err, &te) || !strings.Contains(te.Msg, "stream watchdog") {
		t.Fatalf("with the stream watchdog: %v", err)
	}
}

// CLAUDE_ENABLE_BYTE_WATCHDOG=0 turns the byte idle timeout off.
func TestByteWatchdogOff(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.(http.Flusher).Flush()
		time.Sleep(400 * time.Millisecond)
		io.WriteString(w, "done")
	}))
	defer srv.Close()
	read := func() error {
		resp, err := get(t, HTTPOptions{IdleTimeout: 150 * time.Millisecond}, srv.URL)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		_, err = io.ReadAll(resp.Body)
		return err
	}
	if err := read(); err == nil {
		t.Fatal("the byte watchdog did not fire")
	}
	t.Setenv(EnvByteWatchdog, "0")
	if err := read(); err != nil {
		t.Fatalf("byte watchdog off: %v", err)
	}
}

// ANTHROPIC_DEFAULT_<FAMILY>_MODEL_SUPPORTED_CAPABILITIES (best guess)
// declares what a pinned model supports, in place of the heuristic.
func TestDeclaredCapabilities(t *testing.T) {
	env := map[string]string{
		"ANTHROPIC_DEFAULT_OPUS_MODEL": "my-gateway-opus", "ANTHROPIC_DEFAULT_OPUS_MODEL_SUPPORTED_CAPABILITIES": "effort, adaptive_thinking",
		"SXH_ANTHROPIC_DEFAULT_HAIKU_MODEL": "small", "ANTHROPIC_DEFAULT_HAIKU_MODEL_SUPPORTED_CAPABILITIES": "",
		"ANTHROPIC_DEFAULT_SONNET_MODEL": "no-decl",
	}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	if e, th, m, ok := DeclaredCapabilities(lookup, "my-gateway-opus"); !ok || !e || !th || m != ThinkingAdaptive {
		t.Fatalf("opus: %v %v %q %v", e, th, m, ok)
	}
	if e, th, m, ok := DeclaredCapabilities(lookup, "small"); !ok || e || th || m != ThinkingNone {
		t.Fatalf("haiku (declared empty): %v %v %q %v", e, th, m, ok)
	}
	if _, _, _, ok := DeclaredCapabilities(lookup, "no-decl"); ok {
		t.Fatal("a pin without a declaration counted")
	}
	if _, _, _, ok := DeclaredCapabilities(lookup, "other"); ok {
		t.Fatal("an unpinned model counted")
	}
}
