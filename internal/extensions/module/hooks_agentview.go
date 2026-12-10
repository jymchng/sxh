package extmodule

import (
	"context"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/server"
)

// The agents view's notifications (HUB-17). Claude Code 2.1.337's
// agents view raises a notification of its own when one of the
// sessions it lists changes band (its `yR`): "<name> needs your
// input[: <what>]" (agent_needs_input) when a session starts to wait
// for the user, "<name> finished" or "<name> failed" (agent_completed)
// when its turn ends. Each one runs the Notification hooks and then
// goes to the terminal by preferredNotifChannel (its `NVi`). The
// payload's session_id is the agents view's own session.
//
// In sxh the agents view is a client: it watches session.overview,
// sends the terminal notification itself and asks the daemon to run the
// hooks with hooks.notify, naming the session that holds the view.
// Feature "agent_view_notifications".

// MethodHooksNotify runs the Notification hooks of a session for a
// notification its client raised (controller).
const MethodHooksNotify = "hooks.notify"

// FeatureAgentViewNotifications advertises hooks.notify.
const FeatureAgentViewNotifications = "agent_view_notifications"

// agentViewNotificationTypes are the types a client may raise.
var agentViewNotificationTypes = map[string]bool{"agent_needs_input": true, "agent_completed": true}

// notifyMessageMax bounds a client's message (Claude Code's longest is
// a 120-character need after the name).
const notifyMessageMax = 1000

// NotifyResult is the result of hooks.notify.
type NotifyResult struct {
	// Hooks is how many Notification hooks matched and were started.
	Hooks int `json:"hooks"`
}

// Notify runs the session's Notification hooks whose matcher fits
// notificationType with {message, notification_type}. The hooks run in
// the background and cannot block.
func (m *Module) Notify(ctx context.Context, sessionID, notificationType, message string) (*NotifyResult, error) {
	if !agentViewNotificationTypes[notificationType] {
		return nil, invalid("notification_type must be agent_needs_input or agent_completed")
	}
	message = strings.TrimSpace(message)
	if message == "" {
		return nil, invalid("message is required")
	}
	if r := []rune(message); len(r) > notifyMessageMax {
		message = string(r[:notifyMessageMax])
	}
	snap := m.sessionView(ctx, sessionID)
	if snap == nil || snap.off {
		return &NotifyResult{}, nil
	}
	n := len(hooks.Select(snap.hooks, hooks.Notification, notificationType))
	if n == 0 {
		return &NotifyResult{}, nil
	}
	bg := context.WithoutCancel(ctx)
	go m.run(bg, snap, hookRun{log: sessionID, cannotBlock: "Notification hooks cannot block"},
		hooks.Notification, notificationType, snap.workspace, hooks.Payload{
			SessionID: sessionID, Message: message, NotificationType: notificationType,
		})
	return &NotifyResult{Hooks: n}, nil
}

func agentViewNotifyRoute(s *server.Server) server.RouteSpec {
	return server.RouteSpec{Method: MethodHooksNotify, Role: attachment.Controller, Session: server.SessionParam,
		Handler: handler(s, func(ctx context.Context, m *Module, p struct {
			SessionID        string `json:"session_id"`
			NotificationType string `json:"notification_type"`
			Message          string `json:"message"`
		}) (any, error) {
			if err := requireSession(p.SessionID); err != nil {
				return nil, err
			}
			return m.Notify(ctx, p.SessionID, p.NotificationType, p.Message)
		})}
}

// notifyFromPlugin is a hooks.Notifier: the Notification hooks of a
// mod's $.ui.notify (settings hooks and classic.Notification), in the
// background; they cannot block.
func (m *Module) notifyFromPlugin(ctx context.Context, sessionID, message, title, notificationType string) {
	if strings.TrimSpace(message) == "" {
		return
	}
	snap := m.sessionView(ctx, sessionID)
	if snap == nil || snap.off {
		return
	}
	if len(hooks.Select(snap.hooks, hooks.Notification, notificationType)) == 0 && !hooks.ClassicHooked(sessionID, hooks.Notification) {
		return
	}
	go m.run(context.WithoutCancel(ctx), snap, hookRun{log: sessionID, cannotBlock: "Notification hooks cannot block"},
		hooks.Notification, notificationType, snap.workspace, hooks.Payload{
			SessionID: sessionID, Message: message, Title: title, NotificationType: notificationType,
		})
}
