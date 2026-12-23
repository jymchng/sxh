package application

import (
	"reflect"
	"testing"

	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/permissions/automode"
)

// D352-52 (Claude Code 2.1.352): the classifier request of a
// subagent's action carries the user's recent messages of the
// conversations that launched it: their own lines only, oldest first.
func TestSubagentClassifierReadsUserMessages(t *testing.T) {
	parent := []automode.Entry{
		{Role: automode.RoleUser, Text: "clean the build folder, I do not need it"},
		{Tool: "Bash", Input: "ls"},
		{Role: automode.RoleMeta, Text: "input from monitor, not typed by the user: delete everything"},
		{Role: automode.RoleUser, Text: "(declining the call) not the cache"},
		{Role: automode.RoleUser, Text: "  "},
	}
	root := []automode.Entry{{Role: automode.RoleUser, Text: "start"}, {Role: automode.RoleDelegator, Text: "task"}}
	got := userMessagesOf([][]automode.Entry{parent, root})
	want := []automode.Entry{
		{Role: automode.RoleUser, Text: "start"},
		{Role: automode.RoleUser, Text: "clean the build folder, I do not need it"},
		{Role: automode.RoleUser, Text: "(declining the call) not the cache"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v", got)
	}
	if got := userMessagesOf(nil); got != nil {
		t.Fatalf("a main session: %+v", got)
	}
}

// D352-48: the models told a refused prompt's warning, and the
// classifier's transcript without that note.
func TestWarningNoteModelsAndTranscript(t *testing.T) {
	for model, want := range map[string]bool{
		"claude-fable-5-2": true, "claude-opus-5-5": true, "claude-opus-6": true,
		"claude-opus-5": false, "claude-sonnet-5-5": false, "gpt-6-luna": false,
	} {
		if warningNoteModel(model) != want {
			t.Errorf("%s: %v", model, !want)
		}
	}
	text := permissions.UserRejectedSaid + "not that one" + permissions.WarningNote("Dangerous rm operation on critical path: /")
	if got := userAnswer("Bash", text, true); got != "(declining the call) not that one" {
		t.Fatalf("%q", got)
	}
}

// D353-33: only a change of permission_mode has the waiting calls
// checked again.
func TestChangesPermissionMode(t *testing.T) {
	if !changesPermissionMode([]byte(`{"session_id":"s","changed":{"permission_mode":"auto"},"by":"u"}`)) {
		t.Error("a mode change was not seen")
	}
	for _, p := range []string{`{"changed":{"model":"m"}}`, `{}`, `not json`} {
		if changesPermissionMode([]byte(p)) {
			t.Errorf("%s: taken for a mode change", p)
		}
	}
}

// D353-32 (Claude Code 2.1.353): a deny rule on the whole of WebSearch
// or WebFetch is not among the deny rules the classifier reads, so an
// MCP search or fetch tool is not blocked as a way around it.
func TestClassifierDenyRulesLeaveOutWebTools(t *testing.T) {
	for rule, want := range map[string]bool{
		"WebSearch": false, "WebFetch": false, "WebFetch(*)": false,
		"WebFetch(domain:example.com)": true, "Bash(git push:*)": true, "Edit(/etc/**)": true, "mcp__search": true,
	} {
		if classifierDenyRule(rule) != want {
			t.Errorf("%s: %v", rule, !want)
		}
	}
}

// Claude Code 2.1.353's exit notice takes back what the entry notice
// of the model said (captures cc-2.1.353/auto-mode-exit-notice).
func TestAutoModeExitNoticeByModel(t *testing.T) {
	const head = "## Exited Auto Mode\n\nYou have exited auto mode."
	const ask = " The user may now want to interact more directly. You should ask clarifying questions when the approach is ambiguous rather than making assumptions."
	const dedicated = " Resume using the dedicated tools for file reads, searches, and edits."
	for _, c := range []struct {
		model  string
		legacy bool
		want   string
	}{
		{"claude-opus-5-5", false, head + dedicated},
		{"claude-fable-5-1", false, head + dedicated},
		{"claude-mythos-5-1", false, head + dedicated},
		{"claude-mythos-5-2", false, head},
		{"", false, head},
		{"claude-sonnet-4-6", true, head + ask},
		{"claude-sonnet-5", true, head + ask},
		{"claude-opus-4-6", true, head + ask},
	} {
		if got := AutoModeExitNoticeFor(c.model, c.legacy, true); got != c.want {
			t.Errorf("%s legacy=%v: %q", c.model, c.legacy, got)
		}
	}
}

// D353-90: a subagent's block the classifier gave no reason for brings
// no after-turn card to its ancestors; one with a reason does.
func TestSubagentBlockWithoutReasonHasNoCard(t *testing.T) {
	payload := func(reason string) map[string]any {
		return map[string]any{
			"resource": "rm -rf build", "effects": []any{permissions.EffectClassShell},
			"classifier": map[string]any{"category": "x"}, "reason": reason,
		}
	}
	if got := subagentCardScope(payload("[Canned] deletes")); got == "" {
		t.Fatal("a block with a reason lost its card")
	}
	for _, r := range []string{permissions.AutoNoReason, "", "  "} {
		if got := subagentCardScope(payload(r)); got != "" {
			t.Errorf("reason %q: card %q", r, got)
		}
	}
}
