package server

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

// Instruction files and output styles. Protocol:
// docs/protocol/workspace.md. The style of a session is set through
// session.configure (key output_style), whose validator the workspace
// module registers.

func init() {
	RegisterRoutes("instructions", instructionsRoutes)
	RegisterFeatures("instructions", "instructions_sources", "instructions_budget", "output_styles")
}

func instructionsRoutes(s *Server) []RouteSpec {
	app := s.App()
	return []RouteSpec{
		{Method: methods.InstructionsList, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
			}
			if rerr := sessionIDParam(params, &p); rerr != nil {
				return nil, rerr
			}
			b, err := app.InstructionsList(ctx, p.SessionID)
			if err != nil {
				return nil, MapError(err)
			}
			return dto.FromInstructions(b), nil
		}},
		{Method: methods.InstructionsInitPrompt, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
			}
			if rerr := sessionIDParam(params, &p); rerr != nil {
				return nil, rerr
			}
			prompt, target, exists, err := app.InstructionsInitPrompt(ctx, p.SessionID)
			if err != nil {
				return nil, MapError(err)
			}
			return &dto.InitPrompt{Prompt: prompt, Target: target, Exists: exists}, nil
		}},
		{Method: methods.OutputStyleList, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
			}
			if rerr := sessionIDParam(params, &p); rerr != nil {
				return nil, rerr
			}
			l, err := app.OutputStyles(ctx, p.SessionID)
			if err != nil {
				return nil, MapError(err)
			}
			out := dto.FromOutputStyles(l.Styles, l.Problems, l.Current, l.Missing)
			out.CurrentAsked = l.Asked
			return out, nil
		}},
	}
}
