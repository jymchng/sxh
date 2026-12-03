package server

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

// FeatureTurnSendNow advertises turn.send_now: the session's queued
// prompts go to its running turn now, by moving running shells and
// foreground subagents to the background so the tool round ends at once,
// or else by interrupting the turn (Claude Code's Ctrl+X Ctrl+S). See
// docs/protocol/turns.md "Send now".
const FeatureTurnSendNow = "turn_send_now"

func init() {
	RegisterRoutes("send_now", sendNowRoutes)
	RegisterFeatures(FeatureTurnSendNow)
}

func sendNowRoutes(s *Server) []RouteSpec {
	return []RouteSpec{
		{Method: methods.TurnSendNow, Role: attachment.Controller, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				Interrupt bool   `json:"interrupt"`
			}
			if e := DecodeParams(params, &p); e != nil {
				return nil, e
			}
			if p.SessionID == "" {
				return nil, jsonrpc.InvalidParams("session_id is required")
			}
			res, err := s.App().TurnSendNow(ctx, p.SessionID, p.Interrupt)
			if err != nil {
				return nil, appErr(err)
			}
			return res, nil
		}},
	}
}
