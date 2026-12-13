package usageview

import (
	"strings"
	"testing"
)

// OWN-051: Claude Code's "raised from N to M tokens" row and its
// markdown line while session.context reports load_raise.
func TestContextLoadRaiseRow(t *testing.T) {
	c := Context{Model: "claude-opus-5-5", ContextWindow: 1000000, AutoCompactWindow: 520000, AutoCompactWindowSource: "settings",
		LoadRaise: &LoadRaise{FromWindow: 400000, ToWindow: 520000}, EstimatedTokens: 1000}
	want := "raised from 400k to 520k tokens in this conversation, to fit what loads with every request"
	if got := windowRow(c); got != want {
		t.Fatalf("row = %q", got)
	}
	if md := ContextMeta(c, ContextOptions{}); !strings.Contains(md, "\n\n**Auto-compact window:** "+want+"\n") {
		t.Fatalf("markdown = %s", md)
	}
	if c.Window() != 520000 {
		t.Fatalf("window = %d", c.Window())
	}
	c.LoadRaise = nil
	if got := windowRow(c); got != "520k tokens" {
		t.Fatalf("row without raise = %q", got)
	}
}
