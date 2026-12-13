package extmodule

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/plugins"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
)

// `holdsTools` on UserPromptSubmit (OWN-032; Claude Code 2.1.337, the
// hook runner's `Fu` branch and `KDe`). For the hooks of Anthropic's
// official security-guidance plugin only (plugins.HoldsToolsPlugin):
// the prompt goes to the model without waiting for the hook, the hook's
// output is ignored, and the session's tools (and its Stop hooks) wait
// until the hook exits or times out. Claude Code takes this path for a
// command hook that is not `once` and whose timeout is at most 30
// seconds; any other hook that sets the key runs as an ordinary hook.

// holdsToolsMax is Claude Code's bound on the hook's timeout (`Auo`).
const holdsToolsMax = 30 * time.Second

// holdsToolsHook reports whether a plugin hook takes the holdsTools
// path.
func holdsToolsHook(p *plugins.Plugin, h hooks.Hook) bool {
	return h.Event == hooks.UserPromptSubmit && h.TypeOf() == config.HookCommand && !h.Once &&
		plugins.HoldsToolsPlugin(p.Name, p.Marketplace) && hooks.TimeoutOf(h) <= holdsToolsMax &&
		p.HoldsToolsSet(h.Event, h.Matcher, h.Command)
}

// holdsToolsPostHook reports whether a plugin's PostToolUse hook is a
// holdsTools hook (Claude Code 2.1.337 `v4i`): a command hook of the
// official plugin with holdsTools true, without async, asyncRewake or
// once, and with a stated timeout of at most 30 seconds.
func holdsToolsPostHook(p *plugins.Plugin, h hooks.Hook) bool {
	return h.Event == hooks.PostToolUse && h.TypeOf() == config.HookCommand && !h.Async && !h.AsyncRewake && !h.Once &&
		h.Timeout > 0 && h.Timeout <= holdsToolsMax &&
		plugins.HoldsToolsPlugin(p.Name, p.Marketplace) && p.HoldsToolsSet(h.Event, h.Matcher, h.Command)
}

// heldPostKey names a PostToolUse hook in snapshot.heldPost.
func heldPostKey(h hooks.Hook) string {
	return h.Plugin + "\x00" + h.Matcher + "\x00" + h.Command
}

// RewriteDroppedWarning is Claude Code's log line for a held PostToolUse
// hook that answers updatedToolOutput (`QLr`).
const RewriteDroppedWarning = "A PostToolUse hook that sets holdsTools tried to rewrite the output of a tool; the rewrite was dropped"

// dropsRewrite reports whether a PostToolUse hook's updatedToolOutput
// is dropped: the hook holds the tools and the call is the main
// session's (in a subagent Claude Code runs it as an ordinary hook).
// Claude Code sends the next request while such a hook runs and sends
// it again when the hook adds context or blocks; sxh waits for the hook
// first, which gives the model the same conversation.
func (m *Module) dropsRewrite(ctx context.Context, snap *snapshot, sessionID string, h hooks.Hook) bool {
	if snap == nil || !snap.heldPost[heldPostKey(h)] {
		return false
	}
	if _, _, sub := m.subagentOf(ctx, sessionID); sub {
		return false
	}
	m.app.Logger().Warn(RewriteDroppedWarning)
	return true
}

// holdsToolsHooks are the loop hooks of the hold: a tool call and the
// end of the turn (its Stop hooks) wait for the held hooks.
func (m *Module) holdsToolsHooks() *agent.Hooks {
	return &agent.Hooks{
		BeforeToolCall: []func(context.Context, *agent.ToolCallInfo) (*tools.Result, error){
			func(ctx context.Context, call *agent.ToolCallInfo) (*tools.Result, error) {
				m.waitToolHolds(ctx, call.SessionID)
				return nil, nil
			},
		},
		BeforeFinish: []func(context.Context, agent.TurnInfo) string{
			func(ctx context.Context, info agent.TurnInfo) string {
				m.waitToolHolds(ctx, info.SessionID)
				return ""
			},
		},
	}
}

// waitToolHolds blocks until the session's held hooks have ended.
func (m *Module) waitToolHolds(ctx context.Context, sessionID string) {
	m.mu.Lock()
	holds := append([]chan struct{}(nil), m.toolHolds[sessionID]...)
	m.mu.Unlock()
	for _, done := range holds {
		select {
		case <-done:
		case <-ctx.Done():
			return
		}
	}
}

// holdsToolsTurnStart starts the held UserPromptSubmit hooks of a
// prompt without waiting for them. A subagent's prompt has no hold
// (Claude Code holds the main session's tools only): there the hooks
// run as ordinary ones.
func (m *Module) holdsToolsTurnStart(ctx context.Context, t application.TurnStart) (application.TurnStartDecision, error) {
	snap := m.sessionView(ctx, t.SessionID)
	if snap == nil || snap.off || len(snap.heldHooks) == 0 {
		return application.TurnStartDecision{}, nil
	}
	payload := hooks.Payload{SessionID: t.SessionID, TurnID: t.TurnID, Prompt: t.Input, Source: promptSource(t)}
	if _, _, sub := m.subagentOf(ctx, t.SessionID); sub {
		res := m.runner.DispatchObserved(ctx, snap.heldHooks, hooks.UserPromptSubmit, "", t.WorkspacePath, payload, hooks.Observer{
			Done: func(o hooks.Outcome) { m.record(t.SessionID, t.TurnID, "", "", o) },
		})
		if res.Blocked {
			return application.TurnStartDecision{Block: true, Reason: res.Reason}, nil
		}
		return application.TurnStartDecision{AdditionalContext: strings.Join(hookTexts(hooks.UserPromptSubmit, "", res), "\n\n")}, nil
	}
	done := make(chan struct{})
	m.mu.Lock()
	if m.toolHolds == nil {
		m.toolHolds = map[string][]chan struct{}{}
	}
	m.toolHolds[t.SessionID] = append(m.toolHolds[t.SessionID], done)
	m.mu.Unlock()
	bg := context.WithoutCancel(ctx)
	var used []string
	for _, h := range snap.heldHooks {
		if h.Plugin != "" {
			used = append(used, h.Plugin)
		}
	}
	m.notePluginsUsed(snap, used...)
	go func() {
		defer func() {
			m.mu.Lock()
			list := m.toolHolds[t.SessionID]
			for i, c := range list {
				if c == done {
					list = append(list[:i:i], list[i+1:]...)
					break
				}
			}
			if len(list) == 0 {
				delete(m.toolHolds, t.SessionID)
			} else {
				m.toolHolds[t.SessionID] = list
			}
			m.mu.Unlock()
			close(done)
		}()
		m.runner.DispatchObserved(bg, snap.heldHooks, hooks.UserPromptSubmit, "", t.WorkspacePath, payload, hooks.Observer{
			Done: func(o hooks.Outcome) { m.heldHookDone(bg, t, o) },
		})
	}()
	return application.TurnStartDecision{}, nil
}

// heldHookDone handles the end of a held hook: its output is ignored,
// and a hook that did not end well is reported (Claude Code's system
// warning).
func (m *Module) heldHookDone(ctx context.Context, t application.TurnStart, o hooks.Outcome) {
	m.record(t.SessionID, t.TurnID, "", "", o)
	name := hooks.HookName(hooks.UserPromptSubmit, "")
	label := o.Hook.Label()
	if strings.TrimSpace(o.Stdout) != "" {
		m.app.Logger().Warn(fmt.Sprintf("Hooks: %s [%s] sets holdsTools, so its output is ignored", name, label))
	}
	if text := HeldHookWarning(name, o); text != "" {
		m.hookRow(ctx, hookRun{log: t.SessionID, turnID: t.TurnID}, map[string]any{
			"subtype": RowHookSystemMessage, "hook_name": name, "hook_event": hooks.UserPromptSubmit,
			"command": clipText(label, maxEventCommand), "text": text, "content": text, "level": "warning",
		})
	}
}

// HeldHookWarning is Claude Code's warning for a held hook that timed
// out, could not start or failed ("" when it ended well), with "Claude"
// read as "sxh".
func HeldHookWarning(name string, o hooks.Outcome) string {
	var what string
	switch {
	case o.TimedOut:
		what = fmt.Sprintf("did not finish within %d seconds of the message", int(hooks.TimeoutOf(o.Hook)/time.Second))
	case o.ExitCode < 0:
		what = "could not start"
	case o.ExitCode != 0:
		what = fmt.Sprintf("failed with exit code %d", o.ExitCode)
	default:
		return ""
	}
	text := fmt.Sprintf("%s hook [%s] %s. sxh's tools no longer wait for it, so its work may not be done. Start sxh with --debug to see its output.", name, o.Hook.Label(), what)
	if o.Hook.Plugin != "" {
		text += "\nThis hook comes from the " + o.Hook.Plugin + " plugin."
	}
	return text
}
