package server

// Routes of agent teams (AGENT-16, MSG-22). Contract:
// docs/protocol/agents.md "Agent teams".

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

func init() {
	RegisterRoutes("teams", teamRoutes)
	// application.FeatureTeamPlanApproval, FeatureTeammateMode,
	// FeatureTeamPlanWait, FeatureTeammateLeft
	RegisterFeatures("agent_teams", "team_plan_approval", "teammate_mode_follow", "team_plan_wait", "teammate_left")
}

func teamRoutes(s *Server) []RouteSpec {
	return []RouteSpec{
		{Method: methods.TeamGet, Role: attachment.Observer, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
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
			sess, err := s.App().SessionGet(ctx, p.SessionID)
			if err != nil {
				return nil, appErr(err)
			}
			if !m.TeamsOn(ctx, sess) {
				return map[string]any{"session_id": p.SessionID, "enabled": false}, nil
			}
			cfg, name, err := m.TeamOf(ctx, p.SessionID)
			if err != nil {
				return map[string]any{"session_id": p.SessionID, "enabled": true}, nil
			}
			return map[string]any{"session_id": p.SessionID, "enabled": true, "team_name": cfg.Name, "member": name, "team": cfg}, nil
		}},
	}
}
