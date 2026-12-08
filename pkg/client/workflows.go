package client

import (
	"context"
	"encoding/json"
	"time"
)

// WorkflowPhase is a phase a workflow script declares in its meta.
type WorkflowPhase struct {
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"`
	Model  string `json:"model,omitempty"`
}

// WorkflowRow is one progress row of a workflow run: a workflow_agent,
// workflow_phase or workflow_log row (Claude Code's workflowProgress).
type WorkflowRow struct {
	Type              string `json:"type"`
	Index             int    `json:"index,omitempty"`
	Label             string `json:"label,omitempty"`
	PhaseIndex        int    `json:"phaseIndex,omitempty"`
	PhaseTitle        string `json:"phaseTitle,omitempty"`
	AgentID           string `json:"agentId,omitempty"`
	AgentType         string `json:"agentType,omitempty"`
	Isolation         string `json:"isolation,omitempty"`
	Model             string `json:"model,omitempty"`
	State             string `json:"state,omitempty"`
	StartedAt         int64  `json:"startedAt,omitempty"`
	QueuedAt          int64  `json:"queuedAt,omitempty"`
	Attempt           int    `json:"attempt,omitempty"`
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

// Workflow is a workflow run (a local_workflow task).
type Workflow struct {
	TaskID        string          `json:"task_id"`
	RunID         string          `json:"run_id"`
	SessionID     string          `json:"session_id"`
	TurnID        string          `json:"turn_id,omitempty"`
	CallID        string          `json:"call_id,omitempty"`
	Name          string          `json:"name"`
	Description   string          `json:"description"`
	Phases        []WorkflowPhase `json:"phases,omitempty"`
	Status        string          `json:"status"` // running | completed | failed | killed | paused
	StartedAt     time.Time       `json:"started_at"`
	EndedAt       *time.Time      `json:"ended_at,omitempty"`
	ScriptPath    string          `json:"script_path,omitempty"`
	TranscriptDir string          `json:"transcript_dir,omitempty"`
	OutputFile    string          `json:"output_file,omitempty"`
	Args          json.RawMessage `json:"args,omitempty"`
	Result        json.RawMessage `json:"result,omitempty"`
	Error         string          `json:"error,omitempty"`
	AgentCount    int             `json:"agent_count"`
	Tokens        int64           `json:"tokens"`
	ToolCalls     int             `json:"tool_calls"`
	DurationMs    int64           `json:"duration_ms,omitempty"`
	Logs          []string        `json:"logs,omitempty"`
	Progress      []WorkflowRow   `json:"progress"`
	Script        string          `json:"script,omitempty"`
	DefaultModel  string          `json:"default_model,omitempty"`
	Resumed       bool            `json:"resumed,omitempty"`
}

// NamedWorkflow is a saved or built-in workflow.
type NamedWorkflow struct {
	Name           string          `json:"name"`
	Description    string          `json:"description"`
	WhenToUse      string          `json:"when_to_use,omitempty"`
	Phases         []WorkflowPhase `json:"phases,omitempty"`
	Source         string          `json:"source"` // built-in | userSettings | projectSettings
	FilePath       string          `json:"file_path,omitempty"`
	ModelInvocable bool            `json:"model_invocable"`
}

// WorkflowList lists a session's workflow runs, newest first.
func (c *Client) WorkflowList(ctx context.Context, sessionID string) ([]Workflow, error) {
	var out struct {
		Workflows []Workflow `json:"workflows"`
	}
	err := c.Do(ctx, "workflow.list", map[string]any{"session_id": sessionID}, &out)
	return out.Workflows, err
}

// WorkflowGet returns a workflow run with its script.
func (c *Client) WorkflowGet(ctx context.Context, taskID string) (*Workflow, error) {
	var out struct {
		Workflow Workflow `json:"workflow"`
	}
	if err := c.Do(ctx, "workflow.get", map[string]any{"task_id": taskID}, &out); err != nil {
		return nil, err
	}
	return &out.Workflow, nil
}

// WorkflowStop stops a running workflow (controller).
func (c *Client) WorkflowStop(ctx context.Context, taskID string) (stopped bool, err error) {
	var out struct {
		Stopped bool `json:"stopped"`
	}
	err = c.Do(ctx, "workflow.stop", map[string]any{"task_id": taskID}, &out)
	return out.Stopped, err
}

// WorkflowNamed lists a session's saved and built-in workflows.
func (c *Client) WorkflowNamed(ctx context.Context, sessionID string) ([]NamedWorkflow, error) {
	var out struct {
		Workflows []NamedWorkflow `json:"workflows"`
	}
	err := c.Do(ctx, "workflow.named", map[string]any{"session_id": sessionID}, &out)
	return out.Workflows, err
}

// WorkflowSave saves a run's script as a named workflow (scope
// "project" or "user"); without overwrite an existing file is a
// conflict.
func (c *Client) WorkflowSave(ctx context.Context, taskID, name, scope string, overwrite bool) (savedName, path string, err error) {
	var out struct {
		Name string `json:"name"`
		Path string `json:"path"`
	}
	err = c.Do(ctx, "workflow.save", map[string]any{"task_id": taskID, "name": name, "scope": scope, "overwrite": overwrite}, &out)
	return out.Name, out.Path, err
}

// WorkflowPause pauses a running workflow (feature workflow_controls).
func (c *Client) WorkflowPause(ctx context.Context, taskID string) (paused bool, err error) {
	var out struct {
		Paused bool `json:"paused"`
	}
	err = c.Do(ctx, "workflow.pause", map[string]any{"task_id": taskID}, &out)
	return out.Paused, err
}

// WorkflowResume has the model resume a paused workflow.
func (c *Client) WorkflowResume(ctx context.Context, taskID string) error {
	return c.Do(ctx, "workflow.resume", map[string]any{"task_id": taskID}, nil)
}

// WorkflowAgentSkip skips a running agent of a workflow: its agent()
// call returns null.
func (c *Client) WorkflowAgentSkip(ctx context.Context, taskID, agentID string) (bool, error) {
	var out struct {
		Skipped bool `json:"skipped"`
	}
	err := c.Do(ctx, "workflow.agent.skip", map[string]any{"task_id": taskID, "agent_id": agentID}, &out)
	return out.Skipped, err
}

// WorkflowAgentRetry restarts a running agent of a workflow.
func (c *Client) WorkflowAgentRetry(ctx context.Context, taskID, agentID string) (bool, error) {
	var out struct {
		Retried bool `json:"retried"`
	}
	err := c.Do(ctx, "workflow.agent.retry", map[string]any{"task_id": taskID, "agent_id": agentID}, &out)
	return out.Retried, err
}
