package extmodule

import (
	"context"
	"time"

	"github.com/sxh-io/sxh/internal/domain/permission"
	"github.com/sxh-io/sxh/internal/hooks"
)

// Claude Code 2.1.337's notification timing: a permission dialog still
// open after 6 seconds notifies ("Claude needs your permission"), and a
// session waiting for its user for 60 seconds (messageIdleNotifThresholdMs)
// notifies "Claude is waiting for your input". Tests shorten them.
var (
	PermissionNotificationDelay = 6 * time.Second
	IdleNotificationDelay       = 60 * time.Second
)

// Notification texts of Claude Code 2.1.337.
const (
	notifyPermission = "Claude needs your permission"
	notifyIdle       = "Claude is waiting for your input"
)

// notifyPermissionPrompt runs the permission_prompt Notification hooks
// of a prompt nobody answered: in print mode at once, "Claude needs your
// permission to use <tool>"; in an interactive session once the prompt
// has been open PermissionNotificationDelay, "Claude needs your
// permission".
func (m *Module) notifyPermissionPrompt(ctx context.Context, snap *snapshot, sessionID, approvalID, turnID, tool string) {
	const kind = "permission_prompt"
	if len(hooks.Select(snap.hooks, hooks.Notification, kind)) == 0 {
		return
	}
	fire := func(ctx context.Context, msg string) {
		m.run(ctx, snap, hookRun{log: sessionID, turnID: turnID, cannotBlock: "Notification hooks cannot block"},
			hooks.Notification, kind, snap.workspace, hooks.Payload{
				SessionID: sessionID, Message: msg, NotificationType: kind,
			})
	}
	if headless, _, _ := m.headlessOf(ctx, sessionID); headless {
		fire(ctx, notifyPermission+" to use "+tool)
		return
	}
	bg := context.WithoutCancel(ctx)
	go func() {
		time.Sleep(PermissionNotificationDelay)
		if r, err := m.app.ApprovalGet(bg, approvalID); err != nil || r.State != permission.Pending {
			return
		}
		fire(bg, notifyPermission)
	}()
}

// scheduleIdleNotification runs the idle_prompt Notification hooks when
// an interactive session's turn ended and nothing happened for
// IdleNotificationDelay: no new turn, no open prompt, no background
// agent at work.
func (m *Module) scheduleIdleNotification(ctx context.Context, snap *snapshot, sessionID, turnID string) {
	const kind = "idle_prompt"
	if len(hooks.Select(snap.hooks, hooks.Notification, kind)) == 0 {
		return
	}
	if headless, _, _ := m.headlessOf(ctx, sessionID); headless {
		return
	}
	bg := context.WithoutCancel(ctx)
	go func() {
		time.Sleep(IdleNotificationDelay)
		turns, err := m.app.TurnList(bg, sessionID, 1)
		if err != nil || len(turns) == 0 || turns[0].ID != turnID || !turns[0].Status.Terminal() {
			return
		}
		if l, err := m.app.ApprovalsList(bg, sessionID, string(permission.Pending)); err == nil && len(l) > 0 {
			return
		}
		if m.app.RunningBackgroundAgents(bg, sessionID) > 0 {
			return
		}
		m.run(bg, snap, hookRun{log: sessionID, cannotBlock: "Notification hooks cannot block"},
			hooks.Notification, kind, snap.workspace, hooks.Payload{
				SessionID: sessionID, Message: notifyIdle, NotificationType: kind,
			})
	}()
}
