package app

import (
	"strings"
	"testing"
	"time"
)

// Claude Code 2.1.346 (D346-31): "Fixed the cursor jumping out of the
// prompt while you type when an MCP server's form is waiting". Text
// typed while the form opens stays in the composer draft: it does not
// fill the form's focused field, and Enter does not answer it.
func TestTypingStaysInThePromptWhenAnElicitationOpens(t *testing.T) {
	f := elicitFixture(t)
	runningTurn(f)
	f.typeText("hel")
	f.advance(200 * time.Millisecond)
	elicitationRequested(f, "int-e")
	f.mustContain("MCP server “test” requests your input", "Your name: ▏Type something…")
	f.typeText("lo")
	f.key("space")
	f.typeText("x")
	f.key("backspace")
	if got := f.m.comp.Value(); got != "hello " {
		t.Fatalf("draft = %q, want %q", got, "hello ")
	}
	f.mustContain("Your name: ▏Type something…") // the form's field is untouched
	f.key("enter")
	if n := len(f.link.CallsTo("interaction.answer")); n != 0 {
		t.Fatalf("type-ahead Enter answered the form (%d)", n)
	}
	if !strings.Contains(f.toastText(), "kept in the composer") {
		t.Fatalf("toast = %q", f.toastText())
	}
	// A deliberate key ends the burst: the keys are the form's again.
	f.key("down")
	f.key("up")
	f.typeText("Ada")
	f.mustContain("Your name: Ada")
	if got := f.m.comp.Value(); got != "hello " {
		t.Fatalf("draft after the form took the keys = %q", got)
	}

	// Without typing before, the form takes the keys once the grace is over.
	g := elicitFixture(t)
	runningTurn(g)
	elicitationRequested(g, "int-e")
	g.advance(typeaheadGrace + 100*time.Millisecond)
	g.typeText("Bo")
	g.mustContain("Your name: Bo")
	if got := g.m.comp.Value(); got != "" {
		t.Fatalf("draft = %q", got)
	}
}
