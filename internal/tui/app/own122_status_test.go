package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// TestStatusSettingSourcesRowWithNone: /status keeps the "Setting
// sources:" row, with nothing after it, when no settings file is loaded
// (Claude Code 2.1.358, live with an empty settings.json).
func TestStatusSettingSourcesRowWithNone(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		scriptContext(l)
		l.Respond("settings.get", map[string]any{"scopes": []map[string]any{
			{"scope": "user", "exists": false, "loaded": true},
			{"scope": "project", "exists": true, "loaded": false},
		}})
	}, "instructions", "memory", "mcp", "model_list", "effort", "settings", "workspace_roots")
	f.send(tea.WindowSizeMsg{Width: 120, Height: 50})
	f.command("/status")
	f.mustContain("Setting sources:", "Auto mode server:")
	for _, line := range strings.Split(f.screen(), "\n") {
		if strings.Contains(line, "Setting sources:") && strings.TrimSpace(line) != "Setting sources:" {
			t.Fatalf("the row names a source: %q", line)
		}
	}
}

// TestExitPlanModeOutsidePlanMode: the call has no row of its own; its
// error hangs right under the prompt, whole, wrapped at words (Claude
// Code 2.1.358, live at 150 columns: two rows, no "● Plan", no blank row
// above, nothing cut).
func TestExitPlanModeOutsidePlanMode(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	withCaps(f, tui3Features...)
	f.send(tea.WindowSizeMsg{Width: 100, Height: 30})
	start := f.clock.Now()
	st := f.ev("turn.started", map[string]any{"turn_id": "turn-1"})
	st.Turn = &state.Turn{ID: "turn-1", SessionID: "ses-1", Input: "q", Status: state.TurnRunning, StartedAt: &start, CreatedAt: start}
	u := f.ev("message.created", map[string]any{"item_id": "u-1", "turn_id": "turn-1", "type": state.ItemUser})
	u.Item = item("u-1", "turn-1", state.ItemUser, 9, map[string]any{"text": "zplan"})
	call := f.ev("message.created", map[string]any{"item_id": "it-p", "turn_id": "turn-1", "type": state.ItemToolCall})
	call.Item = item("it-p", "turn-1", state.ItemToolCall, 10, map[string]any{"call_id": "cp", "name": "ExitPlanMode", "arguments": map[string]any{"plan": "# Plan"}})
	res := f.ev("message.created", map[string]any{"item_id": "res-p", "turn_id": "turn-1", "type": state.ItemToolResult})
	res.Item = item("res-p", "turn-1", state.ItemToolResult, 11, map[string]any{"call_id": "cp", "output": map[string]any{
		"output":   "You are not in plan mode. To enter plan mode, call the EnterPlanMode tool first. If your plan was already approved, continue with implementation.",
		"is_error": true}})
	f.emit(st, u, call, res)
	s := f.screen()
	want := "❯ zplan\n" +
		"  ⎿ \u00a0Error: You are not in plan mode. To enter plan mode, call the EnterPlanMode tool first. If your\n" +
		"     plan was already approved, continue with implementation.\n"
	if !strings.Contains(s, want) || strings.Contains(s, "● Plan") {
		t.Fatalf("rows:\n%s", s)
	}
}

// TestStatusAutoModeServerFollowsTheMode: "Auto mode server:" reads
// Enabled while the session is in auto mode and Disabled in any other
// mode, a daemon that offers auto mode or not (Claude Code 2.1.358,
// live: Disabled in manual mode, Enabled after shift+tab to auto,
// Disabled again one step further).
func TestStatusAutoModeServerFollowsTheMode(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) { scriptContext(l) },
		"instructions", "memory", "mcp", "model_list", "effort", "settings", "workspace_roots", "auto_mode")
	f.send(tea.WindowSizeMsg{Width: 120, Height: 50})
	row := func() string {
		t.Helper()
		f.command("/status")
		f.mustContain("Auto mode server:")
		var got string
		for _, line := range strings.Split(f.screen(), "\n") {
			if strings.Contains(line, "Auto mode server:") {
				got = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "Auto mode server:"))
			}
		}
		f.key("esc")
		return got
	}
	if got := row(); got != "Disabled" {
		t.Fatalf("in manual mode: %q", got)
	}
	f.emit(f.ev("session.config_changed", map[string]any{"changed": map[string]any{"permission_mode": "auto"}, "by": "test"}))
	if got := row(); got != "Enabled" {
		t.Fatalf("in auto mode: %q", got)
	}
	f.emit(f.ev("session.config_changed", map[string]any{"changed": map[string]any{"permission_mode": "acceptEdits"}, "by": "test"}))
	if got := row(); got != "Disabled" {
		t.Fatalf("after leaving auto mode: %q", got)
	}
}

// TestDetailedTranscriptRuleIsDim: the rule over the detailed
// transcript's footer is dim with no colour (Claude Code 2.1.358,
// captures cc-2.1.358/colours `tools-detail`: SGR 2 in every theme and
// depth).
func TestDetailedTranscriptRuleIsDim(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	conversation(f, 2)
	f.key("ctrl+o")
	lines, _ := f.m.Render(f.m.w, f.m.h)
	rule := lines[len(lines)-2]
	if !strings.HasPrefix(rule, "\x1b[2m─") || strings.Contains(rule, "38;") {
		t.Fatalf("the rule: %q", rule)
	}
}

// TestBackgroundSessionRuleNamesIt: the rule over the prompt of a
// background session carries the session's name, a generated one too
// (Claude Code 2.1.358, live: `──── done. ─` in a session the agents
// view started); another session shows only a name the user gave.
func TestBackgroundSessionRuleNamesIt(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.emit(f.ev("session.updated", map[string]any{"session_id": "ses-1", "name": "fix-parser", "metadata": map[string]any{"name_source": "auto"}}))
	if scr := f.screen(); strings.Contains(scr, " fix-parser ─") {
		t.Fatalf("a generated name on the rule of a plain session:\n%s", scr)
	}
	f.emit(f.ev("session.config_changed", map[string]any{"changed": map[string]any{"background": "true"}, "by": "test"}))
	if scr := f.screen(); !strings.Contains(scr, "─ fix-parser ─") {
		t.Fatalf("the rule of a background session:\n%s", scr)
	}
	// The name a session is created with (its prompt) is no name: the
	// rule of a `--bg` job nobody labelled is plain (Claude Code 2.1.358,
	// live: `hello five` opened from the agents view).
	f.emit(f.ev("session.updated", map[string]any{"session_id": "ses-1", "name": "hello five", "metadata": map[string]any{"name_source": ""}}))
	if scr := f.screen(); strings.Contains(scr, "─ hello five ─") {
		t.Fatalf("the prompt of an unlabelled background session on the rule:\n%s", scr)
	}
}

// OWN-129: until a session has a name, the prompt's rule ends with the
// agent the session runs as, and the header names it before the folder:
// `sxh` for a task of the agents view (Claude Code 2.1.358 writes
// `claude`, the agent its view starts), the agent's name under --agent
// (live, captures cc-2.1.358/session-marks: `──── claude ─`, `──── rev
// ─`, then `──── ok. ─` once a background session is labelled and
// `──── my name ─` after /rename).
func TestRuleNamesTheSessionsAgentUntilItHasAName(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	if scr := f.screen(); strings.Contains(scr, " sxh ─") {
		t.Fatalf("a plain session's rule names an agent:\n%s", scr)
	}
	f.emit(f.ev("session.updated", map[string]any{"session_id": "ses-1", "metadata": map[string]any{"started_from": "agents_view"}}))
	f.emit(f.ev("session.config_changed", map[string]any{"changed": map[string]any{"background": "true"}, "by": "test"}))
	if scr := f.screen(); !strings.Contains(scr, "─ sxh ─") {
		t.Fatalf("the rule of a task of the agents view:\n%s", scr)
	}
	// The name its prompt gave it is no name.
	f.emit(f.ev("session.updated", map[string]any{"session_id": "ses-1", "name": "zwait one", "metadata": map[string]any{"started_from": "agents_view", "name_source": ""}}))
	if scr := f.screen(); !strings.Contains(scr, "─ sxh ─") || strings.Contains(scr, "─ zwait one ─") {
		t.Fatalf("the rule before the session is labelled:\n%s", scr)
	}
	f.emit(f.ev("session.updated", map[string]any{"session_id": "ses-1", "name": "ok.", "metadata": map[string]any{"started_from": "agents_view", "name_source": "auto"}}))
	if scr := f.screen(); !strings.Contains(scr, "─ ok. ─") || strings.Contains(scr, " sxh ─") {
		t.Fatalf("the rule of a labelled session:\n%s", scr)
	}
	// --agent rev in the foreground: the agent, then the name /rename gave.
	g := newFixture(t, daemonlink.RoleApprover)
	g.emit(g.ev("session.config_changed", map[string]any{"changed": map[string]any{"settings": `{"agent":"rev"}`}, "by": "test"}))
	if scr := g.screen(); !strings.Contains(scr, "─ rev ─") {
		t.Fatalf("the rule under --agent rev:\n%s", scr)
	}
	g.emit(g.ev("session.updated", map[string]any{"session_id": "ses-1", "name": "my name", "metadata": map[string]any{"name_source": "user"}}))
	if scr := g.screen(); !strings.Contains(scr, "─ my name ─") || strings.Contains(scr, "─ rev ─") {
		t.Fatalf("the rule after /rename:\n%s", scr)
	}
}
