package extmodule

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
)

// Event type names of this area.
const (
	// EventHookExecuted (durable) records one hook run. Payload: {event,
	// matcher, command, scope, source, exit_code, blocked, timed_out,
	// duration_ms, message?, turn_id?, tool?, call_id?}.
	EventHookExecuted = "hook.executed"
	// EventSkillLoaded (durable): the model loaded a skill. Payload:
	// {name, path, turn_id, call_id}.
	EventSkillLoaded = "skill.loaded"
)

// maxEventCommand bounds the command text copied into events.
const maxEventCommand = 512

// skillIndexBytes bounds the skill list added to the system prompt.
const skillIndexBytes = 16 << 10

func clipText(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

// record persists one hook run as a durable hook.executed event.
func (m *Module) record(sessionID, turnID, tool, callID string, o hooks.Outcome) {
	payload := map[string]any{
		"event":       o.Hook.Event,
		"matcher":     o.Hook.Matcher,
		"command":     clipText(o.Hook.Command, maxEventCommand),
		"scope":       o.Hook.Scope,
		"source":      o.Hook.Source,
		"exit_code":   o.ExitCode,
		"blocked":     o.Blocked,
		"timed_out":   o.TimedOut,
		"duration_ms": o.Duration.Milliseconds(),
	}
	if o.Message != "" {
		payload["message"] = o.Message
	}
	if turnID != "" {
		payload["turn_id"] = turnID
	}
	if tool != "" {
		payload["tool"] = tool
	}
	if callID != "" {
		payload["call_id"] = callID
	}
	// The hook already ran; its record must not be lost to a cancelled
	// turn context.
	if err := m.app.Events().Durable(context.Background(), sessionID, EventHookExecuted, payload); err != nil {
		m.app.Logger().Warn("extensions: hook.executed not recorded", "err", err)
	}
}

// sessionView returns the snapshot of a running turn's session (nil
// when the session is gone).
func (m *Module) sessionView(ctx context.Context, sessionID string) *snapshot {
	snap, err := m.view(ctx, sessionID, false)
	if err != nil {
		return nil
	}
	return snap
}

// loopHooks builds the agent-loop hooks of this area.
func (m *Module) loopHooks() *agent.Hooks {
	return &agent.Hooks{
		ContextBuilders: []agent.ContextBuilder{m.skillContext},
		BeforeToolCall:  []func(context.Context, *agent.ToolCallInfo) (*tools.Result, error){m.preToolUse},
		AfterToolCall:   []func(context.Context, *agent.ToolCallInfo, *tools.Result){m.postToolUse},
		OnTurnEnd:       []func(context.Context, agent.TurnEnd){m.onTurnEnd},
	}
}

// skillContext lists the session's skills in the system prompt.
func (m *Module) skillContext(ctx context.Context, info agent.TurnInfo) (string, error) {
	snap := m.sessionView(ctx, info.SessionID)
	if snap == nil || snap.off {
		return "", nil
	}
	return extensions.SkillIndex(snap.skills, skillIndexBytes), nil
}

// preToolUse runs PreToolUse hooks. A blocking hook denies the call:
// the model receives the reason as an error tool result, the tool does
// not run, and the durable hook.executed event (blocked=true) shows the
// denial to every client.
func (m *Module) preToolUse(ctx context.Context, call *agent.ToolCallInfo) (*tools.Result, error) {
	snap := m.sessionView(ctx, call.SessionID)
	if snap == nil || snap.off {
		return nil, nil
	}
	shell := monitorShellHooks(snap.hooks, call)
	if len(shell) == 0 && len(hooks.Select(snap.hooks, hooks.PreToolUse, call.Name)) == 0 {
		return nil, nil
	}
	observe := func(o hooks.Outcome) { m.record(call.SessionID, call.TurnID, call.Name, call.CallID, o) }
	res := m.runner.Dispatch(ctx, snap.hooks, hooks.PreToolUse, call.Name, call.WorkspacePath, hooks.Payload{
		SessionID: call.SessionID, TurnID: call.TurnID,
		ToolName: call.Name, ToolInput: call.Input, ToolUseID: call.CallID,
	}, observe)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if !res.Blocked && len(shell) > 0 {
		// BG-15: a Monitor command is a shell command, so the shell's
		// PreToolUse hooks run for it too, as in Claude Code (where a
		// "Bash" matcher fires for Monitor with tool_name Bash). Hooks
		// that also match "monitor" already ran above.
		res = m.runner.Dispatch(ctx, shell, hooks.PreToolUse, shellToolName, call.WorkspacePath, hooks.Payload{
			SessionID: call.SessionID, TurnID: call.TurnID,
			ToolName: shellToolName, ToolInput: call.Input, ToolUseID: call.CallID,
		}, observe)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	if res.Blocked {
		return &tools.Result{
			Output:  res.Reason,
			IsError: true,
			Data:    map[string]any{"blocked_by": "hook", "hook_event": hooks.PreToolUse},
		}, nil
	}
	return nil, nil
}

// postToolUse runs PostToolUse hooks. The tool already ran, so a block
// cannot undo it: the reason (and any additional context) is appended
// to the result the model sees.
func (m *Module) postToolUse(ctx context.Context, call *agent.ToolCallInfo, result *tools.Result) {
	snap := m.sessionView(ctx, call.SessionID)
	if snap == nil || snap.off || len(hooks.Select(snap.hooks, hooks.PostToolUse, call.Name)) == 0 {
		return
	}
	// A result produced by a blocking PreToolUse hook is not a tool run.
	if result.Data != nil && result.Data["blocked_by"] == "hook" {
		return
	}
	res := m.runner.Dispatch(ctx, snap.hooks, hooks.PostToolUse, call.Name, call.WorkspacePath, hooks.Payload{
		SessionID: call.SessionID, TurnID: call.TurnID,
		ToolName: call.Name, ToolInput: call.Input, ToolUseID: call.CallID,
		ToolResponse: map[string]any{"output": clipText(result.Output, 64<<10), "is_error": result.IsError},
	}, func(o hooks.Outcome) { m.record(call.SessionID, call.TurnID, call.Name, call.CallID, o) })
	var extra []string
	if res.Blocked {
		extra = append(extra, res.Reason)
	}
	extra = append(extra, res.Context...)
	if len(extra) > 0 {
		result.Output = strings.TrimRight(result.Output, "\n") + "\n\n[hook] " + strings.Join(extra, "\n[hook] ")
	}
}

// onTurnEnd runs Stop hooks. The turn is over, so nothing can be
// blocked; outcomes are recorded.
func (m *Module) onTurnEnd(ctx context.Context, end agent.TurnEnd) {
	snap := m.sessionView(ctx, end.SessionID)
	if snap == nil || snap.off || len(hooks.Select(snap.hooks, hooks.Stop, "")) == 0 {
		return
	}
	active := false
	m.runner.Dispatch(ctx, snap.hooks, hooks.Stop, "", snap.workspace, hooks.Payload{
		SessionID: end.SessionID, TurnID: end.TurnID,
		StopHookActive: &active, LastMessage: clipText(end.FinalText, 64<<10),
	}, func(o hooks.Outcome) {
		// A Stop hook cannot block anything in sxh; say so rather than
		// reporting a block that did not happen.
		if o.Blocked {
			o.Blocked = false
			if o.Message != "" {
				o.Message = "Stop hooks cannot block in sxh: " + o.Message
			}
		}
		m.record(end.SessionID, end.TurnID, "", "", o)
	})
}

// onTurnStart runs SessionStart hooks (first turn of the session, or
// the first turn after a daemon restart) and, for user turns,
// UserPromptSubmit hooks. A blocking UserPromptSubmit hook stops the
// turn before anything reaches the model.
func (m *Module) onTurnStart(ctx context.Context, t application.TurnStart) (application.TurnStartDecision, error) {
	var dec application.TurnStartDecision
	snap := m.sessionView(ctx, t.SessionID)
	if snap == nil || snap.off {
		return dec, nil
	}
	var extra []string

	m.mu.Lock()
	first := !m.started[t.SessionID]
	m.started[t.SessionID] = true
	m.mu.Unlock()
	if first {
		// Plugin monitors start with the session (BG-20), off the session
		// actor (starting one commits records and spawns a process).
		go m.armPluginMonitors(context.WithoutCancel(ctx), t.SessionID, snap, "")
	}
	if first && len(hooks.Select(snap.hooks, hooks.SessionStart, "")) > 0 {
		// The current turn may not be stored yet (a fresh submit is
		// inserted after the hooks ran), so look for any other turn.
		source := "startup"
		if turns, err := m.app.TurnList(ctx, t.SessionID, 2); err == nil {
			for _, tr := range turns {
				if tr.ID != t.TurnID {
					source = "resume" // earlier turns: the daemon restarted
					break
				}
			}
		}
		res := m.runner.Dispatch(ctx, snap.hooks, hooks.SessionStart, source, t.WorkspacePath, hooks.Payload{
			SessionID: t.SessionID, TurnID: t.TurnID, Source: source,
		}, func(o hooks.Outcome) {
			o.Blocked = false // SessionStart cannot block
			m.record(t.SessionID, t.TurnID, "", "", o)
		})
		extra = append(extra, res.Context...)
	}

	if len(hooks.Select(snap.hooks, hooks.UserPromptSubmit, "")) > 0 {
		// BG-21: as in Claude Code, UserPromptSubmit also fires for every
		// automatic input that reaches the model as a prompt (a monitor
		// event or end, a process-exit or agent-completion notice, a
		// scheduled prompt, a peer message), once per input; "source"
		// tells it from a typed prompt.
		res := m.runner.Dispatch(ctx, snap.hooks, hooks.UserPromptSubmit, "", t.WorkspacePath, hooks.Payload{
			SessionID: t.SessionID, TurnID: t.TurnID, Prompt: t.Input, Source: promptSource(t),
		}, func(o hooks.Outcome) { m.record(t.SessionID, t.TurnID, "", "", o) })
		if res.Blocked {
			return application.TurnStartDecision{Block: true, Reason: res.Reason}, nil
		}
		extra = append(extra, res.Context...)
	}
	dec.AdditionalContext = strings.Join(extra, "\n\n")
	return dec, nil
}

// onPermissionRequested runs Notification hooks when a session needs
// the user (an approval is waiting).
func (m *Module) onPermissionRequested(ctx context.Context, env events.Envelope) {
	if !m.firstSeen(env.ID) {
		return
	}
	snap := m.sessionView(ctx, env.SessionID)
	const kind = "permission_prompt"
	if snap == nil || snap.off || len(hooks.Select(snap.hooks, hooks.Notification, kind)) == 0 {
		return
	}
	var p struct {
		Tool    string `json:"tool"`
		Summary string `json:"summary"`
		TurnID  string `json:"turn_id"`
	}
	_ = json.Unmarshal(env.Payload, &p)
	msg := "sxh needs your permission to use " + p.Tool
	if p.Summary != "" {
		msg += ": " + p.Summary
	}
	m.runner.Dispatch(ctx, snap.hooks, hooks.Notification, kind, snap.workspace, hooks.Payload{
		SessionID: env.SessionID, TurnID: p.TurnID, Message: msg, NotificationType: kind,
	}, func(o hooks.Outcome) {
		o.Blocked = false
		m.record(env.SessionID, p.TurnID, "", "", o)
	})
}

// RunPreCompact runs PreCompact hooks for a session. trigger is
// "manual" or "auto". It exists for the compaction workstream, which
// looks this module up by name; PreCompact cannot block.
func (m *Module) RunPreCompact(ctx context.Context, sessionID, trigger string) {
	snap := m.sessionView(ctx, sessionID)
	if snap == nil || snap.off {
		return
	}
	m.runner.Dispatch(ctx, snap.hooks, hooks.PreCompact, trigger, snap.workspace, hooks.Payload{
		SessionID: sessionID, Trigger: trigger,
	}, func(o hooks.Outcome) {
		o.Blocked = false
		m.record(sessionID, "", "", "", o)
	})
}

// shellToolName is the shell tool, whose hooks also guard monitor
// commands.
const shellToolName = "execute_shell"

// monitorShellHooks returns the PreToolUse hooks of the shell tool that
// a command-based monitor call must also run: those matching
// execute_shell and not already matching the monitor tool.
func monitorShellHooks(list []hooks.Hook, call *agent.ToolCallInfo) []hooks.Hook {
	if call.Name != "monitor" {
		return nil
	}
	var in struct {
		Command string `json:"command"`
	}
	if json.Unmarshal(call.Input, &in) != nil || strings.TrimSpace(in.Command) == "" {
		return nil
	}
	var out []hooks.Hook
	for _, h := range list {
		if h.Event == hooks.PreToolUse && hooks.Match(h.Matcher, shellToolName) && !hooks.Match(h.Matcher, call.Name) {
			out = append(out, h)
		}
	}
	return out
}

// promptSource is the UserPromptSubmit "source" of a turn: empty for a
// typed prompt, otherwise the input's trigger (monitor_event,
// monitor_ended, process_exit, schedule, …) or its source.
func promptSource(t application.TurnStart) string {
	if t.Source == application.SourceUser || t.Source == "" {
		return ""
	}
	if tr := t.Meta["trigger"]; tr != "" {
		return tr
	}
	return t.Source
}
