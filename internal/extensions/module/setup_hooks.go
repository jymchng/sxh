package extmodule

import (
	"context"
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

// MethodHooksRunDirectoryAdded runs the DirectoryAdded hooks of a session
// (controller; feature directory_added_hooks): /add-dir calls it after it
// added a directory, as Claude Code 2.1.337 does.
const MethodHooksRunDirectoryAdded = "hooks.run_directory_added"

// DirectoryAddedResult is the result of hooks.run_directory_added:
// the system messages of the hooks that succeeded, and how many failed.
type DirectoryAddedResult struct {
	Ran      int      `json:"ran"`
	Messages []string `json:"messages"`
	Failed   int      `json:"failed"`
}

// RunDirectoryAdded runs the session's DirectoryAdded hooks for dir
// (source: the matcher, "slash_command" for /add-dir).
func (m *Module) RunDirectoryAdded(ctx context.Context, sessionID, dir, source string) (DirectoryAddedResult, error) {
	out := DirectoryAddedResult{Messages: []string{}}
	if strings.TrimSpace(dir) == "" {
		return out, invalid("directory is required")
	}
	if source == "" {
		source = "slash_command"
	}
	snap := m.sessionView(ctx, sessionID)
	if snap == nil || snap.off || len(hooks.Select(snap.hooks, hooks.DirectoryAdded, source)) == 0 {
		return out, nil
	}
	res := m.run(ctx, snap, hookRun{log: sessionID, cannotBlock: "DirectoryAdded hooks cannot block"}, hooks.DirectoryAdded, source, snap.workspace, hooks.Payload{
		SessionID: sessionID, Directory: dir, Source: source,
	})
	out.Ran = len(res.Outcomes)
	for _, o := range res.Outcomes {
		switch {
		case o.ExitCode != 0:
			out.Failed++
		case o.Message != "":
			out.Messages = append(out.Messages, o.Message)
		}
	}
	return out, nil
}
