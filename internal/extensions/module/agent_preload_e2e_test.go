package extmodule_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// The skills an agent definition preloads follow the prompt in the
// agent's first message: the loading metadata, then the skill (Claude
// Code 2.1.354, live, captures/cc-2.1.354/told/zfm).
func TestAgentPreloadedSkillsFollowThePrompt(t *testing.T) {
	e := fullEnv(t, map[string]string{
		".claude/agents/pre.md":       "---\nname: pre\ndescription: Preloads.\nskills: [inl, gone]\n---\nYou preload.\n",
		".claude/skills/inl/SKILL.md": "---\nname: inl\ndescription: Inline.\n---\nInline body\n",
	}, nil)
	ctx := context.Background()
	if _, err := e.c.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(map[string]any{"description": "d", "prompt": "CHILD do it", "subagent_type": "pre", "run_in_background": false})
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^go$", Steps: []fake.ScriptStep{{ToolCalls: []fake.ToolCall{{ID: "a1", Name: "Agent", Args: args}}}, {Text: []string{"done"}}}},
		{Name: "rest", Match: ".*", Steps: []fake.ScriptStep{{Text: []string{"ok"}}}, Then: "repeat_last"},
	}})
	sid := e.headless(e.c, "admin")
	e.run(e.c, sid, "go")
	var first []string
	waitFor(t, "the agent ran", func() bool {
		for _, r := range e.d.Fake().Requests() {
			if strings.Contains(r.System, "You preload.") {
				first = nil
				for _, b := range r.Messages[0].Blocks {
					if tb, ok := b.(providers.TextBlock); ok {
						first = append(first, tb.Text)
					}
				}
				return true
			}
		}
		return false
	})
	i := -1
	for n, s := range first {
		if strings.TrimSpace(s) == "CHILD do it" {
			i = n
		}
	}
	if i < 0 || len(first) < i+3 ||
		first[i+1] != "<command-message>inl</command-message>\n<command-name>inl</command-name>\n<skill-format>true</skill-format>" ||
		!strings.HasPrefix(first[i+2], "Base directory for this skill: ") || !strings.HasSuffix(strings.TrimSpace(first[i+2]), "/.claude/skills/inl\n\nInline body") {
		t.Fatalf("the agent's first message %q", first)
	}
}
