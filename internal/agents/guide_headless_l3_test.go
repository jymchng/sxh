package agents_test

import (
	"slices"
	"testing"
)

// W-16 (Claude Code 2.1.351, live): a -p session lists no built-in
// claude-code-guide agent; an interactive session lists it.
func TestGuideAgentNotListedHeadless(t *testing.T) {
	h := start(t)
	names := func(sid string) []string {
		defs, err := h.c.AgentDefinitions(h.ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, d := range defs.Definitions {
			out = append(out, d.Name)
		}
		return out
	}
	if got := names(h.session("i", "controller")); !slices.Contains(got, "claude-code-guide") {
		t.Fatalf("interactive session lacks claude-code-guide: %v", got)
	}
	if got := names(h.headlessSession("p", "controller")); slices.Contains(got, "claude-code-guide") || !slices.Contains(got, "statusline-setup") {
		t.Fatalf("headless session agents: %v", got)
	}
}
