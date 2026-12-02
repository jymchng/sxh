package server

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

// session.snapshot (BE-B, D24): the state a reattaching client paints
// before subscribing from the returned cursor. See
// docs/protocol/history.md §7.

func init() {
	RegisterRoutes("snapshot", snapshotRoutes)
	RegisterFeatures("session_snapshot")
}

func snapshotRoutes(s *Server) []RouteSpec {
	return []RouteSpec{
		{Method: methods.SessionSnapshot, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			p, e := sessionParams(params)
			if e != nil {
				return nil, e
			}
			m, e := historyModule(s)
			if e != nil {
				return nil, e
			}
			out, err := m.Snapshot(ctx, p.SessionID)
			if err != nil {
				return nil, historyErr(err)
			}
			return out, nil
		}},
	}
}
