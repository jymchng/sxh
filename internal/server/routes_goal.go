package server

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/goals"
	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

// Session goals, /goal (docs/protocol/schedules.md).
func init() {
	RegisterRoutes("goal", goalRoutes)
	RegisterFeatures("goals", "goal_pause", "goal_deferral", "goal_reprompt", "goal_impossible", "goal_unfinished")
}

func goalSvc(s *Server) (*goals.Service, *jsonrpc.Error) {
	svc := application.GoalsOf(s.App())
	if svc == nil {
		return nil, jsonrpc.Unavailable("goals are not loaded")
	}
	return svc, nil
}

func goalRoutes(s *Server) []RouteSpec {
	app := s.App()
	ctl := attachment.Controller
	return []RouteSpec{
		{Method: methods.SessionGoalSet, Role: ctl, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID     string `json:"session_id"`
				Condition     string `json:"condition"`
				MaxIterations uint64 `json:"max_iterations"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			svc, rerr := goalSvc(s)
			if rerr != nil {
				return nil, rerr
			}
			sess, err := app.SessionGet(ctx, p.SessionID)
			if err != nil {
				return nil, appErr(err)
			}
			g, err := svc.Set(ctx, goals.SetSpec{
				SessionID: sess.ID, Condition: p.Condition, MaxIterations: p.MaxIterations, SetBy: ClientIDFrom(ctx),
			})
			if err != nil {
				return nil, e1Err(err)
			}
			out := dto.FromGoal(g)
			out.TurnID = g.PendingTurnID
			return out, nil
		}},
		{Method: methods.SessionGoalGet, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			if p.SessionID == "" {
				return nil, jsonrpc.InvalidParams("session_id is required")
			}
			svc, rerr := goalSvc(s)
			if rerr != nil {
				return nil, rerr
			}
			if _, err := app.SessionGet(ctx, p.SessionID); err != nil {
				return nil, appErr(err)
			}
			g, err := svc.Get(ctx, p.SessionID)
			if errors.Is(err, goals.ErrNotFound) {
				return map[string]any{"goal": nil}, nil
			}
			if err != nil {
				return nil, e1Err(err)
			}
			return map[string]any{"goal": dto.FromGoal(g)}, nil
		}},
		{Method: methods.SessionGoalClear, Role: ctl, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			svc, rerr := goalSvc(s)
			if rerr != nil {
				return nil, rerr
			}
			cleared, err := svc.Clear(ctx, p.SessionID, goals.ClearedByUser)
			if err != nil {
				return nil, e1Err(err)
			}
			return map[string]any{"cleared": cleared}, nil
		}},
	}
}
