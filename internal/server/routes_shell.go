package server

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/settings"

	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

// Shell area routes: the user's shell and its snapshot, the session's
// working directory and launch environment. Protocol:
// docs/protocol/shell.md.

func init() {
	RegisterRoutes("shell", shellRoutes)
	RegisterFeatures("shell_user", "shell_snapshot", "shell_cwd", "shell_call_timeout", "shell_description",
		"shell_launch_env", "shell_output_file", "sandbox", "session_move", "sandbox_update", "sandbox_network_card", "sandbox_path_card", "sandbox_section", "sandbox_allowed_domains", "cd_rules", "session_child_env")
	RegisterFeatures(FeatureShellOneStream)
}

// childEnvPlaces are the places of session.child_env.
var childEnvPlaces = map[string]envx.Place{
	"bash": envx.PlaceBash, "hook": envx.PlaceHook, "mcp": envx.PlaceMCP, "statusline": envx.PlaceStatusLine,
}

// FeatureShellOneStream: the model's Bash commands write stdout
// and stderr down one pipe, so their tool.output chunks all have
// stream "stdout", in the order written, and the result text has no
// "--- stderr ---" marker (TOOL-87, docs/protocol/shell.md).
const FeatureShellOneStream = "shell_one_stream"

func shellRoutes(s *Server) []RouteSpec {
	app := s.App()
	return []RouteSpec{
		{Method: methods.ShellStatus, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
			}
			if rerr := DecodeParams(params, &p); rerr != nil {
				return nil, rerr
			}
			st, err := app.ShellStatus(ctx, p.SessionID)
			if err != nil {
				return nil, MapError(err)
			}
			// The launch environment may hold tokens: values for
			// approvers, names for everyone else.
			if len(st.Env) > 0 && !s.seesEnv(ctx, p.SessionID) {
				masked := make(map[string]string, len(st.Env))
				for k := range st.Env {
					masked[k] = settings.RedactedValue
				}
				st.Env = masked
			}
			return st, nil
		}},
		{Method: methods.SessionChildEnv, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				Place     string `json:"place"`
			}
			if rerr := DecodeParams(params, &p); rerr != nil {
				return nil, rerr
			}
			place, ok := childEnvPlaces[p.Place]
			if !ok {
				return nil, jsonrpc.InvalidParams(`place must be "bash", "hook", "mcp" or "statusline"`)
			}
			if p.SessionID == "" {
				return nil, jsonrpc.InvalidParams("session_id is required")
			}
			list := app.ChildEnv(ctx, p.SessionID, place)
			if list == nil {
				return nil, MapError(application.ErrNotFound)
			}
			env := make(map[string]string, len(list))
			for _, kv := range list {
				if k, v, ok := strings.Cut(kv, "="); ok {
					env[k] = v
				}
			}
			return map[string]any{"session_id": p.SessionID, "place": p.Place, "env": env}, nil
		}},
		{Method: methods.SandboxStatus, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
			}
			if rerr := DecodeParams(params, &p); rerr != nil {
				return nil, rerr
			}
			st, err := app.SandboxStatus(ctx, p.SessionID)
			if err != nil {
				return nil, MapError(err)
			}
			return st, nil
		}},
		// Loosening the sandbox is an approval-level change.
		{Method: methods.SandboxUpdate, Role: attachment.Approver, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID        string `json:"session_id"`
				Enabled          *bool  `json:"enabled"`
				AutoAllow        *bool  `json:"auto_allow"`
				AllowUnsandboxed *bool  `json:"allow_unsandboxed_commands"`
				Exclude          string `json:"exclude"`
			}
			if rerr := DecodeParams(params, &p); rerr != nil {
				return nil, rerr
			}
			res, err := app.SandboxUpdate(ctx, application.SandboxUpdateRequest{
				SessionID: p.SessionID, Enabled: p.Enabled, AutoAllow: p.AutoAllow,
				AllowUnsandboxed: p.AllowUnsandboxed, Exclude: p.Exclude, By: clientOf(ctx),
			})
			if err != nil {
				return nil, settingsErr(err)
			}
			return res, nil
		}},
		// Allowing a host is an approval-level change.
		{Method: methods.SandboxNetworkAllow, Role: attachment.Approver, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				Host      string `json:"host"`
				Scope     string `json:"scope"`
				Retry     bool   `json:"retry"`
			}
			if rerr := DecodeParams(params, &p); rerr != nil {
				return nil, rerr
			}
			res, err := app.SandboxNetworkAllow(ctx, p.SessionID, p.Host, p.Scope, p.Retry, clientOf(ctx))
			if err != nil {
				return nil, settingsErr(err)
			}
			return res, nil
		}},
		{Method: methods.SandboxPathAllow, Role: attachment.Approver, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				Path      string `json:"path"`
				Scope     string `json:"scope"`
				Retry     bool   `json:"retry"`
			}
			if rerr := DecodeParams(params, &p); rerr != nil {
				return nil, rerr
			}
			res, err := app.SandboxPathAllow(ctx, p.SessionID, p.Path, p.Scope, p.Retry, clientOf(ctx))
			if err != nil {
				return nil, settingsErr(err)
			}
			return res, nil
		}},
		// The refresh runs the user's rc files; it waits for the outcome,
		// which the snapshot timeout bounds.
		{Method: methods.ShellSnapshotRefresh, Transport: attachment.Controller, Concurrent: true, Handler: func(ctx context.Context, _ json.RawMessage) (any, *jsonrpc.Error) {
			st, err := app.ShellSnapshotRefresh(ctx)
			if err != nil {
				return nil, MapError(err)
			}
			return st, nil
		}},
		// A PATH changes what an approved command runs, so the launch
		// environment needs the role that approves commands.
		{Method: methods.SessionEnvSet, Role: attachment.Approver, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string            `json:"session_id"`
				Env       map[string]string `json:"env"`
			}
			if rerr := sessionIDParam(params, &p); rerr != nil {
				return nil, rerr
			}
			res, err := app.SessionSetEnv(ctx, p.SessionID, p.Env, ClientIDFrom(ctx))
			if err != nil {
				return nil, MapError(err)
			}
			env := res.Env
			if env == nil {
				env = map[string]string{}
			}
			return map[string]any{"session_id": p.SessionID, "env": env, "ignored": res.Ignored}, nil
		}},
		{Method: methods.SessionCwdSet, Role: attachment.Controller, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				Path      string `json:"path"`
			}
			if rerr := sessionIDParam(params, &p); rerr != nil {
				return nil, rerr
			}
			res, err := app.SessionSetCwd(ctx, p.SessionID, p.Path, ClientIDFrom(ctx))
			if err != nil {
				return nil, MapError(err)
			}
			return map[string]any{"session_id": p.SessionID, "cwd": res.Cwd, "primary": res.Primary, "changed": res.Changed}, nil
		}},
		{Method: methods.SessionMove, Role: attachment.Approver, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				Path      string `json:"path"`
				Check     bool   `json:"check"`
			}
			if rerr := sessionIDParam(params, &p); rerr != nil {
				return nil, rerr
			}
			res, err := app.SessionMove(ctx, p.SessionID, p.Path, ClientIDFrom(ctx), p.Check)
			if err != nil {
				return nil, MapError(err)
			}
			return map[string]any{"session_id": p.SessionID, "primary": res.Primary, "previous": res.Previous, "cwd": res.Primary, "changed": res.Changed}, nil
		}},
	}
}
