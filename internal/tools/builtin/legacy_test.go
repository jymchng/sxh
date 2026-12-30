package builtin

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/ccdefs"
)

// The older tool texts (Claude Code 2.1.339, parity harness model/id and
// model/id-tui) with sxh's edits carried over.
func TestLegacyDefinition(t *testing.T) {
	old, _ := ccdefs.LegacyDescription("Bash", true)
	bash := LegacyDefinition(tools.Definition{Name: "Bash", Description: "x default 1000, max 60000 for a foreground command\n\n# Sandbox\n- s", InputSchema: []byte(`{}`)}, true)
	for _, want := range []string{"(up to 60000ms / 1 minute for a foreground command). By default, your command will timeout after 1000ms (1 second).",
		"Create the commit with a message.\n", "\n\n# Sandbox\n- s"} {
		if !strings.Contains(bash.Description, want) {
			t.Errorf("Bash text lacks %q", want)
		}
	}
	if strings.Contains(bash.Description, "attribution") || strings.Contains(bash.Description, "`run_in_background` parameter to run") || len(bash.Description) > len(old)+20 {
		t.Errorf("Bash text:\n%s", bash.Description)
	}
	read := LegacyDefinition(tools.Definition{Name: "Read", Description: "new"}, false)
	if !strings.Contains(read.Description, "allows sxh to read images") {
		t.Errorf("Read text: %s", read.Description)
	}
	skill := LegacyDefinition(tools.Definition{Name: "Skill", Description: "Available skills appear in a listing from the system with one-line descriptions."}, false)
	if skill.Description != "Available skills appear in a system-reminder listing with one-line descriptions." {
		t.Errorf("Skill text: %s", skill.Description)
	}
	agent := LegacyDefinition(tools.Definition{Name: TaskToolName, Description: "edited"}, true)
	if agent.Description != "edited" {
		t.Error("an Agent text sxh changed must stay")
	}
	cur := tools.Definition{Name: TaskToolName, Description: HeadlessAgentDefinition(NewTaskTool(AgentDescription(true), nil).Definition()).Description}
	if got, _ := ccdefs.LegacyDescription(TaskToolName, true); LegacyDefinition(cur, true).Description != got {
		t.Error("the headless Agent text is not the older one")
	}
}

// claude-opus-4-8 gets the current texts in the older words (Claude
// Code 2.1.351, live 2026-12-20).
func TestReminderWording(t *testing.T) {
	for name, want := range map[string]string{
		TaskToolName: "Available agent types are listed in <system-reminder> messages in the conversation.",
		"ToolSearch": "Deferred tools appear by name in <system-reminder> messages.",
		"Skill":      "Available skills appear in a system-reminder listing with one-line descriptions",
		"Workflow":   "(you'll see a system-reminder confirming it)",
	} {
		cur := ccdefs.Description(name)
		if cur == "" {
			t.Fatalf("no text of %s", name)
		}
		got := ReminderWording(tools.Definition{Name: name, Description: cur}).Description
		if !strings.Contains(got, want) || strings.Contains(got, "from the system") {
			t.Errorf("%s: %q not in the text, or the current words are left:\n%s", name, want, got)
		}
	}
	bash := ccdefs.Description("Bash")
	if got := ReminderWording(tools.Definition{Name: "Bash", Description: bash}).Description; got != bash {
		t.Error("the Bash text keeps the current text")
	}
}

// The older Bash text names the session's background limit, as the
// current one: 30 minutes with an SDK host, 10 with -p (Claude Code
// 2.1.358, live, parity runs autocompact/refill and kept).
func TestLegacyBashBackgroundLimit(t *testing.T) {
	for limit, want := range map[time.Duration]string{
		10 * time.Minute: "in the background (default 600000ms / 10 minutes, max 7200000ms / 2 hours)",
		30 * time.Minute: "in the background (default 1800000ms / 30 minutes, max 7200000ms / 2 hours)",
	} {
		d := tools.Definition{Name: "Bash", InputSchema: []byte(`{"run_in_background":{}}`),
			Description: "It re-invokes you when it exits." + BackgroundTimeoutText(limit, 2*time.Hour)}
		if got := LegacyDefinition(d, true).Description; !strings.Contains(got, want) {
			t.Errorf("limit %s: no %q in\n%s", limit, want, got)
		}
	}
}
