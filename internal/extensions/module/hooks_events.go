package extmodule

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/interactions"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/workspace"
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
	if o.JSON {
		// A decision in the output: its reason alone (2.1.354, live, wpre).
		return label + ` hook blocking error from command: "` + o.Hook.Command + `": ` + o.Message
	}
	return label + ` hook blocking error from command: "` + o.Hook.Command + `": [` + o.Hook.Command + "]: " + o.Message + stderrEnd(o)
}

// stderrEnd is the white space a hook that ended with exit code 2 wrote
// after its message: Claude Code gives the model the hook's stderr as it
// is (2.1.354, live, yhook and wpre: "…: nope\n").
func stderrEnd(o hooks.Outcome) string {
	if o.ExitCode != 2 || o.Message == "" {
		return ""
	}
	said := strings.TrimRight(o.Stderr, " \t\r\n")
	if !strings.HasSuffix(said, o.Message) {
		return ""
	}
	return o.Stderr[len(said):]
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
	addHookNotes(result, extra)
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

// addHookNotes puts what hooks said after a tool's result, each in a
// system reminder (Claude Code 2.1.354: a system message after the
// results, where the model takes one; live, wpre).
func addHookNotes(result *tools.Result, notes []string) {
	for _, n := range notes {
		if result.Followup != "" {
			result.Followup += "\n"
		}
		result.Followup += systemReminder(n)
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
		out.Context = []string{systemReminder(additionalContextText(hooks.PostToolBatch, res.Context))}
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
			return promptStopped(o.StopReason)
		}
		if o.SuppressOriginalPrompt {
			line = ""
		}
		return promptRefused("UserPromptExpansion", o.Message, o.Message, line)
	}
	return application.TurnStartDecision{AdditionalContext: strings.Join(hookTexts(hooks.UserPromptExpansion, "", res), "\n\n")}
}

// modelSwitchSource is the source of a model change made through
// session.configure (Claude Code's "command" for /model; "sdk" for its
// set_model control request, what a headless client sends).
func (m *Module) modelSwitchSource(sess *session.Session) string {
	if sess.Config[application.ConfigEntrypoint] == application.EntrypointHeadless {
		return "sdk"
	}
	return "command"
}

// preModelSwitch runs PreModelSwitch hooks before session.configure
// changes the session's model (a ConfigModel validator), as Claude Code
// 2.1.337's hka: a block (exit 2, "block", permissionDecision deny or a
// timeout) refuses the change with Claude Code's text and wins over
// "ask"; "ask" refuses it with -32004 data {reason: "confirm_required",
// hook_event, model, message} so an interactive client can show Claude
// Code's confirmation and send the switch again with
// confirm_model_switch (the hooks then do not run again); a headless
// session cannot ask. The model before the change is remembered for
// the PostModelSwitch hooks.
func (m *Module) preModelSwitch(ctx context.Context, c application.ConfigCheck) error {
	if c.Session == nil {
		return nil
	}
	_, from := m.app.ModelSelection(c.Session)
	next := *c.Session
	next.Config = map[string]string{}
	for k, v := range c.Current {
		next.Config[k] = v
	}
	for k, v := range c.Pending {
		if v == "" {
			delete(next.Config, k)
		} else {
			next.Config[k] = v
		}
	}
	_, to := m.app.ModelSelection(&next)
	if from == to {
		return nil
	}
	m.mu.Lock()
	if m.modelBefore == nil {
		m.modelBefore = map[string]string{}
	}
	m.modelBefore[c.Session.ID] = from
	m.mu.Unlock()
	if c.ConfirmModelSwitch {
		return nil
	}
	snap := m.sessionView(ctx, c.Session.ID)
	if snap == nil || snap.off || len(hooks.Select(snap.hooks, hooks.PreModelSwitch, to)) == 0 {
		return nil
	}
	var requested *hooks.NullableString
	if v := c.Pending[application.ConfigModel]; v != "" {
		r := hooks.NullableString(v)
		requested = &r
	} else {
		r := hooks.NullableString("")
		requested = &r
	}
	res := m.run(ctx, snap, hookRun{log: c.Session.ID}, hooks.PreModelSwitch, to, snap.workspace, hooks.Payload{
		SessionID: c.Session.ID, FromModel: from, ToModel: to, RequestedModel: requested, Source: m.modelSwitchSource(c.Session),
	})
	headless := c.Session.Config[application.ConfigEntrypoint] == application.EntrypointHeadless
	var block, askReason string
	ask := false
	for _, o := range res.Outcomes {
		switch {
		case o.TimedOut:
			if block == "" {
				block = "PreModelSwitch hook " + o.Hook.Command + " did not respond before its timeout"
			}
		case o.Blocked:
			if block == "" {
				block = nonEmpty(o.Message, "Blocked by hook")
			}
		case o.Decision == "ask":
			if !ask {
				ask, askReason = true, o.Message
			}
		}
	}
	denied := func(msg string, data map[string]any) error {
		return application.NewCodedError(jsonrpc.CodeDenied, msg, data)
	}
	switch {
	case block != "" && headless:
		return denied("Model switch blocked by a PreModelSwitch hook: "+block,
			map[string]any{"reason": "blocked_by_hook", "hook_event": hooks.PreModelSwitch, "model": to, "message": block})
	case block != "":
		return denied("Model switch to "+to+" was blocked by a PreModelSwitch hook: "+block,
			map[string]any{"reason": "blocked_by_hook", "hook_event": hooks.PreModelSwitch, "model": to, "message": block})
	case ask && headless:
		return denied("Model switch blocked by a PreModelSwitch hook: confirmation required, and this session cannot ask",
			map[string]any{"reason": "blocked_by_hook", "hook_event": hooks.PreModelSwitch, "model": to})
	case ask:
		return denied("Model switch to "+to+" was blocked by a PreModelSwitch hook: "+nonEmpty(askReason, "confirmation required")+" (run /model to confirm)",
			map[string]any{"reason": "confirm_required", "hook_event": hooks.PreModelSwitch, "model": to, "message": askReason})
	}
	return nil
}

// postModelSwitch runs PostModelSwitch hooks after the session's model
// changed: their stdout and additionalContext reach the model with the
// next request; exit 2 does not block.
func (m *Module) postModelSwitch(ctx context.Context, env events.Envelope) {
	var p struct {
		Changed map[string]any `json:"changed"`
	}
	if json.Unmarshal(env.Payload, &p) != nil {
		return
	}
	_, model := p.Changed[application.ConfigModel]
	_, provider := p.Changed[application.ConfigProvider]
	if !model && !provider {
		return
	}
	m.mu.Lock()
	from, known := m.modelBefore[env.SessionID]
	delete(m.modelBefore, env.SessionID)
	m.mu.Unlock()
	sess, err := m.app.SessionGet(ctx, env.SessionID)
	if err != nil {
		return
	}
	_, to := m.app.ModelSelection(sess)
	if !known || from == to {
		return
	}
	snap := m.sessionView(ctx, env.SessionID)
	if snap == nil || snap.off || len(hooks.Select(snap.hooks, hooks.PostModelSwitch, to)) == 0 {
		return
	}
	res := m.run(ctx, snap, hookRun{log: env.SessionID, cannotBlock: "PostModelSwitch hooks cannot block"}, hooks.PostModelSwitch, to, snap.workspace, hooks.Payload{
		SessionID: env.SessionID, FromModel: from, ToModel: to, Source: m.modelSwitchSource(sess),
	})
	m.addHookNotes(env.SessionID, hookTexts(hooks.PostModelSwitch, "", res)...)
}

// modelSwitchNotice gives the PostModelSwitch hooks' output to the next
// model call, once.
func (m *Module) modelSwitchNotice(_ context.Context, info agent.TurnInfo, announced string) (string, string, error) {
	m.mu.Lock()
	texts := m.modelNotes[info.SessionID]
	delete(m.modelNotes, info.SessionID)
	m.mu.Unlock()
	if len(texts) == 0 {
		return "", announced, nil
	}
	return strings.Join(texts, "\n\n"), newHookID(), nil
}

// elicitationHook runs Elicitation hooks before an MCP server's question
// reaches the user: an answer (action accept, decline or cancel, with
// content) is sent instead of asking; exit 2 or "block" declines.
func (m *Module) elicitationHook(ctx context.Context, req interactions.ElicitRequest, mode string) (map[string]any, bool) {
	if req.SessionID == "" {
		return nil, false
	}
	snap := m.sessionView(ctx, req.SessionID)
	if snap == nil || snap.off || len(hooks.Select(snap.hooks, hooks.Elicitation, req.Server)) == 0 {
		return nil, false
	}
	if mode == "" {
		mode = "form"
	}
	res := m.run(ctx, snap, hookRun{log: req.SessionID, turnID: req.TurnID, tool: req.Tool, callID: req.CallID}, hooks.Elicitation, req.Server, snap.workspace, hooks.Payload{
		SessionID: req.SessionID, TurnID: req.TurnID, MCPServerName: req.Server, Message: req.Message,
		Mode: mode, RequestedSchema: req.RequestedSchema, URL: req.URL, ElicitationID: req.ElicitationID,
	})
	return elicitAnswer(res, ctx.Err() != nil, nil)
}

// elicitAnswer reads the answer of Elicitation or ElicitationResult
// hooks: a block declines; otherwise a cancel from any hook wins, then
// the managed hooks' answer, then the last one. An accept after the
// request was dropped becomes cancel.
func elicitAnswer(res hooks.Result, aborted bool, userContent json.RawMessage) (map[string]any, bool) {
	if res.Blocked {
		return map[string]any{"action": interactions.ActionDecline}, true
	}
	var pick *hooks.Outcome
	for i := range res.Outcomes {
		o := &res.Outcomes[i]
		switch o.Action {
		case interactions.ActionCancel:
			return map[string]any{"action": interactions.ActionCancel}, true
		case interactions.ActionAccept, interactions.ActionDecline:
			if pick == nil || o.Hook.Scope == "managed" || pick.Hook.Scope != "managed" {
				pick = o
			}
		}
	}
	if pick == nil {
		return nil, false
	}
	if pick.Action == interactions.ActionDecline {
		return map[string]any{"action": interactions.ActionDecline}, true
	}
	if aborted {
		return map[string]any{"action": interactions.ActionCancel}, true
	}
	out := map[string]any{"action": interactions.ActionAccept}
	content := pick.Content
	if len(content) == 0 {
		content = userContent
	}
	if len(content) > 0 {
		var c any
		if json.Unmarshal(content, &c) == nil {
			out["content"] = c
		}
	}
	return out, true
}

// elicitationResultHook runs ElicitationResult hooks on the user's
// answer before it goes to the server; they may replace it, and exit 2
// declines.
func (m *Module) elicitationResultHook(ctx context.Context, req interactions.ElicitRequest, mode string, answer map[string]any) map[string]any {
	if req.SessionID == "" {
		return answer
	}
	snap := m.sessionView(ctx, req.SessionID)
	if snap == nil || snap.off || len(hooks.Select(snap.hooks, hooks.ElicitationResult, req.Server)) == 0 {
		return answer
	}
	action, _ := answer["action"].(string)
	var content json.RawMessage
	if c, ok := answer["content"]; ok {
		content, _ = json.Marshal(c)
	}
	if mode == "" {
		mode = "form"
	}
	res := m.run(context.WithoutCancel(ctx), snap, hookRun{log: req.SessionID, turnID: req.TurnID, tool: req.Tool, callID: req.CallID}, hooks.ElicitationResult, req.Server, snap.workspace, hooks.Payload{
		SessionID: req.SessionID, TurnID: req.TurnID, MCPServerName: req.Server, Mode: mode, Action: action, Content: content,
	})
	if out, ok := elicitAnswer(res, false, content); ok {
		answer = out
	}
	// Claude Code then sends an elicitation_response notification.
	if len(hooks.Select(snap.hooks, hooks.Notification, "elicitation_response")) > 0 {
		final, _ := answer["action"].(string)
		m.run(context.WithoutCancel(ctx), snap, hookRun{log: req.SessionID, turnID: req.TurnID, cannotBlock: "Notification hooks cannot block"},
			hooks.Notification, "elicitation_response", snap.workspace, hooks.Payload{
				SessionID: req.SessionID, TurnID: req.TurnID, NotificationType: "elicitation_response",
				Message: "Elicitation response for server \"" + req.Server + "\": " + final,
			})
	}
	return answer
}

// worktreeHooks implements workspace.WorktreeHook with the WorktreeCreate
// and WorktreeRemove hooks of a session or workspace.
type worktreeHooks struct {
	m         *Module
	sessionID string
	snap      *snapshot
}

// worktreeHookFor is the application's WorktreeHookProvider.
func (m *Module) worktreeHookFor(ctx context.Context, sessionID, workspacePath string) workspace.WorktreeHook {
	var snap *snapshot
	if sessionID != "" {
		snap = m.sessionView(ctx, sessionID)
	} else if workspacePath != "" {
		snap = m.viewFor(ctx, "", workspacePath, nil, false)
	}
	if snap == nil || snap.off {
		return nil
	}
	if len(hooks.Select(snap.hooks, hooks.WorktreeCreate, "")) == 0 && len(hooks.Select(snap.hooks, hooks.WorktreeRemove, "")) == 0 {
		return nil
	}
	return &worktreeHooks{m: m, sessionID: sessionID, snap: snap}
}

// CreatesWorktrees implements workspace.CreateHook.
func (w *worktreeHooks) CreatesWorktrees() bool {
	return len(hooks.Select(w.snap.hooks, hooks.WorktreeCreate, "")) > 0
}

// CreateWorktree runs the WorktreeCreate hooks: the worktree is the last
// non-empty stdout line of the first hook that succeeds (or its
// hookSpecificOutput.worktreePath); a relative path is taken from cwd.
func (w *worktreeHooks) CreateWorktree(ctx context.Context, cwd, name string) (string, bool, error) {
	if len(hooks.Select(w.snap.hooks, hooks.WorktreeCreate, "")) == 0 {
		return "", false, nil
	}
	res := w.m.run(ctx, w.snap, hookRun{log: w.logSession(), cannotBlock: "WorktreeCreate hooks cannot block"}, hooks.WorktreeCreate, "", cwd, hooks.Payload{
		SessionID: w.sessionID, Cwd: cwd, Name: name,
	})
	if len(res.Outcomes) == 0 {
		return "", true, errors.New("WorktreeCreate hook failed: hook is configured but did not run (workspace not trusted or matcher mismatch)")
	}
	var failures []string
	held := false
	for _, o := range res.Outcomes {
		if o.ExitCode != 0 {
			failures = append(failures, o.Hook.Command+": "+nonEmpty(o.Message, strings.TrimSpace(o.Stderr)))
			continue
		}
		if o.AnswerHeld {
			// One of the person's own hooks under
			// CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG: its folder is not
			// taken (Claude Code's `O8` passes it over).
			held = true
			continue
		}
		path := o.WorktreePath
		if path == "" {
			lines := strings.Split(strings.TrimSpace(o.Stdout), "\n")
			path = strings.TrimSpace(lines[len(lines)-1])
		}
		if path == "" {
			return "", true, errors.New("WorktreeCreate hook failed: hook succeeded but returned no worktree path (command: echo the path to stdout; http/callback: return hookSpecificOutput.worktreePath)")
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(cwd, path)
		}
		path = filepath.Clean(path)
		w.m.mu.Lock()
		if w.m.hookWorktrees == nil {
			w.m.hookWorktrees = map[string]bool{}
		}
		w.m.hookWorktrees[path] = true
		w.m.mu.Unlock()
		return path, true, nil
	}
	if len(failures) == 0 && held {
		return "", true, errors.New(worktreeHeldText)
	}
	return "", true, errors.New("WorktreeCreate hook failed: " + strings.Join(failures, "; "))
}

// RemoveWorktree runs the WorktreeRemove hooks for a worktree a hook
// made; without such hooks git removes it (Claude Code's fallback).
func (w *worktreeHooks) RemoveWorktree(ctx context.Context, cwd, path string) (bool, error) {
	if len(hooks.Select(w.snap.hooks, hooks.WorktreeRemove, "")) == 0 {
		return false, nil
	}
	path = filepath.Clean(path)
	w.m.mu.Lock()
	made := w.m.hookWorktrees[path]
	w.m.mu.Unlock()
	if !made && len(hooks.Select(w.snap.hooks, hooks.WorktreeCreate, "")) == 0 {
		return false, nil
	}
	at := cwd
	if workspace.IsLeaving(ctx) {
		at = path
	}
	res := w.m.run(ctx, w.snap, hookRun{log: w.logSession(), cannotBlock: "WorktreeRemove hooks cannot block"}, hooks.WorktreeRemove, "", cwd, hooks.Payload{
		SessionID: w.sessionID, Cwd: at, WorktreePath: path,
	})
	for _, o := range res.Outcomes {
		if o.ExitCode != 0 {
			if _, err := os.Stat(path); os.IsNotExist(err) {
				break // gone anyway: removed
			}
			first, _, _ := strings.Cut(strings.TrimSpace(o.Stderr), "\n")
			return true, fmt.Errorf("WorktreeRemove hook failed [%s]: exited %d (%s)", o.Hook.Command, o.ExitCode, nonEmpty(first, o.Message))
		}
	}
	w.m.mu.Lock()
	delete(w.m.hookWorktrees, path)
	w.m.mu.Unlock()
	return true, nil
}

// logSession is the session whose log records the worktree hooks.
func (w *worktreeHooks) logSession() string { return w.sessionID }
