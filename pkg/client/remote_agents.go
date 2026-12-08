package client

import "context"

// RemoteAgentStartParams are the params of agent.remote_start (feature
// remote_agent_host; docs/protocol/agents.md "Remote agents").
type RemoteAgentStartParams struct {
	WorkspacePath  string `json:"workspace_path"`
	GitRemote      string `json:"git_remote"`
	Branch         string `json:"branch"`
	Commit         string `json:"commit"`
	Name           string `json:"name,omitempty"`
	Prompt         string `json:"prompt"`
	Model          string `json:"model,omitempty"`
	Effort         string `json:"effort,omitempty"`
	PermissionMode string `json:"permission_mode,omitempty"`
	IdempotencyKey string `json:"idempotency_key,omitempty"`
}

// RemoteAgentStarted is the result of agent.remote_start.
type RemoteAgentStarted struct {
	SessionID    string `json:"session_id"`
	TurnID       string `json:"turn_id"`
	WorktreePath string `json:"worktree_path"`
	Branch       string `json:"branch"`
	Base         string `json:"base"`
	Model        string `json:"model,omitempty"`
}

// RemoteAgentStart asks the daemon to make a remote agent's worktree
// from a pushed branch and start its session.
func (c *Client) RemoteAgentStart(ctx context.Context, p RemoteAgentStartParams) (*RemoteAgentStarted, error) {
	var out RemoteAgentStarted
	if err := c.Do(ctx, "agent.remote_start", p, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RemoteAgentFinished is the result of agent.remote_finish.
type RemoteAgentFinished struct {
	Branch    string `json:"branch"`
	Head      string `json:"head"`
	Committed bool   `json:"committed"`
	Commits   int    `json:"commits"`
	Pushed    bool   `json:"pushed"`
	Removed   bool   `json:"removed"`
}

// RemoteAgentFinish asks the daemon to commit what a remote agent left
// and push its branch (removing the worktree after the push when
// removeWorktree is set).
func (c *Client) RemoteAgentFinish(ctx context.Context, sessionID string, removeWorktree bool) (*RemoteAgentFinished, error) {
	var out RemoteAgentFinished
	if err := c.Do(ctx, "agent.remote_finish", map[string]any{"session_id": sessionID, "remove_worktree": removeWorktree}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
