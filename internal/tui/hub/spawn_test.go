package hub

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// AGENT-04: two or more Agent calls in a row show as Claude Code's spawn
// block, then collapse once every agent runs in the background.
func TestSpawnBlockAsClaudeCode(t *testing.T) {
	f := newFx(t)
	f.turn("t1", nil, state.TurnRunning)
	f.item("u", "t1", state.ItemUser, map[string]any{"text": "go"})
	f.item("c1", "t1", state.ItemToolCall, map[string]any{"call_id": "k1", "name": "Agent", "arguments": map[string]any{"description": "Summarise calc.py", "subagent_type": "general-purpose"}})
	f.item("c2", "t1", state.ItemToolCall, map[string]any{"call_id": "k2", "name": "Agent", "arguments": map[string]any{"description": "List tests in test_calc.py", "subagent_type": "general-purpose"}})
	want := "● Running 2 agents… (ctrl+o to expand)\n" +
		"   ├ Summarise calc.py\n" +
		"   │ ⎿  Initializing…\n" +
		"   └ List tests in test_calc.py\n" +
		"     ⎿  Initializing…"
	if out := f.render(80, false); !strings.Contains(out, want) {
		t.Fatalf("running block:\n%s", out)
	}
	for _, k := range []string{"k1", "k2"} {
		f.item("r"+k, "t1", state.ItemToolResult, map[string]any{"call_id": k, "output": map[string]any{"output": "launched", "data": map[string]any{"background": true}}})
	}
	want = "● 2 background agents launched (↓ to manage)\n" +
		"   ├ Summarise calc.py\n" +
		"   └ List tests in test_calc.py"
	if out := f.render(80, false); !strings.Contains(out, want) {
		t.Fatalf("launched block:\n%s", out)
	}
}

// AGENT-18: an agent type with a colour is drawn bold on that colour
// (Claude Code's inverse text); general-purpose shows as "Agent", plain.
func TestAgentTypeColour(t *testing.T) {
	th := theme.Default()
	got := paintType(th, "reviewer", "purple")
	if !strings.Contains(got, "48;5;103") || !strings.Contains(got, "1") {
		t.Fatalf("purple label %q", got)
	}
	if agentLabel("general-purpose") != "Agent" || agentLabel("Explore") != "Explore" {
		t.Fatal("labels")
	}
	f := newFx(t)
	f.turn("t1", nil, state.TurnRunning)
	f.item("c", "t1", state.ItemToolCall, map[string]any{"call_id": "k1", "name": "Agent", "arguments": map[string]any{"description": "Review", "subagent_type": "reviewer"}})
	f.ev("subagent.started", map[string]any{"child_session_id": "ch", "call_id": "k1", "turn_id": "t1", "subagent_type": "reviewer", "color": "purple"}, nil, nil)
	m := transcript.New()
	m.Sync(f.s, state.Change{Session: true})
	raw := strings.Join(m.View(f.s, 80, 20, transcript.Options{Theme: th, Glyphs: term.Unicode, Now: t0, Motion: anim.MotionOff}), "\n")
	if !strings.Contains(raw, "48;5;103") {
		t.Fatalf("the reviewer row is not purple:\n%q", raw)
	}
}

// MEM-04: a tool call that activated on-demand instruction files shows
// Claude Code's `⎿  Loaded <path>` rows, the path relative to the cwd.
func TestLoadedInstructionRows(t *testing.T) {
	s := state.New()
	s.Load(state.Snapshot{Session: state.SessionInfo{ID: "S1", Name: "calc", WorkspacePath: "/w"}})
	f := &fx{t: t, s: s}
	f.turn("t1", nil, state.TurnRunning)
	f.item("c", "t1", state.ItemToolCall, map[string]any{"call_id": "k1", "name": "Edit", "arguments": map[string]any{"file_path": "/w/src/a.py", "old_string": "a", "new_string": "b"}})
	f.item("r", "t1", state.ItemToolResult, map[string]any{"call_id": "k1", "output": map[string]any{"output": "ok"}})
	f.ev("instructions.loaded", map[string]any{"turn_id": "t1", "call_id": "k1", "trigger": "path", "files": []map[string]any{{"path": "/w/.claude/rules/python.md"}, {"path": "/w/src/CLAUDE.md"}}}, nil, nil)
	out := f.render(80, false)
	for _, want := range []string{"  ⎿ \u00a0Loaded .claude/rules/python.md", "  ⎿ \u00a0Loaded src/CLAUDE.md"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q:\n%s", want, out)
		}
	}
	f.ev("instructions.loaded", map[string]any{"turn_id": "t1", "trigger": "turn_start", "files": []map[string]any{{"path": "/w/AGENTS.md"}}}, nil, nil)
	if strings.Contains(f.render(80, false), "AGENTS.md") {
		t.Fatal("turn-start files get no row")
	}
}
