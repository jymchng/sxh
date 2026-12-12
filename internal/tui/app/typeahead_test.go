package app

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// raisePrompt puts a shell permission prompt on top of a running turn.
func raisePrompt(f *fixture) {
	f.t.Helper()
	call := f.ev("message.created", map[string]any{"item_id": "it-5", "turn_id": "turn-1", "type": state.ItemToolCall})
	call.Item = item("it-5", "turn-1", state.ItemToolCall, 5, map[string]any{"call_id": "c2", "name": "Bash", "arguments": map[string]any{"command": "ls"}})
	perm := f.ev("permission.requested", map[string]any{"approval_id": "ap-1", "turn_id": "turn-1", "tool": "Bash", "state": "PENDING"})
	f.emit(call, perm)
	if !strings.Contains(f.screen(), "Do you want to proceed?") {
		f.t.Fatalf("no permission prompt:\n%s", f.screen())
	}
}

// Side-by-side 2026-12-03 B1: text typed while a permission prompt
// opens stays in the composer and decides nothing. The first two
// sentences are the ones that approved and rejected a command in the
// report.
func TestTypeAheadDoesNotAnswerPermissionPrompt(t *testing.T) {
	for _, text := range []string{"after the interrupt, say hello", "thanks, also say hi", "yes 1 2 3 jk"} {
		f := newFixture(t, daemonlink.RoleApprover)
		runningTurn(f)
		// The user is typing when the prompt appears, and keeps typing.
		f.typeText(text[:3])
		f.advance(100 * time.Millisecond)
		raisePrompt(f)
		for _, r := range text[3:] {
			f.advance(60 * time.Millisecond)
			f.typeText(string(r))
		}
		f.advance(60 * time.Millisecond)
		f.key("enter")
		if n := len(f.link.CallsTo("permission.decide")); n != 0 {
			t.Fatalf("%q: type-ahead decided the prompt (%d decisions)", text, n)
		}
		if got := f.m.comp.Value(); got != text {
			t.Fatalf("%q: the draft is %q", text, got)
		}
		if !strings.Contains(f.screen(), "Do you want to proceed?") || !strings.Contains(f.toastText(), "kept in the composer") {
			t.Fatalf("%q: the prompt closed or said nothing:\n%s", text, f.screen())
		}
		// A deliberate Enter now answers the prompt; the draft survives.
		f.advance(700 * time.Millisecond)
		f.key("enter")
		if n := len(f.link.CallsTo("permission.decide")); n != 1 {
			t.Fatalf("%q: a deliberate Enter did not decide (%d decisions)", text, n)
		}
		if got := f.m.comp.Value(); got != text {
			t.Fatalf("%q: the draft was lost on the decision: %q", text, got)
		}
	}
}

// Typing that starts just after the prompt appeared (inside the input
// grace) is type-ahead too; an arrow key hands the keys back to the
// prompt at once. A digit alone inside the grace is a deliberate choice.
func TestTypeAheadGraceAndExplicitKeys(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	runningTurn(f)
	raisePrompt(f)
	f.advance(200 * time.Millisecond)
	f.typeText("k") // a letter inside the grace starts type-ahead
	f.advance(80 * time.Millisecond)
	f.typeText("ok")
	f.key("enter")
	if n := len(f.link.CallsTo("permission.decide")); n != 0 || f.m.comp.Value() != "kok" {
		t.Fatalf("grace: decisions %d, draft %q", n, f.m.comp.Value())
	}
	// Down is a deliberate answer: the next keys belong to the prompt.
	f.key("down")
	f.key("enter")
	if n := len(f.link.CallsTo("permission.decide")); n != 1 {
		t.Fatalf("after Down, Enter did not decide (%d)", n)
	}

	// Without type-ahead the prompt answers at once after the grace,
	// and letters typed later do not go to the composer.
	f = newFixture(t, daemonlink.RoleApprover)
	runningTurn(f)
	raisePrompt(f)
	f.advance(600 * time.Millisecond)
	f.typeText("j")
	if !f.m.comp.Empty() {
		t.Fatalf("a key after the grace was typed into the draft: %q", f.m.comp.Value())
	}
	f.typeText("1")
	if n := len(f.link.CallsTo("permission.decide")); n != 1 {
		t.Fatalf("digit after the grace did not decide (%d)", n)
	}

	// A digit with no type-ahead answers even inside the grace.
	f = newFixture(t, daemonlink.RoleApprover)
	runningTurn(f)
	raisePrompt(f)
	f.typeText("1")
	if n := len(f.link.CallsTo("permission.decide")); n != 1 || !f.m.comp.Empty() {
		t.Fatalf("digit inside the grace: decisions %d, draft %q", n, f.m.comp.Value())
	}
}

// Submitting ends type-ahead: a prompt raised by the turn just
// submitted answers to a digit at once.
func TestTypeAheadEndsOnSubmit(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.typeText("list the files")
	f.key("enter")
	runningTurn(f)
	f.advance(100 * time.Millisecond)
	raisePrompt(f)
	f.typeText("1")
	if n := len(f.link.CallsTo("permission.decide")); n != 1 || !f.m.comp.Empty() {
		t.Fatalf("digit after submit: decisions %d, draft %q", n, f.m.comp.Value())
	}

	// Enter (the preselected Yes) right after a submit answers too: the
	// submit Enter goes through the submit action, not the composer.
	g := newFixture(t, daemonlink.RoleApprover)
	g.typeText("list the files")
	g.key("enter")
	g.advance(200 * time.Millisecond) // the turn asks at once (runningTurn would move the clock 12 s)
	raisePrompt(g)
	g.key("enter")
	if n := len(g.link.CallsTo("permission.decide")); n != 1 {
		t.Fatalf("Enter after submit: decisions %d, toast %q", n, g.toastText())
	}
}

// A deliberate key inside the grace (Down, then Tab to open the
// feedback field) means the user is answering: the note they type goes
// to the prompt, not to the composer (e2e TestToolApprovalDenyWithNote).
func TestTypeAheadDeliberateKeyEndsGrace(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.typeText("go")
	f.key("enter")
	f.advance(2 * time.Second)
	raisePrompt(f)
	f.key("down")
	f.key("tab")
	f.typeText("note")
	if !f.m.comp.Empty() {
		t.Fatalf("the note went to the composer: %q\n%s", f.m.comp.Value(), f.screen())
	}
	if !strings.Contains(f.screen(), "note") {
		t.Fatalf("the note is not in the prompt:\n%s", f.screen())
	}
}

// OWN-014 P7 (PERM-05): once the user opens a text field of the prompt
// (ctrl+e edits the command, Tab adds a comment), the keys are that
// field's text, even inside the input grace: nothing leaks to the
// composer and Enter is not swallowed.
func TestTypeAheadNeverTakesPromptTextFields(t *testing.T) {
	// ctrl+e right after the prompt appeared, then fast typing.
	f := newFixture(t, daemonlink.RoleApprover)
	withCaps(f, append([]string{"permission_amend"}, tui3Features...)...)
	runningTurn(f)
	raisePrompt(f)
	f.advance(50 * time.Millisecond)
	f.key("ctrl+e")
	for _, r := range " -la" {
		f.advance(40 * time.Millisecond)
		f.typeText(string(r))
	}
	if got := f.m.comp.Value(); got != "" {
		t.Fatalf("the edit field's text leaked to the composer: %q", got)
	}
	if !strings.Contains(f.screen(), "ls -la") {
		t.Fatalf("the edit field does not hold the typed text:\n%s", f.screen())
	}
	f.advance(40 * time.Millisecond)
	f.key("enter")
	if f.toastText() != "" && strings.Contains(f.toastText(), "kept in the composer") {
		t.Fatalf("Enter in the edit field was swallowed as type-ahead: %q", f.toastText())
	}
	if n := len(f.link.CallsTo("permission.approve")); n != 1 {
		t.Fatalf("Enter in the edit field decided %d times, want 1 (calls: %v)", n, f.link.Calls())
	}
	p := rpcParams(t, f, "permission.approve", 0)
	in, _ := p["updated_input"].(map[string]any)
	if in["command"] != "ls -la" {
		t.Fatalf("decision = %+v", p)
	}

	// The same while the user was typing into the composer when the
	// prompt opened: the burst ends where the field opens.
	f = newFixture(t, daemonlink.RoleApprover)
	withCaps(f, append([]string{"permission_amend"}, tui3Features...)...)
	runningTurn(f)
	f.typeText("abc")
	f.advance(100 * time.Millisecond)
	raisePrompt(f)
	f.advance(60 * time.Millisecond)
	f.key("ctrl+e")
	f.advance(60 * time.Millisecond)
	f.typeText("x")
	if got := f.m.comp.Value(); got != "abc" {
		t.Fatalf("the draft is %q, want the type-ahead only", got)
	}
	if !strings.Contains(f.screen(), "lsx") {
		t.Fatalf("the edit field does not hold the typed text:\n%s", f.screen())
	}
}
