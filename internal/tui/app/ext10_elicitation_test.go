package app

import (
	tea "charm.land/bubbletea/v2"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/state"
)

func TestElicitationSummary(t *testing.T) {
	payload, _ := json.Marshal(map[string]any{"requested_schema": json.RawMessage(elicitSchema)})
	content := map[string]json.RawMessage{"color": json.RawMessage(`"green"`), "name": json.RawMessage(`"Ada"`),
		"subscribe": json.RawMessage(`true`), "extra": json.RawMessage(`[1,2]`)}
	if got := dialogs.ElicitationSummary(payload, content); got != "Your name: Ada, Subscribe: yes, color: green, extra: 1, 2" {
		t.Fatalf("summary = %q", got)
	}
}

// EXT-10: the MCP elicitation pane (Claude Code's "MCP server “x”
// requests your input" dialog).

const elicitSchema = `{"type":"object","properties":{` +
	`"name":{"type":"string","title":"Your name","description":"How to address you"},` +
	`"age":{"type":"integer","minimum":0,"maximum":150},` +
	`"subscribe":{"type":"boolean","title":"Subscribe"},` +
	`"color":{"type":"string","enum":["red","green","blue"],"enumNames":["Red","Green","Blue"]}},` +
	`"required":["name"]}`

func elicitationRequested(f *fixture, id string) {
	payload := map[string]any{"server": "test", "message": "Please tell me about yourself", "mode": "form", "tool": "ask",
		"requested_schema": json.RawMessage(elicitSchema)}
	f.emit(f.ev("interaction.requested", map[string]any{"interaction_id": id, "session_id": "ses-1", "turn_id": "turn-1",
		"call_id": "c1", "kind": state.KindElicitation, "state": "PENDING", "payload": payload, "required_role": "controller"}))
}

func elicitFixture(t *testing.T) *fixture {
	f := newFixture(t, daemonlink.RoleApprover)
	withCaps(f, tui3Features...)
	f.link.CallFn = func(method string, params, result any) error { return nil }
	return f
}

func TestGoldenElicitation(t *testing.T) {
	goldens(t, "mcp-elicitation", elicitFixture, func(f *fixture) {
		runningTurn(f)
		elicitationRequested(f, "int-e")
	})
}

func TestElicitationAccept(t *testing.T) {
	f := elicitFixture(t)
	runningTurn(f)
	elicitationRequested(f, "int-e")
	f.mustContain("MCP server “test” requests your input", "Please tell me about yourself",
		"❯ * Your name: ▏Type something…", "How to address you", "age: not set", "Subscribe: not set", "Accept", "Decline")

	// Accept with the required name missing: the error shows, nothing is sent.
	f.key("up")
	f.key("up")
	f.key("enter")
	f.mustContain("❯ ⚠ Your name: ▏Type something…", "This field is required")
	if n := len(f.link.CallsTo("interaction.answer")); n != 0 {
		t.Fatalf("answer sent with an invalid form (%d)", n)
	}

	// The cursor is back on the name: fill the form.
	f.typeText("Ada")
	f.key("down")
	f.typeText("36")
	f.key("down")
	f.key("space")
	f.key("down")
	f.key("right")
	f.mustContain("◯ Red", "◯ Green")
	f.key("down")
	f.key("enter")
	f.mustContain("✔ Your name: Ada", "✔ age: 36", "✔ Subscribe: [✔]", "✔ color: Green")
	f.key("down")
	f.key("enter")
	p := rpcParams(t, f, "interaction.answer", 0)
	b, _ := json.Marshal(p["answer"])
	if string(b) != `{"action":"accept","content":{"age":36,"color":"green","name":"Ada","subscribe":true}}` {
		t.Fatalf("answer = %s", b)
	}
	f.mustContain("Sending answer…")
	f.emit(f.ev("interaction.answered", map[string]any{"interaction_id": "int-e", "kind": "elicitation", "state": "ANSWERED", "answered_by": "laptop"}))
	if s := f.screen(); strings.Contains(s, "requests your input") || !strings.Contains(s, "MCP input request answered by laptop") {
		t.Fatalf("after answer:\n%s", s)
	}
}

func TestElicitationDeclineAndCancel(t *testing.T) {
	f := elicitFixture(t)
	runningTurn(f)
	elicitationRequested(f, "int-d")
	f.key("up") // Decline
	f.key("enter")
	p := rpcParams(t, f, "interaction.answer", 0)
	if b, _ := json.Marshal(p["answer"]); string(b) != `{"action":"decline"}` {
		t.Fatalf("decline = %s", b)
	}

	elicitationRequested(f, "int-c")
	f.key("esc")
	c := rpcParams(t, f, "interaction.cancel", 0)
	if c["interaction_id"] != "int-c" {
		t.Fatalf("cancel = %v", c)
	}
}

func TestElicitationObserverIsInert(t *testing.T) {
	f := newFixture(t, daemonlink.RoleObserver)
	withCaps(f, tui3Features...)
	runningTurn(f)
	elicitationRequested(f, "int-o")
	f.mustContain("Waiting for a controller · you are attached as observer")
	f.typeText("x")
	f.key("enter")
	if n := len(f.link.CallsTo("interaction.answer")); n != 0 {
		t.Fatalf("observer answered (%d)", n)
	}
}

// Claude Code 2.1.349 (D349-03; layout inferred from the 2.1.351 string
// table, not captured): the sign-in prompt at a tool call: `Sign in to
// "<server>"`, the question, the advice for a browser that does not
// open, no address; Accept opens the sign-in page and answers.
func signInRequested(f *fixture, id string) {
	payload := map[string]any{"server": "linear", "message": `"linear" needs you to sign in to use this tool. Sign in now?`,
		"mode": "url", "url": "https://auth.example/authorize?x=1", "purpose": "sign_in", "tool": "list_issues"}
	f.emit(f.ev("interaction.requested", map[string]any{"interaction_id": id, "session_id": "ses-1", "turn_id": "turn-1",
		"call_id": "c1", "kind": state.KindElicitation, "state": "PENDING", "payload": payload, "required_role": "controller"}))
}

func TestGoldenMCPSignInPrompt(t *testing.T) {
	goldens(t, "mcp-sign-in-prompt", elicitFixture, func(f *fixture) {
		runningTurn(f)
		signInRequested(f, "int-s")
	})
}

func TestMCPSignInPrompt(t *testing.T) {
	var opened []string
	old := openURL
	openURL = func(u string) { opened = append(opened, u) }
	t.Cleanup(func() { openURL = old })
	f := elicitFixture(t)
	runningTurn(f)
	signInRequested(f, "int-s")
	f.mustContain(`Sign in to "linear"`, `"linear" needs you to sign in to use this tool. Sign in now?`,
		"If it doesn't open, run /mcp to sign back in; its sign-in screen shows the", "Accept", "Decline")
	f.mustNotContain("auth.example", "wants to open a URL")
	f.key("enter")
	_ = f.screen()
	if len(opened) != 1 || opened[0] != "https://auth.example/authorize?x=1" {
		t.Fatalf("opened %v", opened)
	}
	calls := f.link.CallsTo("interaction.answer")
	if len(calls) != 1 || !strings.Contains(string(mustMarshal(calls[0].Args)), `"action":"accept"`) {
		t.Fatalf("answer %+v", calls)
	}
	f.mustNotContain("waiting for completion")
}
