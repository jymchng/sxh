package server

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

// FeatureProfiles is the capability string of settings profiles and the
// flag scope (docs/protocol/profiles.md): profiles.list/get/save/delete,
// the profile and settings parameters of session.create and the profile
// and settings keys of session.configure.
const FeatureProfiles = "profiles"

func init() {
	RegisterRoutes("profiles", profileRoutes)
	RegisterFeatures(FeatureProfiles)
}

// profileRoutes declares the profile methods. Reads need no attachment;
// profiles.save and profiles.delete need the approver role on a session
// of the workspace (a profile holds permission rules, the environment of
// commands and hooks), for the user scope too.
func profileRoutes(s *Server) []RouteSpec {
	app := s.app
	type where struct {
		SessionID     string `json:"session_id"`
		WorkspacePath string `json:"workspace_path"`
	}
	target := func(w where) (application.ProfileContext, *jsonrpc.Error) {
		if w.SessionID != "" && w.WorkspacePath != "" {
			return application.ProfileContext{}, jsonrpc.InvalidParams("give session_id or workspace_path, not both")
		}
		return application.ProfileContext{SessionID: w.SessionID, Workspace: w.WorkspacePath}, nil
	}
	redactFor := func(ctx context.Context) bool {
		caller, _ := application.CallerFrom(ctx)
		return caller.TransportRole.Level() < attachment.Controller.Level()
	}
	return []RouteSpec{
		{Method: methods.ProfilesList, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p where
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			pc, perr := target(p)
			if perr != nil {
				return nil, perr
			}
			list, err := app.Profiles(ctx, pc)
			if err != nil {
				return nil, settingsErr(err)
			}
			return dto.FromProfileList(list, p.SessionID), nil
		}},
		{Method: methods.ProfilesGet, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				where
				Name  string `json:"name"`
				Scope string `json:"scope"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			if p.Name == "" {
				return nil, jsonrpc.InvalidParams("name is required")
			}
			pc, perr := target(p.where)
			if perr != nil {
				return nil, perr
			}
			d, err := app.ProfileGet(ctx, pc, p.Name, p.Scope)
			if err != nil {
				return nil, settingsErr(err)
			}
			return dto.FromProfileDetail(d, p.SessionID, redactFor(ctx)), nil
		}},
		{Method: methods.ProfilesSave, Role: attachment.Approver, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string          `json:"session_id"`
				Name      string          `json:"name"`
				Scope     string          `json:"scope"`
				Content   json.RawMessage `json:"content"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			if p.Name == "" || p.Scope == "" || len(p.Content) == 0 {
				return nil, jsonrpc.InvalidParams("name, scope and content are required")
			}
			info, created, err := app.ProfileSave(ctx, application.ProfileSaveRequest{
				SessionID: p.SessionID, Name: p.Name, Scope: p.Scope, Content: p.Content, By: clientOf(ctx),
			})
			if err != nil {
				return nil, settingsErr(err)
			}
			return map[string]any{"profile": dto.FromProfile(info), "created": created}, nil
		}},
		{Method: methods.ProfilesDelete, Role: attachment.Approver, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				Name      string `json:"name"`
				Scope     string `json:"scope"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			if p.Name == "" || p.Scope == "" {
				return nil, jsonrpc.InvalidParams("name and scope are required")
			}
			path, err := app.ProfileDelete(ctx, p.SessionID, p.Name, p.Scope, clientOf(ctx))
			if err != nil {
				return nil, settingsErr(err)
			}
			return map[string]any{"deleted": true, "name": p.Name, "scope": p.Scope, "path": path}, nil
		}},
	}
}
