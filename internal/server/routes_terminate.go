package server

// session.terminate (HUB-12): stop a session for good. Contract:
// docs/protocol.md (session methods).

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

func init() {
	RegisterRoutes("terminate", terminateRoutes)
	RegisterFeatures("session_terminate", "session_archive_reason")
}

func terminateRoutes(s *Server) []RouteSpec {
	app := s.App()
	return []RouteSpec{
		{Method: methods.SessionTerminate, Role: attachment.Admin, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			p, perr := sessionParams(params)
			if perr != nil {
				return nil, perr
			}
			res, err := app.SessionTerminate(ctx, p.SessionID, clientOf(ctx))
			if err != nil {
				return nil, appErr(err)
			}
			return res, nil
		}},
	}
}
