package server

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/automodesetup"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

// FeatureAutoModeSetup: permission.auto_mode.setup.status, .propose,
// .cancel and .write (/auto-mode-setup: scan the project, draft
// autoMode entries with the session's model, save the accepted ones to
// the user settings). docs/protocol/permissions.md, Auto mode setup.
const FeatureAutoModeSetup = "auto_mode_setup"

// autoModeSetupTimeout bounds a scan with its model calls.
const autoModeSetupTimeout = 15 * time.Minute

func init() {
	RegisterRoutes("auto_mode_setup", autoModeSetupRoutes)
	RegisterFeatures(FeatureAutoModeSetup)
}

func autoModeSetupRoutes(s *Server) []RouteSpec {
	app := s.app
	apr := attachment.Approver
	return []RouteSpec{
		{Method: methods.PermissionAutoModeSetupStatus, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			st, err := app.AutoModeSetupStatus(ctx, p.SessionID)
			if err != nil {
				return nil, appErr(err)
			}
			return st, nil
		}},
		{Method: methods.PermissionAutoModeSetupPropose, Role: apr, Session: SessionParam, Concurrent: true, Timeout: autoModeSetupTimeout,
			Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
				var p struct {
					SessionID string                       `json:"session_id"`
					Posture   string                       `json:"posture"`
					Scope     string                       `json:"scope"`
					Depth     string                       `json:"depth"`
					Env       application.AutoModeSetupEnv `json:"env"`
				}
				if err := DecodeParams(params, &p); err != nil {
					return nil, err
				}
				if p.Scope == "" {
					p.Scope = "project"
				}
				proposal, err := app.AutoModeSetupPropose(ctx, p.SessionID, automodesetup.Answers{Posture: p.Posture, Scope: p.Scope, Depth: p.Depth}, p.Env)
				var fail *automodesetup.Failure
				switch {
				case errors.As(err, &fail):
					return map[string]any{"ok": false, "code": fail.Code, "reason": fail.Reason}, nil
				case err != nil:
					return nil, appErr(err)
				}
				return map[string]any{"ok": true, "proposal": proposal}, nil
			}},
		{Method: methods.PermissionAutoModeSetupCancel, Role: apr, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			return map[string]any{"cancelled": app.AutoModeSetupCancel(p.SessionID)}, nil
		}},
		{Method: methods.PermissionAutoModeSetupWrite, Role: apr, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				automodesetup.WriteInput
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			res, err := app.AutoModeSetupWrite(ctx, p.SessionID, p.WriteInput)
			var refused *automodesetup.WriteError
			switch {
			case errors.As(err, &refused):
				return map[string]any{"ok": false, "code": refused.Code, "reason": refused.Message}, nil
			case err != nil:
				return nil, appErr(err)
			}
			return map[string]any{"ok": true, "result": res, "config_command": application.AutoModeSetupCommand}, nil
		}},
	}
}
