package server

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
)

// Push notifications (docs/protocol/cloudtools.md): the attached
// terminal reports focus and keypresses, PushNotification's presence
// check.
func init() {
	RegisterRoutes("push", pushRoutes)
	RegisterFeatures(FeaturePushNotifications)
}

// FeaturePushNotifications advertises session.presence and the
// PushNotification tool.
const FeaturePushNotifications = "push_notifications"

func pushRoutes(s *Server) []RouteSpec {
	return []RouteSpec{
		{Method: methods.SessionPresence, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID  string `json:"session_id"`
				Focused    *bool  `json:"focused"`
				Interacted bool   `json:"interacted"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			m := application.PushOf(s.App())
			if m == nil {
				return nil, jsonrpc.Unavailable("push notifications are not loaded")
			}
			if _, err := s.App().SessionGet(ctx, p.SessionID); err != nil {
				return nil, appErr(err)
			}
			m.ReportPresence(p.SessionID, ClientIDFrom(ctx), p.Focused, p.Interacted)
			return map[string]any{"ok": true}, nil
		}},
	}
}
