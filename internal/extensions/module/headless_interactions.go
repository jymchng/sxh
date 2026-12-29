package extmodule

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/interactions"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
)

// Questions and plan approvals in a non-interactive session ("sxh -p"),
// as Claude Code 2.1.337 treats them (bundle qtr, t3):
//
//   - Without a permission prompt tool, nobody can answer: the session is
//     not offered AskUserQuestion, EnterPlanMode or ExitPlanMode. With
//     channels (--channels) they are not offered either.
//   - With one (--permission-prompt-tool), the tool answers them as it
//     answers a permission prompt: it gets {tool_name, input,
//     tool_use_id}, with ExitPlanMode's input {plan, planFilePath} and
//     AskUserQuestion's {questions}; "allow" approves the plan, or
//     answers the questions with its updatedInput.answers, and "deny"
//     rejects the plan (its message is the feedback) or declines the
//     questions.

// nobodyAnswers lists the tools a non-interactive session without a
// prompt tool is not offered.
var nobodyAnswers = map[string]bool{"AskUserQuestion": true, "EnterPlanMode": true, "ExitPlanMode": true}

// headlessOf reports a non-interactive session (or a subagent of one),
// its permission prompt tool and whether it has channels.
func (m *Module) headlessOf(ctx context.Context, sessionID string) (nonInteractive bool, promptTool string, channels bool) {
	for depth, id := 0, sessionID; id != "" && depth < 16; depth++ {
		sess, err := m.app.SessionGet(ctx, id)
		if err != nil {
			break
		}
		nonInteractive = nonInteractive || sess.Config[ConfigMCPNonInteractive] == "true"
		channels = channels || len(channelEntries(sess.Config[ConfigMCPChannels])) > 0
		if promptTool == "" {
			promptTool = sess.Config[ConfigPermissionPromptTool]
		}
		id = sess.ParentSessionID
	}
	return
}

// filterNobodyAnswers hides the tools nobody can answer in a
// non-interactive session (Claude Code's qtr).
func (m *Module) filterNobodyAnswers(ctx context.Context, info agent.TurnInfo, defs []tools.Definition) []tools.Definition {
	nonInteractive, promptTool, channels := m.headlessOf(ctx, info.SessionID)
	if !nonInteractive || (promptTool != "" && !channels) {
		return defs
	}
	// A subagent in plan mode of its own (its agent file's
	// permissionMode) keeps ExitPlanMode, as in Claude Code 2.1.358
	// (live, auto-agent-special): a call is answered with the dialog's
	// question as an error and the agent stays in plan mode
	// (interactions.PlanNobodyAnswers).
	ownPlan := false
	if sess, err := m.app.SessionGet(ctx, info.SessionID); err == nil && sess.ParentSessionID != "" {
		mode, source, err := m.app.PermissionMode(ctx, info.SessionID)
		ownPlan = err == nil && mode == permissions.ModePlan && source != permissions.ModeSourceParent
	}
	out := defs[:0:0]
	for _, d := range defs {
		if !nobodyAnswers[d.Name] || (ownPlan && d.Name == "ExitPlanMode") {
			out = append(out, d)
		}
	}
	return out
}

// onInteractionRequested has the permission prompt tool of a
// non-interactive session answer its question or plan approval.
func (m *Module) onInteractionRequested(ctx context.Context, env events.Envelope) {
	if !m.firstSeen(env.ID) {
		return
	}
	var p struct {
		ID      string          `json:"interaction_id"`
		Kind    string          `json:"kind"`
		TurnID  string          `json:"turn_id"`
		CallID  string          `json:"call_id"`
		Payload json.RawMessage `json:"payload"`
	}
	if json.Unmarshal(env.Payload, &p) != nil {
		return
	}
	snap := m.sessionView(ctx, env.SessionID)
	im := m.interactionsModule()
	if snap == nil || im == nil {
		return
	}
	nonInteractive, promptTool, _ := m.headlessOf(ctx, env.SessionID)
	switch interactions.Kind(p.Kind) {
	case interactions.KindElicitation:
		// Claude Code's elicitation dialog notifies like a permission
		// prompt nobody answers ("Claude Code needs your input").
		if !snap.off && !nonInteractive {
			kind := "elicitation_dialog"
			var ep interactions.ElicitationPayload
			if json.Unmarshal(p.Payload, &ep) == nil && ep.Mode == "url" {
				kind = "elicitation_url_dialog"
			}
			m.notifyDialog(ctx, snap, im, env.SessionID, p.ID, p.TurnID, kind, notifyElicitation)
		}
	case interactions.KindPlan, interactions.KindQuestion:
		if nonInteractive && promptTool != "" && promptTool != PromptToolHost {
			go m.answerInteraction(context.WithoutCancel(ctx), snap, im, promptTool, p.ID, interactions.Kind(p.Kind), p.CallID, p.Payload)
			return
		}
		if !snap.off {
			go m.interactionHooks(context.WithoutCancel(ctx), snap, im, env.SessionID, p.ID, p.TurnID, interactions.Kind(p.Kind), p.Payload, nonInteractive)
		}
	}
}

// interactionHooks runs, for an AskUserQuestion or ExitPlanMode dialog,
// the hooks Claude Code runs for the tool's permission prompt:
// PermissionRequest hooks (matcher: the tool name), which may answer it
// (allow with updatedInput.answers answers the questions, allow approves
// the plan, deny declines the questions or rejects the plan with the
// hook's message), then the permission_prompt Notification when nobody
// answered.
func (m *Module) interactionHooks(ctx context.Context, snap *snapshot, im *interactions.Module, sessionID, id, turnID string, kind interactions.Kind, payload json.RawMessage, headless bool) {
	const by = "hook:PermissionRequest"
	tool := "AskUserQuestion"
	var input json.RawMessage
	var q interactions.QuestionPayload
	if kind == interactions.KindPlan {
		tool = "ExitPlanMode"
		var pl interactions.PlanPayload
		_ = json.Unmarshal(payload, &pl)
		input, _ = json.Marshal(map[string]any{"plan": pl.Plan, "planFilePath": pl.PlanPath})
	} else {
		_ = json.Unmarshal(payload, &q)
		input, _ = json.Marshal(map[string]any{"questions": ccQuestions(q.Questions)})
	}
	ans := m.permissionHooks(ctx, snap, sessionID, turnID, tool, input, nil)
	if ans.decided {
		var raw json.RawMessage
		switch {
		case kind == interactions.KindPlan && ans.approved:
			raw, _ = json.Marshal(map[string]any{"approved": true})
		case kind == interactions.KindPlan:
			answer := map[string]any{"approved": false}
			if ans.note != "" {
				answer["feedback"] = ans.note
			}
			raw, _ = json.Marshal(answer)
		case ans.approved:
			var given struct {
				Answers map[string]string `json:"answers"`
			}
			_ = json.Unmarshal(ans.updatedInput, &given)
			if answers := questionAnswers(q.Questions, given.Answers); answers != nil {
				raw, _ = json.Marshal(map[string]any{"answers": answers})
			}
			// An allow without answers leaves the questions to the user.
		default:
			if _, err := im.Service().Cancel(ctx, id, by, ans.note); err == nil {
				return
			}
		}
		if raw != nil {
			if _, err := im.Answer(ctx, id, by, raw, ""); err == nil {
				return
			}
		}
		if ans.interrupt && turnID != "" {
			_, _ = m.app.TurnCancel(ctx, sessionID, turnID)
			return
		}
	}
	if headless {
		return // nobody is there to notify
	}
	m.notifyDialog(ctx, snap, im, sessionID, id, turnID, "permission_prompt", notifyPermission)
}

// notifyDialog runs the Notification hooks of a dialog (a question, a
// plan, an elicitation) still open after PermissionNotificationDelay,
// as Claude Code notifies for a dialog nobody answers.
func (m *Module) notifyDialog(ctx context.Context, snap *snapshot, im *interactions.Module, sessionID, id, turnID, kind, msg string) {
	if len(hooks.Select(snap.hooks, hooks.Notification, kind)) == 0 {
		return
	}
	bg := context.WithoutCancel(ctx)
	go func() {
		time.Sleep(PermissionNotificationDelay)
		if in, err := im.Service().Get(bg, id); err != nil || in.State != "PENDING" {
			return
		}
		m.run(bg, snap, hookRun{log: sessionID, turnID: turnID, cannotBlock: "Notification hooks cannot block"},
			hooks.Notification, kind, snap.workspace, hooks.Payload{
				SessionID: sessionID, Message: msg, NotificationType: kind,
			})
	}()
}

func (m *Module) answerInteraction(ctx context.Context, snap *snapshot, im *interactions.Module, promptTool, id string, kind interactions.Kind, callID string, payload json.RawMessage) {
	by := "tool:" + promptTool
	if kind == interactions.KindPlan {
		var pl interactions.PlanPayload
		_ = json.Unmarshal(payload, &pl)
		input, _ := json.Marshal(map[string]any{"plan": pl.Plan, "planFilePath": pl.PlanPath})
		approved, note, _ := m.askPromptTool(ctx, snap, promptTool, "ExitPlanMode", callID, input)
		answer := map[string]any{"approved": approved}
		if !approved && note != "" {
			answer["feedback"] = note
		}
		raw, _ := json.Marshal(answer)
		if _, err := im.Answer(ctx, id, by, raw, ""); err != nil {
			m.app.Logger().Warn("extensions: prompt tool plan answer", "interaction", id, "err", err)
		}
		return
	}
	var q interactions.QuestionPayload
	_ = json.Unmarshal(payload, &q)
	input, _ := json.Marshal(map[string]any{"questions": ccQuestions(q.Questions)})
	approved, _, updated := m.askPromptTool(ctx, snap, promptTool, "AskUserQuestion", callID, input)
	var given struct {
		Answers map[string]string `json:"answers"`
	}
	_ = json.Unmarshal(updated, &given)
	answers := questionAnswers(q.Questions, given.Answers)
	if approved && answers == nil {
		// The call was allowed with nobody to answer it: Claude Code's
		// "The user did not answer the questions." (not an error).
		_, _ = im.Service().Cancel(ctx, id, by, interactions.ReasonNotAnswered)
		return
	}
	if !approved {
		_, _ = im.Service().Cancel(ctx, id, by, "")
		return
	}
	raw, _ := json.Marshal(map[string]any{"answers": answers})
	if _, err := im.Answer(ctx, id, by, raw, ""); err != nil {
		m.app.Logger().Warn("extensions: prompt tool question answer", "interaction", id, "err", err)
		_, _ = im.Service().Cancel(ctx, id, by, "")
	}
}

// ccQuestions is AskUserQuestion's input as Claude Code writes it.
func ccQuestions(qs []interactions.Question) []map[string]any {
	out := []map[string]any{}
	for _, q := range qs {
		opts := []map[string]any{}
		for _, o := range q.Options {
			opt := map[string]any{"label": o.Label, "description": o.Description}
			if o.Preview != "" {
				opt["preview"] = o.Preview
			}
			opts = append(opts, opt)
		}
		out = append(out, map[string]any{"question": q.Question, "header": q.Header, "options": opts, "multiSelect": q.MultiSelect})
	}
	return out
}

// questionAnswers turns Claude Code's answers (question text -> the
// chosen label, labels joined with ", " for a multi-select, or free
// text) into an interaction answer; nil when a question is unanswered.
func questionAnswers(qs []interactions.Question, given map[string]string) map[string]any {
	out := map[string]any{}
	for _, q := range qs {
		a, ok := given[q.Question]
		if !ok || strings.TrimSpace(a) == "" {
			return nil
		}
		label := func(s string) bool {
			for _, o := range q.Options {
				if o.Label == s {
					return true
				}
			}
			return false
		}
		switch {
		case label(a):
			if q.MultiSelect {
				out[q.Question] = []string{a}
			} else {
				out[q.Question] = a
			}
		case q.MultiSelect:
			parts := strings.Split(a, ", ")
			all := true
			for _, p := range parts {
				all = all && label(p)
			}
			if all {
				out[q.Question] = parts
			} else {
				out[q.Question] = map[string]string{"other": a}
			}
		default:
			out[q.Question] = map[string]string{"other": a}
		}
	}
	return out
}
