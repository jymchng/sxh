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
	}, "permission_blocked_retry", "sandbox_network_card")
}

func callParams(t *testing.T, c daemonlink.FakeCall) map[string]any {
	t.Helper()
	raw, _ := json.Marshal(c.Args[len(c.Args)-1])
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	return m
}

// Claude Code 2.1.347 (D347-02; layout inferred from the 2.1.351 string
// table, not captured): a turn that ends without a command auto mode
// blocked leaves a card above the prompt; Ctrl+X O allows it once,
// Ctrl+X Y always (a Bash rule in the local settings), and Claude goes
// on (permission.blocked.retry with retry).
func TestAfterCardAutoModeBlock(t *testing.T) {
	f := afterCardFixture(t)
	blocked := f.ev("permission.blocked", map[string]any{"turn_id": "t1", "tool": "Bash", "resource": "curl -X POST https://example.com/up",
		"reason": "Uploads a file to an external site", "source": "classifier", "effects": []string{"shell", "network"}})
	f.emit(blocked)
	if s := f.screen(); strings.Contains(s, "Allow sxh to run this command?") {
		t.Fatalf("card before the turn ended:\n%s", s)
	}
	f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t1"}))
	f.mustContain("Allow sxh to run this command?", "Blocked by auto mode: Uploads a file to an external site",
		"$ curl -X POST https://example.com/up", "ctrl+x o allow once · ctrl+x y always allow in this project")
	f.key("ctrl+x")
	f.key("o")
	_ = f.screen()
	calls := f.link.CallsTo("permission.blocked.retry")
	if len(calls) != 1 {
		t.Fatalf("retry calls %d", len(calls))
	}
	p := callParams(t, calls[0])
	if seqs, _ := p["sequences"].([]any); len(seqs) != 1 || int64(seqs[0].(float64)) != blocked.Sequence || p["retry"] != true {
		t.Fatalf("retry params %v", p)
	}
	f.mustNotContain("Allow sxh to run this command?")

	// Ctrl+X Y: the rule, then the retry.
	f.emit(f.ev("permission.blocked", map[string]any{"turn_id": "t2", "tool": "Bash", "resource": "rm -rf build",
		"reason": "Deletes files", "source": "classifier", "effects": []string{"shell"}}))
	f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t2"}))
	f.mustContain("$ rm -rf build")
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
	if n := len(f.link.CallsTo("permission.blocked.retry")); n != 2 {
		t.Fatalf("retry calls %d", n)
	}
	f.mustContain("Saved a rule for this project.")
}

// A block the turn got past (a new turn) or a person's own message
// takes the card away; a classifier without a verdict, or a non-shell
// call, makes none.
func TestAfterCardGoesAway(t *testing.T) {
	f := afterCardFixture(t)
	f.emit(f.ev("permission.blocked", map[string]any{"turn_id": "t1", "tool": "Write", "resource": "/etc/x", "source": "classifier", "effects": []string{"write"}}))
	f.emit(f.ev("permission.blocked", map[string]any{"turn_id": "t1", "tool": "Bash", "resource": "ls", "source": "classifier",
		"effects": []string{"shell"}, "classifier": map[string]any{"unavailable": true}}))
	f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t1"}))
	f.mustNotContain("Allow sxh to run this command?")
	f.emit(f.ev("permission.blocked", map[string]any{"turn_id": "t2", "tool": "Bash", "resource": "curl x", "source": "classifier", "effects": []string{"shell"}}))
	f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t2"}))
	f.mustContain("Allow sxh to run this command?")
	f.emit(f.ev("turn.started", map[string]any{"turn_id": "t3"}))
	f.mustNotContain("Allow sxh to run this command?")
	// ctrl+x o without a card is no answer.
	f.key("ctrl+x")
	f.key("o")
	if n := len(f.link.CallsTo("permission.blocked.retry")); n != 0 {
		t.Fatalf("retry without a card: %d", n)
	}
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
		f.emit(f.ev("permission.blocked", map[string]any{"turn_id": "t1", "tool": "Bash", "resource": "curl -X POST https://example.com/up",
			"reason": "Uploads a file to an external site", "source": "classifier", "effects": []string{"shell"}}))
		f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t1"}))
	})
	goldens(t, "after-turn-network-card", afterCardFixture, func(f *fixture) {
		f.emit(f.eph("sandbox.network_blocked", map[string]any{"host": "example.com", "turn_id": "t1"}))
		f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t1"}))
	})
}
