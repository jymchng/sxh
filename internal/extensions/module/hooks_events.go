package extmodule

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
)

// The hook events of Claude Code 2.1.337 beyond the original set: their
// payloads, matchers and answers follow its bundle (hooks payload
// builders uka, fka, O6o, AYi, xYi; the /hooks descriptions of F7n).

// permissionDeniedRetryText is the meta message Claude Code adds when a
// PermissionDenied hook answers retry: true (I_n).
const permissionDeniedRetryText = "The PermissionDenied hook indicated you may retry this tool call."

// additionalContextText words a hook's additionalContext for the model
// (Claude Code's hook_additional_context).
func additionalContextText(label string, texts []string) string {
	return label + " hook additional context: " + strings.Join(texts, "\n")
}

// blockingErrorText words a hook's exit-2 or "block" answer for the
// model (Claude Code's hook_blocking_error).
func blockingErrorText(label string, o hooks.Outcome) string {
	return label + ` hook blocking error from command: "` + o.Hook.Command + `": [` + o.Hook.Command + "]: " + o.Message
}

// postToolUseFailure runs PostToolUseFailure hooks for a call that ran
// and failed: exit 2 or "block" and additionalContext reach the model
// after the error (the call is not run again).
func (m *Module) postToolUseFailure(ctx context.Context, call *agent.ToolCallInfo, result *tools.Result) {
	snap := m.sessionView(ctx, call.SessionID)
	if snap == nil || snap.off || len(hooks.Select(snap.hooks, hooks.PostToolUseFailure, call.Name)) == 0 {
		return
	}
	interrupted := ctx.Err() != nil || result.Data != nil && result.Data["interrupted"] == true
	payload := hooks.Payload{
		SessionID: call.SessionID, TurnID: call.TurnID,
		ToolName: call.Name, ToolInput: call.Input, ToolUseID: call.CallID,
		Error: clipText(result.Output, 64<<10), IsInterrupt: &interrupted,
	}
	if result.Duration > 0 {
		ms := result.Duration.Milliseconds()
		payload.DurationMS = &ms
	}
	res := m.run(context.WithoutCancel(ctx), snap, hookRun{log: call.SessionID, turnID: call.TurnID, tool: call.Name, callID: call.CallID},
		hooks.PostToolUseFailure, call.Name, call.WorkspacePath, payload)
	label := hooks.PostToolUseFailure + ":" + call.Name
	var extra []string
	for _, o := range res.Outcomes {
		if o.Blocked && !o.Stopped {
			extra = append(extra, blockingErrorText(label, o))
		}
	}
	if len(res.Context) > 0 {
		extra = append(extra, additionalContextText(label, res.Context))
	}
	if len(extra) > 0 {
		result.Output = strings.TrimRight(result.Output, "\n") + "\n\n" + strings.Join(extra, "\n\n")
	}
}

// permissionDenied runs PermissionDenied hooks when the auto mode
// classifier refused a call. Only "retry": true is read: the model is
// then told it may make the call again (not after a refusal without a
// verdict).
func (m *Module) permissionDenied(ctx context.Context, call *agent.ToolCallInfo, result *tools.Result) {
	decision, reason := tools.AutoModeDecision(*result)
	if decision != tools.AutoModeBlocked && decision != tools.AutoModeUnavailable {
		return
	}
	snap := m.sessionView(ctx, call.SessionID)
	if snap == nil || snap.off || len(hooks.Select(snap.hooks, hooks.PermissionDenied, call.Name)) == 0 {
		return
	}
	if reason == "" {
		reason = "Permission denied"
	}
	res := m.run(context.WithoutCancel(ctx), snap, hookRun{log: call.SessionID, turnID: call.TurnID, tool: call.Name, callID: call.CallID, cannotBlock: "PermissionDenied hooks cannot block"},
		hooks.PermissionDenied, call.Name, call.WorkspacePath, hooks.Payload{
			SessionID: call.SessionID, TurnID: call.TurnID,
			ToolName: call.Name, ToolInput: call.Input, ToolUseID: call.CallID, Reason: reason,
		})
	if decision != tools.AutoModeBlocked {
		return
	}
	for _, o := range res.Outcomes {
		if o.Retry {
			if result.Followup != "" {
				result.Followup += "\n\n"
			}
			result.Followup += permissionDeniedRetryText
			return
		}
	}
}

// postToolBatch runs PostToolBatch hooks once every call of a response
// has its result: additionalContext goes to the model once for the
// batch; exit 2, "block" or continue: false end the turn.
func (m *Module) postToolBatch(ctx context.Context, info agent.TurnInfo, batch []agent.ToolBatchCall) agent.ToolBatchOutcome {
	var out agent.ToolBatchOutcome
	snap := m.sessionView(ctx, info.SessionID)
	if snap == nil || snap.off || len(hooks.Select(snap.hooks, hooks.PostToolBatch, "")) == 0 {
		return out
	}
	calls := make([]hooks.BatchCall, 0, len(batch))
	for _, c := range batch {
		calls = append(calls, hooks.BatchCall{ToolName: c.Name, ToolInput: c.Input, ToolUseID: c.CallID, ToolResponse: clipText(c.Output, 64<<10)})
	}
	res := m.run(ctx, snap, hookRun{log: info.SessionID, turnID: info.TurnID},
		hooks.PostToolBatch, "", info.WorkspacePath, hooks.Payload{SessionID: info.SessionID, TurnID: info.TurnID, ToolCalls: calls})
	if len(res.Context) > 0 {
		out.Context = []string{additionalContextText(hooks.PostToolBatch, res.Context)}
	}
	if res.Blocked {
		out.Stop = true
		out.Message = "Execution stopped by PostToolBatch hook"
		if o := res.Outcomes[len(res.Outcomes)-1]; o.Stopped && o.StopReason != "" {
			out.Message = o.StopReason
		} else if o.Message != "" && !o.Stopped {
			out.Message = o.Message
		}
	}
	return out
}

// stopFailureKind maps a turn's failure onto Claude Code's StopFailure
// error kinds (the matcher subject).
func stopFailureKind(err error) string {
	var pe *providers.Error
	if !errors.As(err, &pe) {
		return "unknown"
	}
	switch pe.Kind {
	case providers.ErrRateLimit:
		return "rate_limit"
	case providers.ErrOverloaded:
		return "overloaded"
	case providers.ErrAuth:
		return "authentication_failed"
	case providers.ErrBadRequest:
		if pe.StatusCode == http.StatusNotFound {
			return "model_not_found"
		}
		return "invalid_request"
	case providers.ErrServer:
		return "server_error"
	}
	return "unknown"
}

// turnInterrupted reports whether a turn ended by an interrupt (a stop
// or a refused permission) rather than a failure.
func turnInterrupted(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, agent.ErrInterrupted)
}

// stopFailure runs StopFailure hooks instead of Stop when an API error
// ended the turn. Their output and exit codes are ignored.
func (m *Module) stopFailure(ctx context.Context, snap *snapshot, end agent.TurnEnd) {
	kind := stopFailureKind(end.Err)
	if len(hooks.Select(snap.hooks, hooks.StopFailure, kind)) == 0 {
		return
	}
	m.run(ctx, snap, hookRun{log: end.SessionID, turnID: end.TurnID, cannotBlock: "StopFailure hooks cannot block"},
		hooks.StopFailure, kind, snap.workspace, hooks.Payload{
			SessionID: end.SessionID, TurnID: end.TurnID, Error: kind,
			ErrorDetails: clipText(end.Err.Error(), 8<<10), LastMessage: clipText(end.FinalText, 64<<10),
		})
}

// interrupt runs Interrupt hooks when the main conversation's turn was
// interrupted: a person's stop (source user, reason stop) or a refused
// permission (reason permission_denied). Output and exit codes are
// ignored.
func (m *Module) interrupt(ctx context.Context, snap *snapshot, end agent.TurnEnd) {
	source, reason := "user", "stop"
	if errors.Is(end.Err, agent.ErrInterrupted) {
		reason = "permission_denied"
	}
	if len(hooks.Select(snap.hooks, hooks.Interrupt, source)) == 0 {
		return
	}
	m.run(ctx, snap, hookRun{log: end.SessionID, turnID: end.TurnID, cannotBlock: "Interrupt hooks cannot block"},
		hooks.Interrupt, source, snap.workspace, hooks.Payload{
			SessionID: end.SessionID, TurnID: end.TurnID, Source: source, Reason: reason,
		})
}

// preSkillShellCommand runs PreSkillShellCommand hooks before an inline
// shell command (!`cmd`) of a skill or command runs. by is
// "skill:<name>" or "command:<name>"; a model's Skill call (callID set)
// is invoked_by "claude", the user's /command "user". Exit 2, "block",
// a permissionDecision other than allow, or any updatedInput keep the
// command from running; a hook that fails or times out does not.
func (m *Module) preSkillShellCommand(ctx context.Context, sessionID, turnID, callID, by, command string) (blocked bool, reason string) {
	snap := m.sessionView(ctx, sessionID)
	if snap == nil || snap.off || len(hooks.Select(snap.hooks, hooks.PreSkillShellCommand, shellToolName)) == 0 {
		return false, ""
	}
	kind, name, _ := strings.Cut(by, ":")
	invokedBy := "user"
	if callID != "" {
		invokedBy = "claude"
	}
	source := ""
	if kind == "skill" {
		if sk, ok := snap.skill(name); ok {
			source, _, _ = strings.Cut(skillSourceLabel(sk), ":")
		}
	}
	input, _ := json.Marshal(map[string]any{"command": command})
	res := m.run(ctx, snap, hookRun{log: sessionID, turnID: turnID, tool: shellToolName},
		hooks.PreSkillShellCommand, shellToolName, snap.workspace, hooks.Payload{
			SessionID: sessionID, TurnID: turnID, ToolName: shellToolName, ToolInput: input,
			ToolUseID: "toolu_skill_" + newHookID(), CommandName: name, CommandSource: source, InvokedBy: invokedBy,
		})
	for _, o := range res.Outcomes {
		switch {
		case o.Blocked:
			return true, o.Message
		case o.Decision == "ask" || o.Decision == "defer":
			return true, nonEmpty(o.Message, "the hook asked to "+o.Decision)
		case len(o.UpdatedInput) > 0:
			return true, nonEmpty(o.Message, "the hook changed the command")
		}
	}
	return false, ""
}

func nonEmpty(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}

// newHookID is a fresh id for a tool_use_id that names no transcript
// call.
func newHookID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// userPromptExpansion runs UserPromptExpansion hooks when a user-typed
// command (a custom command, a skill or an MCP prompt) expands into a
// prompt: exit-0 stdout and additionalContext reach the model; exit 2,
// "block" or continue: false stop the turn before the model sees it.
func (m *Module) userPromptExpansion(ctx context.Context, snap *snapshot, t application.TurnStart) application.TurnStartDecision {
	name := t.Meta[turn.MetaCommandName]
	if name == "" || t.Source != application.SourceUser || len(hooks.Select(snap.hooks, hooks.UserPromptExpansion, name)) == 0 {
		return application.TurnStartDecision{}
	}
	args := t.Meta[turn.MetaCommandArgs]
	line := agent.CommandLine(name, args)
	kind, source := "slash_command", ""
	if strings.HasPrefix(name, "mcp__") || strings.Contains(name, ":") && strings.HasSuffix(name, "(MCP)") {
		kind, source = "mcp_prompt", "mcp"
	} else if sk, ok := snap.skill(name); ok {
		source, _, _ = strings.Cut(skillSourceLabel(sk), ":")
	}
	res := m.run(ctx, snap, hookRun{log: t.SessionID, turnID: t.TurnID}, hooks.UserPromptExpansion, name, t.WorkspacePath, hooks.Payload{
		SessionID: t.SessionID, TurnID: t.TurnID, ExpansionType: kind,
		CommandName: name, CommandArgs: args, CommandSource: source, Prompt: line,
	})
	if res.Blocked {
		o := res.Outcomes[len(res.Outcomes)-1]
		if o.Stopped {
			return application.TurnStartDecision{Block: true, Reason: "Operation stopped by hook: " + o.StopReason}
		}
		reason := "UserPromptExpansion operation blocked by hook:\n" + o.Message
		if !o.SuppressOriginalPrompt {
			reason += "\n\nOriginal prompt: " + line
		}
		return application.TurnStartDecision{Block: true, Reason: reason}
	}
	return application.TurnStartDecision{AdditionalContext: strings.Join(hookTexts(hooks.UserPromptExpansion, "", res), "\n\n")}
}
