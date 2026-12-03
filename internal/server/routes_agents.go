package server

// Routes of the agents module (BE-E2): subagent tree, cancellation and
// agent definitions. Contract: docs/protocol/agents.md.

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

func init() {
	RegisterRoutes("agents", agentRoutes)
	RegisterFeatures("subagents", "background_agents", "agent_definitions", "session_tree", "hub_child_decisions", "agent_mentions", "agent_background")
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
		{Method: methods.AgentBackground, Role: attachment.Controller, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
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
			moved, status, err := m.Background(ctx, p.SessionID)
			if err != nil {
				return nil, agentsErr(err)
			}
			return map[string]any{"session_id": p.SessionID, "backgrounded": moved, "status": status}, nil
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
