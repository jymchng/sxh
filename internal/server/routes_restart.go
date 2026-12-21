package server

// runtime.restart: restart the daemon in place, keeping its sockets
// (handover.go). Contract: docs/protocol/transport.md "Session sockets
// across restarts".

import (
	"context"
	"encoding/json"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

// DefaultRestartDrain bounds how long a restart waits for running turns
// to finish before it hands over (a turn still running then is
// interrupted, as at a stop).
const DefaultRestartDrain = 30 * time.Second

// FeatureRestartEnv is advertised when runtime.restart takes env (the
// caller's credential variables) and runtime.keys answers.
const FeatureRestartEnv = "restart_env"

// FeatureSessionKeys is advertised when session.keys.set takes the key
// variables of a client's shell for its session (OWN-100), and
// shell.status names them (key_env).
const FeatureSessionKeys = "session_keys"

func init() {
	RegisterRoutes("restart", restartRoutes)
	RegisterFeatures(FeatureRestartEnv, FeatureSessionKeys)
}

func restartRoutes(s *Server) []RouteSpec {
	return []RouteSpec{
		{Method: methods.RuntimeRestart, Transport: attachment.Admin, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p application.RuntimeRestartParams
			if len(params) > 0 && json.Unmarshal(params, &p) != nil {
				// The message never quotes the params: they may hold keys.
				return nil, jsonrpc.InvalidParams("params must be an object {drain_ms?, env?}")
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
			if len(p.Env) > 0 {
				if why := envRefusal(connFrom(ctx)); why != "" {
					return nil, jsonrpc.Denied(why)
				}
			}
			// Only the credential variables of the configuration are
			// carried (KeyEnvNames); the rest of the environment stays
			// the old daemon's.
			env, ignored := s.app.RestartEnv(p.Env)
			if err := s.restart(drain, env); err != nil {
				return nil, jsonrpc.Unavailable(err.Error())
			}
			carried := make([]string, 0, len(env))
			for n := range env {
				carried = append(carried, n)
			}
			sort.Strings(carried)
			if ignored == nil {
				ignored = []string{}
			}
			return map[string]any{"restarting": true, "pid": os.Getpid(), "drain_ms": drain.Milliseconds(),
				"carried_env": carried, "ignored_env": ignored}, nil
		}},
		// The keys of the shell that started or resumed the session
		// (OWN-100): approver, as session.env.set, and only from a
		// process outside every session, over the Unix socket, as
		// runtime.restart's env.
		{Method: methods.SessionKeysSet, Role: attachment.Approver, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string            `json:"session_id"`
				Keys      map[string]string `json:"keys"`
			}
			if len(params) == 0 || json.Unmarshal(params, &p) != nil || p.SessionID == "" {
				// The message never quotes the params: they hold keys.
				return nil, jsonrpc.InvalidParams("params must be an object {session_id, keys: {NAME: value}}")
			}
			if len(p.Keys) > 0 {
				if why := envRefusal(connFrom(ctx)); why != "" {
					return nil, jsonrpc.Denied(strings.Replace(why, "env is", "keys are", 1))
				}
			}
			res, err := s.app.SessionSetKeys(ctx, p.SessionID, p.Keys)
			if err != nil {
				return nil, MapError(err)
			}
			return map[string]any{"session_id": p.SessionID, "keys": res.Keys, "ignored": res.Ignored}, nil
		}},
		{Method: methods.RuntimeKeys, Transport: attachment.Admin, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p application.RuntimeKeysParams
			if len(params) > 0 && json.Unmarshal(params, &p) != nil {
				return nil, jsonrpc.InvalidParams("params must be an object {salt?, hashes?}")
			}
			return s.app.KeyStatus(ctx, p), nil
		}},
	}
}

// envRefusal is why a connection may not carry keys into the daemon
// ("" when it may): only the control socket's clients that judgePeer
// cleared at accept may (peer.go). HTTP and WebSocket never may: sxh and
// its terminal use the Unix socket, and those transports have no TLS.
func envRefusal(ci *ConnInfo) string {
	switch {
	case ci == nil:
		return "env is refused: the connection is unknown"
	case ci.transport == "http" || ci.transport == "ws":
		return "env is accepted only over the Unix socket: run `sxh daemon restart` on the daemon's machine"
	case ci.transport != "unix":
		return "env is accepted only over the Unix socket"
	case ci.scope != "":
		return "env is refused on a session's socket: a session's environment must not reach every session. Run `sxh daemon restart` in your own terminal, outside sxh."
	}
	return ci.peerVerdict
}
