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

// Claude Code 2.1.351, captured signed in (D347-02, D348-56;
// docs/cc-parity/captures/cc-2.1.351/signedin): when a turn ends on a
// command auto mode blocked, a card above the prompt asks about it:
//
//   - Blocked by auto mode: <reason>
//     <command>
//     ctrl+x y to always allow and retry · ctrl+x o to allow once
//
// ("to allow for this session and retry" for a compound command). The
// prompt stays usable. Ctrl+X O tells Claude it may retry the command
// once ("∷ Told sxh it may retry …"); Ctrl+X Y saves a Bash rule for the
// exact command in the project's local settings first ("∷ Saved a rule
// for this project."), or allows a compound command for the session ("∷
// Allowed for this session.", no rule). The answered call's row drops
// "· /permissions to review".
func TestAfterTurnBlockedCard(t *testing.T) {
	if !harness.FakeScriptsSupported() {
		t.Skip("this checkout's fake provider has no JSON scripts")
	}
	run := func(t *testing.T, key rune, prompt, command, keys, notice string) *fixture {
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
		s := term.WaitFor(harness.All("• Blocked by auto mode: [Canned] Sends data out", "  "+command, keys,
			"Blocked by auto mode · /permissions to review"))
		term.Checkpoint("aftercard-blocked")
		if n, p := s.Row("• Blocked by auto mode: [Canned] Sends data out"), s.LastRow("❯"); n < 0 || p < n {
			t.Fatalf("the card (row %d) must sit above the prompt (row %d):\n%s", n, p, s.Framed())
		}
		if s.Contains("Allow sxh to run this command?") {
			t.Fatalf("the card has a title row:\n%s", s.Framed())
		}
		term.Send(harness.KeyCtrlX)
		term.Type(string(key))
		term.WaitFlat("Aftercard-retried-marker.")
		term.WaitFlat(notice)
		s = waitIdle(term)
		if s.Contains("• Blocked by auto mode") || s.Contains("/permissions to review") {
			t.Fatalf("the card or the review hint stayed after the answer:\n%s", s.Framed())
		}
		return f
	}
	const single = "sh -c 'echo aftercard-ran'"
	local := func(f *fixture) string {
		raw, _ := os.ReadFile(filepath.Join(f.workspace, ".sxh", "settings.local.json"))
		return string(raw)
	}
	t.Run("once", func(t *testing.T) {
		f := run(t, 'o', "e2e aftercard once", single, "ctrl+x y to always allow and retry · ctrl+x o to allow once",
			"∷ Told sxh it may retry "+single+". Auto mode checks it again; this adds no rule.")
		if raw := local(f); strings.Contains(raw, "aftercard-ran") {
			t.Fatalf("allow once saved a rule: %s", raw)
		}
	})
	t.Run("always", func(t *testing.T) {
		f := run(t, 'y', "e2e aftercard always", single, "ctrl+x y to always allow and retry · ctrl+x o to allow once",
			"∷ Saved a rule for this project.")
		if raw := local(f); !strings.Contains(raw, `"Bash(sh -c 'echo aftercard-ran')"`) {
			t.Fatalf("settings.local.json: %s", raw)
		}
	})
	t.Run("session", func(t *testing.T) {
		f := run(t, 'y', "e2e aftercard session", "echo sizes | cat && "+single,
			"ctrl+x y to allow for this session and retry · ctrl+x o to allow once", "∷ Allowed for this session.")
		if raw := local(f); strings.Contains(raw, "aftercard-ran") {
			t.Fatalf("allow for the session saved a rule: %s", raw)
		}
	})
}
