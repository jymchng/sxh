package server

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/design"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

// DesignSync's local store (docs/protocol/cloudtools.md): the projects a
// session's DesignSync reads and writes.
func init() {
	RegisterRoutes("design", designRoutes)
	RegisterFeatures(FeatureDesignSync)
}

// FeatureDesignSync advertises design.project.list and the DesignSync
// tool on a local store.
const FeatureDesignSync = "design_sync_local"

func designRoutes(s *Server) []RouteSpec {
	return []RouteSpec{
		{Method: methods.DesignProjectList, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			if p.SessionID == "" {
				return nil, jsonrpc.InvalidParams("session_id is required")
			}
			dm := application.DesignOf(s.App())
			if dm == nil {
				return nil, jsonrpc.Unavailable("DesignSync is not loaded")
			}
			ps, dir, err := dm.Projects(ctx, p.SessionID)
			if err != nil {
				return nil, jsonrpc.InternalError(err.Error())
			}
			if ps == nil {
				ps = []*design.Project{}
			}
			return map[string]any{"enabled": dir != "", "dir": dir, "projects": ps}, nil
		}},
	}
}
