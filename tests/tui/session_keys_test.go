package tui

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/pkg/client"
	"github.com/sxh-io/sxh/tests/tui/harness"
)

// AUTH-11 (OWN-100): sxh-daemon was started with one value of a
// provider's key variable and this terminal has another. The session
// the TUI starts takes this terminal's value (session.keys.set), as a
// new Claude Code reads its shell: no question, no daemon restart, and
// the daemon's own environment keeps its value. No screen, answer or
// log line shows a value.
func TestSessionKeysFromTerminal(t *testing.T) {
	const daemonKey, terminalKey = "sk-test-e2e-daemon-old", "sk-test-e2e-terminal-new"
	f := newFixture(t, harness.DaemonOptions{
		Rules: []harness.Rule{harness.Ask("Bash")},
		Config: map[string]any{"providers": map[string]any{
			"gw": map[string]any{"type": "openai", "model": "gw-model", "baseUrl": "http://127.0.0.1:9/v1", "apiKeyEnv": "E2E_GW_KEY"},
		}},
		Env: []string{"E2E_GW_KEY=" + daemonKey, "SXH_CREDENTIAL_STORE=file"},
	})
	f.env = append(f.env, "E2E_GW_KEY="+terminalKey, "UNRELATED_API_KEY=sk-test-e2e-unrelated")
	pid := f.d.PID()
	term := f.open(normal)
	waitReady(term)

	ctx, cancel := context.WithTimeout(context.Background(), harness.Scale(30*time.Second))
	defer cancel()
	c := f.d.Dial("e2e-keys")
	var sid string
	var withSession client.KeyStatus
	deadline := time.Now().Add(harness.Scale(30 * time.Second))
	for {
		var list struct {
			Sessions []struct {
				ID string `json:"id"`
			} `json:"sessions"`
		}
		if err := c.Do(ctx, "session.list", map[string]any{}, &list); err == nil && len(list.Sessions) > 0 {
			sid = list.Sessions[0].ID
			if err := c.Do(ctx, "runtime.keys", map[string]any{"session_id": sid}, &withSession); err == nil && shellKey(withSession, "gw") {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("the session did not take the terminal's key: %s %+v\n%s", sid, withSession, f.d.Logs())
		}
		time.Sleep(200 * time.Millisecond)
	}
	// The daemon's own environment is unchanged, and it did not restart.
	st, err := c.Keys(ctx, map[string]string{"E2E_GW_KEY": daemonKey})
	if err != nil || !matched(st, "E2E_GW_KEY") || f.d.PID() != pid {
		t.Fatalf("the daemon's key changed: %+v %v", st, err)
	}
	time.Sleep(harness.Scale(time.Second))
	scr := term.Screen()
	if scr.Contains("Use this terminal's API keys?") {
		t.Errorf("the old restart offer is shown:\n%s", scr)
	}
	raw, _ := json.Marshal(withSession)
	for _, leak := range []string{daemonKey, terminalKey} {
		if scr.Contains(leak) || strings.Contains(string(raw), leak) {
			t.Errorf("a key value is shown: %q", leak)
		}
	}
	if b, err := os.ReadFile(f.d.LogPath); err == nil {
		for _, k := range []string{daemonKey, terminalKey} {
			if strings.Contains(string(b), k) {
				t.Errorf("a key value reached the daemon log")
			}
		}
	}
}

// shellKey reports whether runtime.keys (asked for a session) says the
// provider's key is the launching shell's.
func shellKey(st client.KeyStatus, provider string) bool {
	for _, p := range st.Providers {
		if p.Name == provider && p.Shell && p.Source == "env" {
			return true
		}
	}
	return false
}

// matched reports whether runtime.keys found name equal to the
// compared value.
func matched(st client.KeyStatus, name string) bool {
	for _, v := range st.Variables {
		if v.Name == name && v.Match != nil && *v.Match {
			return true
		}
	}
	return false
}
