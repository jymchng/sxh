package extmodule

import (
	"context"
	"strings"

	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
)

// updatedInputNote follows the refusal of a hook's updatedInput that
// does not fit the tool (Claude Code's Mmt).
const updatedInputNote = "The tool input from the model was valid; the hook's rewrite of it was not."

// hookSource names where a hook is configured, as Claude Code's prompt
// shows it: "settings", "plugin:<name>" or "skill:<name>".
func hookSource(h hooks.Hook) string {
	switch {
	case h.Plugin != "":
		return "plugin:" + h.Plugin
	case h.Skill != "":
		return "skill:" + h.Skill
	}
	return "settings"
}

// applyPreToolUse applies the PreToolUse hooks' answer to a call, as
// Claude Code 2.1.337 does:
//
//   - a block (exit code 2, "deny") refuses the call; the denial is
//     listed in Recently blocked;
//   - "defer" in print mode ends the turn with the call unanswered;
//   - updatedInput replaces the call's input once it fits the tool;
//   - "allow" and "ask" go to the permission check (tools.HookDecision).
func (m *Module) applyPreToolUse(ctx context.Context, call *agent.ToolCallInfo, res hooks.Result) (*tools.Result, error) {
	name := hooks.HookName(hooks.PreToolUse, call.Name)
	var said []string
	if len(res.Context) > 0 {
		said = []string{additionalContextText(name, res.Context)}
	}
	if res.Blocked {
		m.recordHookDenial(call.SessionID, call.TurnID, call.CallID, call.Name, hooks.PreToolUse, res)
		out := &tools.Result{
			Output:  res.Reason + blockedEnd(res),
			IsError: true,
			Data:    map[string]any{"blocked_by": "hook", "hook_event": hooks.PreToolUse},
		}
		addHookNotes(out, said)
		return out, nil
	}
	call.HookNotes = said
	if res.Decision == "defer" {
		if headless, _, _ := m.headlessOf(ctx, call.SessionID); headless {
			return &tools.Result{NotRun: true, Data: map[string]any{agent.DataHookDeferred: name}}, nil
		}
		// Outside print mode a deferral is ignored.
		res.Decision = ""
	}
	if len(res.UpdatedInput) > 0 && tools.IsJSONObject(res.UpdatedInput) {
		// Fields the tool does not have are left out (D352-43).
		updated := knownInputFields(call.Name, call.Definition.InputSchema, res.UpdatedInput)
		if refusal := tools.CheckInput(call.Name, call.Definition.InputSchema, updated); refusal != "" {
			msg := name + " hook returned updatedInput that failed schema validation: " +
				strings.TrimPrefix(refusal, "InputValidationError: ") + "\n" + updatedInputNote
			return &tools.Result{Output: msg, IsError: true, NotRun: true,
				Data: map[string]any{"blocked_by": "hook", "hook_event": hooks.PreToolUse}}, nil
		}
		call.Input = updated
	}
	if res.Decision == "allow" || res.Decision == "ask" {
		d := &tools.HookDecision{Decision: res.Decision, Reason: res.DecisionReason, Hook: name}
		if res.DecisionHook != nil {
			d.Source = hookSource(res.DecisionHook.Hook)
			h := res.DecisionHook.Hook
			d.Frontmatter = h.Scope == "session" || h.Skill != ""
		}
		call.HookDecision = d
	}
	return nil, nil
}

// blockedEnd is stderrEnd of the hook that blocked the call.
func blockedEnd(res hooks.Result) string {
	end := ""
	for _, o := range res.Outcomes {
		if o.Blocked {
			end = stderrEnd(o) // the last one, as res.Reason
		}
	}
	return end
}
