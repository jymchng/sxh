package server

// runtime.restart: restart the daemon in place, keeping its sockets
// (handover.go). Contract: docs/protocol/transport.md "Session sockets
// across restarts".

import (
	"context"
	"encoding/json"
	"os"
	"time"

	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

// DefaultRestartDrain bounds how long a restart waits for running turns
// to finish before it hands over (a turn still running then is
// interrupted, as at a stop).
const DefaultRestartDrain = 30 * time.Second

func init() {
	RegisterRoutes("restart", restartRoutes)
}

func restartRoutes(s *Server) []RouteSpec {
	return []RouteSpec{
		{Method: methods.RuntimeRestart, Transport: attachment.Admin, Handler: func(_ context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				DrainMs *int64 `json:"drain_ms"`
			}
			if len(params) > 0 && json.Unmarshal(params, &p) != nil {
				return nil, jsonrpc.InvalidParams("params must be an object {drain_ms?}")
			}
			drain := DefaultRestartDrain
			if p.DrainMs != nil {
				if *p.DrainMs < 0 {
					return nil, jsonrpc.InvalidParams("drain_ms must be >= 0")
				}
				drain = time.Duration(*p.DrainMs) * time.Millisecond
			}
			if s.restart == nil {
				return nil, jsonrpc.Unavailable("this daemon cannot restart in place; stop and start it")
			}
			if err := s.restart(drain); err != nil {
				return nil, jsonrpc.Unavailable(err.Error())
			}
			return map[string]any{"restarting": true, "pid": os.Getpid(), "drain_ms": drain.Milliseconds()}, nil
		}},
	}
}
