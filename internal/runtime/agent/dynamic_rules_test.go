package agent

import (
	"testing"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/providers"
)

// D353-97: the auto mode rules reminder stays the first block of the
// first user message; the user context follows it.
func TestWithDynamicKeepsAutoModeRulesFirst(t *testing.T) {
	rules := ccprompt.AutoModeRulesOpen + "Denied tool calls, as tool or tool(pattern):\n- Bash(rm *)\n</system-reminder>"
	msgs := []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{
		providers.TextBlock{Text: rules + "\n"}, providers.TextBlock{Text: "hello"},
	}}}
	got := withDynamic(msgs, []string{"CTX-1", "CTX-2"})
	var texts []string
	for _, b := range got[0].Blocks {
		texts = append(texts, b.(providers.TextBlock).Text)
	}
	want := []string{rules, "CTX-1", "CTX-2", "hello"}
	if len(texts) != len(want) {
		t.Fatalf("blocks = %q", texts)
	}
	for i := range want {
		if texts[i] != want[i] {
			t.Fatalf("block %d = %q, want %q", i, texts[i], want[i])
		}
	}
	if msgs[0].Blocks[0].(providers.TextBlock).Text != rules+"\n" {
		t.Fatal("the stored message was changed")
	}
	// Without the reminder the user context is first, as before.
	plain := withDynamic([]providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "hello"}}}}, []string{"CTX-1"})
	if plain[0].Blocks[0].(providers.TextBlock).Text != "CTX-1" || len(plain[0].Blocks) != 2 {
		t.Fatalf("plain = %+v", plain[0].Blocks)
	}
}
