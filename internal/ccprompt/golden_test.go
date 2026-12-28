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
	// The product line: sxh is a terminal CLI only.
	{"Claude Code is available as a CLI in the terminal, desktop app (Mac/Windows), web app (claude.ai/code), and IDE extensions (VS Code, JetBrains).", ProductAvailability},
	{"Fast mode for Claude Code gives", "Fast mode for " + Product + " gives"},
	{"You are Claude Code, Anthropic's official CLI for Claude.", IdentityInteractive},
	{"You are a Claude agent, built on Anthropic's Claude Agent SDK.", IdentityAgent},
	{"Claude Code attached this context automatically", Product + " attached this context automatically"},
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
	// 2.1.348 and later: MEMORY.md in its own block, every line quoted
	// (D348-59, W-07; captures/cc-2.1.351/requests/p-memory-2.1.351.json).
	mem := Reminder(AutoMemory([]InstructionFile{{Path: "/tmp/cc351-wire/h/.claude/projects/-tmp-cc351-wire-proj/memory/MEMORY.md", Content: "- [Fact one](one.md) — first line\n- [Fact two](two.md) — second line\n"}}))
	diff(t, "auto memory", fixture(t, "user-context-automemory.txt"), mem)
	// A blank line is quoted too ("> "), as a probe of 2.1.351 showed.
	if got := AutoMemory([]InstructionFile{{Path: "/m/MEMORY.md", Content: "- a\n\n  b\n"}}); !strings.HasSuffix(got, "\n\n> - a\n> \n>   b") {
		t.Fatalf("blank line: %q", got)
	}
	if AutoMemory(nil) != "" || AutoMemory([]InstructionFile{{Path: "/m/MEMORY.md", Content: " \n"}}) != "" {
		t.Fatal("an empty index makes no block")
	}
	g := GitStatus{Branch: "master", MainBranch: "main", Commits: "9a5f2ab setup\n826ade2 claude\ne375dab init"}
	diff(t, "git status", adapt(fixture(t, "user-context-gitstatus.txt")), Reminder(SessionContext(g.Text())))
}

func TestModelNotice(t *testing.T) {
	for model, want := range map[string]string{
		"gpt-6-luna":               "You are powered by the model gpt-6-luna.",
		"claude-opus-5-5":          "You are powered by the model named Opus 5.5. The exact model ID is claude-opus-5-5. Assistant knowledge cutoff is June 2026.",
		"claude-opus-4-1-20250805": "You are powered by the model named Opus 4.1. The exact model ID is claude-opus-4-1-20250805. Assistant knowledge cutoff is January 2025.",
		// Live 2.1.358 (parity oddcli2/model-retired, oddcli/model-odd3,
		// odd8, oddcli2/model-opus4).
		"claude-3-5-haiku-20241022":  "You are powered by the model named Claude 3.5 Haiku. The exact model ID is claude-3-5-haiku-20241022.",
		"claude-3-5-sonnet-20241022": "You are powered by the model named Claude 3.5 Sonnet. The exact model ID is claude-3-5-sonnet-20241022.",
		"claude-opus-5-6[1m]":        "You are powered by the model named Opus 5.6. The exact model ID is claude-opus-5-6. Assistant knowledge cutoff is October 2026.",
		"claude-opus-4":              "You are powered by the model named Opus 4. The exact model ID is claude-opus-4. Assistant knowledge cutoff is January 2025.",
		"claude-3-haiku-20240307":    "You are powered by the model claude-3-haiku-20240307.",
		"CLAUDE-OPUS-5-6":            "You are powered by the model named Opus 5.6. The exact model ID is CLAUDE-OPUS-5-6. Assistant knowledge cutoff is October 2026.",
		// Live 2.1.351 (parity model/opus-4-6-1m): the 1M tag is named.
		"claude-opus-4-6[1m]": "You are powered by the model named Opus 4.6 (1M context). The exact model ID is claude-opus-4-6[1m]. Assistant knowledge cutoff is May 2025.",
	} {
		if got := ModelNotice(model); got != want {
			t.Errorf("%s: %q", model, got)
		}
	}
}

// The auto-mode notice's Bash paragraph by model (live 2.1.351,
// 2026-12-18, docs/cc-parity/captures/cc-2.1.351/attrib/NOTES.md).
func TestAutoModeBashParagraph(t *testing.T) {
	for model, want := range map[string]string{
		"claude-opus-5-5":          "You can do much of your work through the Bash tool when it is the simpler route:",
		"claude-opus-5-5-20261101": "You can do much of your work through the Bash tool when it is the simpler route:",
		"claude-fable-5-1":         "Do your work through the Bash tool wherever it can accomplish the job:",
		"claude-mythos-5-1":        "Do your work through the Bash tool wherever it can accomplish the job:",
		"claude-sonnet-5-5":        "",
		"claude-haiku-5-5":         "",
		"claude-fable-5-2":         "",
		"claude-fable-5":           "",
		"claude-mythos-5-2":        "",
		"claude-opus-5":            "",
		"claude-opus-4-8":          "",
		"gpt-6-luna":               "",
	} {
		got := AutoModeBashParagraph(model)
		if want == "" && got != "" || !strings.HasPrefix(got, want) {
			t.Errorf("%s: %q", model, got)
		}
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

// Claude Code 2.1.358 ends the system prompt with one paragraph when
// EndConversation is a deferred tool (live, run ects of
// captures/cc-2.1.358/flags).
func TestEndConversationDeferredParagraph(t *testing.T) {
	m := Main{Interactive: true, SystemTurns: true, Model: "claude-opus-5-6"}
	if got := Sections(m); got[len(got)-1] == EndConversationDeferred {
		t.Fatalf("the paragraph is there without the tool")
	}
	m.EndConversation = true
	got := Sections(m)
	if got[len(got)-1] != EndConversationDeferred || got[len(got)-2] != ActDontRederive {
		t.Errorf("last sections: %q", got[len(got)-2:])
	}
	if want := `EndConversation (deferred tool): for sustained user abuse directed at the assistant, after a warning, or when the user asks to end the conversation permanently. Load the full guidance via ToolSearch("select:EndConversation") before using it.`; EndConversationDeferred != want {
		t.Errorf("text %q", EndConversationDeferred)
	}
}
