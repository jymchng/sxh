package server

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

// agent.fork: the TUI's /subtask (docs/protocol/agents.md).

func init() {
	RegisterRoutes("agent_fork", agentForkRoutes)
	RegisterFeatures("agent_fork")
}

func agentForkRoutes(s *Server) []RouteSpec {
	app := s.App()
	return []RouteSpec{
		// Starting a subagent is starting work: the role that submits.
		{Method: methods.AgentFork, Role: attachment.Controller, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				Task      string `json:"task"`
			}
			if rerr := DecodeParams(params, &p); rerr != nil {
				return nil, rerr
			}
			if p.SessionID == "" {
				return nil, jsonrpc.InvalidParams("session_id is required")
			}
			res, err := app.Subtask(ctx, p.SessionID, p.Task)
			if err != nil {
				return nil, MapError(err)
			}
			return res, nil
		}},
	}
}
