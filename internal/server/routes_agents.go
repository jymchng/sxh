package server

// Routes of the agents module (BE-E2): subagent tree, cancellation and
// agent definitions. Contract: docs/protocol/agents.md.

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

func init() {
	RegisterRoutes("agents", agentRoutes)
	RegisterFeatures("subagents", "background_agents", "agent_definitions", "session_tree", "hub_child_decisions", "agent_mentions",
		"subagent_waiting", "agent_tool_counts", "agent_background", "agent_foreground", "subagent_effort", "subagent_shells", "agent_fork_directive", "agent_worktree", "subagent_tool_use", "agent_cancel_all", "subagent_retry", "agent_max_budget", "agent_failure", "subagent_last_usage")
}

// agentsModule returns the loaded agents module or an unavailable error.
func agentsModule(s *Server) (*application.AgentsModule, *jsonrpc.Error) {
	m := s.App().Agents()
	if m == nil {
		return nil, jsonrpc.Unavailable("the agents module is not loaded in this daemon")
	}
	return m, nil
}

// agentsErr maps agents/messaging errors: refusals are conflicts with
// data.reason, invalid input is invalid params, the rest as core errors.
func agentsErr(err error) *jsonrpc.Error {
	if r, ok := application.AsRefusal(err); ok {
		return appErr(application.RefusalError(r))
	}
	if application.IsInvalid(err) {
		return jsonrpc.InvalidParams(err.Error())
	}
	return appErr(err)
}

func agentRoutes(s *Server) []RouteSpec {
	return []RouteSpec{
		{Method: methods.SessionTree, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			if p.SessionID == "" {
				return nil, jsonrpc.InvalidParams("session_id is required")
			}
			m, rerr := agentsModule(s)
			if rerr != nil {
				return nil, rerr
			}
			root, err := m.Tree(ctx, p.SessionID)
			if err != nil {
				return nil, agentsErr(err)
			}
			return map[string]any{"root": root}, nil
		}},
		{Method: methods.AgentCancel, Role: attachment.Controller, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			m, rerr := agentsModule(s)
			if rerr != nil {
				return nil, rerr
			}
			cancelled, status, err := m.Cancel(ctx, p.SessionID)
			if err != nil {
				return nil, agentsErr(err)
			}
			return map[string]any{"session_id": p.SessionID, "cancelled": cancelled, "status": status}, nil
		}},
		{Method: methods.AgentCancelAll, Role: attachment.Controller, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				Passive   bool   `json:"passive"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			m, rerr := agentsModule(s)
			if rerr != nil {
				return nil, rerr
			}
			out, err := m.CancelAll(ctx, p.SessionID, p.Passive)
			if err != nil {
				return nil, agentsErr(err)
			}
			return out, nil
		}},
		{Method: methods.AgentWorktree, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			if p.SessionID == "" {
				return nil, jsonrpc.InvalidParams("session_id is required")
			}
			m, rerr := agentsModule(s)
			if rerr != nil {
				return nil, rerr
			}
			out, err := m.Worktree(ctx, p.SessionID)
			if err != nil {
				return nil, agentsErr(err)
			}
			return out, nil
		}},
		{Method: methods.AgentBackground, Role: attachment.Controller, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			return agentMove(ctx, s, params, true)
		}},
		{Method: methods.AgentForeground, Role: attachment.Controller, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			return agentMove(ctx, s, params, false)
		}},
		{Method: methods.AgentFork, Role: attachment.Controller, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string                  `json:"session_id"`
				Directive string                  `json:"directive"`
				Extra     []application.ForkExtra `json:"extra_messages"`
				Origin    string                  `json:"origin"`
				// Task is /subtask's form: Claude Code's subtask naming
				// and its {started, refused} answer.
				Task string `json:"task"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			if p.Directive == "" && p.Task != "" {
				if p.SessionID == "" {
					return nil, jsonrpc.InvalidParams("session_id is required")
				}
				res, err := s.App().Subtask(ctx, p.SessionID, p.Task)
				if err != nil {
					return nil, MapError(err)
				}
				return res, nil
			}
			m, rerr := agentsModule(s)
			if rerr != nil {
				return nil, rerr
			}
			res, err := m.ForkDirective(ctx, p.SessionID, p.Directive, p.Extra)
			var fr *application.ForkRefusedError
			if errors.As(err, &fr) {
				return nil, jsonrpc.Conflict(fr.Text)
			}
			if err != nil {
				return nil, agentsErr(err)
			}
			return res, nil
		}},
		{Method: methods.AgentDefinitionsList, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			if p.SessionID == "" {
				return nil, jsonrpc.InvalidParams("session_id is required")
			}
			m, rerr := agentsModule(s)
			if rerr != nil {
				return nil, rerr
			}
			out, err := m.ListDefinitions(ctx, p.SessionID)
			if err != nil {
				return nil, agentsErr(err)
			}
			return out, nil
		}},
	}
}

// agentMove implements agent.background (background=true) and
// agent.foreground.
func agentMove(ctx context.Context, s *Server, params json.RawMessage, background bool) (any, *jsonrpc.Error) {
	var p struct {
		SessionID string `json:"session_id"`
	}
	if err := DecodeParams(params, &p); err != nil {
		return nil, err
	}
	m, rerr := agentsModule(s)
	if rerr != nil {
		return nil, rerr
	}
	clientID := ""
	if ci := connFrom(ctx); ci != nil {
		clientID = ci.ClientID()
	}
	var (
		res *application.MoveResult
		err error
	)
	if background {
		res, err = m.Background(ctx, p.SessionID, clientID)
	} else {
		res, err = m.Foreground(ctx, p.SessionID, clientID)
	}
	if err != nil {
		return nil, agentsErr(err)
	}
	return res, nil
}
