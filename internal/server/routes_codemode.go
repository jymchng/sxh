package server

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

// Code Mode (docs/protocol/code-mode.md).
func init() {
	RegisterRoutes("code_mode", codeModeRoutes)
	RegisterFeatures("code_mode")
}

func codeModeRoutes(s *Server) []RouteSpec {
	app := s.App()
	ctl := attachment.Controller
	return []RouteSpec{
		{Method: methods.SessionCodeMode, Role: ctl, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID   string  `json:"session_id"`
				Env         *string `json:"env"`
				Interactive bool    `json:"interactive"`
				Background  bool    `json:"background"`
				Answer      string  `json:"answer"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			st, err := app.SessionCodeMode(ctx, application.CodeModeRequest{
				SessionID: p.SessionID, Env: p.Env, Interactive: p.Interactive, Background: p.Background, Answer: p.Answer,
			})
			if err != nil {
				return nil, appErr(err)
			}
			return st, nil
		}},
		{Method: methods.SessionCodeModeScripts, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			list := app.CodeModeRunning(p.SessionID)
			out := make([]map[string]any, 0, len(list))
			for _, i := range list {
				out = append(out, map[string]any{"id": i.ID, "snippet": i.Snippet, "age_ms": i.AgeMs, "state": i.State})
			}
			return map[string]any{"scripts": out}, nil
		}},
		{Method: methods.SessionCodeModeStop, Role: ctl, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				ID        int    `json:"id"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			if why := app.CodeModeStop(p.SessionID, p.ID); why != "" {
				return nil, jsonrpc.InvalidParams(why)
			}
			return map[string]any{"stopped": true}, nil
		}},
	}
}
