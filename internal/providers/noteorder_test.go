package providers

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

// After tool results: agent types, what came meanwhile, the silence
// note, the tokens left (2.1.354, live, told/agent-messages).
func TestOrderNotes(t *testing.T) {
	user := func(texts ...string) Message {
		m := Message{Role: RoleUser}
		for _, s := range texts {
			m.Blocks = append(m.Blocks, TextBlock{Text: SystemReminder(s)})
		}
		return m
	}
	msgs := []Message{
		{Role: RoleTool, Blocks: []ContentBlock{ToolResultBlock{CallID: "c1", Content: "out"}}},
		user("<total_tokens>1000 left</total_tokens>"),
		{Role: RoleSystem, Blocks: []ContentBlock{TextBlock{Text: "The user hasn't heard from you in a while. As"}}},
		user("a hook said"),
		{Role: RoleSystem, Blocks: []ContentBlock{TextBlock{Text: "Available agent types for the Agent tool:\n- x"}}},
		user("While auto mode is active:\n\nx"),
		{Role: RoleAssistant, Blocks: []ContentBlock{TextBlock{Text: "ok"}}},
	}
	before := len(msgs[1].Blocks)
	var order []string
	out := orderNotes(msgs)
	for _, m := range out[1 : len(out)-1] {
		for _, b := range m.Blocks {
			order = append(order, strings.TrimPrefix(b.(TextBlock).Text, reminderHead)[:9])
		}
	}
	if want := []string{"Available", "While aut", "a hook sa", "The user ", "<total_to"}; !reflect.DeepEqual(order, want) {
		t.Fatalf("order %q, want %q", order, want)
	}
	if len(msgs[1].Blocks) != before {
		t.Fatal("input modified")
	}
}

// The listings announced again after a compaction in the middle of a
// turn: the deferred tools stay before the agent types (2.1.358, live,
// auto-compact-auto).
func TestOrderNotesKeepsDeferredBeforeAgents(t *testing.T) {
	msgs := []Message{
		{Role: RoleTool, Blocks: []ContentBlock{ToolResultBlock{CallID: "c1", Content: "out"}}},
		{Role: RoleSystem, Blocks: []ContentBlock{
			TextBlock{Text: "The following deferred tools are now available via ToolSearch. Their schemas"},
			TextBlock{Text: "Available agent types for the Agent tool:\n- x"},
			TextBlock{Text: "The following skills are available for use with the Skill tool:"},
		}},
	}
	if out := orderNotes(msgs); !reflect.DeepEqual(out, msgs) {
		t.Fatalf("reordered: %#v", out)
	}
}

// OWN-122: after a compaction in the middle of a turn everything is
// told again behind the tool result; the tokens left stand before it
// (Claude Code 2.1.358, live, parity run autocompact/kept).
func TestOrderNotesTokensBeforeWhatIsToldAgain(t *testing.T) {
	sys := func(s string) Message {
		return Message{Role: RoleSystem, Blocks: []ContentBlock{TextBlock{Text: s}}}
	}
	msgs := []Message{
		{Role: RoleTool, Blocks: []ContentBlock{ToolResultBlock{Content: "out"}}},
		sys("The following deferred tools are now available via ToolSearch. x"),
		sys("# Environment\nYou have been invoked"),
		sys("<total_tokens>100 tokens left</total_tokens>"),
	}
	out := orderNotes(msgs)
	var got []string
	for _, m := range out[1:] {
		for _, b := range m.Blocks {
			got = append(got, b.(TextBlock).Text[:8])
		}
	}
	if want := []string{"<total_t", "The foll", "# Enviro"}; !slices.Equal(got, want) {
		t.Errorf("order %q, want %q", got, want)
	}
	// Without the environment the tokens left stay last.
	out = orderNotes([]Message{msgs[0], msgs[3], msgs[1]})
	if last := out[len(out)-1].Blocks; !strings.HasPrefix(last[len(last)-1].(TextBlock).Text, "<total_tokens>") {
		t.Errorf("order %+v", out[1:])
	}
}
