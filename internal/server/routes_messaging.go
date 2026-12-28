package server

// Inter-session messaging routes (BE-E2). Contract:
// docs/protocol/messaging.md.

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/messaging"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

func init() {
	RegisterRoutes("messaging", messagingRoutes)
	RegisterFeatures("messaging", "message_any_session", "message_handles", "message_replies", "message_cancel", "message_expiry", "message_idle_notice", "message_idle_subscription", "peers_started", "peers_teammate", "peers_team_lead", "session_always_deliver")
}

// SessionFromSender resolves the session a session.send_message call is
// authorized against: the sender (from_session_id) when the client
// speaks for a session, else the recipient (to_session_id).
func SessionFromSender(_ context.Context, _ *Server, params json.RawMessage) (string, *jsonrpc.Error) {
	var p struct {
		From   string `json:"from_session_id"`
		To     string `json:"to_session_id"`
		Target string `json:"to"`
	}
	if err := DecodeParams(params, &p); err != nil {
		return "", err
	}
	if p.To == "" && (p.Target == "" || p.From == "") {
		return "", jsonrpc.InvalidParams("to_session_id is required (or from_session_id with to)")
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
				Target         string `json:"to"`
				From           string `json:"from_session_id"`
				Text           string `json:"text"`
				Summary        string `json:"summary"`
				Kind           string `json:"kind"`
				InReplyTo      string `json:"in_reply_to"`
				NotifyWhenIdle bool   `json:"notify_when_idle"`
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
			if p.From != "" && p.To != "" && p.From != p.To {
				// Speaking for a session reaches what that session's
				// SendMessage tool reaches (every live session); an
				// archived recipient also needs controller on it (and is
				// then refused as target_archived).
				ok, err := m.Addressable(ctx, p.From, p.To)
				if err != nil {
					return nil, agentsErr(err)
				}
				if !ok {
					att, aerr := s.App().AttachmentFor(ctx, p.To, ClientIDFrom(ctx))
					if aerr != nil || att.Role.Level() < attachment.Controller.Level() {
						return nil, jsonrpc.Denied("the recipient is not a live session the sender can address; controller role on the recipient required")
					}
				}
			}
			o := application.SendOptions{
				FromSessionID: p.From, ToSessionID: p.To, Text: p.Text, Wake: p.Wake,
				Summary: p.Summary, Kind: p.Kind, InReplyTo: p.InReplyTo, NotifyWhenIdle: p.NotifyWhenIdle,
				IdempotencyKey: p.IdempotencyKey, ClientID: ClientIDFrom(ctx),
			}
			if p.To == "" {
				// A target string resolved like the sender's SendMessage
				// tool: it only reaches what that tool reaches.
				o.To = p.Target
				if messaging.TargetKeyword(p.Target) == messaging.TargetChildren {
					sends, err := m.SendToChildren(ctx, o)
					if err != nil {
						return nil, agentsErr(err)
					}
					out := make([]map[string]any, 0, len(sends))
					for _, c := range sends {
						e := map[string]any{"session_id": c.SessionID}
						if c.Refusal != nil {
							e["reason"], e["detail"] = c.Refusal.Reason, c.Refusal.Error()
						} else {
							e["result"] = c.Result
						}
						out = append(out, e)
					}
					return map[string]any{"children": out}, nil
				}
			}
			res, err := m.SendMessage(ctx, o)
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
			return map[string]any{"messages": list, "queued_messages": queued,
				"agent_messages_refused": m.AgentMessagesRefused(ctx, p.SessionID)}, nil
		}},
		{Method: methods.SessionPeers, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				Scope     string `json:"scope"`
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
			out, err := m.PeersScoped(ctx, p.SessionID, p.Scope)
			if err != nil {
				return nil, agentsErr(err)
			}
			return out, nil
		}},
		{Method: methods.SessionCancelMessage, Role: attachment.Controller, Session: SessionFromMessage, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				MessageID string `json:"message_id"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			m, rerr := agentsModule(s)
			if rerr != nil {
				return nil, rerr
			}
			v, err := m.CancelMessage(ctx, p.MessageID, ClientIDFrom(ctx))
			if err != nil {
				return nil, agentsErr(err)
			}
			return map[string]any{"message": v}, nil
		}},
	}
}

// SessionFromMessage authorizes session.cancel_message against the
// message's recipient (the queue it waits in).
func SessionFromMessage(ctx context.Context, s *Server, params json.RawMessage) (string, *jsonrpc.Error) {
	var p struct {
		MessageID string `json:"message_id"`
	}
	if err := DecodeParams(params, &p); err != nil {
		return "", err
	}
	if p.MessageID == "" {
		return "", jsonrpc.InvalidParams("message_id is required")
	}
	m, rerr := agentsModule(s)
	if rerr != nil {
		return "", rerr
	}
	id, err := m.MessageRecipient(ctx, p.MessageID)
	if err != nil {
		return "", agentsErr(err)
	}
	return id, nil
}
