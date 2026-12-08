package server

// Routes of remote agents (REMOTE-07..09): the host side of the Agent
// tool's isolation "remote". Contract: docs/protocol/agents.md "Remote
// agents".

import (
	"context"
	"encoding/json"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

// Features of remote agents.
const (
	// FeatureRemoteAgentHost: agent.remote_start and agent.remote_finish
	// (this daemon runs agents for another daemon).
	FeatureRemoteAgentHost = "remote_agent_host"
	// FeatureRemoteAgents: the Agent tool's isolation "remote" runs the
	// agent on a configured remote daemon (remotes in the configuration),
	// and the subagent events carry isolation "remote".
	FeatureRemoteAgents = "remote_agents"
	// FeatureAgentModelAliases: the Agent tool's model is Claude Code's
	// enum, mapped onto the session's provider.
	FeatureAgentModelAliases = "agent_model_aliases"
	// FeatureRemoteApprovals: a remote agent's permission prompts are
	// relayed to the local session (requested_by "remote_agent"), and
	// permission.requested carries escalated.
	FeatureRemoteApprovals = "remote_approvals"
	// FeatureSubagentNoSmallModels: agents.subagent_no_small_models
	// (CLAUDE_CODE_SUBAGENT_NO_SMALL_MODELS).
	FeatureSubagentNoSmallModels = "subagent_no_small_models"
)

func init() {
	RegisterRoutes("remote_agents", remoteAgentRoutes)
	RegisterFeatures(FeatureRemoteAgentHost, FeatureRemoteAgents, FeatureAgentModelAliases, FeatureRemoteApprovals, FeatureSubagentNoSmallModels)
}

// remoteGitTimeout bounds a handler that runs networked git commands.
const remoteGitTimeout = 8 * time.Minute

func remoteAgentRoutes(s *Server) []RouteSpec {
	ctl := attachment.Controller
	return []RouteSpec{
		{Method: methods.AgentRemoteStart, Transport: ctl, Concurrent: true, Timeout: remoteGitTimeout, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				WorkspacePath  string `json:"workspace_path"`
				GitRemote      string `json:"git_remote"`
				Branch         string `json:"branch"`
				Commit         string `json:"commit"`
				Name           string `json:"name"`
				Prompt         string `json:"prompt"`
				Model          string `json:"model"`
				Effort         string `json:"effort"`
				PermissionMode string `json:"permission_mode"`
				IdempotencyKey string `json:"idempotency_key"`
			}
			if rerr := DecodeParams(params, &p); rerr != nil {
				return nil, rerr
			}
			out, err := s.App().RemoteAgentStart(ctx, application.RemoteAgentStartOptions{
				WorkspacePath: p.WorkspacePath, GitRemote: p.GitRemote, Branch: p.Branch, Commit: p.Commit,
				Name: p.Name, Prompt: p.Prompt, Model: p.Model, Effort: p.Effort, PermissionMode: p.PermissionMode,
				IdempotencyKey: p.IdempotencyKey,
			})
			if err != nil {
				return nil, MapError(err)
			}
			return out, nil
		}},
		{Method: methods.AgentRemoteFinish, Transport: ctl, Concurrent: true, Timeout: remoteGitTimeout, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID      string `json:"session_id"`
				RemoveWorktree bool   `json:"remove_worktree"`
			}
			if rerr := sessionIDParam(params, &p); rerr != nil {
				return nil, rerr
			}
			out, err := s.App().RemoteAgentFinish(ctx, p.SessionID, p.RemoveWorktree)
			if err != nil {
				return nil, MapError(err)
			}
			return out, nil
		}},
	}
}
