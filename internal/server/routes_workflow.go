package server

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

// Dynamic workflows, Claude Code's Workflow tool (docs/protocol/workflows.md).
func init() {
	RegisterRoutes("workflow", workflowRoutes)
	RegisterFeatures("workflows")
}

// SessionFromWorkflow resolves the session owning params.task_id.
func SessionFromWorkflow(_ context.Context, s *Server, params json.RawMessage) (string, *jsonrpc.Error) {
	var p struct {
		TaskID string `json:"task_id"`
	}
	if err := DecodeParams(params, &p); err != nil {
		return "", err
	}
	if p.TaskID == "" {
		return "", jsonrpc.InvalidParams("task_id is required")
	}
	wf := s.App().Workflows()
	if wf == nil {
		return "", jsonrpc.Unavailable("workflows are not loaded")
	}
	sid, ok := wf.SessionOf(p.TaskID)
	if !ok {
		return "", jsonrpc.NotFound("no workflow task " + p.TaskID)
	}
	return sid, nil
}

func workflowRoutes(s *Server) []RouteSpec {
	return []RouteSpec{
		{Method: methods.WorkflowList, Session: SessionParam, Handler: func(_ context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			wf := s.App().Workflows()
			if wf == nil {
				return map[string]any{"workflows": []any{}}, nil
			}
			return map[string]any{"workflows": wf.List(p.SessionID)}, nil
		}},
		{Method: methods.WorkflowGet, Session: SessionFromWorkflow, Handler: func(_ context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				TaskID string `json:"task_id"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			v, ok := s.App().Workflows().Get(p.TaskID)
			if !ok {
				return nil, jsonrpc.NotFound("no workflow task " + p.TaskID)
			}
			return map[string]any{"workflow": v}, nil
		}},
		{Method: methods.WorkflowStop, Role: attachment.Controller, Session: SessionFromWorkflow, Handler: func(_ context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				TaskID string `json:"task_id"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			wf := s.App().Workflows()
			_, stopped := wf.Stop(p.TaskID)
			v, _ := wf.Get(p.TaskID)
			return map[string]any{"stopped": stopped, "workflow": v}, nil
		}},
		{Method: methods.WorkflowNamed, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			wf := s.App().Workflows()
			if wf == nil {
				return map[string]any{"workflows": []any{}}, nil
			}
			list, err := wf.NamedFor(ctx, p.SessionID)
			if err != nil {
				return nil, jsonrpc.NotFound(err.Error())
			}
			return map[string]any{"workflows": list}, nil
		}},
	}
}
