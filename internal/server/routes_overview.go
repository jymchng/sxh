package server

// session.overview (BE-E2, hub data). Contract: docs/protocol/agents.md
// §3.5.

import (
	"context"
	"encoding/json"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

func init() {
	RegisterRoutes("overview", overviewRoutes)
	RegisterFeatures("session_overview", "session_stall", "overview_session_ids")
}

func overviewRoutes(s *Server) []RouteSpec {
	return []RouteSpec{
		{Method: methods.SessionOverview, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				WorkspacePath   string `json:"workspace_path"`
				IncludeArchived bool   `json:"include_archived"`
				// SessionIDs keeps only these sessions in the answer
				// (feature overview_session_ids).
				SessionIDs []string `json:"session_ids"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			m, rerr := agentsModule(s)
			if rerr != nil {
				return nil, rerr
			}
			live := map[string]bool{}
			for _, id := range s.hub.Clients() {
				live[id] = true
			}
			list, err := m.Overview(ctx, application.OverviewOptions{WorkspacePath: p.WorkspacePath, IncludeArchived: p.IncludeArchived, SessionIDs: p.SessionIDs,
				Connected: func(id string) bool { return live[id] }})
			if err != nil {
				return nil, agentsErr(err)
			}
			return map[string]any{"sessions": list, "generated_at": time.Now().UTC()}, nil
		}},
	}
}
