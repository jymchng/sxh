package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/history"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

// Turn control and streaming routes (BE-B): turn.steer,
// tool.output_tail, artifact.get. See docs/protocol/turns.md.

func init() {
	RegisterRoutes("turns", turnRoutes)
	RegisterFeatures("tool_result_search", "tool_result_file_change", "tool_call_only_reads", "turn_steer", "tool_output_stream", "artifacts_read", "edit_hunks", "write_hunks", "usage_estimates", "provider_retry_events", "turn_error_codes", "turn_error_messages", "turn_error_class", "turn_error_request_id", "turn_error_refusal", "turn_prompt_hook", "item_api_ids", "item_start_usage", "message_started", "tool_allowed_by", "tool_allowed_by_rule", "tool_input_issues", "tool_allowed_rule", "tool_use_result", "tool_input_changed", "tool_result_media", "item_thinking_replay", "tool_result_mcp")
	RegisterFeatures("tool_result_search", "tool_result_file_change", "tool_call_only_reads", "turn_steer", "tool_output_stream", "artifacts_read", "edit_hunks", "write_hunks", "usage_estimates", "provider_retry_events", "turn_error_codes", "turn_error_messages", "turn_error_class", "turn_error_request_id", "turn_error_refusal", "turn_prompt_hook", "item_api_ids", "item_start_usage", "message_started", "tool_allowed_by", "tool_allowed_by_rule", "tool_input_issues", "tool_allowed_rule", "tool_use_result", "tool_input_changed", "tool_result_media", "item_thinking_replay", "tool_output_process_id", "usage_tool_calls")
}

// artifact.get limits.
const (
	artifactDefaultBytes = 256 << 10
	artifactMaxBytes     = 4 << 20
)

func turnRoutes(s *Server) []RouteSpec {
	app := s.app
	return []RouteSpec{
		{Method: methods.TurnSteer, Role: attachment.Controller, Session: SessionFromTurn, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID      string `json:"session_id"`
				TurnID         string `json:"turn_id"`
				Input          string `json:"input"`
				IdempotencyKey string `json:"idempotency_key"`
			}
			if e := DecodeParams(params, &p); e != nil {
				return nil, e
			}
			if p.TurnID == "" {
				return nil, jsonrpc.InvalidParams("turn_id is required")
			}
			if strings.TrimSpace(p.Input) == "" {
				return nil, jsonrpc.InvalidParams("input is required")
			}
			res, err := app.TurnSteer(ctx, application.SteerOptions{
				SessionID: p.SessionID, TurnID: p.TurnID, Input: p.Input,
				IdempotencyKey: p.IdempotencyKey, By: ClientIDFrom(ctx),
			})
			if err != nil {
				return nil, appErr(err)
			}
			out := map[string]any{
				"input_id": res.InputID, "session_id": res.SessionID, "turn_id": res.TurnID, "outcome": res.Outcome,
			}
			if res.QueuedTurnID != "" {
				out["queued_turn_id"] = res.QueuedTurnID
			}
			return out, nil
		}},
		{Method: methods.ToolOutputTail, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				CallID    string `json:"call_id"`
			}
			if e := DecodeParams(params, &p); e != nil {
				return nil, e
			}
			if p.CallID == "" {
				return nil, jsonrpc.InvalidParams("call_id is required")
			}
			mod, e := historyModule(s)
			if e != nil {
				return nil, e
			}
			t, ok := mod.Tails().Get(p.CallID)
			if !ok || (p.SessionID != "" && t.SessionID != p.SessionID) {
				return nil, jsonrpc.NotFound("no live output tail for call " + p.CallID)
			}
			return history.TailDTO(t), nil
		}},
		{Method: methods.ArtifactGet, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				ArtifactID string `json:"artifact_id"`
				Offset     int64  `json:"offset"`
				MaxBytes   int64  `json:"max_bytes"`
			}
			if e := DecodeParams(params, &p); e != nil {
				return nil, e
			}
			if p.ArtifactID == "" {
				return nil, jsonrpc.InvalidParams("artifact_id is required")
			}
			if p.Offset < 0 {
				return nil, jsonrpc.InvalidParams("offset must not be negative")
			}
			if p.MaxBytes <= 0 {
				p.MaxBytes = artifactDefaultBytes
			}
			if p.MaxBytes > artifactMaxBytes {
				p.MaxBytes = artifactMaxBytes
			}
			meta, err := app.Repos().Artifacts.GetTx(ctx, app.DB().SQL(), p.ArtifactID)
			if err != nil {
				return nil, jsonrpc.NotFound("artifact " + p.ArtifactID + " not found")
			}
			data, _, err := app.Artifacts().ReadAll(ctx, p.ArtifactID)
			if err != nil {
				return nil, jsonrpc.InternalError("artifact unreadable: " + err.Error())
			}
			if p.Offset > int64(len(data)) {
				return nil, jsonrpc.InvalidParams("offset beyond the artifact size")
			}
			return artifactSlice(meta.ID, meta.SessionID, meta.ContentType, meta.SHA256, data, p.Offset, p.MaxBytes), nil
		}},
	}
}

// artifactSlice renders one page of an artifact: text when the content
// type is textual and the slice is valid UTF-8 (cut back to a rune
// boundary), base64 otherwise.
func artifactSlice(id, sessionID, contentType, sha string, data []byte, offset, max int64) map[string]any {
	end := offset + max
	if end > int64(len(data)) {
		end = int64(len(data))
	}
	chunk := data[offset:end]
	encoding := "base64"
	text := ""
	if textual(contentType) {
		cut := chunk
		if end < int64(len(data)) {
			for i := 0; i < utf8.UTFMax && len(cut) > 0 && !utf8.Valid(cut); i++ {
				cut = cut[:len(cut)-1]
			}
		}
		if utf8.Valid(cut) && len(cut) > 0 || len(chunk) == 0 {
			chunk, encoding, text = cut, "text", string(cut)
		}
	}
	if encoding == "base64" {
		text = base64.StdEncoding.EncodeToString(chunk)
	}
	return map[string]any{
		"artifact_id": id, "session_id": sessionID, "content_type": contentType, "size": len(data), "sha256": sha,
		"offset": offset, "length": len(chunk), "encoding": encoding, "data": text,
		"eof": offset+int64(len(chunk)) >= int64(len(data)),
	}
}

func textual(ct string) bool {
	ct = strings.ToLower(ct)
	return strings.HasPrefix(ct, "text/") || strings.Contains(ct, "json") || strings.Contains(ct, "xml") || ct == ""
}

// historyModule returns the history module or an unavailable error when
// it is not linked into this daemon.
func historyModule(s *Server) (*history.Module, *jsonrpc.Error) {
	if m := history.From(s.app); m != nil {
		return m, nil
	}
	return nil, jsonrpc.Unavailable("the history area is not available in this daemon")
}

// historyErr maps history errors onto protocol errors.
func historyErr(err error) *jsonrpc.Error {
	switch {
	case history.ErrInvalid(err):
		return jsonrpc.InvalidParams(err.Error())
	case errors.Is(err, history.ErrSideQueryCancelled):
		return &jsonrpc.Error{Code: jsonrpc.CodeConflict, Message: "cancelled"}
	}
	return appErr(err)
}
