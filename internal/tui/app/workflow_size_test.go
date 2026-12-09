package app

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// Claude Code 2.1.337's SQ: more scheduled agents than the cap (25, or
// the size guideline's 5/10/50, or the env value), or tokens spent or
// projected above 1.5M (or the env value); never with ultracode.
func TestWorkflowIsLarge(t *testing.T) {
	none := func(string) string { return "" }
	env := func(kv map[string]string) func(string) string { return func(k string) string { return kv[k] } }
	for _, tc := range []struct {
		name               string
		scheduled, started int
		tokens             int64
		ultra              bool
		guideline          string
		getenv             func(string) string
		want               bool
	}{
		{"25 started agents is the cap", 25, 25, 100, false, "", none, false},
		{"21 unstarted agents project 1.47M", 21, 0, 0, false, "", none, false},
		{"22 unstarted agents project 1.54M", 22, 0, 0, false, "", none, true},
		{"26 agents", 26, 26, 100, false, "", none, true},
		{"medium guideline: 11 agents", 11, 11, 100, false, "medium", none, true},
		{"medium guideline: 10 agents", 10, 10, 100, false, "medium", none, false},
		{"small guideline: 6 agents", 6, 6, 100, false, "small", none, true},
		{"large guideline: 50 agents", 50, 50, 100, false, "large", none, false},
		{"unrestricted keeps 25", 26, 26, 100, false, "unrestricted", none, true},
		{"tokens spent", 2, 2, 1500001, false, "", none, true},
		{"tokens at the cap", 2, 2, 1500000, false, "", none, false},
		{"projected: 4 of 20 started at 100k each", 20, 4, 400000, false, "", none, true},
		{"projected below", 20, 4, 200000, false, "", none, false},
		{"ultracode", 100, 100, 9000000, true, "", none, false},
		{"env agents wins over the guideline", 11, 11, 100, false, "medium", env(map[string]string{"CLAUDE_CODE_WORKFLOW_SIZE_WARNING_AGENTS": "40"}), false},
		{"SXH env agents", 5, 5, 100, false, "", env(map[string]string{"SXH_WORKFLOW_SIZE_WARNING_AGENTS": "4"}), true},
		{"env tokens", 2, 2, 5000, false, "", env(map[string]string{"CLAUDE_CODE_WORKFLOW_SIZE_WARNING_TOKENS": "4000"}), true},
		{"a bad env value is ignored", 26, 26, 100, false, "", env(map[string]string{"CLAUDE_CODE_WORKFLOW_SIZE_WARNING_AGENTS": "-3"}), true},
	} {
		if got := workflowIsLarge(tc.scheduled, tc.started, tc.tokens, tc.ultra, tc.guideline, tc.getenv); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

// The notice shows on the notifications row while a large run runs,
// stays once the run was warned, and leaves when the run ends.
func TestLargeWorkflowNotice(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	const text = "Large workflow · /workflows to stop"
	rows := make([]state.WorkflowRow, 0, 30)
	for i := 0; i < 30; i++ {
		rows = append(rows, state.WorkflowRow{Type: "workflow_agent", Index: i, State: "start", StartedAt: 1, Tokens: 10})
	}
	small := state.Workflow{TaskID: "w-1", RunID: "r-1", Status: "running", StartedAt: time.Now(), AgentCount: 3, Progress: rows[:3]}
	f.m.s.SeedWorkflows([]state.Workflow{small})
	if strings.Contains(f.screen(), text) {
		t.Fatalf("a small run is warned:\n%s", f.screen())
	}
	big := small
	big.AgentCount, big.Progress = 30, rows
	f.m.s.SeedWorkflows([]state.Workflow{big})
	if !strings.Contains(f.screen(), text) {
		t.Fatalf("no warning for 30 agents:\n%s", f.screen())
	}
	// Warned once, warned until the end (a raised guideline changes nothing).
	f.m.prefs = f.m.prefs.With(prefs.WorkflowSize, "large")
	if !strings.Contains(f.screen(), text) {
		t.Fatalf("the warning left a warned run:\n%s", f.screen())
	}
	done := big
	done.Status = "completed"
	f.m.s.SeedWorkflows([]state.Workflow{done})
	if strings.Contains(f.screen(), text) {
		t.Fatalf("the warning outlived the run:\n%s", f.screen())
	}
}
