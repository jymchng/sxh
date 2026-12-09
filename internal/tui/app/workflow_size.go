package app

import (
	"math"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/statusline"
)

// The large workflow warning (Claude Code 2.1.337, bundle `SQ`, `$Te`):
// a running dynamic workflow that schedules more agents than the cap,
// or whose tokens (spent, or projected from the average per started
// agent) pass the token cap, shows `Large workflow · /workflows to
// stop`. Claude Code draws it in the workflow's footer row, and as a
// pinned warning notice of medium priority where those rows are not
// drawn; sxh draws no workflow rows in the footer (the pill and
// /workflows show the runs), so the notice is the place. A run that was
// warned once stays warned until it ends. Ultracode turns the warning
// off.

// Claude Code's defaults (`rPo`, `sPo`, `iPo`) and the agent caps of the
// workflowSizeGuideline values (`t={small:5,medium:10,large:50}`).
const (
	workflowWarnAgents      = 25
	workflowWarnTokens      = 1500000
	workflowTokensPerAgent  = 70000
	workflowSizeWarningText = statusline.LargeWorkflowText
)

var workflowGuidelineAgents = map[string]int{"small": 5, "medium": 10, "large": 50}

// positiveEnv is Claude Code's FZ over a numeric variable: a finite
// number above zero, else unset.
func positiveEnv(getenv func(string) string, name string) (float64, bool) {
	for _, n := range envx.Names(name) {
		if v, err := strconv.ParseFloat(strings.TrimSpace(getenv(n)), 64); err == nil && v > 0 && !math.IsInf(v, 0) && !math.IsNaN(v) {
			return v, true
		}
	}
	return 0, false
}

// workflowIsLarge is Claude Code's SQ: scheduled agents of the run,
// those that started, the tokens spent so far, the configured size
// guideline ("" when none is set) and the environment.
func workflowIsLarge(scheduled, started int, tokens int64, ultracode bool, guideline string, getenv func(string) string) bool {
	if ultracode {
		return false
	}
	agentCap := float64(workflowWarnAgents)
	if n, ok := workflowGuidelineAgents[guideline]; ok {
		agentCap = float64(n)
	}
	if v, ok := positiveEnv(getenv, "CLAUDE_CODE_WORKFLOW_SIZE_WARNING_AGENTS"); ok {
		agentCap = v
	}
	tokenCap := float64(workflowWarnTokens)
	if v, ok := positiveEnv(getenv, "CLAUDE_CODE_WORKFLOW_SIZE_WARNING_TOKENS"); ok {
		tokenCap = v
	}
	perAgent := float64(workflowTokensPerAgent)
	if started > 0 {
		perAgent = float64(tokens) / float64(started)
	}
	projected := math.Max(float64(tokens), math.Round(perAgent*float64(scheduled)))
	return float64(scheduled) > agentCap || float64(tokens) > tokenCap || projected > tokenCap
}

// workflowProgress is Claude Code's ZXt: the agents a run schedules (the
// declared count or the rows seen, whichever is larger) and those that
// started (done, failed, or running with a start time, no queue time or
// tokens: its G1o).
func workflowProgress(w *state.Workflow) (scheduled, started int) {
	rows := 0
	for _, r := range w.Progress {
		if r.Type != "workflow_agent" {
			continue
		}
		rows++
		switch r.State {
		case "done", "error":
			started++
		case "start", "progress":
			if r.StartedAt != 0 || r.QueuedAt == 0 || r.Tokens > 0 {
				started++
			}
		}
	}
	return max(w.AgentCount, rows), started
}

// workflowGuideline is the configured workflowSizeGuideline: the
// settings key (managed settings set it), else the global file's; ""
// when neither is set (Claude Code's m9o).
func (m *Model) workflowGuideline() string {
	if v := m.prefs.String(prefs.U("workflowSizeGuideline")); v != "" {
		return v
	}
	if m.prefs.IsSet(prefs.WorkflowSize) {
		return m.prefs.String(prefs.WorkflowSize)
	}
	return ""
}

type workflowWarnState struct {
	// warned are the running runs that were warned (sticky until they
	// end, as Claude Code's set of warned task ids).
	warned map[string]bool
}

// largeWorkflow reports a running workflow of the session that is, or
// was, over a cap.
func (m *Model) largeWorkflow() bool {
	st := feature[workflowWarnState](m, "workflows.size")
	if st.warned == nil {
		st.warned = map[string]bool{}
	}
	live := map[string]bool{}
	large := false
	ultra, guideline := m.ultracodeOn(), m.workflowGuideline()
	getenv := func(k string) string {
		v, _ := m.getenv(k)
		return v
	}
	for _, w := range m.s.Workflows() {
		if !w.Running() {
			continue
		}
		live[w.TaskID] = true
		if !st.warned[w.TaskID] {
			scheduled, started := workflowProgress(w)
			if !workflowIsLarge(scheduled, started, w.Tokens, ultra, guideline, getenv) {
				continue
			}
			st.warned[w.TaskID] = true
		}
		large = true
	}
	for id := range st.warned {
		if !live[id] {
			delete(st.warned, id)
		}
	}
	return large
}

func init() {
	RegisterStatusValue(statusline.ValLargeWorkflow, func(m *Model) string {
		if m.largeWorkflow() {
			return "1"
		}
		return ""
	})
}
