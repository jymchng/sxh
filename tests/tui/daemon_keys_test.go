package tui

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/pkg/client"
	"github.com/sxh-io/sxh/tests/tui/harness"
)

// AUTH-06: sxh-daemon was started with one value of a provider's key
// variable and this terminal has another. The TUI offers once, in
// Claude Code's dialog style, to restart the daemon with this
// terminal's keys (comparing salted hashes, sending the value only
// after Yes); Yes restarts the daemon in place with the new value.
func TestDaemonKeysOffer(t *testing.T) {
	const daemonKey, terminalKey = "sk-test-e2e-daemon-old", "sk-test-e2e-terminal-new"
	f := newFixture(t, harness.DaemonOptions{
		Rules: []harness.Rule{harness.Ask("Bash")},
		Config: map[string]any{"providers": map[string]any{
			"gw": map[string]any{"type": "openai", "model": "gw-model", "baseUrl": "http://127.0.0.1:9/v1", "apiKeyEnv": "E2E_GW_KEY"},
		}},
		Env: []string{"E2E_GW_KEY=" + daemonKey, "SXH_CREDENTIAL_STORE=file"},
	})
	// The restart replaces the harness's daemon process: stop whichever
	// daemon serves the socket at the end.
	t.Cleanup(func() { _, _ = f.d.Do("runtime.shutdown", map[string]any{}) })
	f.env = append(f.env, "E2E_GW_KEY="+terminalKey, "UNRELATED_API_KEY=sk-test-e2e-unrelated")

	term := f.open(normal)
	scr := term.WaitFor(harness.All("Use this terminal's API keys?", "E2E_GW_KEY", "Yes, restart sxh-daemon with this terminal's keys", "No, keep the daemon's keys"))
	term.Checkpoint("daemon-keys-offer")
	for _, leak := range []string{daemonKey, terminalKey, "UNRELATED_API_KEY"} {
		if scr.Contains(leak) {
			t.Errorf("the offer shows %q:\n%s", leak, scr)
		}
	}
	oldPID := f.d.PID()
	term.Send(harness.KeyEnter)

	// The new daemon holds this terminal's value, carried by the restart.
	ctx, cancel := context.WithTimeout(context.Background(), harness.Scale(60*time.Second))
	defer cancel()
	var st client.KeyStatus
	deadline := time.Now().Add(harness.Scale(60 * time.Second))
	for {
		c, err := client.DialUnix(ctx, f.d.Socket, client.Options{ClientID: "e2e-keys"})
		if err == nil {
			st, err = c.Keys(ctx, map[string]string{"E2E_GW_KEY": terminalKey})
			_ = c.Close()
		}
		if err == nil && matched(st, "E2E_GW_KEY") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the daemon did not restart with the terminal's key: %+v %v\n%s", st, err, f.d.Logs())
		}
		time.Sleep(200 * time.Millisecond)
	}
	for _, v := range st.Variables {
		if v.Name == "E2E_GW_KEY" && v.Source != "restart" {
			t.Errorf("E2E_GW_KEY source = %q, want restart", v.Source)
		}
	}
	if pid := f.d.PID(); pid != oldPID && pid != 0 {
		t.Logf("harness pid %d -> %d", oldPID, pid)
	}
	// The TUI reconnects and does not ask again in this launch.
	waitReady(term)
	time.Sleep(harness.Scale(time.Second))
	if s := term.Screen(); s.Contains("Use this terminal's API keys?") {
		t.Errorf("the offer came back after the restart:\n%s", s)
	}
	if raw, err := os.ReadFile(f.d.LogPath); err == nil {
		for _, k := range []string{daemonKey, terminalKey} {
			if strings.Contains(string(raw), k) {
				t.Errorf("a key value reached the daemon log")
			}
		}
	}
}

// No: nothing is sent and the daemon keeps its value.
func TestDaemonKeysOfferDeclined(t *testing.T) {
	const daemonKey, terminalKey = "sk-test-e2e-daemon-keep", "sk-test-e2e-terminal-other"
	f := newFixture(t, harness.DaemonOptions{
		Rules: []harness.Rule{harness.Ask("Bash")},
		Config: map[string]any{"providers": map[string]any{
			"gw": map[string]any{"type": "openai", "model": "gw-model", "baseUrl": "http://127.0.0.1:9/v1", "apiKeyEnv": "E2E_GW_KEY"},
		}},
		Env: []string{"E2E_GW_KEY=" + daemonKey, "SXH_CREDENTIAL_STORE=file"},
	})
	f.env = append(f.env, "E2E_GW_KEY="+terminalKey)
	term := f.open(normal)
	term.WaitFor("Use this terminal's API keys?")
	pid := f.d.PID()
	term.Send(harness.KeyEsc)
	term.WaitGone("Use this terminal's API keys?")
	waitReady(term)
	c := f.d.Dial("e2e-keys")
	ctx, cancel := context.WithTimeout(context.Background(), harness.DefaultTimeout())
	defer cancel()
	st, err := c.Keys(ctx, map[string]string{"E2E_GW_KEY": daemonKey})
	if err != nil || !matched(st, "E2E_GW_KEY") || f.d.PID() != pid || !f.d.Running() {
		t.Fatalf("after No the daemon changed: %+v %v", st, err)
	}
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
