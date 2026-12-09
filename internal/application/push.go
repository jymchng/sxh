package application

import (
	"context"
	"encoding/json"
	"github.com/sxh-io/sxh/internal/envx"
	"os"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/permission"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/push"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workspace"
)

// Push notifications (docs/configuration.md, "Push notifications"):
// Claude Code's PushNotification tool and its "Push when actions
// required" alerts, sent to the channels of the pushNotifications
// setting (ntfy, a webhook) instead of Claude Code's Remote Control
// bridge. The attached terminal reports focus and keypresses
// (session.presence), which is Claude Code's presence check; the
// terminal shows the desktop notification itself.

// PushModuleName names the push notifications module.
const PushModuleName = "push"

func init() { RegisterModule(PushModuleName, func() Module { return &PushModule{} }) }

// Settings keys the module reads.
const (
	settingAgentPush   = "agentPushNotifEnabled"
	settingInputNeeded = "inputNeededNotifEnabled"
)

// MonitorPushSuffix is Claude Code's paragraph appended to Monitor's
// description when PushNotification is enabled.
const MonitorPushSuffix = "\n\nWhen an event lands that the user would want to act on now — an error appeared, the status they were waiting on flipped — send a PushNotification. Not every event is worth a push; the ones that change what they'd do next are."

// inputNeededDelay lets a hook or a prompt tool answer a request before
// it counts as waiting for the user.
const inputNeededDelay = 1500 * time.Millisecond

// PushModule provides PushNotification, presence and input-needed pushes.
type PushModule struct {
	s      *Services
	Sender *push.Sender

	mu       sync.Mutex
	presence map[string]map[string]*clientPresence // session -> client -> state
	sent     map[string]bool                       // input-needed requests already pushed
}

type clientPresence struct {
	focusKnown, focused bool
	lastInteraction     time.Time
}

// PushOf returns the daemon's push module (nil when not loaded).
func PushOf(s *Services) *PushModule {
	for _, m := range s.moduleList() {
		if p, ok := m.(*PushModule); ok {
			return p
		}
	}
	return nil
}

// Name implements Module.
func (m *PushModule) Name() string { return PushModuleName }

// Init implements Module.
func (m *PushModule) Init(s *Services) error {
	m.s = s
	if m.Sender == nil {
		m.Sender = &push.Sender{Getenv: os.Getenv}
	}
	m.presence = map[string]map[string]*clientPresence{}
	m.sent = map[string]bool{}
	s.RegisterToolProvider(m.toolProvider)
	builtin.RegisterMonitorPromptSuffix(m.monitorSuffix)
	s.OnEvent(event.PermissionRequested, m.onPermissionRequested)
	s.OnEvent(event.InteractionRequested, m.onInteractionRequested)
	return nil
}

// Recover implements Module.
func (m *PushModule) Recover(context.Context) error { return nil }

// Close implements Module.
func (m *PushModule) Close(context.Context) error { return nil }

// settings reads a session's channels and switches.
func (m *PushModule) settings(ctx context.Context, sessionID string) (cfg *push.Config, agentPush, inputNeeded bool) {
	snap, err := m.s.SettingsForSession(ctx, sessionID)
	if err != nil || snap == nil {
		return nil, false, false
	}
	if v, ok := snap.Lookup(push.SettingKey); ok {
		if c, err := push.Parse(v); err == nil {
			cfg = c
		} else {
			m.s.log.Warn("push: ignoring the pushNotifications setting", "session", sessionID, "err", err)
		}
	}
	agentPush, _ = snap.Bool(settingAgentPush)
	inputNeeded, _ = snap.Bool(settingInputNeeded)
	return cfg, agentPush, inputNeeded
}

// enabled reports whether PushNotification is offered to a session: the
// pushNotifications setting is present (Claude Code's
// tengu_kairos_push_notifications gate).
func (m *PushModule) enabled(ctx context.Context, sessionID string) bool {
	cfg, _, _ := m.settings(ctx, sessionID)
	return cfg.Configured()
}

func (m *PushModule) monitorSuffix(sessionID string) string {
	cfg, agentPush, _ := m.settings(context.Background(), sessionID)
	if cfg.Configured() && agentPush {
		return MonitorPushSuffix
	}
	return ""
}

func (m *PushModule) toolProvider(ws *workspace.Workspace, info builtin.SessionInfo) ([]tools.Tool, error) {
	if info.SessionID == "" {
		return nil, nil
	}
	ctx := context.Background()
	if !m.enabled(ctx, info.SessionID) {
		return nil, nil
	}
	sid := info.SessionID
	t := &push.Tool{
		SessionID: sid,
		Workspace: info.WorkspacePath,
		Settings: func(ctx context.Context) (*push.Config, bool) {
			cfg, agentPush, _ := m.settings(ctx, sid)
			return cfg, agentPush
		},
		Presence: func() push.Presence { return m.Presence(context.Background(), sid) },
		Send:     m.send,
		Getenv:   envx.Get,
	}
	if sess, err := m.s.SessionGet(ctx, sid); err == nil {
		t.SessionName = sess.Name
	}
	return []tools.Tool{t}, nil
}

func (m *PushModule) send(ctx context.Context, cfg *push.Config, msg push.Message) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), push.DefaultTimeout)
	defer cancel()
	err := m.Sender.Send(ctx, cfg, msg)
	if err != nil {
		m.s.log.Warn("push: a channel refused the notification", "session", msg.SessionID, "kind", msg.Kind, "err", err)
	}
	return err
}

// ReportPresence records what a client's terminal reports: its focus
// (nil: unknown) and a keypress.
func (m *PushModule) ReportPresence(sessionID, clientID string, focused *bool, interacted bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	byClient := m.presence[sessionID]
	if byClient == nil {
		byClient = map[string]*clientPresence{}
		m.presence[sessionID] = byClient
	}
	p := byClient[clientID]
	if p == nil {
		p = &clientPresence{}
		byClient[clientID] = p
	}
	if focused != nil {
		p.focusKnown, p.focused = true, *focused
	}
	if interacted {
		p.lastInteraction = time.Now()
	}
}

// Presence merges the reports of the clients still attached to a
// session: focused when any reports focus, the latest keypress.
func (m *PushModule) Presence(ctx context.Context, sessionID string) push.Presence {
	attached := map[string]bool{}
	if atts, err := m.s.SessionAttachments(ctx, sessionID); err == nil {
		for _, a := range atts {
			attached[a.ClientID] = true
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var out push.Presence
	for client, p := range m.presence[sessionID] {
		if !attached[client] {
			delete(m.presence[sessionID], client)
			continue
		}
		out.Interactive = true
		if p.focusKnown {
			out.FocusKnown = true
			out.Focused = out.Focused || p.focused
		}
		if p.lastInteraction.After(out.LastInteraction) {
			out.LastInteraction = p.lastInteraction
		}
	}
	return out
}

func (m *PushModule) onPermissionRequested(ctx context.Context, env events.Envelope) {
	var p struct {
		ID string `json:"approval_id"`
	}
	_ = json.Unmarshal(env.Payload, &p)
	if p.ID == "" {
		return
	}
	go m.inputNeeded(context.WithoutCancel(ctx), env.SessionID, "approval:"+p.ID, "Claude needs your permission", func(ctx context.Context) bool {
		r, err := m.s.ApprovalGet(ctx, p.ID)
		return err == nil && r.State == permission.Pending
	})
}

func (m *PushModule) onInteractionRequested(ctx context.Context, env events.Envelope) {
	var p struct {
		ID   string `json:"interaction_id"`
		Kind string `json:"kind"`
	}
	_ = json.Unmarshal(env.Payload, &p)
	if p.ID == "" {
		return
	}
	text := "Claude needs your input"
	if p.Kind == "elicitation" {
		text = "An MCP server needs your input" // Claude Code's text for an MCP input request
	}
	go m.inputNeeded(context.WithoutCancel(ctx), env.SessionID, "interaction:"+p.ID, text, func(ctx context.Context) bool {
		return !m.interactionResolved(ctx, env.SessionID, env.Sequence, p.ID)
	})
}

// interactionResolved reports whether a later event ended the
// interaction.
func (m *PushModule) interactionResolved(ctx context.Context, sessionID string, after int64, id string) bool {
	list, err := m.s.EventsReplay(ctx, sessionID, after, 200, []string{event.InteractionAnswered, event.InteractionCancelled})
	if err != nil {
		return false
	}
	for _, e := range list {
		var p struct {
			ID string `json:"interaction_id"`
		}
		if json.Unmarshal(e.Payload, &p) == nil && p.ID == id {
			return true
		}
	}
	return false
}

// inputNeeded pushes "Push when actions required" (Claude Code's
// inputNeededNotifEnabled) for a request still waiting after a moment,
// when the user is away.
func (m *PushModule) inputNeeded(ctx context.Context, sessionID, key, text string, waiting func(context.Context) bool) {
	cfg, _, on := m.settings(ctx, sessionID)
	if !on || !cfg.HasTransport() {
		return
	}
	m.mu.Lock()
	if m.sent[key] {
		m.mu.Unlock()
		return
	}
	m.sent[key] = true
	m.mu.Unlock()
	timer := time.NewTimer(inputNeededDelay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return
	case <-timer.C:
	}
	if !waiting(ctx) {
		return
	}
	if p := m.Presence(ctx, sessionID); p.Interactive && envx.Get("CLAUDE_CODE_DISABLE_NOTIFICATION_PRESENCE_CHECK") == "" && p.Present(time.Now()) {
		return
	}
	msg := push.Message{Title: "sxh", Message: text, Kind: push.KindInputNeeded, SessionID: sessionID}
	if sess, err := m.s.SessionGet(ctx, sessionID); err == nil {
		msg.SessionName, msg.Workspace = sess.Name, sess.WorkspacePath
	}
	_ = m.send(ctx, cfg, msg)
}
