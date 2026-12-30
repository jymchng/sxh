package server

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/procs"
	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

// Monitors (docs/protocol/processes.md).
func init() {
	RegisterRoutes("monitor", monitorRoutes)
	RegisterFeatures("monitors", "monitor_filters", "monitor_ws", "monitor_end_summary")
}

// SessionFromMonitor resolves the session owning params.monitor_id.
func SessionFromMonitor(ctx context.Context, s *Server, params json.RawMessage) (string, *jsonrpc.Error) {
	var p struct {
		MonitorID string `json:"monitor_id"`
	}
	if err := DecodeParams(params, &p); err != nil {
		return "", err
	}
	if p.MonitorID == "" {
		return "", jsonrpc.InvalidParams("monitor_id is required")
	}
	m, rerr := procsMgr(s)
	if rerr != nil {
		return "", rerr
	}
	rec, err := m.GetMonitor(ctx, p.MonitorID)
	if err != nil {
		return "", e1Err(err)
	}
	return rec.SessionID, nil
}

func monitorRoutes(s *Server) []RouteSpec {
	return []RouteSpec{
		{Method: methods.MonitorList, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				State     string `json:"state"`
				Limit     int    `json:"limit"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			switch procs.MonitorState(p.State) {
			case "", procs.MonitorActive, procs.MonitorEnded, procs.MonitorFailed, procs.MonitorStopped, procs.MonitorExpired:
			default:
				return nil, jsonrpc.InvalidParams("state must be active, ended, failed, stopped or expired")
			}
			m, rerr := procsMgr(s)
			if rerr != nil {
				return nil, rerr
			}
			list, err := m.ListMonitors(ctx, p.SessionID)
			if err != nil {
				return nil, e1Err(err)
			}
			if p.Limit <= 0 {
				p.Limit = 200
			}
			out := list[:0]
			for _, rec := range list {
				if p.State == "" || string(rec.State) == p.State {
					out = append(out, rec)
				}
			}
			if len(out) > p.Limit {
				out = out[:p.Limit]
			}
			return map[string]any{"monitors": dto.FromMonitors(out)}, nil
		}},
		{Method: methods.MonitorGet, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				MonitorID string `json:"monitor_id"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			m, rerr := procsMgr(s)
			if rerr != nil {
				return nil, rerr
			}
			rec, err := m.GetMonitor(ctx, p.MonitorID)
			if err != nil {
				return nil, e1Err(err)
			}
			return dto.FromMonitor(rec), nil
		}},
		{Method: methods.MonitorStop, Role: attachment.Controller, Session: SessionFromMonitor, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				MonitorID string `json:"monitor_id"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			m, rerr := procsMgr(s)
			if rerr != nil {
				return nil, rerr
			}
			rec, err := m.StopMonitorByUser(ctx, p.MonitorID)
			if err != nil {
				return nil, e1Err(err)
			}
			return dto.FromMonitor(rec), nil
		}},
	}
}
