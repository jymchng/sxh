package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/providers"
)

// OWN-022: a NoticeGate leaves notices out before they are built and
// may move one (Claude Code's short list under
// CLAUDE_CODE_DISABLE_ATTACHMENTS names the agent types before the
// environment).
func TestNoticeGates(t *testing.T) {
	built := map[string]bool{}
	mk := func(kind string, order int) Notice {
		return Notice{Kind: kind, Order: order, Build: func(context.Context, TurnInfo, string) (string, string, error) {
			built[kind] = true
			return kind, "s", nil
		}}
	}
	var sawPost []bool
	hooks := &Hooks{
		Notices: []Notice{mk("env", NoticeOrderEnvironment), mk("agents", NoticeOrderAgents), mk("skills", NoticeOrderSkills), mk("date", NoticeOrderDate)},
		NoticeGates: []NoticeGate{
			func(_ context.Context, _ TurnInfo, post bool) func(string, int) (int, bool) {
				sawPost = append(sawPost, post)
				return nil // no opinion
			},
			func(context.Context, TurnInfo, bool) func(string, int) (int, bool) {
				return func(kind string, order int) (int, bool) {
					switch kind {
					case "skills":
						return order, false
					case "agents":
						return NoticeOrderEnvironment - 1, true
					}
					return order, true
				}
			},
		},
	}
	got := gateNotices(context.Background(), hooks, TurnInfo{}, true)
	var kinds []string
	for _, n := range got {
		kinds = append(kinds, n.Kind)
	}
	if s := strings.Join(kinds, " "); s != "env agents date" {
		t.Fatalf("kept %q", s)
	}
	if got[1].Order != NoticeOrderEnvironment-1 {
		t.Fatalf("agents order %d", got[1].Order)
	}
	if len(sawPost) != 1 || !sawPost[0] {
		t.Fatalf("afterCompaction not passed: %v", sawPost)
	}
	if len(built) != 0 {
		t.Fatalf("a notice was built by the gate: %v", built)
	}
	if hooks.Notices[1].Order != NoticeOrderAgents {
		t.Fatal("the registered notice was changed")
	}
	merged := (&Hooks{}).Merge(hooks)
	if len(merged.NoticeGates) != 2 {
		t.Fatalf("Merge dropped the gates: %d", len(merged.NoticeGates))
	}
}

// OWN-022: the bare system prompt (Claude Code 2.1.341 with --bare or
// CLAUDE_CODE_SIMPLE=1, captures cc-2.1.341/disable-attachments): the
// identity line, then "CWD: …\nDate: …"; the user's text and the
// appended text follow; the default prompt and the context sections are
// not sent.
func TestBareSystemPrompt(t *testing.T) {
	place := "CWD: /work\nDate: 2026-12-13"
	sections := []SystemPart{{Kind: "memory", Text: "MEMORY"}, {Kind: "system", Text: "SECTION"}}
	system, parts, blocks := systemPrompt(promptSpec{identity: "ID", bare: true, place: place, static: []string{"STATIC"}}, sections)
	if want := "ID\n" + place; system != want {
		t.Fatalf("system %q, want %q", system, want)
	}
	if len(parts) != 1 || parts[0].Text != system {
		t.Fatalf("parts %+v", parts)
	}
	if len(blocks) != 3 || blocks[0].Text != "ID" || blocks[1].Text != "\n" || blocks[2].Text != place {
		t.Fatalf("blocks %+v", blocks)
	}
	system, _, _ = systemPrompt(promptSpec{identity: "ID", bare: true, place: place, user: "USER\n", appendix: "APPENDED"}, sections)
	if want := "ID\n" + place + "\n\nUSER\n\nAPPENDED"; system != want {
		t.Fatalf("system %q, want %q", system, want)
	}
	// Without the place (ExcludeDynamic) only the identity line is left.
	if system, _, _ = systemPrompt(promptSpec{identity: "ID", bare: true}, sections); system != "ID" {
		t.Fatalf("system %q", system)
	}
	// A replaced prompt and a subagent's prompt are not bare.
	if system, _, _ = systemPrompt(promptSpec{identity: "ID", bare: true, place: place, replace: true, user: "MINE"}, nil); strings.Contains(system, "CWD:") {
		t.Fatalf("replaced prompt: %q", system)
	}
	if system, _, _ = systemPrompt(promptSpec{identity: "ID", bare: true, place: place, subagent: true, user: "AGENT"}, nil); strings.Contains(system, "CWD:") {
		t.Fatalf("subagent prompt: %q", system)
	}
}

// A subagent's system blocks: the identity line and its prompt, the
// second without a newline at its start (Claude Code 2.1.351).
func TestSubagentSystemBlocks(t *testing.T) {
	system, _, blocks := systemPrompt(promptSpec{identity: "ID", subagent: true, user: "AGENT"}, []SystemPart{{Kind: "env", Text: "ENV\n"}})
	if providers.JoinSystem(blocks) != system {
		t.Fatalf("blocks add up to %q, system %q", providers.JoinSystem(blocks), system)
	}
	var sent []string
	for _, b := range blocks {
		if b.Kind != providers.SystemGap {
			sent = append(sent, b.Text)
		}
	}
	if len(sent) != 2 || sent[0] != "ID" || !strings.HasPrefix(sent[1], "AGENT") || !strings.HasSuffix(sent[1], "\n\nENV") {
		t.Fatalf("sent blocks %q", sent)
	}
}

// A teammate's default prompt has its parts one newline apart (Claude
// Code 2.1.351, parity harness teams.tui mate#1): the static part and
// each session section; what is appended (the teammate section) keeps
// its blank line. The main conversation keeps blank lines throughout.
func TestTeammatePromptJoinsPartsWithOneNewline(t *testing.T) {
	spec := promptSpec{identity: "ID", user: "# Agent Teammate Communication\n\nRules", main: ccprompt.Main{Interactive: true, SystemTurns: true, Skills: true, Model: "claude-opus-5-5"}}
	mainText, _, _ := systemPrompt(spec, nil)
	spec.teammate = true
	mate, parts, blocks := systemPrompt(spec, nil)
	var joined string
	for _, p := range parts {
		joined += p.Text
	}
	if joined != mate || providers.JoinSystem(blocks) != mate || len(blocks) != 2 {
		t.Fatalf("parts or blocks do not add up to the prompt (%d blocks)", len(blocks))
	}
	static, sections := ccprompt.Static(spec.main), ccprompt.Sections(spec.main)
	if want := "ID\n" + static + "\n" + strings.Join(sections, "\n") + "\n\n# Agent Teammate Communication\n\nRules"; mate != want {
		t.Fatalf("teammate prompt:\n%q\nwant\n%q", mate, want)
	}
	if want := "ID\n" + static + "\n\n" + strings.Join(sections, "\n\n") + "\n\n# Agent Teammate Communication\n\nRules"; mainText != want {
		t.Fatalf("main prompt changed:\n%q", mainText)
	}
}

// The note after tool results that goes with one request only (Claude
// Code 2.1.351 on claude-fable-5-1 and claude-mythos-5-1).
func TestApartNoteAfterToolResults(t *testing.T) {
	user := providers.Message{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "go"}}}
	results := providers.Message{Role: providers.RoleTool, Blocks: []providers.ContentBlock{providers.ToolResultBlock{CallID: "c1", Content: "ok"}}}
	sys := providers.Message{Role: providers.RoleSystem, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "<total_tokens>1 tokens left</total_tokens>"}}}
	if followsToolResults([]providers.Message{user}) || followsToolResults([]providers.Message{user, sys}) || followsToolResults(nil) {
		t.Fatal("no tool results before")
	}
	msgs := []providers.Message{user, results, sys}
	if !followsToolResults(msgs) || !followsToolResults(msgs[:2]) {
		t.Fatal("tool results before, the trailing system message aside")
	}
	got := appendApartNote(msgs, ccprompt.ParallelNudgeText)
	last := got[len(got)-1]
	if len(got) != 3 || len(last.Blocks) != 2 || !last.Blocks[1].(providers.TextBlock).Apart || last.Blocks[0].(providers.TextBlock).Apart || len(msgs[2].Blocks) != 1 {
		t.Fatalf("note: %+v (input %+v)", last, msgs[2])
	}
	got = appendApartNote(msgs[:2], ccprompt.ParallelNudgeText)
	if len(got) != 3 || got[2].Role != providers.RoleSystem || !got[2].Blocks[0].(providers.TextBlock).Apart {
		t.Fatalf("note without a system message: %+v", got)
	}
	for m, want := range map[string]bool{"claude-fable-5-1": true, "claude-mythos-5-1": true, "claude-fable-5-1[1m]": true,
		"claude-fable-5-2": false, "claude-opus-5-5": false, "claude-fable-5": false, "gpt-6-luna": false} {
		if ccprompt.ParallelNudge(m) != want {
			t.Errorf("%s: %v", m, !want)
		}
	}
}
