package server

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/sxh-io/sxh/internal/application"

	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

// Dynamic workflows, Claude Code's Workflow tool (docs/protocol/workflows.md).
func init() {
	RegisterRoutes("workflow", workflowRoutes)
	RegisterFeatures("workflows", "workflow_controls")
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
		{Method: methods.WorkflowList, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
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
			return map[string]any{"workflows": wf.List(ctx, p.SessionID)}, nil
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
		{Method: methods.WorkflowPause, Role: attachment.Controller, Session: SessionFromWorkflow, Handler: func(_ context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				TaskID string `json:"task_id"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			wf := s.App().Workflows()
			_, paused := wf.Pause(p.TaskID)
			v, _ := wf.Get(p.TaskID)
			return map[string]any{"paused": paused, "workflow": v}, nil
		}},
		{Method: methods.WorkflowResume, Role: attachment.Controller, Session: SessionFromWorkflow, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				TaskID string `json:"task_id"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			if err := s.App().Workflows().Resume(ctx, p.TaskID); err != nil {
				return nil, appErr(err)
			}
			return map[string]any{"queued": true}, nil
		}},
		{Method: methods.WorkflowAgentSkip, Role: attachment.Controller, Session: SessionFromWorkflow, Handler: func(_ context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				TaskID  string `json:"task_id"`
				AgentID string `json:"agent_id"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			return map[string]any{"skipped": s.App().Workflows().SkipAgent(p.TaskID, p.AgentID)}, nil
		}},
		{Method: methods.WorkflowAgentRetry, Role: attachment.Controller, Session: SessionFromWorkflow, Handler: func(_ context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				TaskID  string `json:"task_id"`
				AgentID string `json:"agent_id"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			return map[string]any{"retried": s.App().Workflows().RetryAgent(p.TaskID, p.AgentID)}, nil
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
		{Method: methods.WorkflowSave, Role: attachment.Controller, Session: SessionFromWorkflow, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				TaskID    string `json:"task_id"`
				Name      string `json:"name"`
				Scope     string `json:"scope"`
				Overwrite bool   `json:"overwrite"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			name, path, err := s.App().Workflows().Save(ctx, p.TaskID, p.Name, p.Scope, p.Overwrite)
			if err != nil {
				var ex *application.ErrWorkflowExists
				if errors.As(err, &ex) {
					return nil, &jsonrpc.Error{Code: jsonrpc.CodeConflict, Message: err.Error(), Data: map[string]any{"reason": "exists", "path": ex.Path}}
				}
				return nil, jsonrpc.InvalidParams(err.Error())
			}
			if p.Scope == "" {
				p.Scope = "project"
			}
			return map[string]any{"name": name, "path": path, "scope": p.Scope}, nil
		}},
	}
}
