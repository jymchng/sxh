package app

import (
	"encoding/json"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

func capTaskList(statuses ...string) []map[string]any {
	names := []string{"Write alpha file", "Write beta file", "Write gamma file"}
	var out []map[string]any
	for i, st := range statuses {
		out = append(out, map[string]any{"id": string(rune('1' + i)), "subject": names[i], "description": names[i] + ".",
			"active_form": strings.Replace(names[i], "Write", "Writing", 1), "status": st, "blocks": []string{}, "blocked_by": []string{}})
	}
	return out
}

// TOOL-97: the task panel under the spinner (cap01), the spinner says
// what the task in progress does; ctrl+t hides it and the row under the
// spinner names the next task (cap02); a change shows it again; idle, it
// stands on its own with its header (cap04).
func TestTaskPanelLive(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.link.CallFn = func(method string, params, result any) error {
		if method == "session.tasks" {
			return json.Unmarshal([]byte(`{"task_list_id":"ses-1","tasks":[]}`), result)
		}
		return nil
	}
	withCaps(f, append(tui3Features, "tasks")...)
	f.send(tea.WindowSizeMsg{Width: 100, Height: 30})
	runningTurn(f)
	f.emit(f.ev("tasks.updated", map[string]any{"task_list_id": "ses-1", "tasks": capTaskList("in_progress", "pending", "pending")}))
	s := f.screen()
	if !strings.Contains(s, "Writing alpha file…") || !strings.Contains(s, "  ⎿ \u00a0◼ Write alpha file\n     ◻ Write beta file\n     ◻ Write gamma file") ||
		!strings.Contains(s, "ctrl+t to hide tasks") {
		t.Fatalf("cap01:\n%s", s)
	}
	f.key("ctrl+t")
	if s = f.screen(); strings.Contains(s, "◻ Write beta file") || !strings.Contains(s, "  ⎿ \u00a0Next: Write beta file") || !strings.Contains(s, "ctrl+t to show tasks") {
		t.Fatalf("cap02:\n%s", s)
	}
	f.emit(f.ev("tasks.updated", map[string]any{"task_list_id": "ses-1", "tasks": capTaskList("completed", "in_progress", "pending")}))
	if s = f.screen(); !strings.Contains(s, "     ◼ Write beta file") || !strings.Contains(s, "Writing beta file…") {
		t.Fatalf("shown again after a change:\n%s", s)
	}
}

// TOOL-97: the idle panel is seeded by session.tasks.
func TestTaskPanelIdleSeed(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.link.CallFn = func(method string, params, result any) error {
		if method == "session.tasks" {
			b, _ := json.Marshal(map[string]any{"task_list_id": "ses-1", "tasks": capTaskList("completed", "in_progress", "pending")})
			return json.Unmarshal(b, result)
		}
		return nil
	}
	withCaps(f, append(tui3Features, "tasks")...)
	f.send(tea.WindowSizeMsg{Width: 100, Height: 30})
	if s := f.screen(); !strings.Contains(s, "  1/3 tasks done · 1 in progress\n  ✔ Write alpha file\n  ◼ Write beta file\n  ◻ Write gamma file") {
		t.Fatalf("cap04:\n%s", s)
	}
}

// TOOL-97, owner decision 2026-12-08: todoFeatureEnabled false ("Enable
// the todo / task tracking panel") hides the panel, its Next row and its
// ctrl+t hint; the spinner still names the task in progress.
func TestTaskPanelFeatureOff(t *testing.T) {
	f := cfgFixture(t, map[string]string{"settings.json": `{"todoFeatureEnabled": false}`}, nil, append(tui3Features, "tasks")...)
	f.send(tea.WindowSizeMsg{Width: 100, Height: 30})
	runningTurn(f)
	f.emit(f.ev("tasks.updated", map[string]any{"task_list_id": "ses-1", "tasks": capTaskList("in_progress", "pending", "pending")}))
	s := f.screen()
	if !strings.Contains(s, "Writing alpha file…") || strings.Contains(s, "◻ Write beta file") || strings.Contains(s, "Next:") || strings.Contains(s, "ctrl+t to") {
		t.Fatalf("panel drawn with todoFeatureEnabled false:\n%s", s)
	}
}

// The task tools' calls draw nothing, in the detailed view either
// (Claude Code 2.1.358, live, ctrl+o); a call in a session without the
// tools is its error row.
func TestTaskToolCallsDrawNothing(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.send(tea.WindowSizeMsg{Width: 100, Height: 30})
	runningTurn(f)
	call := func(id, name, out string, isErr bool) {
		c := f.ev("message.created", map[string]any{"item_id": "c-" + id, "turn_id": "turn-1", "type": state.ItemToolCall})
		c.Item = item("c-"+id, "turn-1", state.ItemToolCall, 10, map[string]any{"call_id": id, "name": name, "arguments": map[string]any{"subject": "Read the notes"}})
		r := f.ev("message.created", map[string]any{"item_id": "r-" + id, "turn_id": "turn-1", "type": state.ItemToolResult})
		r.Item = item("r-"+id, "turn-1", state.ItemToolResult, 11, map[string]any{"call_id": id, "output": map[string]any{"output": out, "is_error": isErr}})
		f.emit(c, r)
	}
	call("k1", "TaskCreate", "Task #1 created successfully: Read the notes", false)
	f.key("ctrl+o")
	if s := f.screen(); strings.Contains(s, "TaskCreate") || !strings.Contains(s, "Showing detailed transcript") {
		t.Fatalf("detailed view draws the call:\n%s", s)
	}
	f.key("ctrl+o")
	call("k2", "TaskCreate", "<tool_use_error>Error: No such tool available: TaskCreate. TaskCreate is disabled for this session.</tool_use_error>", true)
	if s := f.screen(); !strings.Contains(s, "⎿ \u00a0Error: No such tool available: TaskCreate.") {
		t.Fatalf("no error row for a call the session does not offer:\n%s", s)
	}
}
