package extmodule

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/events"

	"github.com/sxh-io/sxh/internal/domain/permission"
	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/sxhhome"
)

// Claude Code 2.1.337's notification timing: a permission dialog still
// open after 6 seconds notifies ("Claude needs your permission"), and a
// session waiting for its user for messageIdleNotifThresholdMs (a key of
// the global file, 60 seconds when absent) notifies "Claude is waiting
// for your input". Tests shorten them; IdleNotificationDelay 0 reads the
// global file.
var (
	PermissionNotificationDelay = 6 * time.Second
	IdleNotificationDelay       time.Duration
)

// idleDelay is how long a session waits for its user before the idle
// notification.
func (m *Module) idleDelay() time.Duration {
	if IdleNotificationDelay > 0 {
		return IdleNotificationDelay
	}
	return sxhhome.For(m.cfg.DataDir).MessageIdleNotifThreshold()
}

// Notification texts of Claude Code 2.1.337.
const (
	notifyPermission = "Claude needs your permission"
	notifyIdle       = "Claude is waiting for your input"
	// notifyElicitation is the text of an open MCP elicitation dialog.
	notifyElicitation = "Claude Code needs your input"
)

// notifyElicitationComplete is the text of an elicitation_complete
// notification.
func notifyElicitationComplete(server string) string {
	return "MCP server \"" + server + "\" confirmed elicitation"
}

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
// the idle delay (idleDelay): no new turn, no open prompt, no background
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
	delay := m.idleDelay()
	go func() {
		time.Sleep(delay)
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

// needsMax is where Claude Code cuts what a background agent needs.
const needsMax = 80

// onSubagentCompleted runs the agent_completed Notification hooks of
// the parent session when a background agent ends: "<label> finished",
// or "<label> failed" (Claude Code says nothing for an agent the user
// stopped).
func (m *Module) onSubagentCompleted(ctx context.Context, env events.Envelope) {
	const kind = "agent_completed"
	var p struct {
		Child      string `json:"child_session_id"`
		Status     string `json:"status"`
		Background bool   `json:"background"`
	}
	if json.Unmarshal(env.Payload, &p) != nil || !p.Background || !m.firstSeen(env.ID) {
		return
	}
	outcome := "finished"
	switch p.Status {
	case agents.StatusFailed:
		outcome = "failed"
	case agents.StatusCompleted:
	default:
		return // cancelled or interrupted: the user stopped it
	}
	m.agentNotification(ctx, env.SessionID, p.Child, kind, func(label string) string { return label + " " + outcome })
}

// onSubagentAttention runs the agent_needs_input Notification hooks of
// the parent session when a background agent waits for an approval or
// an answer: "<label> needs your input[: <what>]".
func (m *Module) onSubagentAttention(ctx context.Context, env events.Envelope) {
	const kind = "agent_needs_input"
	var p struct {
		Child   string `json:"child_session_id"`
		State   string `json:"state"`
		Via     string `json:"via_session_id"`
		Tool    string `json:"tool"`
		Summary string `json:"summary"`
	}
	if json.Unmarshal(env.Payload, &p) != nil || p.State != "requested" || p.Via != "" || !m.firstSeen(env.ID) {
		return
	}
	needs := strings.Join(strings.Fields(nonEmpty(p.Summary, p.Tool)), " ")
	if r := []rune(needs); len(r) > needsMax {
		needs = string(r[:needsMax-1]) + "…"
	}
	m.agentNotification(ctx, env.SessionID, p.Child, kind, func(label string) string {
		if needs == "" {
			return label + " needs your input"
		}
		return label + " needs your input: " + needs
	})
}

func (m *Module) agentNotification(ctx context.Context, parentID, childID, kind string, text func(label string) string) {
	snap := m.sessionView(ctx, parentID)
	if snap == nil || snap.off || len(hooks.Select(snap.hooks, hooks.Notification, kind)) == 0 {
		return
	}
	label, ok := m.app.BackgroundAgentLabel(ctx, childID)
	if !ok {
		return
	}
	bg := context.WithoutCancel(ctx)
	go m.run(bg, snap, hookRun{log: parentID, cannotBlock: "Notification hooks cannot block"},
		hooks.Notification, kind, snap.workspace, hooks.Payload{
			SessionID: parentID, Message: text(label), NotificationType: kind,
		})
}
