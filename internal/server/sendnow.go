package server

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/application"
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

// FeatureSendNowHeld advertises turn.send_now {held: true} (the client
// holds slash commands queued behind the turn: send now pushes the turn
// to its end so that they run) and the mid-turn delivery of command
// turns submitted with delivery "mid_turn" (a custom command or skill
// sent now). Claude Code 2.1.341's Ctrl+X Ctrl+S with slash commands.
const FeatureSendNowHeld = "send_now_held"

func init() {
	RegisterRoutes("send_now", sendNowRoutes)
	RegisterFeatures(FeatureTurnSendNow, FeatureSendNowHeld)
}

func sendNowRoutes(s *Server) []RouteSpec {
	return []RouteSpec{
		{Method: methods.TurnSendNow, Role: attachment.Controller, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				Interrupt bool   `json:"interrupt"`
				Held      bool   `json:"held"`
			}
			if e := DecodeParams(params, &p); e != nil {
				return nil, e
			}
			if p.SessionID == "" {
				return nil, jsonrpc.InvalidParams("session_id is required")
			}
			res, err := s.App().TurnSendNowWith(ctx, p.SessionID, application.SendNowOptions{Interrupt: p.Interrupt, Held: p.Held})
			if err != nil {
				return nil, appErr(err)
			}
			return res, nil
		}},
	}
}
