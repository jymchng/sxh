package server

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
	"github.com/sxh-io/sxh/internal/settings"
)

// FeatureSettings is the capability string of the layered settings files
// (docs/protocol/settings.md): settings.get, settings.update and the
// settings.changed event.
const FeatureSettings = "settings"

// FeatureSettingsValidation is the capability string of the validation
// list of settings.get (validation_errors: Claude Code's settings error
// list), the global env source and the managed drop-ins.
const FeatureSettingsValidation = "settings.validation"

func init() {
	RegisterRoutes("settings", settingsRoutes)
	RegisterFeatures(FeatureSettings, FeatureSettingsValidation)
}

func settingsErr(err error) *jsonrpc.Error {
	if errors.Is(err, application.ErrSettingsUnavailable) {
		return jsonrpc.Unavailable(err.Error())
	}
	return appErr(err)
}

// seesEnv reports whether the caller may read the values of env settings
// (they often hold tokens): the approver role or above, on the connection
// and, when the call names a session, on the caller's attachment to it.
// Everybody else gets the variable names and where they come from.
func (s *Server) seesEnv(ctx context.Context, sessionID string) bool {
	caller, _ := application.CallerFrom(ctx)
	if caller.TransportRole.Level() < attachment.Approver.Level() {
		return false
	}
	if sessionID == "" {
		return true
	}
	att, err := s.app.AttachmentFor(ctx, sessionID, caller.ClientID)
	return err == nil && att.Role.Level() >= attachment.Approver.Level()
}

// settingsRoutes declares settings.get (a read) and settings.update.
// Every settings key shapes what a session may do (permission rules, the
// environment of commands, hooks), so settings.update needs the approver
// role on a session of the workspace, for the user scope too.
func settingsRoutes(s *Server) []RouteSpec {
	app := s.app
	return []RouteSpec{
		{Method: methods.SettingsGet, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID     string `json:"session_id"`
				WorkspacePath string `json:"workspace_path"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			if p.SessionID != "" && p.WorkspacePath != "" {
				return nil, jsonrpc.InvalidParams("give session_id or workspace_path, not both")
			}
			var snap *settings.Snapshot
			var err error
			if p.SessionID != "" {
				// With the session's flag scope (profile, --settings).
				snap, err = app.SettingsForSession(ctx, p.SessionID)
			} else {
				snap, err = app.Settings(ctx, p.WorkspacePath)
			}
			if err != nil {
				return nil, settingsErr(err)
			}
			return dto.FromSettings(snap, p.SessionID, !s.seesEnv(ctx, p.SessionID)), nil
		}},
		{Method: methods.SettingsUpdate, Role: attachment.Approver, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string          `json:"session_id"`
				Scope     string          `json:"scope"`
				Key       string          `json:"key"`
				Op        string          `json:"op"`
				Value     json.RawMessage `json:"value"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			if p.Scope == "" || p.Key == "" {
				return nil, jsonrpc.InvalidParams("scope and key are required")
			}
			if p.Op == "" {
				p.Op = "set"
			}
			res, snap, err := app.SettingsUpdate(ctx, application.SettingsUpdateRequest{
				SessionID: p.SessionID, Scope: p.Scope, Key: p.Key, Op: p.Op, Value: p.Value, By: clientOf(ctx),
			})
			if err != nil {
				return nil, settingsErr(err)
			}
			return &dto.SettingsUpdateResult{
				Scope: string(res.Scope), Path: res.Path, Key: p.Key, Changed: res.Changed, Created: res.Created,
				GitIgnore: res.GitIgnore, Settings: dto.FromSettings(snap, p.SessionID, false),
			}, nil
		}},
	}
}
