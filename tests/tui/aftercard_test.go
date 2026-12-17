package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

const afterCardScript = "testdata/scripts/aftercard.json"

// Claude Code 2.1.347 (D347-02; the card's layout is inferred from the
// 2.1.351 string table, not captured): when Claude stops without a
// command auto mode blocked, a card above the prompt offers it: "Allow
// sxh to run this command?", "Blocked by auto mode: <reason>", the
// command, and "ctrl+x o allow once · ctrl+x y always allow in this
// project". The prompt stays usable. Ctrl+X O approves the call and
// Claude retries it; Ctrl+X Y saves a Bash rule for the exact command in
// the project's local settings first.
func TestAfterTurnBlockedCard(t *testing.T) {
	if !harness.FakeScriptsSupported() {
		t.Skip("this checkout's fake provider has no JSON scripts")
	}
	run := func(t *testing.T, key rune, prompt string) *fixture {
		f := newFixture(t, harness.DaemonOptions{Provider: harness.FakeScript(afterCardScript)})
		f.do("workspace.trust.set", map[string]any{"path": f.workspace, "trusted": true})
		term := f.start(normal)
		c := f.d.Dial("e2e-aftercard")
		ctx, cancel := context.WithTimeout(context.Background(), harness.DefaultTimeout())
		defer cancel()
		if _, err := c.SessionAttach(ctx, f.sessionID(), "controller"); err != nil {
			t.Fatal(err)
		}
		if err := c.Do(ctx, "session.configure", map[string]any{"session_id": f.sessionID(), "permission_mode": "auto"}, nil); err != nil {
			t.Fatal(err)
		}
		_ = c.Close()
		term.WaitFor("auto mode on")

		submit(term, prompt)
		term.WaitFlat("Aftercard-stopped-marker.")
		s := term.WaitFor(harness.All("Allow sxh to run this command?", "Blocked by auto mode: [Canned] Sends data out",
			"$ sh -c 'echo aftercard-ran'", "ctrl+x o allow once · ctrl+x y always allow in this project"))
		term.Checkpoint("aftercard-blocked")
		if n, p := s.Row("Allow sxh to run this command?"), s.LastRow("❯"); n < 0 || p < n {
			t.Fatalf("the card (row %d) must sit above the prompt (row %d):\n%s", n, p, s.Framed())
		}
		term.Send(harness.KeyCtrlX)
		term.Type(string(key))
		term.WaitFlat("Aftercard-retried-marker.")
		s = waitIdle(term)
		if s.Contains("Allow sxh to run this command?") {
			t.Fatalf("the card stayed after the answer:\n%s", s.Framed())
		}
		return f
	}
	t.Run("once", func(t *testing.T) { run(t, 'o', "e2e aftercard once") })
	t.Run("always", func(t *testing.T) {
		f := run(t, 'y', "e2e aftercard always")
		raw, err := os.ReadFile(filepath.Join(f.workspace, ".sxh", "settings.local.json"))
		if err != nil || !strings.Contains(string(raw), `"Bash(sh -c 'echo aftercard-ran')"`) {
			t.Fatalf("settings.local.json: %s %v", raw, err)
		}
	})
}
