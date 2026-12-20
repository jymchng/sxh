package extmodule

import (
	"context"
	"github.com/sxh-io/sxh/internal/application"
	"strings"

	"github.com/sxh-io/sxh/internal/hooks"
)

// Setup hooks (Claude Code's --init, --init-only and --maintenance):
// hooks.run_setup runs a session's Setup hooks with the trigger "init"
// or "maintenance" (the matcher). Their additionalContext joins the
// context of the session's next turn. Feature "setup_hooks".

// MethodHooksRunSetup runs the Setup hooks of a session (controller).
const MethodHooksRunSetup = "hooks.run_setup"

// SetupResult is the result of hooks.run_setup.
type SetupResult struct {
	// Ran is the number of hooks that ran.
	Ran int `json:"ran"`
	// Blocked: a hook exited 2 (or answered block); Reason says why.
	Blocked bool   `json:"blocked"`
	Reason  string `json:"reason,omitempty"`
	// Messages are the hooks' messages (failures, stderr), in order.
	Messages []string `json:"messages,omitempty"`
}

// RunSetup runs the session's Setup hooks for trigger. With
// sessionStart it then runs the SessionStart hooks (source "startup")
// too, which the session's first turn then does not run again (Claude
// Code's --init-only).
func (m *Module) RunSetup(ctx context.Context, sessionID, trigger string, sessionStart bool) (SetupResult, error) {
	if trigger != "init" && trigger != "maintenance" {
		return SetupResult{}, invalid(`trigger must be "init" or "maintenance"`)
	}
	snap := m.sessionView(ctx, sessionID)
	if snap == nil || snap.off {
		return SetupResult{}, nil
	}
	var res hooks.Result
	var texts, ssTexts []string
	if len(hooks.Select(snap.hooks, hooks.Setup, trigger)) > 0 {
		res = m.run(ctx, snap, hookRun{log: sessionID}, hooks.Setup, trigger, snap.workspace, hooks.Payload{
			SessionID: sessionID, Trigger: trigger,
		})
		texts = hookTexts(hooks.Setup, trigger, res)
	}
	if sessionStart && !res.Blocked {
		m.mu.Lock()
		first := !m.started[sessionID]
		m.started[sessionID] = true
		m.mu.Unlock()
		if first && len(hooks.Select(snap.hooks, hooks.SessionStart, "startup")) > 0 {
			ss := m.run(ctx, snap, hookRun{log: sessionID, cannotBlock: "SessionStart hooks cannot block"}, hooks.SessionStart, "startup", snap.workspace, hooks.Payload{
				SessionID: sessionID, Source: "startup",
			})
			res.Outcomes = append(res.Outcomes, ss.Outcomes...)
			ssTexts = hookTexts(hooks.SessionStart, "startup", ss)
		}
	}
	out := SetupResult{Ran: len(res.Outcomes), Blocked: res.Blocked, Reason: res.Reason}
	for _, o := range res.Outcomes {
		if o.Message != "" {
			out.Messages = append(out.Messages, o.Message)
		}
	}
	if texts = append(texts, ssTexts...); len(texts) > 0 {
		m.mu.Lock()
		if m.setupContext == nil {
			m.setupContext = map[string]string{}
		}
		m.setupContext[sessionID] = strings.Join(texts, "\n\n")
		m.mu.Unlock()
	}
	return out, nil
}

// takeSetupContext returns and forgets the Setup hooks' context of a
// session.
func (m *Module) takeSetupContext(sessionID string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	v := m.setupContext[sessionID]
	delete(m.setupContext, sessionID)
	return v
}

// MethodHooksSessionStart runs the SessionStart hooks of a session now
// (controller): an interactive client calls it when it opens a session
// and after /clear.
const MethodHooksSessionStart = "hooks.session_start"

// RunSessionStart runs the session's SessionStart hooks now, when they
// did not run yet in this daemon's life, and keeps what they say for
// the first model request of the next turn. Claude Code 2.1.351 runs
// them when the session opens and at once on /clear, before any prompt
// (docs/cc-parity/captures/cc-2.1.351/hooks-session-start; D347-29):
// the row "SessionStart:clear says: …" is on the screen above the
// "/clear" row. The source is the one the first turn would give
// (sessionStartSource). The first turn does not run them again.
func (m *Module) RunSessionStart(ctx context.Context, sessionID string) (SetupResult, error) {
	snap := m.sessionView(ctx, sessionID)
	if snap == nil || snap.off {
		return SetupResult{}, nil
	}
	if _, _, sub := m.subagentOf(ctx, sessionID); sub {
		return SetupResult{}, nil
	}
	// One at a time per session: a second caller waits for the first
	// one's hooks, so that what it does next comes after their rows.
	m.mu.Lock()
	if m.startRuns == nil {
		m.startRuns = map[string]chan struct{}{}
	}
	if wait, running := m.startRuns[sessionID]; running {
		m.mu.Unlock()
		select {
		case <-wait:
		case <-ctx.Done():
		}
		return SetupResult{}, nil
	}
	first := !m.started[sessionID]
	if !first {
		m.mu.Unlock()
		return SetupResult{}, nil
	}
	m.started[sessionID] = true
	done := make(chan struct{})
	m.startRuns[sessionID] = done
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.startRuns, sessionID)
		m.mu.Unlock()
		close(done)
	}()
	// What the first turn starts with the session (onTurnStart).
	go m.armPluginMonitors(context.WithoutCancel(ctx), sessionID, snap, "")
	m.ensureFileWatch(sessionID, snap)
	t := application.TurnStart{SessionID: sessionID, WorkspacePath: snap.workspace}
	source := m.sessionStartSource(ctx, t)
	if len(hooks.Select(snap.hooks, hooks.SessionStart, source)) == 0 {
		return SetupResult{}, nil
	}
	res := m.run(ctx, snap, hookRun{log: sessionID, cannotBlock: "SessionStart hooks cannot block"},
		hooks.SessionStart, source, snap.workspace, m.sessionStartPayload(ctx, t, source))
	texts := hookTexts(hooks.SessionStart, source, res)
	texts = append(texts, m.applySessionHookFields(ctx, t, res)...)
	out := SetupResult{Ran: len(res.Outcomes)}
	for _, o := range res.Outcomes {
		if o.Message != "" {
			out.Messages = append(out.Messages, o.Message)
		}
	}
	if len(texts) > 0 {
		m.mu.Lock()
		if m.setupContext == nil {
			m.setupContext = map[string]string{}
		}
		if prev := m.setupContext[sessionID]; prev != "" {
			texts = append([]string{prev}, texts...)
		}
		m.setupContext[sessionID] = strings.Join(texts, "\n\n")
		m.mu.Unlock()
	}
	return out, nil
}
