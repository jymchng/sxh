package server

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/goals"
	"github.com/sxh-io/sxh/internal/procs"
	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
	"github.com/sxh-io/sxh/internal/scheduler"
	"github.com/sxh-io/sxh/internal/workspace"
)

// Background processes and tool.background (docs/protocol/processes.md).
func init() {
	RegisterRoutes("process", processRoutes)
	RegisterFeatures("processes", "process_logs", "tool_background", "process_exit_trigger", "idle_reaping", "process_prompt_warning", "process_deadline", "process_checkin", "background_tasks_disable", "message_moves", "task_notification_xml", "task_notification_monitor", "task_notification_agent", "task_notification_human_turn", "tool_aliases", "process_stop_quiet")
}

// e1Err maps BE-E1 area errors (procs, scheduler, goals) onto protocol
// errors; anything else maps like a core error.
func e1Err(err error) *jsonrpc.Error {
	switch {
	case errors.Is(err, procs.ErrNotFound), errors.Is(err, scheduler.ErrNotFound), errors.Is(err, goals.ErrNotFound):
		return jsonrpc.NotFound(err.Error())
	case errors.Is(err, procs.ErrInvalid), errors.Is(err, scheduler.ErrInvalid), errors.Is(err, goals.ErrInvalid):
		return jsonrpc.InvalidParams(err.Error())
	case errors.Is(err, procs.ErrConflict), errors.Is(err, procs.ErrLimit),
		errors.Is(err, scheduler.ErrConflict), errors.Is(err, scheduler.ErrLimit):
		return jsonrpc.Conflict(err.Error())
	case errors.Is(err, procs.ErrClosed):
		return jsonrpc.Unavailable(err.Error())
	}
	return appErr(err)
}

func procsMgr(s *Server) (*procs.Manager, *jsonrpc.Error) {
	m := application.ProcsOf(s.App())
	if m == nil {
		return nil, jsonrpc.Unavailable("the process manager is not loaded")
	}
	return m, nil
}

// SessionFromProcess resolves the session owning params.process_id.
func SessionFromProcess(ctx context.Context, s *Server, params json.RawMessage) (string, *jsonrpc.Error) {
	var p struct {
		ProcessID string `json:"process_id"`
	}
	if err := DecodeParams(params, &p); err != nil {
		return "", err
	}
	if p.ProcessID == "" {
		return "", jsonrpc.InvalidParams("process_id is required")
	}
	m, rerr := procsMgr(s)
	if rerr != nil {
		return "", rerr
	}
	rec, err := m.Get(ctx, p.ProcessID)
	if err != nil {
		return "", e1Err(err)
	}
	return rec.SessionID, nil
}

// resolveCwd confines a process.start cwd to the session workspace:
// empty means the workspace root, relative paths are taken from it.
func resolveCwd(root, cwd string) (string, error) {
	ws, err := workspace.New(root)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(cwd) == "" {
		return ws.Root(), nil
	}
	return ws.Resolve(cwd)
}

func processRoutes(s *Server) []RouteSpec {
	app := s.App()
	ctl := attachment.Controller
	return []RouteSpec{
		{Method: methods.ProcessStart, Role: ctl, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID    string `json:"session_id"`
				Command      string `json:"command"`
				Name         string `json:"name"`
				Cwd          string `json:"cwd"`
				NotifyOnExit bool   `json:"notify_on_exit"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			if strings.TrimSpace(p.Command) == "" {
				return nil, jsonrpc.InvalidParams("command is required")
			}
			m, rerr := procsMgr(s)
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
			cwd, err := resolveCwd(sess.WorkspacePath, p.Cwd)
			if err != nil {
				return nil, jsonrpc.InvalidParams("cwd: " + err.Error())
			}
			rec, err := m.Start(ctx, procs.StartSpec{
				SessionID: sess.ID, Name: p.Name, Command: p.Command, Cwd: cwd,
				StartedBy: procs.StartedByUser, NotifyOnExit: p.NotifyOnExit,
			})
			if err != nil {
				return nil, e1Err(err)
			}
			return dto.FromProcess(rec, time.Now()), nil
		}},
		{Method: methods.ProcessList, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				Status    string `json:"status"`
				Limit     int    `json:"limit"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			switch procs.Status(p.Status) {
			case "", procs.StatusRunning, procs.StatusExited, procs.StatusKilled, procs.StatusLost:
			default:
				return nil, jsonrpc.InvalidParams("status must be running, exited, killed or lost")
			}
			m, rerr := procsMgr(s)
			if rerr != nil {
				return nil, rerr
			}
			list, err := m.List(ctx, p.SessionID)
			if err != nil {
				return nil, e1Err(err)
			}
			if p.Limit <= 0 {
				p.Limit = 200
			}
			out := list[:0]
			for _, rec := range list {
				if p.Status == "" || string(rec.Status) == p.Status {
					out = append(out, rec)
				}
			}
			if len(out) > p.Limit {
				out = out[:p.Limit]
			}
			return map[string]any{"processes": dto.FromProcesses(out, time.Now())}, nil
		}},
		{Method: methods.ProcessGet, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				ProcessID string `json:"process_id"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			m, rerr := procsMgr(s)
			if rerr != nil {
				return nil, rerr
			}
			rec, err := m.Get(ctx, p.ProcessID)
			if err != nil {
				return nil, e1Err(err)
			}
			return dto.FromProcess(rec, time.Now()), nil
		}},
		{Method: methods.ProcessLogs, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				ProcessID string `json:"process_id"`
				Offset    int64  `json:"offset"`
				TailLines int    `json:"tail_lines"`
				MaxBytes  int64  `json:"max_bytes"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			m, rerr := procsMgr(s)
			if rerr != nil {
				return nil, rerr
			}
			chunk, eof, err := m.Logs(ctx, p.ProcessID, procs.LogsRequest{Offset: p.Offset, TailLines: p.TailLines, MaxBytes: p.MaxBytes})
			if err != nil {
				return nil, e1Err(err)
			}
			return dto.FromLogChunk(p.ProcessID, chunk, eof), nil
		}},
		{Method: methods.ProcessStop, Role: ctl, Session: SessionFromProcess, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				ProcessID string `json:"process_id"`
				Signal    string `json:"signal"`
				// Notice false: no notice of the stop is held for the
				// agent (feature process_stop_quiet; a rewind that
				// removed the call that started it).
				Notice *bool `json:"notice"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			m, rerr := procsMgr(s)
			if rerr != nil {
				return nil, rerr
			}
			if p.Notice != nil && !*p.Notice {
				rec, err := m.Stop(ctx, p.ProcessID, p.Signal, "stopped by user")
				if err != nil {
					return nil, e1Err(err)
				}
				return dto.FromProcess(rec, time.Now()), nil
			}
			rec, err := m.StopByUser(ctx, p.ProcessID, p.Signal)
			if err != nil {
				return nil, e1Err(err)
			}
			return dto.FromProcess(rec, time.Now()), nil
		}},
		{Method: methods.ToolBackground, Role: ctl, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				CallID    string `json:"call_id"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			if p.CallID == "" {
				return nil, jsonrpc.InvalidParams("call_id is required")
			}
			m, rerr := procsMgr(s)
			if rerr != nil {
				return nil, rerr
			}
			rec, err := m.Background(ctx, p.SessionID, p.CallID)
			if err != nil {
				return nil, e1Err(err)
			}
			return dto.FromProcess(rec, time.Now()), nil
		}},
	}
}
