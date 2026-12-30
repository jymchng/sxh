package providers

import (
	"reflect"
	"strings"
	"testing"
)

// Claude Code 2.1.339's layout for a model without mid-conversation
// system messages (parity harness model/id, model/id-tools): each
// announcement is its own reminder before the prompt; after tool results
// the reminders join the last result's text.
func TestLegacyReminders(t *testing.T) {
	r := SystemReminder
	sys := Message{Role: RoleSystem, Blocks: []ContentBlock{TextBlock{Text: "env"}, TextBlock{Text: "date"}}}
	msgs := []Message{
		{Role: RoleUser, Blocks: []ContentBlock{TextBlock{Text: r("context")}, TextBlock{Text: "prompt"}}},
		sys,
		{Role: RoleAssistant, Blocks: []ContentBlock{ToolUseBlock{CallID: "c1", Name: "Bash"}}},
		{Role: RoleTool, Blocks: []ContentBlock{ToolResultBlock{CallID: "c1", Content: "out"}}},
		{Role: RoleUser, Blocks: []ContentBlock{TextBlock{Text: r("tokens")}}},
		{Role: RoleSystem, Blocks: []ContentBlock{TextBlock{Text: "skills"}}},
	}
	got := LegacyReminders(msgs)
	want := []Message{
		{Role: RoleUser, Blocks: []ContentBlock{TextBlock{Text: r("env")}, TextBlock{Text: r("date")}, TextBlock{Text: r("context") + "\n"}, TextBlock{Text: "prompt"}}},
		msgs[2],
		{Role: RoleTool, Blocks: []ContentBlock{ToolResultBlock{CallID: "c1", Content: "out\n\n" + r("tokens") + "\n\n" + r("skills"), Notes: []string{r("tokens"), r("skills")}}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %#v\nwant %#v", got, want)
	}
	if msgs[0].Blocks[1].(TextBlock).Text != "prompt" || msgs[3].Blocks[0].(ToolResultBlock).Content != "out" {
		t.Fatal("input modified")
	}
	if sys.Text() != "env\n\ndate" {
		t.Fatalf("system text %q", sys.Text())
	}
}

// Claude Code 2.1.354 (live, zhk, zhl): the notices, the user context,
// the date, then the prompt; a newline ends the block before the prompt.
func TestLegacyRemindersDateLast(t *testing.T) {
	r := SystemReminder
	date := "Today's date is 2026-12-22."
	got := LegacyReminders([]Message{
		{Role: RoleUser, Blocks: []ContentBlock{TextBlock{Text: r("context") + "\n"}, TextBlock{Text: "prompt"}}},
		{Role: RoleSystem, Blocks: []ContentBlock{TextBlock{Text: "env"}, TextBlock{Text: date}}},
	})
	want := []Message{{Role: RoleUser, Blocks: []ContentBlock{
		TextBlock{Text: r("env")}, TextBlock{Text: r("context")}, TextBlock{Text: r(date) + "\n"}, TextBlock{Text: "prompt"}}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %#v\nwant %#v", got, want)
	}
}

// What follows tool results goes in a system message without its tags to
// a model that takes one; a message of the user stays the user's (live
// 2.1.354, yhook, yfiles).
func TestHoistReminders(t *testing.T) {
	r := SystemReminder
	result := Message{Role: RoleTool, Blocks: []ContentBlock{ToolResultBlock{CallID: "c1", Content: "out"}}}
	call := Message{Role: RoleAssistant, Blocks: []ContentBlock{ToolUseBlock{CallID: "c1", Name: "Bash"}}}
	got := hoistReminders([]Message{call, result, {Role: RoleUser, Blocks: []ContentBlock{TextBlock{Text: r("hook said")}}},
		{Role: RoleSystem, Blocks: []ContentBlock{TextBlock{Text: "skills"}}}})
	want := []Message{call, result, {Role: RoleSystem, Blocks: []ContentBlock{TextBlock{Text: "hook said"}, TextBlock{Text: "skills"}}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %#v\nwant %#v", got, want)
	}
	// Read's nested instruction files stay a reminder of the user's side.
	nested := []Message{call, result, {Role: RoleUser, Blocks: []ContentBlock{TextBlock{Text: r("Contents of /ws/sub/CLAUDE.md:\n\nrule\n")}}}}
	if got := hoistReminders(nested); !reflect.DeepEqual(got, nested) {
		t.Fatalf("a nested instruction file moved: %#v", got)
	}
	// The ask for a visible answer after an empty reply stays a text
	// block behind the results (Claude Code 2.1.358, live:
	// auto-empty-main after-tool).
	asked := []Message{call, {Role: RoleTool, Blocks: []ContentBlock{ToolResultBlock{CallID: "c1", Content: "out"},
		TextBlock{Text: r("[Your previous response had no visible output. Please continue and produce a user-visible response.]")}}}}
	if got := hoistReminders(asked); !reflect.DeepEqual(got, asked) {
		t.Fatalf("the ask for a visible answer moved: %#v", got)
	}
	said := []Message{call, result, {Role: RoleUser, Blocks: []ContentBlock{TextBlock{Text: "the user's words"}}}}
	if got := hoistReminders(said); !reflect.DeepEqual(got, said) {
		t.Fatalf("a user's message moved: %#v", got)
	}
}

// The instruction files a tool reached stand behind its result, one
// reminder each (live 2.1.354, zinst).
func TestSinkNested(t *testing.T) {
	r := SystemReminder
	result := Message{Role: RoleTool, Blocks: []ContentBlock{ToolResultBlock{CallID: "c1", Content: "out"}}}
	msgs := []Message{result, {Role: RoleSystem, Blocks: []ContentBlock{
		TextBlock{Text: "Contents of /a/CLAUDE.md:\n\nA\n\n\nContents of /b/CLAUDE.md:\n\nB\n"}, TextBlock{Text: "skills"}}}}
	got := sinkNested(msgs)
	want := []Message{
		{Role: RoleTool, Blocks: []ContentBlock{result.Blocks[0], TextBlock{Text: r("Contents of /a/CLAUDE.md:\n\nA\n")}, TextBlock{Text: r("Contents of /b/CLAUDE.md:\n\nB\n")}}},
		{Role: RoleSystem, Blocks: []ContentBlock{TextBlock{Text: "skills"}}},
	}
	if !reflect.DeepEqual(got, want) || len(msgs[0].Blocks) != 1 {
		t.Fatalf("got  %#v\nwant %#v", got, want)
	}
}

// COMPACT-31 (Claude Code 2.1.358, live, claude-sonnet-4-6 and
// claude-opus-5-6, probes ks* and ko* of 2026-12-30): where what is
// told again after a compaction stands when a prompt follows it.
func TestNoticesAfterACompactionBeforeAPrompt(t *testing.T) {
	const date = "Today's date is 2026-12-30."
	tokens, sum := "<total_tokens>15 tokens left</total_tokens>", summaryHead+" The summary."
	user := func(s string) Message { return Message{Role: RoleUser, Blocks: []ContentBlock{TextBlock{Text: s}}} }
	system := func(s ...string) Message {
		m := Message{Role: RoleSystem}
		for _, x := range s {
			m.Blocks = append(m.Blocks, TextBlock{Text: x})
		}
		return m
	}
	kept := Message{Role: RoleAssistant, Blocks: []ContentBlock{TextBlock{Text: "kept"}}}
	flat := func(msgs []Message) string {
		var out []string
		for _, m := range msgs {
			var b []string
			for _, x := range m.Blocks {
				text := x.(TextBlock).Text
				if isReminder(x) {
					text = "R(" + strings.TrimSuffix(strings.TrimPrefix(strings.TrimSuffix(text, "\n"), reminderHead), reminderTail) + ")"
				}
				text = strings.NewReplacer(date, "date", tokens, "tokens", sum, "summary").Replace(text)
				b = append(b, text)
			}
			out = append(out, string(m.Role)+": "+strings.Join(b, ", "))
		}
		return strings.Join(out, " | ")
	}
	for name, c := range map[string]struct {
		msgs           []Message
		legacy, system string
	}{
		"automatic, nothing kept": {[]Message{user(sum), system(date), user("next"), system("tools", "env", tokens)},
			"user: R(date), R(tokens), R(tools), R(env), summary\n, next", "user: summary\n | user: next | system: date, tools, env, tokens"},
		"automatic, a round kept": {[]Message{user(sum), system(date), kept, user("next"), system("tools", "env", tokens)},
			"user: R(date), summary | assistant: kept | user: R(tokens), R(tools), R(env), next",
			"user: summary | system: date | assistant: kept | user: next | system: tools, env, tokens"},
		"asked for": {[]Message{user(sum), user("record"), user("next"), system("tools", "env", tokens, date)},
			"user: R(tools), R(env), R(tokens), R(date), summary\n, record, next", "user: summary\n | user: record | user: next | system: tools, env, tokens, date"},
	} {
		if got := flat(LegacyReminders(c.msgs)); got != c.legacy {
			t.Errorf("%s, reminders:\n%s\nwant\n%s", name, got, c.legacy)
		}
		if got := flat(PlaceSystemMessages(c.msgs)); got != c.system {
			t.Errorf("%s, system messages:\n%s\nwant\n%s", name, got, c.system)
		}
	}
}
