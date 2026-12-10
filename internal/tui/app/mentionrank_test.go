package app

import (
	"reflect"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/composer"
)

// ccAgents are Claude Code 2.1.339's built-in agents as its "@" list
// sees them: "type (agent)" and the first 60 columns of whenToUse.
func ccAgents() []mentionSource {
	var out []mentionSource
	for _, a := range [][2]string{
		{"general-purpose", "General-purpose agent for researching complex questions, searching for code, and executing multi-step tasks."},
		{"statusline-setup", "Use this agent to configure the user's Claude Code status line setting."},
		{"Explore", "Fast read-only search agent for locating code. Use it to find files by pattern."},
		{"Plan", "Software architect agent for designing implementation plans. Use this when you need to plan."},
		{"claude-code-guide", `Use this agent when the user asks questions ("Can Claude...", "Does Claude...").`},
		{"claude", "Catch-all for any task that doesn't fit a more specific agent. FleetView's default."},
	} {
		out = append(out, mentionSource{kind: composer.MentionAgent, displayText: a[0] + " (agent)",
			description: ccTruncate(a[1], 60), agentType: a[0]})
	}
	return out
}

func ccResources() []mentionSource {
	return []mentionSource{
		{kind: composer.MentionMCP, displayText: "docs:file:///notes/todo.md", description: "The team todo list", name: "todo", server: "docs"},
		{kind: composer.MentionMCP, displayText: "docs:mem://empty", description: "An empty resource", name: "empty", server: "docs"},
		{kind: composer.MentionMCP, displayText: "docs:mem://bin", description: "blob", name: "blob", server: "docs"},
	}
}

func files(ps ...string) []composer.Mention {
	var out []composer.Mention
	for _, p := range ps {
		out = append(out, composer.Mention{Kind: composer.MentionFile, Value: p})
	}
	return out
}

// The merged "@" list, in Claude Code 2.1.339's order (captured live on
// 2026-12-10 by arrowing through the list; the files are what its file
// index returned, workspace.files mode "mention" returns the same).
func TestMentionMergeMatchesClaudeCode(t *testing.T) {
	for _, c := range []struct {
		q     string
		files []composer.Mention
		want  []string
	}{
		{"t", files("mid.txt", "huge.txt", "long.txt", "small.txt", "src/sub/deep.txt", ".gitignore", "docs/.secret", "docs/zeta.md", "my notes.txt"),
			[]string{"mid.txt", "statusline-setup (agent)", "Plan (agent)", "claude (agent)", "Explore (agent)", "claude-code-guide (agent)",
				"general-purpose (agent)", "huge.txt", "docs:file:///notes/todo.md", "docs:mem://empty", "long.txt", "small.txt",
				"src/sub/deep.txt", ".gitignore", "docs/.secret"}},
		{"st", files("small.txt", "my notes.txt", "docs/.secret", "src/sub/deep.txt", "docs/zeta.md"),
			[]string{"small.txt", "statusline-setup (agent)", "docs:file:///notes/todo.md", "docs:mem://empty", "my notes.txt",
				"docs:mem://bin", "docs/.secret", "src/sub/deep.txt", "docs/zeta.md"}},
		{"pl", nil, []string{"Plan (agent)", "Explore (agent)", "docs:mem://bin", "docs:mem://empty", "docs:file:///notes/todo.md"}},
		{"gd", files("docs/guide.md"), []string{"docs/guide.md", "docs:file:///notes/todo.md", "docs:mem://empty", "docs:mem://bin"}},
	} {
		var got []string
		for _, m := range ccMentionItems(c.files, ccAgents(), ccResources(), c.q) {
			got = append(got, m.Value)
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("@%s:\n got %s\nwant %s", c.q, strings.Join(got, " | "), strings.Join(c.want, " | "))
		}
	}
	// An empty query: files, then resources, then agents, 15 in all.
	got := ccMentionItems(files("a", "b"), ccAgents(), ccResources(), "")
	if len(got) != 11 || got[2].Value != "docs:file:///notes/todo.md" || got[5].Value != "general-purpose (agent)" {
		t.Errorf("empty query: %v", got)
	}
}
