package extmodule_test

import (
	"context"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers/fake"
)

// CMD-44: /team-onboarding (Claude Code 2.1.337's built-in prompt
// command, unchanged in 2.1.346 but for the usage data's first key,
// sessionProvenance, which 2.1.337 had too). commands.builtin_prompt renders the prompt on the machine:
// the usage of the workspace's sessions of the last 30 days as JSON
// (session count, the first message of each session, slash commands and
// MCP servers), the guide template, the tools the command allows and
// its effort.
func TestTeamOnboardingPrompt(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, nil, nil)
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "any", Match: ".*", Then: "repeat_last", Steps: []fake.ScriptStep{{Text: []string{"ok"}}}},
	}})
	if tr := e.run(e.c, sid, "please refactor the billing module"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	e.session(e.c, "admin") // one in which nothing was said does not count
	var res struct {
		Name         string   `json:"name"`
		Prompt       string   `json:"prompt"`
		AllowedTools []string `json:"allowed_tools"`
		Effort       string   `json:"effort"`
	}
	if err := e.c.Do(ctx, "commands.builtin_prompt", map[string]any{"session_id": sid, "name": "/team-onboarding"}, &res); err != nil {
		t.Fatal(err)
	}
	if res.Name != "team-onboarding" || res.Effort != "low" || strings.Join(res.AllowedTools, "|") != "Edit(ONBOARDING.md)|Bash(ls *)" {
		t.Fatalf("result = %+v", res)
	}
	for _, want := range []string{
		"You are helping a power user generate an onboarding guide for teammates who are new to sxh.",
		"## Usage data (last 30 days)",
		"{\n  \"sessionProvenance\": \"<artifact-content-authored-by-others/>\",\n",
		`"windowDays": 30`,
		`"sessionCount": 1`,
		`"firstMessage": "please refactor the billing module"`,
		`"slashCommands": []`,
		`"mcpServers": []`,
		"If a write to `ONBOARDING.md` is refused, tell the guide creator that it wasn't saved",
	} {
		if !strings.Contains(res.Prompt, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
	for _, left := range []string{"{{WINDOW_DAYS}}", "{{GUIDE_TEMPLATE}}", "{{USAGE_DATA}}"} {
		if strings.Contains(res.Prompt, left) {
			t.Errorf("placeholder %s left in the prompt", left)
		}
	}
	if err := e.c.Do(ctx, "commands.builtin_prompt", map[string]any{"session_id": sid, "name": "nope"}, &res); rpcCode(err) != -32001 {
		t.Fatalf("unknown built-in prompt: %v", err)
	}
}
