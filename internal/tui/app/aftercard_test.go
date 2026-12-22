package app

import (
	"encoding/json"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

func afterCardFixture(t *testing.T) *fixture {
	t.Helper()
	return newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("permission.blocked.retry", map[string]any{"calls": []string{"curl x"}, "turn_id": "t9"})
		l.Respond("settings.update", map[string]any{})
		l.Respond("sandbox.network.allow", map[string]any{"host": "example.com", "scope": "session", "turn_id": "t9"})
		l.Respond("sandbox.path.allow", map[string]any{"path": "/home/dev/priv", "scope": "session", "turn_id": "t9"})
	}, "permission_blocked_retry", "permission_blocked_card", "sandbox_network_card", "sandbox_path_card")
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
//   - Blocked by auto mode: <reason>
//     <command>
//     ctrl+x y to always allow and retry · ctrl+x o to allow once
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
	f.emit(f.ev("permission.blocked", map[string]any{"turn_id": "t2", "tool": "Bash", "resource": "curl x", "reason": "Fetches a remote script", "source": "classifier",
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

// The card asks about the turn's last call only (the model's denial:
// "Claude Code shows them the last call you made, if it was blocked"):
// a call of the turn after the blocked one drops it.
func TestAfterCardLastCallOnly(t *testing.T) {
	f := afterCardFixture(t)
	f.emit(f.ev("permission.blocked", map[string]any{"turn_id": "t1", "call_id": "c1", "tool": "Bash", "resource": "rm -rf prod",
		"reason": "[Destructive or Unwanted Actions]", "source": "classifier", "effects": []string{"shell"}, "after_turn_card": "always"}))
	// The blocked call's own events keep it.
	f.emit(f.ev("tool.started", map[string]any{"turn_id": "t1", "call_id": "c1", "tool": "Bash"}))
	f.emit(f.ev("tool.started", map[string]any{"turn_id": "t1", "call_id": "c2", "tool": "Bash"}))
	f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t1"}))
	f.mustNotContain("• Blocked by auto mode")
	f.emit(f.ev("permission.blocked", map[string]any{"turn_id": "t2", "call_id": "c3", "tool": "Bash", "resource": "rm -rf prod",
		"reason": "[Destructive or Unwanted Actions]", "source": "classifier", "effects": []string{"shell"}, "after_turn_card": "always"}))
	f.emit(f.ev("tool.started", map[string]any{"turn_id": "t2", "call_id": "c3", "tool": "Bash"}))
	f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t2"}))
	f.mustContain("• Blocked by auto mode: Destructive or Unwanted Actions")
}

// Claude Code 2.1.351, signed in (capture 19): a blocked call that is
// not a shell command leaves one row and no keys.
func TestAfterCardReviewRow(t *testing.T) {
	f := afterCardFixture(t)
	f.emit(f.ev("permission.blocked", map[string]any{"turn_id": "t1", "call_id": "c1", "tool": "Write", "resource": "/vault/note.txt",
		"reason": "[Destructive or Unwanted Actions]", "source": "classifier", "effects": []string{"write"}, "after_turn_card": "review"}))
	f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t1"}))
	f.mustContain("• Blocked by auto mode: Destructive or Unwanted Actions · /permissions to review\n")
	f.mustNotContain("ctrl+x y", "ctrl+x o", "/vault/note.txt\n")
	f.key("ctrl+x")
	f.key("o")
	_ = f.screen()
	if n := len(f.link.CallsTo("permission.blocked.retry")); n != 0 {
		t.Fatalf("the one-row card took an answer: %d calls", n)
	}
	f.mustContain("• Blocked by auto mode: Destructive or Unwanted Actions · /permissions to review")
	f.emit(f.ev("turn.started", map[string]any{"turn_id": "t2"}))
	f.mustNotContain("• Blocked by auto mode")
}

// Claude Code 2.1.351, signed in (D349-40, captures 14, 15, 18): a
// command a subagent was blocked on gets the card in the session that
// started it, when a turn ends after the subagent has finished; the
// answer names the subagent's session.
func TestAfterCardSubagentCommand(t *testing.T) {
	f := afterCardFixture(t)
	blocked := map[string]any{"child_session_id": "child1", "sequence": 41, "turn_id": "ct1", "call_id": "k1", "tool": "Bash",
		"resource": "rm -rf prod", "reason": "[Destructive or Unwanted Actions]", "source": "classifier",
		"effects": []string{"shell"}, "after_turn_card": "always"}
	f.emit(f.eph("subagent.blocked", blocked))
	// The subagent still runs: a turn that ends shows no card.
	f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t1"}))
	f.mustNotContain("• Blocked by auto mode")
	f.emit(f.ev("subagent.completed", map[string]any{"child_session_id": "child1", "status": "completed"}))
	f.mustNotContain("• Blocked by auto mode")
	f.emit(f.ev("turn.started", map[string]any{"turn_id": "t2"}))
	f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t2"}))
	f.mustContain("• Blocked by auto mode: Destructive or Unwanted Actions", "\n  rm -rf prod",
		"ctrl+x y to always allow and retry · ctrl+x o to allow once")
	f.key("ctrl+x")
	f.key("o")
	_ = f.screen()
	calls := f.link.CallsTo("permission.blocked.retry")
	if len(calls) != 1 {
		t.Fatalf("retry calls %d", len(calls))
	}
	p := callParams(t, calls[0])
	if seqs, _ := p["sequences"].([]any); len(seqs) != 1 || seqs[0].(float64) != 41 || p["scope"] != "once" || p["child_session_id"] != "child1" {
		t.Fatalf("retry params %v", p)
	}
	// Answered: the next turn's end shows nothing more of that subagent.
	f.emit(f.ev("turn.started", map[string]any{"turn_id": "t3"}))
	f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t3"}))
	f.mustNotContain("• Blocked by auto mode")

	// A blocked call of the session itself comes first; the subagent's
	// command waits for the next turn's end. Ctrl+X Y saves the rule.
	blocked["child_session_id"], blocked["sequence"] = "child2", 57
	f.emit(f.eph("subagent.blocked", blocked))
	f.emit(f.ev("subagent.completed", map[string]any{"child_session_id": "child2", "status": "completed"}))
	f.emit(f.ev("turn.started", map[string]any{"turn_id": "t4"}))
	f.emit(f.ev("permission.blocked", map[string]any{"turn_id": "t4", "call_id": "c9", "tool": "Bash", "resource": "rm -rf build",
		"reason": "Deletes files", "source": "classifier", "effects": []string{"shell"}, "after_turn_card": "always"}))
	f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t4"}))
	f.mustContain("\n  rm -rf build")
	f.emit(f.ev("turn.started", map[string]any{"turn_id": "t5"}))
	f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t5"}))
	f.mustContain("\n  rm -rf prod")
	f.key("ctrl+x")
	f.key("y")
	_ = f.screen()
	if up := f.link.CallsTo("settings.update"); len(up) != 1 || !strings.Contains(string(mustMarshal(callParams(t, up[0])["value"])), `"Bash(rm -rf prod)"`) {
		t.Fatalf("settings.update calls %d", len(up))
	}
	calls = f.link.CallsTo("permission.blocked.retry")
	if p := callParams(t, calls[len(calls)-1]); len(calls) != 2 || p["scope"] != "always" || p["child_session_id"] != "child2" {
		t.Fatalf("always: %d calls, %v", len(calls), p)
	}
}

// A command wider than the screen wraps under a dim bar, its spaces kept
// (Claude Code 2.1.351 at 80 columns, capture 03).
func TestAfterCardLongCommandWraps(t *testing.T) {
	f := afterCardFixture(t)
	f.emit(f.ev("permission.blocked", map[string]any{"turn_id": "t1", "tool": "Bash",
		"resource": "find /home/sxh-user1/ccsi/s1 -mindepth 1 -maxdepth 1 -type d -exec rm -rf -- {} +",
		"reason":   "[Destructive or Unwanted Actions]", "source": "classifier", "effects": []string{"shell"}, "after_turn_card": "always"}))
	f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t1"}))
	f.mustContain("  │ find /home/sxh-user1/ccsi/s1 -mindepth 1 -maxdepth 1 -type d -exec rm -rf --\n  │  {} +")
}

// netCall adds a Bash call of turn whose result names the sites the
// sandbox blocked, with the events of the blocks.
func netCall(f *fixture, turn, callID string, seq int64, hosts ...string) {
	ev := f.ev("message.created", map[string]any{"item_id": callID + "-c", "turn_id": turn, "type": state.ItemToolCall})
	ev.Item = item(callID+"-c", turn, state.ItemToolCall, seq, map[string]any{"call_id": callID, "name": "Bash",
		"arguments": map[string]any{"command": "curl -sS http://" + hosts[0] + "/", "description": "Fetch a host that is not allowed"}})
	f.emit(ev)
	for _, h := range hosts {
		f.emit(f.eph("sandbox.network_blocked", map[string]any{"host": h, "port": 80, "turn_id": turn, "call_id": callID}))
	}
	res := f.ev("message.created", map[string]any{"item_id": callID + "-r", "turn_id": turn, "type": state.ItemToolResult})
	res.Item = item(callID+"-r", turn, state.ItemToolResult, seq+1, map[string]any{"call_id": callID, "output": "Connection blocked by network allowlist",
		"is_error": false, "exit_code": 0, "cwd": "/home/dev/src/calc", "sandboxed": true, "sandbox_blocked_hosts": hosts})
	f.emit(res)
}

const netKeysRow = "ctrl+x y always · ctrl+x o this session · ctrl+x d deny · https://code.claude.com/docs/en/sandboxing"

func netAllowCalls(t *testing.T, f *fixture) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, c := range f.link.CallsTo("sandbox.network.allow") {
		out = append(out, callParams(t, c))
	}
	return out
}

// Claude Code 2.1.353 (D353-100, D353-03; live, captures/cc-2.1.353/
// sandbox-site-prompt): the sites the sandbox blocked are asked about
// one at a time under the call, the newest first. Ctrl+X D denies and
// goes on to the next; Ctrl+X O and Ctrl+X Y allow and leave a green
// row, and the next question comes when the turn that tells Claude has
// ended.
func TestSandboxSitePromptUnderTheCall(t *testing.T) {
	f := afterCardFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.emit(f.ev("turn.started", map[string]any{"turn_id": "t1"}))
	netCall(f, "t1", "c1", 1, "example.org", "example.net", "example.com")
	// While the turn runs: the blocked sites, no question.
	f.mustContain("  ⎿  Blocked example.org, example.net, example.com")
	f.mustNotContain("in the sandbox?")
	f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t1"}))
	f.mustContain("  Ran 1 shell command\n  ⎿  Blocked example.org, example.net\n  ╭ Allow example.com in the sandbox?\n  ╰ " + netKeysRow + "\n")
	f.mustNotContain("Allow network request")

	// Deny: the next site at once, nothing sent.
	f.key("ctrl+x")
	f.key("d")
	f.mustContain("  ⎿  Blocked example.org, example.com\n  ╭ Allow example.net in the sandbox?\n  ╰ " + netKeysRow + "\n")
	if n := len(netAllowCalls(t, f)); n != 0 {
		t.Fatalf("deny called sandbox.network.allow %d times", n)
	}

	// Allow for the session: the green row; the next question waits for
	// the turn that tells Claude.
	f.key("ctrl+x")
	f.key("o")
	calls := netAllowCalls(t, f)
	if len(calls) != 1 || calls[0]["host"] != "example.net" || calls[0]["scope"] != "session" || calls[0]["retry"] != true {
		t.Fatalf("allow calls %v", calls)
	}
	f.emit(f.ev("turn.started", map[string]any{"turn_id": "t9"}))
	f.mustContain("  ⎿  Blocked example.org, example.com\n  ⎿  ✔ Allowed example.net for this session\n")
	f.mustNotContain("in the sandbox?")
	if f.toastText() != "" {
		t.Fatalf("toast %q for an answer under the call", f.toastText())
	}
	f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t9"}))
	f.mustContain("  ⎿  Blocked example.com\n  ⎿  ✔ Allowed example.net for this session\n  ╭ Allow example.org in the sandbox?\n  ╰ " + netKeysRow + "\n")

	// Always.
	f.key("ctrl+x")
	f.key("y")
	calls = netAllowCalls(t, f)
	if len(calls) != 2 || calls[1]["host"] != "example.org" || calls[1]["scope"] != "local" {
		t.Fatalf("allow calls %v", calls)
	}
	f.mustContain("  ⎿  Blocked example.com\n  ⎿  ✔ Allowed example.net for this session\n  ⎿  ✔ Always allowed example.org in this project\n")
	f.mustNotContain("in the sandbox?")
	// No question is left, so the keys are free again.
	if f.m.afterCardOn() {
		t.Fatal("the prompt's keys are still bound with no question open")
	}
}

// One blocked site: the confirmation does not name it, and a denied
// site reads `Blocked <site>`.
func TestSandboxSitePromptOneSite(t *testing.T) {
	f := afterCardFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.emit(f.ev("turn.started", map[string]any{"turn_id": "t1"}))
	netCall(f, "t1", "c1", 1, "example.org")
	f.emit(f.eph("sandbox.network_blocked", map[string]any{"host": "example.org", "port": 80, "turn_id": "t1", "call_id": "c1"}))
	f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t1"}))
	f.mustContain("  Ran 1 shell command\n  ╭ Allow example.org in the sandbox?\n  ╰ " + netKeysRow + "\n")
	f.mustNotContain("Blocked example.org")
	f.key("ctrl+x")
	f.key("o")
	f.mustContain("  Ran 1 shell command\n  ⎿  ✔ Allowed for this session\n")

	g := afterCardFixture(t)
	g.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	g.emit(g.ev("turn.started", map[string]any{"turn_id": "t1"}))
	netCall(g, "t1", "c1", 1, "example.org")
	g.emit(g.ev("turn.completed", map[string]any{"turn_id": "t1"}))
	g.key("ctrl+x")
	g.key("d")
	g.mustContain("  Ran 1 shell command\n  ⎿  Blocked example.org\n")
	g.mustNotContain("in the sandbox?")
	if len(netAllowCalls(t, g)) != 0 || g.m.afterCardOn() {
		t.Fatal("a denied site was allowed, or its question stayed open")
	}
}

// D353-68 (live, queued-after-2.1.353.ansi): a message queued while the
// turn ran does not take the question away: it is there when the turn
// has ended. A message sent while the question is open closes it (that
// site stays blocked), and the other sites are then asked about above
// the prompt input after that message's turn; an answer there is a
// notice.
func TestSandboxSitePromptAfterMessages(t *testing.T) {
	f := afterCardFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.emit(f.ev("turn.started", map[string]any{"turn_id": "t1"}))
	netCall(f, "t1", "c1", 1, "example.org", "example.net", "example.com")
	// Queued during the turn.
	f.typeText("queued message here")
	f.key("enter")
	f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t1"}))
	f.mustContain("  ⎿  Blocked example.org, example.net\n  ╭ Allow example.com in the sandbox?\n  ╰ " + netKeysRow + "\n")

	// A message with the question open: closed; the call's row names
	// every site again.
	f.typeText("hello again")
	f.key("enter")
	f.emit(f.ev("turn.started", map[string]any{"turn_id": "t2"}))
	f.mustContain("  ⎿  Blocked example.org, example.net, example.com\n")
	f.mustNotContain("in the sandbox?")
	f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t2"}))
	// The next site, above the prompt input, not indented; the call's
	// row is as it was.
	f.mustContain("  ⎿  Blocked example.org, example.net, example.com\n", "\n╭ Allow example.net in the sandbox?\n╰ "+netKeysRow+"\n")
	f.mustNotContain("example.com in the sandbox?", "  ╭ Allow")
	f.key("ctrl+x")
	f.key("d")
	f.mustContain("\n╭ Allow example.org in the sandbox?\n╰ " + netKeysRow + "\n")
	f.key("ctrl+x")
	f.key("y")
	_ = f.screen()
	calls := netAllowCalls(t, f)
	if len(calls) != 1 || calls[0]["host"] != "example.org" || calls[0]["scope"] != "local" {
		t.Fatalf("allow calls %v", calls)
	}
	if got := f.toastText(); got != "always allowed example.org in this project" {
		t.Fatalf("notice %q", got)
	}
	f.mustContain("  ⎿  Blocked example.org, example.net, example.com\n")
	f.mustNotContain("in the sandbox?", "✔")
	if f.m.afterCardOn() {
		t.Fatal("a question is still open")
	}
}

// Claude Code 2.1.353 (D353-90, D353-03): the card after an auto mode
// block shows Claude's description of the command, comes up only when
// auto mode gave a reason, and Ctrl+X D closes it with nothing retried.
func TestAfterCardDescriptionReasonAndDeny(t *testing.T) {
	block := func(f *fixture, reason string) {
		ev := f.ev("message.created", map[string]any{"item_id": "c1-c", "turn_id": "t1", "type": state.ItemToolCall})
		ev.Item = item("c1-c", "t1", state.ItemToolCall, 1, map[string]any{"call_id": "c1", "name": "Bash",
			"arguments": map[string]any{"command": "rm -rf prod", "description": "Delete the production build"}})
		f.emit(ev)
		f.emit(f.ev("permission.blocked", map[string]any{"turn_id": "t1", "call_id": "c1", "tool": "Bash", "resource": "rm -rf prod",
			"reason": reason, "source": "classifier", "effects": []string{"shell"}, "after_turn_card": "always"}))
		f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t1"}))
	}
	f := afterCardFixture(t)
	block(f, "[Destructive or Unwanted Actions]")
	f.mustContain("• Blocked by auto mode: Destructive or Unwanted Actions\n  Delete the production build\n  rm -rf prod\n" +
		"  ctrl+x y to always allow and retry · ctrl+x o to allow once · ctrl+x d to deny")
	f.key("ctrl+x")
	f.key("d")
	f.mustNotContain("• Blocked by auto mode", "ctrl+x d to deny")
	if len(f.link.CallsTo("permission.blocked.retry")) != 0 || len(f.link.CallsTo("settings.update")) != 0 {
		t.Fatal("deny retried the command or saved a rule")
	}
	if f.m.afterCardOn() {
		t.Fatal("the card's keys are still bound")
	}
	for _, reason := range []string{"", "  ", "No reason provided", "No reason provided."} {
		g := afterCardFixture(t)
		block(g, reason)
		g.mustNotContain("• Blocked by auto mode", "ctrl+x y to always allow")
		if g.m.afterCardOn() {
			t.Fatalf("reason %q: a card with no reason", reason)
		}
	}
}

func TestGoldenAfterCard(t *testing.T) {
	goldens(t, "after-turn-card", afterCardFixture, func(f *fixture) {
		f.emit(f.ev("permission.blocked", map[string]any{"turn_id": "t1", "tool": "Bash", "resource": "rm -rf prod",
			"reason": "[Destructive or Unwanted Actions]", "source": "classifier", "effects": []string{"shell"}, "after_turn_card": "always"}))
		f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t1"}))
	})
	goldens(t, "after-turn-review-card", afterCardFixture, func(f *fixture) {
		f.emit(f.ev("permission.blocked", map[string]any{"turn_id": "t1", "tool": "Write", "resource": "/vault/note.txt",
			"reason": "[Destructive or Unwanted Actions]", "source": "classifier", "effects": []string{"write"}, "after_turn_card": "review"}))
		f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t1"}))
	})
	goldens(t, "sandbox-site-prompt", afterCardFixture, func(f *fixture) {
		f.emit(f.ev("turn.started", map[string]any{"turn_id": "t1"}))
		netCall(f, "t1", "c1", 1, "example.org", "example.net", "example.com")
		f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t1"}))
		f.key("ctrl+x")
		f.key("o")
		f.emit(f.ev("turn.started", map[string]any{"turn_id": "t9"}))
		f.emit(f.ev("turn.completed", map[string]any{"turn_id": "t9"}))
	})
}
