package server

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/history"
	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

// History routes (BE-B): compaction, context accounting, fork, rewind,
// checkpoints, changes, export and side questions. See
// docs/protocol/history.md.

func init() {
	RegisterRoutes("history", historyRoutes)
	RegisterFeatures(
		"compaction", "auto_compaction", "context_accounting", "session_auto_compact_ratio",
		"auto_compact_window", "precomputed_compaction", "idle_compaction", "total_tokens_reminder",
		"reactive_compaction", "context_level", "context_categories", "context_count_tokens", "context_messages", "post_compact_files",
		"session_fork", "session_fork_briefing", "session_fork_untitled", "fork_subagents", "context_auto_window", "context_load_raise", "compacting_error_code", "context_window_raised", "compacted_coarse_tokens", "compaction_failed_event", "session_rewind", "rewind_to_item", "rewind_to_command", "checkpoint_permission_mode", "fork_at_item", "file_snapshots", "session_changes", "session_export",
		"side_query",
		"side_query_purpose",
		// side_query_retry: a side query retries retryable failures and
		// announces each retry (ephemeral side_query.retrying).
		"side_query_retry",
		// compaction_memories: session.compacted and the compaction
		// record carry memories_changed; side_query_usage: a side
		// question's usage is a durable usage.recorded (purpose
		// side_question).
		"compaction_memories", "compaction_replaced", "side_query_usage",
		// side_query_synthetic: a side question whose request failed, or
		// whose reply was a tool call, answers with Claude Code's
		// bracketed text and synthetic: true instead of an error.
		"side_query_synthetic",
	)
}

func historyRoutes(s *Server) []RouteSpec {
	ctl := attachment.Controller
	// with wraps a handler that needs the history module.
	with := func(h func(ctx context.Context, m *history.Module, params json.RawMessage) (any, *jsonrpc.Error)) func(context.Context, json.RawMessage) (any, *jsonrpc.Error) {
		return func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			m, e := historyModule(s)
			if e != nil {
				return nil, e
			}
			return h(ctx, m, params)
		}
	}
	return []RouteSpec{
		{Method: methods.SessionCompact, Role: ctl, Session: SessionParam, Handler: with(func(ctx context.Context, m *history.Module, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID      string `json:"session_id"`
				Instructions   string `json:"instructions"`
				IdempotencyKey string `json:"idempotency_key"`
				FromTurnID     string `json:"from_turn_id"`
				UpToTurnID     string `json:"up_to_turn_id"`
			}
			if e := DecodeParams(params, &p); e != nil {
				return nil, e
			}
			tr, err := m.Compact(ctx, history.CompactOptions{
				SessionID: p.SessionID, Instructions: p.Instructions, IdempotencyKey: p.IdempotencyKey,
				FromTurnID: p.FromTurnID, UpToTurnID: p.UpToTurnID,
			})
			if err != nil {
				return nil, historyErr(err)
			}
			return dto.FromTurn(tr), nil
		})},
		{Method: methods.SessionContext, Handler: with(func(ctx context.Context, m *history.Module, params json.RawMessage) (any, *jsonrpc.Error) {
			p, e := sessionParams(params)
			if e != nil {
				return nil, e
			}
			var opt struct {
				Count bool `json:"count"`
			}
			_ = json.Unmarshal(params, &opt)
			context := m.Context
			if opt.Count {
				context = m.ContextCounted // feature context_count_tokens
			}
			rep, err := context(ctx, p.SessionID)
			if err != nil {
				return nil, historyErr(err)
			}
			return rep, nil
		})},
		{Method: methods.SessionFork, Role: ctl, Transport: ctl, Session: SessionParam, Handler: with(func(ctx context.Context, m *history.Module, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				AtTurnID  string `json:"at_turn_id"`
				AtItemID  string `json:"at_item_id"`
				Position  string `json:"position"`
				Name      string `json:"name"`
				Briefing  string `json:"briefing"`
				Untitled  bool   `json:"untitled"`
			}
			if e := DecodeParams(params, &p); e != nil {
				return nil, e
			}
			if len(p.Briefing) > 16<<10 {
				return nil, jsonrpc.InvalidParams("briefing is longer than 16 KiB")
			}
			res, err := m.Fork(ctx, history.ForkOptions{SessionID: p.SessionID, AtTurnID: p.AtTurnID, AtItemID: p.AtItemID, Position: p.Position, Name: p.Name, Briefing: p.Briefing, Untitled: p.Untitled})
			if err != nil {
				return nil, historyErr(err)
			}
			return dto.FromSession(res.Session), nil
		})},
		{Method: methods.SessionRewind, Role: ctl, Session: SessionParam, Handler: with(func(ctx context.Context, m *history.Module, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				ToTurnID  string `json:"to_turn_id"`
				ToItemID  string `json:"to_item_id"`
				Mode      string `json:"mode"`
				Position  string `json:"position"`
				Force     bool   `json:"force"`
				DryRun    bool   `json:"dry_run"`
			}
			if e := DecodeParams(params, &p); e != nil {
				return nil, e
			}
			res, err := m.Rewind(ctx, history.RewindOptions{
				SessionID: p.SessionID, ToTurnID: p.ToTurnID, ToItemID: p.ToItemID, Mode: p.Mode, Position: p.Position,
				Force: p.Force, DryRun: p.DryRun, By: ClientIDFrom(ctx),
			})
			if err != nil {
				return nil, historyErr(err)
			}
			return res, nil
		})},
		{Method: methods.SessionUnrewind, Role: ctl, Session: SessionParam, Handler: with(func(ctx context.Context, m *history.Module, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				RewindID  string `json:"rewind_id"`
			}
			if e := DecodeParams(params, &p); e != nil {
				return nil, e
			}
			n, err := m.Unrewind(ctx, p.SessionID, p.RewindID, ClientIDFrom(ctx))
			if err != nil {
				return nil, historyErr(err)
			}
			return map[string]any{"rewind_id": p.RewindID, "items_restored": n}, nil
		})},
		{Method: methods.SessionCheckpoints, Handler: with(func(ctx context.Context, m *history.Module, params json.RawMessage) (any, *jsonrpc.Error) {
			p, e := sessionParams(params)
			if e != nil {
				return nil, e
			}
			cps, err := m.Checkpoints(ctx, p.SessionID)
			if err != nil {
				return nil, historyErr(err)
			}
			list := make([]map[string]any, 0, len(cps))
			for _, c := range cps {
				files, bad := c.FilesChanged, c.Unrestorable
				if files == nil {
					files = []string{}
				}
				if bad == nil {
					bad = []string{}
				}
				row := map[string]any{
					"turn_id": c.TurnID, "input": c.Input, "input_preview": c.InputPreview, "source": c.Source,
					"status": c.Status, "has_prompt": c.HasPrompt, "first_seq": c.FirstSeq, "last_seq": c.LastSeq,
					"files_changed": files, "unrestorable": bad, "created_at": c.CreatedAt,
				}
				if c.PermissionMode != "" {
					row["permission_mode"] = c.PermissionMode
				}
				if c.Restore != nil {
					row["restore"] = c.Restore
				}
				list = append(list, row)
			}
			return map[string]any{"checkpoints": list}, nil
		})},
		{Method: methods.SessionChanges, Handler: with(func(ctx context.Context, m *history.Module, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID    string `json:"session_id"`
				TurnID       string `json:"turn_id"`
				Diff         bool   `json:"diff"`
				ContextLines int    `json:"context_lines"`
			}
			if e := DecodeParams(params, &p); e != nil {
				return nil, e
			}
			turns, err := m.Changes(ctx, history.ChangesOptions{SessionID: p.SessionID, TurnID: p.TurnID, Diff: p.Diff, ContextLines: p.ContextLines})
			if err != nil {
				return nil, historyErr(err)
			}
			return map[string]any{"turns": turns}, nil
		})},
		{Method: methods.SessionExport, Handler: with(func(ctx context.Context, m *history.Module, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID     string `json:"session_id"`
				Format        string `json:"format"`
				IncludeTools  *bool  `json:"include_tools"`
				MaxToolOutput int    `json:"max_tool_output"`
			}
			if e := DecodeParams(params, &p); e != nil {
				return nil, e
			}
			if p.Format == "" {
				p.Format = history.FormatMarkdown
			}
			content, n, err := m.Export(ctx, p.SessionID, history.ExportOptions{
				Format: p.Format, OmitTools: p.IncludeTools != nil && !*p.IncludeTools, MaxToolOutput: p.MaxToolOutput,
			})
			if err != nil {
				return nil, historyErr(err)
			}
			return map[string]any{"format": p.Format, "content": content, "items": n}, nil
		})},
		{Method: methods.SessionSideQuery, Role: ctl, Session: SessionParam, Concurrent: true, Handler: with(func(ctx context.Context, m *history.Module, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				Question  string `json:"question"`
				QueryID   string `json:"query_id"`
				Purpose   string `json:"purpose"`
			}
			if e := DecodeParams(params, &p); e != nil {
				return nil, e
			}
			res, err := m.SideQuery(ctx, history.SideQueryOptions{
				SessionID: p.SessionID, Question: p.Question, QueryID: p.QueryID, ClientID: ClientIDFrom(ctx),
				Purpose: p.Purpose,
			})
			if err != nil {
				return nil, historyErr(err)
			}
			return res, nil
		})},
		{Method: methods.SessionSideQueryCancel, Role: ctl, Session: SessionParam, Handler: with(func(ctx context.Context, m *history.Module, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				QueryID   string `json:"query_id"`
			}
			if e := DecodeParams(params, &p); e != nil {
				return nil, e
			}
			if p.QueryID == "" {
				return nil, jsonrpc.InvalidParams("query_id is required")
			}
			return map[string]any{"cancelled": m.CancelSideQuery(p.SessionID, p.QueryID)}, nil
		})},
	}
}
