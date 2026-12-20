package providers

import "testing"

func TestAcceptsMidConversationSystem(t *testing.T) {
	cases := map[string]bool{
		"claude-opus-4-8":                    true,
		"claude-opus-5-5":                    true,
		"gpt-6-luna":                         true,
		"claude-opus-4-7":                    false,
		"claude-sonnet-4-5-20250929":         false,
		"us.anthropic.claude-haiku-4-5-v1:0": false,
		"claude-sonnet-4-6[1m]":              false,
		"claude-3-7-sonnet-20250219":         false,
		"claude-opus-4-20250514":             false,
		"anthropic/claude-opus-4-1":          false,
		"CLAUDE-OPUS-4-6":                    false,
		"claude-opus-4-8-20261101":           true,
	}
	for model, want := range cases {
		if got := AcceptsMidConversationSystem(model, nil); got != want {
			t.Errorf("%s: got %v, want %v", model, got, want)
		}
	}
	force := func(k string) (string, bool) { return "1", k == "CLAUDE_CODE_FORCE_MID_CONVERSATION_SYSTEM" }
	if !AcceptsMidConversationSystem("claude-opus-4-6", force) {
		t.Error("CLAUDE_CODE_FORCE_MID_CONVERSATION_SYSTEM: older model refused")
	}
}

func TestSystemAsReminders(t *testing.T) {
	text := func(r Role, s string) Message { return Message{Role: r, Blocks: []ContentBlock{TextBlock{Text: s}}} }
	in := []Message{text(RoleUser, "hi"), text(RoleSystem, "# Environment"), text(RoleAssistant, "ok"), text(RoleSystem, "date")}
	got := SystemAsReminders(in)
	if len(got) != 3 || got[0].Role != RoleUser || len(got[0].Blocks) != 2 ||
		got[0].Blocks[1].(TextBlock).Text != "<system-reminder>\n# Environment\n</system-reminder>" {
		t.Fatalf("folded into the prompt: %+v", got)
	}
	if got[2].Role != RoleUser || got[2].Text() != "<system-reminder>\ndate\n</system-reminder>" {
		t.Fatalf("after an assistant message: %+v", got[2])
	}
	if len(in[0].Blocks) != 1 {
		t.Fatal("input modified")
	}
}

// Claude Code 2.1.351 (live): a prompt sent mid-turn reaches a model that
// takes mid-conversation system messages without the reminder tags.
func TestPlaceSystemMessagesUnwrapsMidTurn(t *testing.T) {
	wrapped := "<system-reminder>\nThe user sent a new message while you were working:\nhi\n\nThis is how … turn.\n</system-reminder>"
	in := []Message{{Role: RoleUser, Blocks: []ContentBlock{ToolResultBlock{CallID: "c", Content: "done"}, TextBlock{Text: wrapped}}}}
	out := PlaceSystemMessages(in)
	if got := out[0].Blocks[1].(TextBlock).Text; got != "The user sent a new message while you were working:\nhi\n\nThis is how … turn." {
		t.Fatalf("got %q", got)
	}
	if in[0].Blocks[1].(TextBlock).Text != wrapped {
		t.Fatal("the input was modified")
	}
	other := []Message{{Role: RoleUser, Blocks: []ContentBlock{TextBlock{Text: "<system-reminder>\nother\n</system-reminder>"}}}}
	if PlaceSystemMessages(other)[0].Blocks[0].(TextBlock).Text != "<system-reminder>\nother\n</system-reminder>" {
		t.Fatal("another reminder was unwrapped")
	}
}

// Claude Code 2.1.351 (parity scenario sdk/interrupt): a prompt stopped
// before the model answered, the record and the next prompt are one user
// message; the system message after the stopped prompt follows it.
func TestPlaceSystemMessagesJoinsInterrupted(t *testing.T) {
	text := func(r Role, s ...string) Message {
		m := Message{Role: r}
		for _, x := range s {
			m.Blocks = append(m.Blocks, TextBlock{Text: x})
		}
		return m
	}
	in := []Message{text(RoleUser, "slow"), text(RoleSystem, "# Environment"),
		text(RoleUser, interruptedByUser, "quick")}
	out := PlaceSystemMessages(in)
	if len(out) != 2 || out[0].Role != RoleUser || out[1].Role != RoleSystem || out[1].Text() != "# Environment" {
		t.Fatalf("layout: %+v", out)
	}
	var got []string
	for _, b := range out[0].Blocks {
		got = append(got, b.(TextBlock).Text)
	}
	if want := []string{"slow\n", interruptedByUser, "quick"}; len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("blocks %q", got)
	}
	if in[0].Blocks[0].(TextBlock).Text != "slow" || len(in) != 3 {
		t.Fatal("the input was modified")
	}
	// A record already joined to its prompt: the prompt ends in a newline.
	joined := []Message{text(RoleAssistant, "ok"), text(RoleUser, "p2", interruptedByUser, "p3")}
	if got := PlaceSystemMessages(joined)[1].Blocks[0].(TextBlock).Text; got != "p2\n" {
		t.Fatalf("joined: %q", got)
	}
	if joined[1].Blocks[0].(TextBlock).Text != "p2" {
		t.Fatal("the input was modified")
	}
	// After a partial answer the record stays after it.
	partial := []Message{text(RoleUser, "p"), text(RoleAssistant, "half"), text(RoleUser, interruptedByUser, "next")}
	if out := PlaceSystemMessages(partial); len(out) != 3 {
		t.Fatalf("partial: %+v", out)
	}
}

// claude-sonnet-5 in Claude Code 2.1.351 (live, 2026-12-20): a role
// "system" message whose notices are inside <system-reminder> tags, the
// older prompt and texts, no per-turn effort.
func TestReminderSystemModel(t *testing.T) {
	for _, m := range []string{"claude-sonnet-5", "claude-sonnet-5-20260115", "us.anthropic.claude-sonnet-5"} {
		if !AcceptsMidConversationSystem(m, nil) || !LegacyClaude(m, nil) || !ReminderSystemMessages(m) || PerTurnControl(m, nil) {
			t.Errorf("%s: accepts %v legacy %v reminders %v per turn %v", m, AcceptsMidConversationSystem(m, nil), LegacyClaude(m, nil), ReminderSystemMessages(m), PerTurnControl(m, nil))
		}
	}
	for _, m := range []string{"claude-sonnet-5-5", "claude-opus-5-5", "claude-fable-5-1", "claude-fable-5-2", "claude-mythos-5-2", "claude-haiku-5-5"} {
		if LegacyClaude(m, nil) || ReminderSystemMessages(m) || !PerTurnControl(m, nil) {
			t.Errorf("%s: legacy %v reminders %v per turn %v", m, LegacyClaude(m, nil), ReminderSystemMessages(m), PerTurnControl(m, nil))
		}
	}
	// These take system messages and the current prompt, without the
	// per-turn-control beta.
	for _, m := range []string{"claude-opus-4-8", "claude-opus-5", "claude-fable-5", "claude-mythos-5-1", "claude-opus-5[1m]"} {
		if LegacyClaude(m, nil) || PerTurnControl(m, nil) || !NoPerTurnControl(m) {
			t.Errorf("%s: legacy %v per turn %v", m, LegacyClaude(m, nil), PerTurnControl(m, nil))
		}
	}
	if PerTurnControl("x-opus", nil) || PerTurnControl("claude-sonnet-4-6", nil) {
		t.Error("an unknown or older model states no effort per turn")
	}
	msgs := []Message{
		{Role: RoleUser, Blocks: []ContentBlock{TextBlock{Text: "hi"}}},
		{Role: RoleSystem, Blocks: []ContentBlock{TextBlock{Text: "# Environment"}, TextBlock{Text: "skills"}}},
	}
	got := WrapSystemMessages(msgs)
	if got[1].Role != RoleSystem || got[1].Blocks[0].(TextBlock).Text != "<system-reminder>\n# Environment\n</system-reminder>" ||
		got[1].Blocks[1].(TextBlock).Text != "<system-reminder>\nskills\n</system-reminder>" || got[0].Blocks[0].(TextBlock).Text != "hi" {
		t.Fatalf("wrapped: %+v", got)
	}
	if msgs[1].Blocks[0].(TextBlock).Text != "# Environment" {
		t.Fatal("the input was modified")
	}
}
