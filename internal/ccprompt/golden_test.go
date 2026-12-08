package ccprompt

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// fixture reads a text captured from Claude Code 2.1.337
// (testdata/, cut from docs/cc-parity/captures/prompts).
func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// adapt applies sxh's documented adaptations to a Claude Code text:
// the product's name, and the features sxh does not have.
func adapt(s string) string {
	for _, r := range adaptations {
		s = strings.ReplaceAll(s, r[0], r[1])
	}
	return s
}

var adaptations = [][2]string{
	// sxh does not tag pasted text.
	{"\n - " + PastedContentNote, ""},
	// The product line: sxh is a terminal CLI only.
	{"Claude Code is available as a CLI in the terminal, desktop app (Mac/Windows), web app (claude.ai/code), and IDE extensions (VS Code, JetBrains).", ProductAvailability},
	// No /fast in sxh: the bullet Claude Code leaves out without fast mode.
	{"\n - Fast mode for Claude Code gives faster output on this session's model if it supports fast mode, and otherwise switches the session to Claude Opus. It can be toggled with /fast.", ""},
	{"You are Claude Code, Anthropic's official CLI for Claude.", IdentityInteractive},
	{"You are a Claude agent, built on Anthropic's Claude Agent SDK.", IdentityAgent},
	{"Claude Code attached this context automatically", Product + " attached this context automatically"},
	{"this replaces Claude Code's own earlier attribution guidance", "this replaces " + Product + "'s own earlier attribution guidance"},
	{"Co-Authored-By: Claude Code <noreply@anthropic.com>", "Co-Authored-By: " + Product + " <noreply@anthropic.com>"},
	{"🤖 Generated with [Claude Code](https://claude.com/claude-code)", "🤖 Generated with [" + Product + "](" + ProductURL + ")"},
}

// diff reports the first difference between want and got.
func diff(t *testing.T, what, want, got string) {
	t.Helper()
	if want == got {
		return
	}
	i := 0
	for i < len(want) && i < len(got) && want[i] == got[i] {
		i++
	}
	lo := max(0, i-120)
	t.Errorf("%s differs from Claude Code at byte %d:\nwant …%q…\n got …%q…", what, i, want[lo:min(len(want), i+160)], got[lo:min(len(got), i+160)])
}

var memorySection = regexp.MustCompile(`(?s)\n\n(# Memory\n.*?)\n\n# Environment`)

func TestMainPromptMatchesClaudeCode(t *testing.T) {
	for _, tc := range []struct {
		file string
		m    Main
	}{
		{"main-interactive.txt", Main{Interactive: true, SystemTurns: true, Skills: true}},
		{"main-headless-output-style.txt", Main{OutputStyle: true, SystemTurns: true, Skills: true}},
	} {
		want := adapt(fixture(t, tc.file))
		mem := memorySection.FindStringSubmatch(want)
		if mem == nil {
			t.Fatalf("%s: no memory section", tc.file)
		}
		tc.m.Memory = mem[1]
		static, session := MainPrompt(tc.m)
		diff(t, tc.file, want, "\n"+static+"\n\n"+session)
	}
}

func TestIdentityMatchesClaudeCode(t *testing.T) {
	diff(t, "interactive identity", adapt(fixture(t, "identity-interactive.txt")), Identity(true))
	diff(t, "agent identity", adapt(fixture(t, "identity-agent.txt")), Identity(false))
}

func TestReminderTagsNoteReplacesSystemTurns(t *testing.T) {
	s := Static(Main{})
	if !strings.Contains(s, " - "+ReminderTagsNote+hooksNote+"\n") || strings.Contains(s, SystemTurnsNote) {
		t.Fatalf("static part without system turns:\n%s", s)
	}
	if g := SessionGuidance(false, false); g != "" {
		t.Fatalf("guidance without bullets: %q", g)
	}
}

func TestUserContextMatchesClaudeCode(t *testing.T) {
	got := Reminder(Instructions([]InstructionFile{{Path: "/root/.cache/sxhcap/proj/CLAUDE.md", Kind: InstructionsProject, Content: "# Test project\n\nUse tabs for indentation.\n"}}))
	diff(t, "instructions", adapt(fixture(t, "user-context-claudemd.txt")), got)
	g := GitStatus{Branch: "master", MainBranch: "main", Commits: "9a5f2ab setup\n826ade2 claude\ne375dab init"}
	diff(t, "git status", adapt(fixture(t, "user-context-gitstatus.txt")), Reminder(SessionContext(g.Text())))
	commit, pr := DefaultAttribution("")
	diff(t, "attribution", adapt(fixture(t, "user-context-attribution.txt")), Reminder(Attribution(commit, pr))+"\n")
}

func TestModelNotice(t *testing.T) {
	for model, want := range map[string]string{
		"gpt-6-luna":                "You are powered by the model gpt-6-luna.",
		"claude-opus-5-5":           "You are powered by the model named Opus 5.5. The exact model ID is claude-opus-5-5. Assistant knowledge cutoff is June 2026.",
		"claude-opus-4-1-20250805":  "You are powered by the model named Opus 4.1. The exact model ID is claude-opus-4-1-20250805. Assistant knowledge cutoff is January 2025.",
		"claude-3-5-haiku-20241022": "You are powered by the model named Haiku 3.5. The exact model ID is claude-3-5-haiku-20241022.",
	} {
		if got := ModelNotice(model); got != want {
			t.Errorf("%s: %q", model, got)
		}
	}
	if AttributionName("claude-opus-5-5") != "Claude Opus 5.5" || AttributionName("gpt-6-luna") != Product {
		t.Error("attribution names")
	}
}

func TestAgentMemoryMatchesClaudeCode(t *testing.T) {
	mem := AgentMemory("/root/.cache/sxhcap/proj/.claude/agent-memory/scribe", AgentMemoryProject, "- [Build](build.md) — uses make\n")
	diff(t, "agent memory subagent", adapt(fixture(t, "subagent-agent-memory.txt")), Subagent("You take notes.\n\n"+mem))
}

// Claude Code's mcp_instructions_delta renderer (bundle, case
// "mcp_instructions_delta").
func TestMCPInstructionsText(t *testing.T) {
	got := MCPInstructions([]string{"## a\nDo A.", "## b\nDo B."}, []string{"c"})
	want := "# MCP Server Instructions\n\nThe following MCP servers have provided instructions for how to use their tools and resources:\n\n## a\nDo A.\n\n## b\nDo B.\n\nThe following MCP servers have disconnected. Their instructions above no longer apply:\nc\n\nThis is ambient context — do not narrate it to the user unless they ask or it is directly relevant to their request."
	if got != want {
		t.Fatalf("got %q", got)
	}
}

// The fork's first message (docs/cc-parity/captures/prompts/031).
func TestForkDirectiveMatchesClaudeCode(t *testing.T) {
	want, err := os.ReadFile("testdata/fork-directive.txt")
	if err != nil {
		t.Fatal(err)
	}
	if got := ForkDirective("Run `wc -l calc.py` in the project working directory and report its output."); got != string(want) {
		t.Fatalf("got %q", got)
	}
}
