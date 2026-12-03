package harness

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// daemonGuard skips daemon subprocess tests in -short mode and when
// terminal-driven tests are disabled.
func daemonGuard(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("daemon subprocess test skipped in -short mode")
	}
	if os.Getenv(EnvE2E) == "0" {
		t.Skip("disabled (" + EnvE2E + "=0)")
	}
}

func TestDaemonLifecycle(t *testing.T) {
	daemonGuard(t)
	d := StartDaemon(t, DaemonOptions{Rules: []Rule{Ask("execute_shell")}})
	if len(d.Socket) > 100 {
		t.Fatalf("socket path %q is %d bytes; it must stay well under the 108-byte limit", d.Socket, len(d.Socket))
	}
	health, err := d.Do("runtime.health", map[string]any{})
	if err != nil {
		t.Fatalf("health: %v", err)
	}
	t.Logf("health: %v", health)

	c := d.Dial("e2e-self-test")
	ctx, cancel := context.WithTimeout(context.Background(), DefaultTimeout())
	defer cancel()
	sess, err := c.SessionCreate(ctx, "lifecycle", t.TempDir(), "k1")
	if err != nil {
		t.Fatalf("session.create: %v", err)
	}
	id := findString(sess, "id")
	if id == "" {
		t.Fatalf("no session id in %v", sess)
	}

	// Graceful restart: new process, same data.
	pid := d.PID()
	d.Restart()
	if d.PID() == pid || d.PID() == 0 {
		t.Fatalf("restart kept pid %d (now %d)", pid, d.PID())
	}
	if _, err := d.Do("session.get", map[string]any{"session_id": id}); err != nil {
		t.Fatalf("session lost across restart: %v", err)
	}

	// Crash: SIGKILL leaves the socket file behind; the daemon must come
	// back on the same path.
	d.Kill()
	if d.Running() {
		t.Fatal("daemon still running after Kill")
	}
	if _, err := d.Do("runtime.health", map[string]any{}); err == nil {
		t.Fatal("a killed daemon answered")
	}
	d.Start()
	if _, err := d.Do("session.get", map[string]any{"session_id": id}); err != nil {
		t.Fatalf("session lost across crash: %v", err)
	}
	if !strings.Contains(d.Logs(), "sxh daemon") {
		t.Fatalf("daemon log not captured:\n%s", d.Logs())
	}
	d.Stop()
	d.Stop() // idempotent
	if d.Running() {
		t.Fatal("daemon still running after Stop")
	}
}

// findString returns the first string value stored under key anywhere
// in a decoded JSON value.
func findString(v any, key string) string {
	switch x := v.(type) {
	case map[string]any:
		if s, ok := x[key].(string); ok {
			return s
		}
		for _, child := range x {
			if s := findString(child, key); s != "" {
				return s
			}
		}
	case []any:
		for _, child := range x {
			if s := findString(child, key); s != "" {
				return s
			}
		}
	}
	return ""
}

// TestDaemonFakeScript drives a scripted turn through the real daemon:
// a gate freezes the stream mid-answer, the test observes the partial
// state, then releases it.
func TestDaemonFakeScript(t *testing.T) {
	daemonGuard(t)
	if !FakeScriptsSupported() {
		t.Skip("this checkout's fake provider has no JSON scripts yet (Phase 0 not merged)")
	}
	script := filepath.Join(t.TempDir(), "script.json")
	if err := os.WriteFile(script, []byte(`{
	  "rules": [
	    {"name": "held", "match": "^say held$", "steps": [
	      {"text": ["alpha-part ", "omega-part"], "hold": "g1", "hold_at": 1}
	    ]}
	  ],
	  "on_exhausted": "echo"
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	d := StartDaemon(t, DaemonOptions{Provider: FakeScript(script)})
	c := d.Dial("e2e-self-test")
	ctx, cancel := context.WithTimeout(context.Background(), Scale(30*time.Second))
	defer cancel()
	sess, err := c.SessionCreate(ctx, "script", t.TempDir(), "k1")
	if err != nil {
		t.Fatalf("session.create: %v", err)
	}
	id := findString(sess, "id")
	if _, err := c.SessionAttach(ctx, id, "controller"); err != nil {
		t.Fatalf("session.attach: %v", err)
	}
	history := func() string {
		var out json.RawMessage
		if err := c.Do(ctx, "conversation.history", map[string]any{"session_id": id}, &out); err != nil {
			t.Fatalf("conversation.history: %v", err)
		}
		return string(out)
	}
	waitHistory := func(want string) {
		t.Helper()
		deadline := time.Now().Add(DefaultTimeout())
		for !strings.Contains(history(), want) {
			if time.Now().After(deadline) {
				t.Fatalf("history never contained %q:\n%s\nsxh-daemon log:\n%s", want, history(), tail([]byte(d.Logs()), 4096))
			}
			time.Sleep(20 * time.Millisecond)
		}
	}

	if _, err := c.TurnSubmit(ctx, id, "say held", "t1"); err != nil {
		t.Fatalf("turn.submit: %v", err)
	}
	d.WaitHeld("g1")
	if h := history(); strings.Contains(h, "omega-part") {
		t.Fatalf("the gate did not hold the stream:\n%s", h)
	}
	d.Release("g1")
	waitHistory("alpha-part omega-part")

	// Unmatched prompts fall through to the echo fallback. The reply is in
	// the history before the first turn is marked finished, so retry
	// while the session still reports it busy (-32002).
	deadline := time.Now().Add(DefaultTimeout())
	for {
		_, err := c.TurnSubmit(ctx, id, "anything else", "t2")
		if err == nil {
			break
		}
		if !strings.Contains(err.Error(), "-32002") || time.Now().After(deadline) {
			t.Fatalf("turn.submit: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	waitHistory("(fake) anything else")
}

func TestLiveOpenAIPresetIsOptIn(t *testing.T) {
	t.Setenv(EnvLive, "")
	r := &recorder{TB: t}
	_ = LiveOpenAI(r)
	if !strings.Contains(r.skipped, "SXH_LIVE_OPENAI=1") {
		t.Fatalf("live preset without opt-in: skipped=%q, want a skip naming the switch", r.skipped)
	}

	t.Setenv(EnvLive, "1")
	t.Setenv(EnvLiveBaseURL, "")
	t.Setenv(EnvLiveModel, "")
	t.Setenv(EnvLiveAPIKey, "")
	p := LiveOpenAI(t)
	live := p.registry["live"].(map[string]any)
	if p.name != "live" || live["base_url"] != "http://localhost:4000/v1" || live["model"] != "gpt-6-luna" || live["type"] != "openai" {
		t.Fatalf("default live preset: %+v", p)
	}
	if len(p.env) != 1 || p.env[0] != live["api_key_env"].(string)+"=dummy" {
		t.Fatalf("default live key env: %v", p.env)
	}
	if _, ok := p.registry["fake"]; !ok {
		t.Fatal("the fake provider must stay configured next to the live one")
	}

	t.Setenv(EnvLiveBaseURL, "https://gw.example/v1")
	t.Setenv(EnvLiveModel, "other-model")
	t.Setenv(EnvLiveAPIKey, "sk-test")
	p = LiveOpenAI(t)
	live = p.registry["live"].(map[string]any)
	if live["base_url"] != "https://gw.example/v1" || live["model"] != "other-model" || !strings.HasSuffix(p.env[0], "=sk-test") {
		t.Fatalf("live preset ignores the environment: %+v", p)
	}
}
