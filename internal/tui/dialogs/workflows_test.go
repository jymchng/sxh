package dialogs

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// wfSession has one run: phase "Scan" with a running agent, a finished
// one and a failed one; phase "Report" not started.
func wfSession(status string) *state.Session {
	s := state.New()
	s.Load(state.Snapshot{Session: state.SessionInfo{ID: "ses-1"}})
	at := now.Add(-90 * 1e9).UnixMilli()
	s.SeedWorkflows([]state.Workflow{{TaskID: "w1", RunID: "wf_1", Name: "audit", Status: status, ScriptPath: "/s/audit.js",
		Phases: []state.WorkflowPhase{{Title: "Scan"}, {Title: "Report"}}, StartedAt: now.Add(-90 * 1e9),
		Progress: []state.WorkflowRow{
			{Type: "workflow_agent", Index: 1, Label: "scan api", PhaseTitle: "Scan", AgentID: "ag-1", State: "progress", QueuedAt: at, StartedAt: at, Model: "m"},
			{Type: "workflow_agent", Index: 2, Label: "scan db", PhaseTitle: "Scan", AgentID: "ag-2", State: "done", QueuedAt: at, StartedAt: at, DurationMs: 3000, ResultPreview: "ok",
				Attempt: 2, LastAttemptReason: "user-retry"},
			{Type: "workflow_agent", Index: 3, Label: "scan ui", PhaseTitle: "Scan", AgentID: "ag-3", State: "error", Error: "boom", QueuedAt: at, StartedAt: at},
		}}})
	return s
}

func press(t *testing.T, d *Workflows, e Env, key string) tea.Msg {
	t.Helper()
	var cmd tea.Cmd
	if a, ok := map[string]keymap.Action{"enter": keymap.SelectAccept, "down": keymap.SelectNext, "up": keymap.SelectPrev,
		"j": keymap.SelectNext, "k": keymap.SelectPrev, "x": TaskStop, "f": TaskForeground, "space": TaskClose, "esc": keymap.SelectCancel}[key]; ok {
		_, cmd = d.HandleAction(e, a, key)
	} else {
		_, cmd = d.HandleKey(e, tea.KeyPressMsg{Text: key, Code: rune(key[0])})
	}
	if cmd == nil {
		return nil
	}
	return cmd()
}

// WF-14: the wide layout puts phases and agents side by side; f cycles
// the agent filter through the states present; x, r and p ask for the
// agent and run controls, with Claude Code's hints.
func TestWorkflowsDialogControls(t *testing.T) {
	s := wfSession("running")
	e := env(s)
	d := NewWorkflows()
	out := plain(d.View(e, 100, 40))
	checkWidth(t, d.View(e, 100, 40), 100)
	for _, want := range []string{"╭ Phases ", "┬ Scan · 3 agents ", "│ ❯ ✘ Scan   1/3 │", "│   2 Report", "scan api",
		"↑/↓ to navigate · x to stop workflow · p to pause · s to save · enter to view · esc to close"} {
		if !strings.Contains(out, want) {
			t.Fatalf("wide detail lacks %q:\n%s", want, out)
		}
	}
	// Narrow: one column.
	if narrow := plain(d.View(e, 50, 40)); strings.Contains(narrow, "╭") || !strings.Contains(narrow, "Scan · 3 agents") {
		t.Fatalf("narrow detail:\n%s", narrow)
	}
	press(t, d, e, "enter") // agents level
	out = plain(d.View(e, 100, 40))
	if !strings.Contains(out, "x to stop · r to restart · p to pause · f to filter · s to save · enter to view · esc to go back") {
		t.Fatalf("agents hints:\n%s", out)
	}
	if m, ok := press(t, d, e, "x").(WorkflowAgentIntent); !ok || m.AgentID != "ag-1" || m.Retry {
		t.Fatalf("x on a running agent: %#v", m)
	}
	if m, ok := press(t, d, e, "r").(WorkflowAgentIntent); !ok || m.AgentID != "ag-1" || !m.Retry {
		t.Fatalf("r: %#v", m)
	}
	if m, ok := press(t, d, e, "p").(WorkflowPauseIntent); !ok || m.TaskID != "w1" {
		t.Fatalf("p: %#v", m)
	}
	// f: all → running → failed → done → all (queued and the others absent).
	for _, want := range []string{"showing 1 running", "showing 1 failed", "showing 1 completed", "Scan · 3 agents"} {
		press(t, d, e, "f")
		if out := plain(d.View(e, 100, 40)); !strings.Contains(out, want) {
			t.Fatalf("filter: want %q:\n%s", want, out)
		}
	}
	press(t, d, e, "f") // running
	if out := plain(d.View(e, 100, 40)); !strings.Contains(out, "f to filter (running)") {
		t.Fatalf("filter hint:\n%s", out)
	}
	// Enter on a filtered agent opens its card with the filter reset.
	press(t, d, e, "enter")
	out = plain(d.View(e, 100, 40))
	for _, want := range []string{"╭ Scan · 3 agen… ┬ scan api ", "Running", "Prompt", "Activity", "No tool calls yet.", "Outcome", "Still running…",
		"↑/↓ to switch agent · x to stop · r to restart · p to pause · s to save · esc to go back"} {
		if !strings.Contains(out, want) {
			t.Fatalf("agent card lacks %q:\n%s", want, out)
		}
	}
	press(t, d, e, "down")
	if out := plain(d.View(e, 100, 40)); !strings.Contains(out, "attempt 2 (you retried)") || !strings.Contains(out, "Completed") {
		t.Fatalf("retried agent card:\n%s", out)
	}
	// x on a finished agent does nothing; space closes.
	if m := press(t, d, e, "x"); m != nil {
		t.Fatalf("x on a finished agent: %#v", m)
	}

	// Claude Code 2.1.345 (D345-01): p also resumes a failed and a
	// stopped run; a completed one has no p.
	for status, want := range map[string]bool{"failed": true, "killed": true, "completed": false} {
		fd, fe := NewWorkflows(), env(wfSession(status))
		if got := strings.Contains(plain(fd.View(fe, 100, 40)), "p to resume"); got != want {
			t.Fatalf("%s run: p to resume shown = %v, want %v", status, got, want)
		}
		_, isBatch := press(t, fd, fe, "p").(tea.BatchMsg)
		if isBatch != want {
			t.Fatalf("%s run: p resumed = %v, want %v", status, isBatch, want)
		}
	}

	// A paused run: p resumes (and closes the dialog).
	ps := wfSession("paused")
	pe := env(ps)
	pd := NewWorkflows()
	out = plain(pd.View(pe, 100, 40))
	if !strings.Contains(out, "p to resume") || strings.Contains(out, "x to stop") {
		t.Fatalf("paused hints:\n%s", out)
	}
	msg := press(t, pd, pe, "p")
	batch, ok := msg.(tea.BatchMsg)
	if !ok {
		t.Fatalf("p on a paused run: %#v", msg)
	}
	found := false
	for _, c := range batch {
		if c != nil {
			if r, ok := c().(WorkflowResumeIntent); ok && r.TaskID == "w1" {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("no resume intent")
	}
}

// The panel's head and box as Claude Code 2.1.358 draws them (live,
// captures cc-2.1.358/terminal-5 workflows-*): the name, then the
// description with `1/1 agent · 1m41s · done` at the right, two cells
// from the edge like the box; models by their display names; times
// without a blank.
func TestWorkflowPanelHead(t *testing.T) {
	s := state.New()
	s.Load(state.Snapshot{Session: state.SessionInfo{ID: "ses-1"}})
	s.SetExt(state.ExtModelCatalog, []state.ModelInfo{{Provider: "anthropic", Model: "claude-opus-5-6", Display: "Opus 5.6"}})
	at := now.Add(-101 * 1e9)
	run := state.Workflow{TaskID: "w1", RunID: "wf_1", Name: "ztuwf", Description: "a terminal workflow", Status: "running", StartedAt: at,
		Phases:   []state.WorkflowPhase{{Title: "One"}, {Title: "Two"}},
		Progress: []state.WorkflowRow{{Type: "workflow_agent", Index: 1, Label: "first", PhaseTitle: "One", AgentID: "ag-1", State: "progress", QueuedAt: at.UnixMilli(), StartedAt: at.Add(1e9).UnixMilli(), Model: "claude-opus-5-6"}}}
	s.SeedWorkflows([]state.Workflow{run})
	e := env(s)
	rows := func() []string { return strings.Split(plain(NewWorkflows().View(e, 120, 40)), "\n") }
	got := rows()
	if got[1] != "  ztuwf" || got[2] != "  a terminal workflow"+strings.Repeat(" ", 118-21-17)+"0/1 agent · 1m41s" ||
		!strings.HasPrefix(got[4], "  ╭ Phases ") || len([]rune(got[4])) != 118 || !strings.Contains(got[5], "● first        Opus 5.6 ") || !strings.HasSuffix(got[5], " 1m40s │") {
		t.Errorf("running:\n%s", strings.Join(got[:7], "\n"))
	}
	end := now
	run.Status, run.EndedAt, run.AgentCount = "completed", &end, 1
	run.Progress[0].State, run.Progress[0].DurationMs, run.Progress[0].Tokens = "done", 100000, 101
	s.SeedWorkflows([]state.Workflow{run})
	if got := rows(); got[2] != "  a terminal workflow"+strings.Repeat(" ", 118-21-24)+"1/1 agent · 1m41s · done" || !strings.Contains(got[5], "✔ first        Opus 5.6 · 101 tokens") {
		t.Errorf("done:\n%s", strings.Join(got[:7], "\n"))
	}
	// Opened from the Background dialog, esc goes back to it.
	d := NewWorkflowsRun("w1")
	if out := plain(d.View(e, 120, 40)); !strings.Contains(out, "esc to go back") {
		t.Errorf("from the Background dialog:\n%s", out)
	}
	if _, ok := press(t, d, e, "esc").(tea.BatchMsg); !ok {
		t.Errorf("esc does not go back")
	}
}
