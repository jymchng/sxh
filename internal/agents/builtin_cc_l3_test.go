package agents_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// PROMPT-28: Claude Code 2.1.337's claude-code-guide, statusline-setup
// and claude built-ins: the guide lists the user's custom agents and
// has its tools; statusline-setup has Read and Edit and sxh's settings
// folder; claude keeps the main system prompt and appends its text.
func TestClaudeCodeBuiltinAgents(t *testing.T) {
	h := start(t)
	writeDef(t, h.userDir, "reviewer", "Reviews diffs.", "", "REVIEWER PROMPT")
	sid := h.session("p", "controller")
	spawn := func(id, typ, prompt string) json.RawMessage {
		args, _ := json.Marshal(map[string]any{"description": typ, "prompt": prompt, "subagent_type": typ, "run_in_background": false})
		return args
	}
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		// One response spawns the three: in an interactive session they
		// run in the background (Claude Code 2.1.337), and a finished
		// one's notification would join the parent's next request.
		{Name: "parent", Match: "^spawn$", Steps: []fake.ScriptStep{
			calls(fake.ToolCall{ID: "c1", Name: "Agent", Args: spawn("c1", "claude-code-guide", "GUIDEQ")},
				fake.ToolCall{ID: "c2", Name: "Agent", Args: spawn("c2", "statusline-setup", "STATUSQ")},
				fake.ToolCall{ID: "c3", Name: "Agent", Args: spawn("c3", "claude", "CLAUDEQ")}),
			text("done"),
		}},
		{Name: "guide", Match: "^GUIDEQ$", Steps: []fake.ScriptStep{text("g")}},
		{Name: "status", Match: "^STATUSQ$", Steps: []fake.ScriptStep{text("s")}},
		{Name: "claude", Match: "^CLAUDEQ$", Steps: []fake.ScriptStep{text("c")}},
	}})
	h.waitTurn(sid, h.submit(sid, "spawn"), "COMPLETED")
	one := func(name string) providers.Request {
		t.Helper()
		// Subagents of an interactive session run in the background.
		h.eventually(name+" request", func() bool { return len(h.d.Fake().RequestsFor(name)) > 0 })
		return h.d.Fake().RequestsFor(name)[0]
	}
	g := one("guide")
	if !strings.Contains(g.System, "\nYou are the Claude guide agent.") || !strings.Contains(g.System, "**Available custom agents configured:**\n- reviewer: Reviews diffs.") {
		t.Fatalf("guide system prompt:\n%s", g.System)
	}
	if !strings.Contains(g.System, "# Plugin eval and /skill-doctor (embedded offline reference)") {
		t.Fatalf("the guide prompt lacks Claude Code 2.1.351's plugin-eval reference:\n%s", g.System)
	}
	// No Skill tool, no skill listing (Claude Code 2.1.351, parity
	// guide.tui); the parent, which has the tool, gets its listing.
	if b, _ := json.Marshal(g.Messages); strings.Contains(string(b), "The following skills are available for use with the Skill tool") {
		t.Fatalf("the guide, which has no Skill tool, got the skill listing:\n%s", b)
	}
	if b, _ := json.Marshal(h.d.Fake().RequestsFor("parent")[0].Messages); !strings.Contains(string(b), "The following skills are available for use with the Skill tool") {
		t.Fatalf("the parent lacks the skill listing:\n%s", b)
	}
	got := toolNames(g)
	slices.Sort(got)
	// Claude Code's list (WebSearch is offered only with a search
	// backend; Bash stands for Glob and Grep when they are off).
	if !slices.Contains(got, "Read") || !slices.Contains(got, "WebFetch") || slices.Contains(got, "Edit") || slices.Contains(got, "Write") || slices.Contains(got, "Agent") {
		t.Fatalf("guide tools %v", got)
	}
	s := one("status")
	if !strings.Contains(s.System, "\nYou are a status line setup agent for sxh.") || !strings.Contains(s.System, "/settings.json with:") {
		t.Fatalf("statusline system prompt:\n%s", s.System)
	}
	got = toolNames(s)
	slices.Sort(got)
	if !slices.Contains(got, "Edit") || !slices.Contains(got, "Read") || slices.Contains(got, "Bash") {
		t.Fatalf("statusline tools %v", got)
	}
	c := one("claude")
	if !strings.HasPrefix(c.System, "You are a Claude agent, built on sxh.\n") || !strings.Contains(c.System, strings.TrimSpace(ccprompt.ClaudeAgentPrompt)) {
		t.Fatalf("claude system prompt:\n%s", c.System)
	}
}
