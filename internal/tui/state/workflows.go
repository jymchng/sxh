package state

import (
	"encoding/json"
	"sort"
	"time"
)

// Dynamic workflows (Claude Code's Workflow tool, local_workflow tasks):
// the mirror of a session's runs, from workflow.list on attach and the
// workflow.started, workflow.progress and workflow.ended events.

// WorkflowPhase is a phase a script's meta declares.
type WorkflowPhase struct {
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"`
	Model  string `json:"model,omitempty"`
}

// WorkflowRow is a progress row: workflow_agent, workflow_phase or
// workflow_log.
type WorkflowRow struct {
	Type       string `json:"type"`
	Index      int    `json:"index,omitempty"`
	Label      string `json:"label,omitempty"`
	PhaseIndex int    `json:"phaseIndex,omitempty"`
	PhaseTitle string `json:"phaseTitle,omitempty"`
	AgentID    string `json:"agentId,omitempty"`
	AgentType  string `json:"agentType,omitempty"`
	Isolation  string `json:"isolation,omitempty"`
	Model      string `json:"model,omitempty"`
	State      string `json:"state,omitempty"`
	StartedAt  int64  `json:"startedAt,omitempty"`
	QueuedAt   int64  `json:"queuedAt,omitempty"`
	Attempt    int    `json:"attempt,omitempty"`
	// LastAttemptReason is why the agent was restarted ("user-retry").
	LastAttemptReason string `json:"lastAttemptReason,omitempty"`
	LastToolName      string `json:"lastToolName,omitempty"`
	LastToolSummary   string `json:"lastToolSummary,omitempty"`
	PromptPreview     string `json:"promptPreview,omitempty"`
	PromptFramed      bool   `json:"promptFramed,omitempty"`
	LastProgressAt    int64  `json:"lastProgressAt,omitempty"`
	Tokens            int64  `json:"tokens,omitempty"`
	ToolCalls         int    `json:"toolCalls,omitempty"`
	DurationMs        int64  `json:"durationMs,omitempty"`
	ResultPreview     string `json:"resultPreview,omitempty"`
	Cached            bool   `json:"cached,omitempty"`
	Skipped           bool   `json:"skipped,omitempty"`
	Blocked           bool   `json:"blocked,omitempty"`
	Error             string `json:"error,omitempty"`
	Title             string `json:"title,omitempty"`
	Kind              string `json:"kind,omitempty"`
	Message           string `json:"message,omitempty"`
}

// Workflow is one run.
type Workflow struct {
	TaskID        string          `json:"task_id"`
	RunID         string          `json:"run_id"`
	CallID        string          `json:"call_id,omitempty"`
	Name          string          `json:"name"`
	Description   string          `json:"description"`
	Phases        []WorkflowPhase `json:"phases,omitempty"`
	Status        string          `json:"status"`
	StartedAt     time.Time       `json:"started_at"`
	EndedAt       *time.Time      `json:"ended_at,omitempty"`
	ScriptPath    string          `json:"script_path,omitempty"`
	TranscriptDir string          `json:"transcript_dir,omitempty"`
	OutputFile    string          `json:"output_file,omitempty"`
	Result        json.RawMessage `json:"result,omitempty"`
	Error         string          `json:"error,omitempty"`
	AgentCount    int             `json:"agent_count"`
	Tokens        int64           `json:"tokens"`
	ToolCalls     int             `json:"tool_calls"`
	DurationMs    int64           `json:"duration_ms,omitempty"`
	Progress      []WorkflowRow   `json:"progress"`
	DefaultModel  string          `json:"default_model,omitempty"`
}

// Running reports a run still in progress.
func (w *Workflow) Running() bool { return w.Status == "" || w.Status == "running" }

// Agents are the run's agent rows, by index.
func (w *Workflow) Agents() []WorkflowRow {
	var out []WorkflowRow
	for _, r := range w.Progress {
		if r.Type == "workflow_agent" {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Index < out[j].Index })
	return out
}

// Elapsed is the run's duration so far (at now while running).
func (w *Workflow) Elapsed(now time.Time) time.Duration {
	if w.EndedAt != nil {
		return w.EndedAt.Sub(w.StartedAt)
	}
	if w.DurationMs > 0 && !w.Running() {
		return time.Duration(w.DurationMs) * time.Millisecond
	}
	if w.StartedAt.IsZero() {
		return 0
	}
	return max(now.Sub(w.StartedAt), 0)
}

func (w *Workflow) put(r WorkflowRow) {
	if r.Type == "workflow_agent" {
		for i := range w.Progress {
			if w.Progress[i].Type == "workflow_agent" && w.Progress[i].Index == r.Index {
				w.Progress[i] = r
				w.sum()
				return
			}
		}
	}
	w.Progress = append(w.Progress, r)
	w.sum()
}

func (w *Workflow) sum() {
	var tok int64
	calls, n := 0, 0
	for _, r := range w.Progress {
		if r.Type == "workflow_agent" {
			tok += r.Tokens
			calls += r.ToolCalls
			n++
		}
	}
	w.Tokens, w.ToolCalls = tok, calls
	if n > w.AgentCount {
		w.AgentCount = n
	}
}

// workflowsKey is the Ext key of the mirror.
const workflowsKey = "workflows"

type workflowStore struct {
	runs map[string]*Workflow
	// early: the rows of runs whose workflow.started has not come yet.
	// The rows are ephemeral and can overtake that durable event.
	early map[string][]WorkflowRow
}

func (s *Session) wfStore() *workflowStore {
	st, _ := s.Ext(workflowsKey).(*workflowStore)
	if st == nil {
		st = &workflowStore{runs: map[string]*Workflow{}}
		s.SetExt(workflowsKey, st)
	}
	return st
}

// Workflows lists the session's runs, newest first.
func (s *Session) Workflows() []*Workflow {
	st := s.wfStore()
	out := make([]*Workflow, 0, len(st.runs))
	for _, w := range st.runs {
		out = append(out, w)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].StartedAt.Equal(out[j].StartedAt) {
			return out[i].StartedAt.After(out[j].StartedAt)
		}
		return out[i].TaskID < out[j].TaskID
	})
	return out
}

// Workflow returns one run (nil when unknown).
func (s *Session) Workflow(taskID string) *Workflow { return s.wfStore().runs[taskID] }

// WorkflowForCall returns the run a Workflow tool call launched.
func (s *Session) WorkflowForCall(callID string) *Workflow {
	if callID == "" {
		return nil
	}
	for _, w := range s.wfStore().runs {
		if w.CallID == callID {
			return w
		}
	}
	return nil
}

// RunningWorkflows counts the runs in progress.
func (s *Session) RunningWorkflows() int {
	n := 0
	for _, w := range s.wfStore().runs {
		if w.Running() {
			n++
		}
	}
	return n
}

// SeedWorkflows loads workflow.list results.
func (s *Session) SeedWorkflows(list []Workflow) {
	st := s.wfStore()
	for i := range list {
		w := list[i]
		if w.TaskID == "" {
			continue
		}
		st.runs[w.TaskID] = &w
		s.Touch(s.ToolCallItem(w.CallID))
	}
	s.nextRev()
}

func (s *Session) wfChanged(w *Workflow) Change {
	ch := Change{Workers: true}
	if it := s.ToolCallItem(w.CallID); it != nil {
		s.Touch(it)
		ch.Items = append(ch.Items, it.ID)
	}
	return ch
}

func init() {
	Register("workflow.started", func(s *Session, e Event) Change {
		var w Workflow
		if e.Decode(&w) != nil || w.TaskID == "" {
			return Change{}
		}
		st := s.wfStore()
		if old := st.runs[w.TaskID]; old != nil {
			w.Progress = old.Progress
		}
		for _, row := range st.early[w.TaskID] {
			w.put(row)
		}
		delete(st.early, w.TaskID)
		if w.Status == "" {
			w.Status = "running"
		}
		st.runs[w.TaskID] = &w
		return s.wfChanged(&w)
	})
	Register("workflow.progress", func(s *Session, e Event) Change {
		var p struct {
			TaskID string      `json:"task_id"`
			Row    WorkflowRow `json:"row"`
		}
		if e.Decode(&p) != nil {
			return Change{}
		}
		st := s.wfStore()
		w := st.runs[p.TaskID]
		if w == nil {
			if st.early == nil {
				st.early = map[string][]WorkflowRow{}
			}
			if len(st.early[p.TaskID]) < 64 {
				st.early[p.TaskID] = append(st.early[p.TaskID], p.Row)
			}
			return Change{}
		}
		w.put(p.Row)
		return s.wfChanged(w)
	})
	Register("workflow.ended", func(s *Session, e Event) Change {
		var p struct {
			TaskID     string          `json:"task_id"`
			Status     string          `json:"status"`
			Result     json.RawMessage `json:"result"`
			Error      string          `json:"error"`
			AgentCount int             `json:"agent_count"`
			Tokens     int64           `json:"tokens"`
			ToolCalls  int             `json:"tool_calls"`
			DurationMs int64           `json:"duration_ms"`
		}
		if e.Decode(&p) != nil {
			return Change{}
		}
		w := s.wfStore().runs[p.TaskID]
		if w == nil {
			return Change{}
		}
		w.Status, w.Result, w.Error, w.AgentCount = p.Status, p.Result, p.Error, p.AgentCount
		w.Tokens, w.ToolCalls, w.DurationMs = p.Tokens, p.ToolCalls, p.DurationMs
		end := w.StartedAt.Add(time.Duration(p.DurationMs) * time.Millisecond)
		if p.DurationMs == 0 {
			end = e.Received
		}
		w.EndedAt = &end
		for i := range w.Progress {
			if w.Progress[i].Type == "workflow_agent" && (w.Progress[i].State == "start" || w.Progress[i].State == "progress") {
				w.Progress[i].State = "error"
			}
		}
		return s.wfChanged(w)
	})
	RegisterLoadHook(func(s *Session, _ Snapshot) { s.SetExt(workflowsKey, nil) })
}
