package server

// Inter-session messaging routes (BE-E2). Contract:
// docs/protocol/messaging.md.

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

func init() {
	RegisterRoutes("messaging", messagingRoutes)
	RegisterFeatures("messaging")
}

// SessionFromSender resolves the session a session.send_message call is
// authorized against: the sender (from_session_id) when the client
// speaks for a session, else the recipient (to_session_id).
func SessionFromSender(_ context.Context, _ *Server, params json.RawMessage) (string, *jsonrpc.Error) {
	var p struct {
		From string `json:"from_session_id"`
		To   string `json:"to_session_id"`
	}
	if err := DecodeParams(params, &p); err != nil {
		return "", err
	}
	if p.To == "" {
		return "", jsonrpc.InvalidParams("to_session_id is required")
	}
	if p.From != "" {
		return p.From, nil
	}
	return p.To, nil
}

func messagingRoutes(s *Server) []RouteSpec {
	return []RouteSpec{
		{Method: methods.SessionSendMessage, Role: attachment.Controller, Session: SessionFromSender, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				To             string `json:"to_session_id"`
				From           string `json:"from_session_id"`
				Text           string `json:"text"`
				Wake           *bool  `json:"wake"`
				IdempotencyKey string `json:"idempotency_key"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			m, rerr := agentsModule(s)
			if rerr != nil {
				return nil, rerr
			}
			if p.From != "" && p.From != p.To {
				// Speaking for a session reaches what that session's
				// send_message tool reaches; anything else also needs
				// controller on the recipient.
				ok, err := m.Addressable(ctx, p.From, p.To)
				if err != nil {
					return nil, agentsErr(err)
				}
				if !ok {
					att, aerr := s.App().AttachmentFor(ctx, p.To, ClientIDFrom(ctx))
					if aerr != nil || att.Role.Level() < attachment.Controller.Level() {
						return nil, jsonrpc.Denied("the recipient is outside the sender's session tree and message_peers; controller role on the recipient required")
					}
				}
			}
			res, err := m.SendMessage(ctx, application.SendOptions{
				FromSessionID: p.From, ToSessionID: p.To, Text: p.Text, Wake: p.Wake,
				IdempotencyKey: p.IdempotencyKey, ClientID: ClientIDFrom(ctx),
			})
			if err != nil {
				return nil, agentsErr(err)
			}
			return res, nil
		}},
		{Method: methods.SessionMessages, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				Direction string `json:"direction"`
				State     string `json:"state"`
				Limit     int    `json:"limit"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			if p.SessionID == "" {
				return nil, jsonrpc.InvalidParams("session_id is required")
			}
			m, rerr := agentsModule(s)
			if rerr != nil {
				return nil, rerr
			}
			list, queued, err := m.Messages(ctx, p.SessionID, p.Direction, p.State, p.Limit)
			if err != nil {
				return nil, agentsErr(err)
			}
			return map[string]any{"messages": list, "queued_messages": queued}, nil
		}},
		{Method: methods.SessionPeers, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			if p.SessionID == "" {
				return nil, jsonrpc.InvalidParams("session_id is required")
			}
			m, rerr := agentsModule(s)
			if rerr != nil {
				return nil, rerr
			}
			out, err := m.Peers(ctx, p.SessionID)
			if err != nil {
				return nil, agentsErr(err)
			}
			return out, nil
		}},
	}
}
