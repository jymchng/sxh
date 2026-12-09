package server

import (
	"context"
	"encoding/json"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
	"github.com/sxh-io/sxh/internal/scheduler"
)

// Schedules and wake-ups (docs/protocol/schedules.md).
func init() {
	RegisterRoutes("schedule", scheduleRoutes)
	RegisterFeatures("schedules", "ScheduleWakeup", "cron_tools", "cron_jitter", "cron_disable", FeatureWakeupInterrupt, FeatureScheduleMove)
}

// FeatureWakeupInterrupt advertises the wake-up rules of Claude Code
// 2.1.337: a due wake-up waits for the session to be idle, turn.cancel
// cancels the session's pending wake-ups (schedule.ended, reason
// cancelled; ephemeral schedule.wakeups_cancelled), and
// schedule.wakeups.cancel does the same for an idle session.
const FeatureWakeupInterrupt = "wakeup_interrupt"

// FeatureScheduleMove advertises schedule.move: a live schedule moves to
// another session with its id, so a job of the cron tools (a /loop)
// keeps its jitter across /clear, as Claude Code's loops do.
const FeatureScheduleMove = "schedule_move"

func schedSvc(s *Server) (*scheduler.Service, *jsonrpc.Error) {
	svc := application.SchedulerOf(s.App())
	if svc == nil {
		return nil, jsonrpc.Unavailable("the scheduler is not loaded")
	}
	return svc, nil
}

// SessionFromSchedule resolves the session owning params.schedule_id.
func SessionFromSchedule(ctx context.Context, s *Server, params json.RawMessage) (string, *jsonrpc.Error) {
	var p struct {
		ScheduleID string `json:"schedule_id"`
	}
	if err := DecodeParams(params, &p); err != nil {
		return "", err
	}
	if p.ScheduleID == "" {
		return "", jsonrpc.InvalidParams("schedule_id is required")
	}
	svc, rerr := schedSvc(s)
	if rerr != nil {
		return "", rerr
	}
	sch, err := svc.Get(ctx, p.ScheduleID)
	if err != nil {
		return "", e1Err(err)
	}
	return sch.SessionID, nil
}

func scheduleRoutes(s *Server) []RouteSpec {
	app := s.App()
	ctl := attachment.Controller
	return []RouteSpec{
		{Method: methods.ScheduleCreate, Role: ctl, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID  string     `json:"session_id"`
				Prompt     string     `json:"prompt"`
				IntervalMS int64      `json:"interval_ms"`
				Cron       string     `json:"cron"`
				DelayMS    int64      `json:"delay_ms"`
				ExpiresAt  *time.Time `json:"expires_at"`
				MaxRuns    int        `json:"max_runs"`
				RunNow     bool       `json:"run_now"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			svc, rerr := schedSvc(s)
			if rerr != nil {
				return nil, rerr
			}
			sess, err := app.SessionGet(ctx, p.SessionID)
			if err != nil {
				return nil, appErr(err)
			}
			if sess.Status.Terminal() {
				return nil, jsonrpc.Conflict("session " + sess.ID + " is " + sess.Status.String())
			}
			sch, err := svc.Create(ctx, scheduler.CreateSpec{
				SessionID: sess.ID, Prompt: p.Prompt, IntervalMS: p.IntervalMS, Cron: p.Cron, DelayMS: p.DelayMS,
				ExpiresAt: p.ExpiresAt, MaxRuns: p.MaxRuns, CreatedBy: scheduler.CreatedByUser, RunNow: p.RunNow,
			})
			if err != nil {
				return nil, e1Err(err)
			}
			return dto.FromSchedule(sch), nil
		}},
		{Method: methods.ScheduleList, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID    string `json:"session_id"`
				IncludeEnded bool   `json:"include_ended"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			svc, rerr := schedSvc(s)
			if rerr != nil {
				return nil, rerr
			}
			list, err := svc.List(ctx, p.SessionID, p.IncludeEnded)
			if err != nil {
				return nil, e1Err(err)
			}
			return map[string]any{"schedules": dto.FromSchedules(list)}, nil
		}},
		{Method: methods.ScheduleGet, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				ScheduleID string `json:"schedule_id"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			svc, rerr := schedSvc(s)
			if rerr != nil {
				return nil, rerr
			}
			sch, err := svc.Get(ctx, p.ScheduleID)
			if err != nil {
				return nil, e1Err(err)
			}
			return dto.FromSchedule(sch), nil
		}},
		{Method: methods.ScheduleUpdate, Role: ctl, Session: SessionFromSchedule, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				ScheduleID string  `json:"schedule_id"`
				Enabled    *bool   `json:"enabled"`
				Prompt     *string `json:"prompt"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			svc, rerr := schedSvc(s)
			if rerr != nil {
				return nil, rerr
			}
			sch, err := svc.Update(ctx, p.ScheduleID, scheduler.UpdateSpec{Enabled: p.Enabled, Prompt: p.Prompt})
			if err != nil {
				return nil, e1Err(err)
			}
			return dto.FromSchedule(sch), nil
		}},
		{Method: methods.ScheduleWakeupsCancel, Role: ctl, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			if _, rerr := schedSvc(s); rerr != nil {
				return nil, rerr
			}
			if _, err := app.SessionGet(ctx, p.SessionID); err != nil {
				return nil, appErr(err)
			}
			res, err := app.CancelWakeups(ctx, p.SessionID)
			if err != nil {
				return nil, e1Err(err)
			}
			out := map[string]any{"cancelled": res.Count(), "schedules": dto.FromSchedules(res.Schedules)}
			if len(res.TurnIDs) > 0 {
				out["turn_ids"] = res.TurnIDs
			}
			return out, nil
		}},
		{Method: methods.ScheduleDelete, Role: ctl, Session: SessionFromSchedule, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				ScheduleID string `json:"schedule_id"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			svc, rerr := schedSvc(s)
			if rerr != nil {
				return nil, rerr
			}
			sch, err := svc.Delete(ctx, p.ScheduleID)
			if err != nil {
				return nil, e1Err(err)
			}
			return map[string]any{"deleted": true, "schedule": dto.FromSchedule(sch)}, nil
		}},
		// schedule.move: controller of the target session (session_id)
		// and of the schedule's own session.
		{Method: methods.ScheduleMove, Role: ctl, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				ScheduleID string `json:"schedule_id"`
				SessionID  string `json:"session_id"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			if p.ScheduleID == "" {
				return nil, jsonrpc.InvalidParams("schedule_id is required")
			}
			svc, rerr := schedSvc(s)
			if rerr != nil {
				return nil, rerr
			}
			cur, err := svc.Get(ctx, p.ScheduleID)
			if err != nil {
				return nil, e1Err(err)
			}
			caller, _ := application.CallerFrom(ctx)
			if att, err := app.AttachmentFor(ctx, cur.SessionID, caller.ClientID); err != nil {
				return nil, jsonrpc.Unauthorized("client is not attached to session " + cur.SessionID)
			} else if att.Role.Level() < ctl.Level() {
				return nil, jsonrpc.Denied(string(ctl) + " role required on session " + cur.SessionID)
			}
			sess, err := app.SessionGet(ctx, p.SessionID)
			if err != nil {
				return nil, appErr(err)
			}
			if sess.Status.Terminal() {
				return nil, jsonrpc.Conflict("session " + sess.ID + " is " + sess.Status.String())
			}
			sch, err := svc.Move(ctx, p.ScheduleID, sess.ID)
			if err != nil {
				return nil, e1Err(err)
			}
			return dto.FromSchedule(sch), nil
		}},
	}
}
