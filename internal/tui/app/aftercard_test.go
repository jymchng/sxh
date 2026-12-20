package app

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

func afterCardFixture(t *testing.T) *fixture {
	t.Helper()
	return newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("permission.blocked.retry", map[string]any{"calls": []string{"curl x"}, "turn_id": "t9"})
		l.Respond("settings.update", map[string]any{})
		l.Respond("sandbox.network.allow", map[string]any{"host": "example.com", "scope": "session", "turn_id": "t9"})
	}, "permission_blocked_retry", "permission_blocked_card", "sandbox_network_card")
}

func callParams(t *testing.T, c daemonlink.FakeCall) map[string]any {
	t.Helper()
	raw, _ := json.Marshal(c.Args[len(c.Args)-1])
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	return m
}

// Claude Code 2.1.351, signed in (D347-02, D348-56;
// docs/cc-parity/captures/cc-2.1.351/signedin 01, 07, 10): a turn that
// ends on a command the daemon said the card asks about leaves
//
//	• Blocked by auto mode: <reason>
//	  <command>
//	  ctrl+x y to always allow and retry · ctrl+x o to allow once
//
// above the prompt. Ctrl+X O retries once (scope "once"); Ctrl+X Y saves
// the Bash rule, then retries (scope "always"); for a compound command
// Ctrl+X Y allows it for the session (no rule). The daemon writes the
// notice rows.
func TestAfterCardAutoModeBlock(t *testing.T) {
	f := afterCardFixture(t)
	blocked := f.ev("permission.blocked", map[string]any{"turn_id": "t1", "call_id": "c1", "tool": "Bash", "resource": "rm -rf prod",
		"reason": "[Destructive or Unwanted Actions]", "source": "classifier", "effects": []string{"shell"}, "after_turn_card": "always"})
	f.emit(blocked)
	if s := f.screen(); strings.Contains(s, "Blocked by auto mode: Destructive") {
		t.Fatalf("card before the turn ended:\n%s", s)
	}
	f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t1"}))
	f.mustContain("• Blocked by auto mode: Destructive or Unwanted Actions", "\n  rm -rf prod",
		"ctrl+x y to always allow and retry · ctrl+x o to allow once")
	f.mustNotContain("Allow sxh to run this command?")
	f.key("ctrl+x")
	f.key("o")
	_ = f.screen()
	calls := f.link.CallsTo("permission.blocked.retry")
	if len(calls) != 1 {
		t.Fatalf("retry calls %d", len(calls))
	}
	p := callParams(t, calls[0])
	if seqs, _ := p["sequences"].([]any); len(seqs) != 1 || int64(seqs[0].(float64)) != blocked.Sequence || p["scope"] != "once" {
		t.Fatalf("retry params %v", p)
	}
	f.mustNotContain("• Blocked by auto mode")
	if len(f.link.CallsTo("settings.update")) != 0 {
		t.Fatal("allow once saved a rule")
	}

	// Ctrl+X Y on a single command: the rule, then the retry.
	f.emit(f.ev("permission.blocked", map[string]any{"turn_id": "t2", "tool": "Bash", "resource": "rm -rf build",
		"reason": "Deletes files", "source": "classifier", "effects": []string{"shell"}, "after_turn_card": "always"}))
	f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t2"}))
	f.mustContain("\n  rm -rf build")
	f.key("ctrl+x")
	f.key("y")
	_ = f.screen()
	up := f.link.CallsTo("settings.update")
	if len(up) != 1 {
		t.Fatalf("settings.update calls %d", len(up))
	}
	if p := callParams(t, up[0]); p["scope"] != "local" || p["key"] != "permissions.allow" || !strings.Contains(string(mustMarshal(p["value"])), `"Bash(rm -rf build)"`) {
		t.Fatalf("settings.update %v", p)
	}
	calls = f.link.CallsTo("permission.blocked.retry")
	if len(calls) != 2 || callParams(t, calls[1])["scope"] != "always" {
		t.Fatalf("retry calls %d", len(calls))
	}

	// A compound command: "allow for this session", no rule.
	f.emit(f.ev("permission.blocked", map[string]any{"turn_id": "t3", "tool": "Bash", "resource": "du -sh prod build | sort -h && rm -rf prod build",
		"reason": "Deletes files", "source": "classifier", "effects": []string{"shell"}, "after_turn_card": "session"}))
	f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t3"}))
	f.mustContain("ctrl+x y to allow for this session and retry · ctrl+x o to allow once")
	f.key("ctrl+x")
	f.key("y")
	_ = f.screen()
	calls = f.link.CallsTo("permission.blocked.retry")
	if len(calls) != 3 || callParams(t, calls[2])["scope"] != "session" || len(f.link.CallsTo("settings.update")) != 1 {
		t.Fatalf("session answer: retry calls %d, settings.update %d", len(calls), len(f.link.CallsTo("settings.update")))
	}
}

// A block the turn got past (a new turn) or a person's own message
// takes the card away; a block the daemon gives no card (a subagent's,
// one answered before, no verdict, not a shell call) makes none.
func TestAfterCardGoesAway(t *testing.T) {
	f := afterCardFixture(t)
	f.emit(f.ev("permission.blocked", map[string]any{"turn_id": "t1", "tool": "Write", "resource": "/etc/x", "source": "classifier", "effects": []string{"write"}}))
	f.emit(f.ev("permission.blocked", map[string]any{"turn_id": "t1", "tool": "Bash", "resource": "ls", "source": "classifier",
		"effects": []string{"shell"}, "classifier": map[string]any{"unavailable": true}}))
	f.emit(f.ev("permission.blocked", map[string]any{"turn_id": "t1", "tool": "Bash", "resource": "rm -rf prod", "source": "classifier",
		"effects": []string{"shell"}}))
	f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t1"}))
	f.mustNotContain("• Blocked by auto mode")
	f.emit(f.ev("permission.blocked", map[string]any{"turn_id": "t2", "tool": "Bash", "resource": "curl x", "source": "classifier",
		"effects": []string{"shell"}, "after_turn_card": "always"}))
	f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t2"}))
	f.mustContain("• Blocked by auto mode")
	f.emit(f.ev("turn.started", map[string]any{"turn_id": "t3"}))
	f.mustNotContain("• Blocked by auto mode")
	// ctrl+x o without a card is no answer.
	f.key("ctrl+x")
	f.key("o")
	if n := len(f.link.CallsTo("permission.blocked.retry")); n != 0 {
		t.Fatalf("retry without a card: %d", n)
	}
}

// A command wider than the screen wraps under a dim bar, its spaces kept
// (Claude Code 2.1.351 at 80 columns, capture 03).
func TestAfterCardLongCommandWraps(t *testing.T) {
	f := afterCardFixture(t)
	f.emit(f.ev("permission.blocked", map[string]any{"turn_id": "t1", "tool": "Bash",
		"resource": "find /home/sxh-user1/ccsi/s1 -mindepth 1 -maxdepth 1 -type d -exec rm -rf -- {} +",
		"reason": "[Destructive or Unwanted Actions]", "source": "classifier", "effects": []string{"shell"}, "after_turn_card": "always"}))
	f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t1"}))
	f.mustContain("  │ find /home/sxh-user1/ccsi/s1 -mindepth 1 -maxdepth 1 -type d -exec rm -rf --\n  │  {} +")
}

// Claude Code 2.1.349 (D349-43; layout inferred, not captured): a host
// the sandbox refused at once gets a card after the turn; Ctrl+X O
// allows it for the session, Ctrl+X Y always (sandbox.network.allow).
func TestAfterCardSandboxNetwork(t *testing.T) {
	f := afterCardFixture(t)
	f.emit(f.eph("sandbox.network_blocked", map[string]any{"host": "example.com", "port": 443, "turn_id": "t1", "call_id": "c1"}))
	f.emit(f.eph("sandbox.network_blocked", map[string]any{"host": "example.com", "port": 443, "turn_id": "t1", "call_id": "c2"}))
	f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t1"}))
	f.mustContain("Allow network request", "Host: example.com", "Do you want to allow this connection?",
		"ctrl+x o allow for this session · ctrl+x y always allow in this project")
	f.key("ctrl+x")
	f.key("o")
	_ = f.screen()
	calls := f.link.CallsTo("sandbox.network.allow")
	if len(calls) != 1 {
		t.Fatalf("calls %d", len(calls))
	}
	if p := callParams(t, calls[0]); p["host"] != "example.com" || p["scope"] != "session" || p["retry"] != true {
		t.Fatalf("params %v", p)
	}
	f.mustContain("Allowed for this session.")
	f.emit(f.eph("sandbox.network_blocked", map[string]any{"host": "api.example.org", "turn_id": "t2"}))
	f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t2"}))
	f.key("ctrl+x")
	f.key("y")
	_ = f.screen()
	calls = f.link.CallsTo("sandbox.network.allow")
	if p := callParams(t, calls[len(calls)-1]); p["host"] != "api.example.org" || p["scope"] != "local" {
		t.Fatalf("params %v", p)
	}
}

func TestGoldenAfterCard(t *testing.T) {
	goldens(t, "after-turn-card", afterCardFixture, func(f *fixture) {
		f.emit(f.ev("permission.blocked", map[string]any{"turn_id": "t1", "tool": "Bash", "resource": "rm -rf prod",
			"reason": "[Destructive or Unwanted Actions]", "source": "classifier", "effects": []string{"shell"}, "after_turn_card": "always"}))
		f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t1"}))
	})
	goldens(t, "after-turn-network-card", afterCardFixture, func(f *fixture) {
		f.emit(f.eph("sandbox.network_blocked", map[string]any{"host": "example.com", "turn_id": "t1"}))
		f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t1"}))
	})
}
