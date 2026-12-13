package extmodule

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/envx"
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

// heldPostGate is Claude Code's gate of the held PostToolUse path for a
// call on the named provider (plugins.HeldPostToolUseOn).
var heldPostGate = func(m *Module, providerName string) bool {
	return plugins.HeldPostToolUseOn(m.app.ProviderType(providerName) == "anthropic", envx.Lookup)
}

// heldPostHooks splits the PostToolUse hooks of a call: those that hold
// the tools (Claude Code 2.1.337 `v4i`: the snapshot's heldPost, the
// main session, the gate on) and the others. With none held, rest is
// snap.hooks.
func (m *Module) heldPostHooks(ctx context.Context, snap *snapshot, call *agent.ToolCallInfo) (held, rest []hooks.Hook) {
	if len(snap.heldPost) == 0 {
		return nil, snap.hooks
	}
	for _, h := range hooks.Select(snap.hooks, hooks.PostToolUse, call.Name) {
		if snap.heldPost[heldPostKey(h)] {
			held = append(held, h)
		}
	}
	if len(held) == 0 || !heldPostGate(m, call.ProviderName) {
		return nil, snap.hooks
	}
	if _, _, sub := m.subagentOf(ctx, call.SessionID); sub {
		return nil, snap.hooks
	}
	for _, h := range snap.hooks {
		if !(h.Event == hooks.PostToolUse && snap.heldPost[heldPostKey(h)]) {
			rest = append(rest, h)
		}
	}
	return held, rest
}

// heldPostRun is one held PostToolUse run (Claude Code's `TNe` entry):
// what its hooks said for the model once they ended.
type heldPostRun struct {
	turnID string
	done   chan struct{}
	// set when done is closed:
	said []string
	stop string
}

// startHeldPost runs the held PostToolUse hooks of a call without
// waiting for them (OWN-046): the call's result goes on at once, the
// session's tools and Stop hooks wait for them, and the loop sends its
// next request early (heldState). Their rewrite of the output is
// dropped with Claude Code's log line (`QLr`).
func (m *Module) startHeldPost(ctx context.Context, snap *snapshot, held []hooks.Hook, call *agent.ToolCallInfo, payload hooks.Payload) {
	run := &heldPostRun{turnID: call.TurnID, done: make(chan struct{})}
	hold := make(chan struct{})
	m.mu.Lock()
	if m.toolHolds == nil {
		m.toolHolds = map[string][]chan struct{}{}
	}
	if m.heldPost == nil {
		m.heldPost = map[string][]*heldPostRun{}
	}
	m.toolHolds[call.SessionID] = append(m.toolHolds[call.SessionID], hold)
	m.heldPost[call.SessionID] = append(m.heldPost[call.SessionID], run)
	m.mu.Unlock()
	cp := *snap
	cp.hooks = held
	bg := context.WithoutCancel(ctx)
	go func() {
		defer func() {
			m.mu.Lock()
			list := m.toolHolds[call.SessionID]
			for i, c := range list {
				if c == hold {
					list = append(list[:i:i], list[i+1:]...)
					break
				}
			}
			if len(list) == 0 {
				delete(m.toolHolds, call.SessionID)
			} else {
				m.toolHolds[call.SessionID] = list
			}
			m.mu.Unlock()
			close(run.done)
			close(hold)
		}()
		res := m.run(bg, &cp, hookRun{log: call.SessionID, turnID: call.TurnID, tool: call.Name, callID: call.CallID},
			hooks.PostToolUse, call.Name, call.WorkspacePath, payload)
		for _, o := range res.Outcomes {
			if len(o.UpdatedToolOutput) > 0 {
				m.app.Logger().Warn(RewriteDroppedWarning)
			}
			if o.Stopped && run.stop == "" {
				run.stop = nonEmpty(o.StopReason, "Execution stopped by PostToolUse hook")
			}
		}
		run.said = postToolUseFeedback(hooks.HookName(hooks.PostToolUse, call.Name), res)
	}()
}

// heldState is the loop's HeldHooks hook (Claude Code's `qka`): the
// ended runs give what they said (a stop only counts in its own turn)
// and leave; the runs of this turn still running make the request go
// early, and it is sent again when one of them said something
// (`gud`: context, a block or a stop).
func (m *Module) heldState(_ context.Context, info agent.TurnInfo) agent.Held {
	m.mu.Lock()
	runs := m.heldPost[info.SessionID]
	var out agent.Held
	var running []*heldPostRun
	var keep []*heldPostRun
	for _, r := range runs {
		select {
		case <-r.done:
			out.Said = append(out.Said, r.said...)
			if r.stop != "" && r.turnID == info.TurnID && out.Stop == "" {
				out.Stop = r.stop
			}
			continue
		default:
		}
		keep = append(keep, r)
		if r.turnID == info.TurnID {
			running = append(running, r)
		}
	}
	if len(keep) == 0 {
		delete(m.heldPost, info.SessionID)
	} else {
		m.heldPost[info.SessionID] = keep
	}
	m.mu.Unlock()
	if len(running) == 0 {
		return out
	}
	done := make(chan struct{})
	go func() {
		for _, r := range running {
			<-r.done
		}
		close(done)
	}()
	out.Running = done
	out.Resend = func() bool {
		for _, r := range running {
			if len(r.said) > 0 || r.stop != "" {
				return true
			}
		}
		return false
	}
	return out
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
		HeldHooks: []func(context.Context, agent.TurnInfo) agent.Held{m.heldState},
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
