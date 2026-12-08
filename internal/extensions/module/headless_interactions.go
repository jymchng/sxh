package extmodule

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/interactions"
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
	out := defs[:0:0]
	for _, d := range defs {
		if !nobodyAnswers[d.Name] {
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
		CallID  string          `json:"call_id"`
		Payload json.RawMessage `json:"payload"`
	}
	if json.Unmarshal(env.Payload, &p) != nil || (p.Kind != string(interactions.KindPlan) && p.Kind != string(interactions.KindQuestion)) {
		return
	}
	nonInteractive, promptTool, _ := m.headlessOf(ctx, env.SessionID)
	if !nonInteractive || promptTool == "" {
		return
	}
	snap := m.sessionView(ctx, env.SessionID)
	im := m.interactionsModule()
	if snap == nil || im == nil {
		return
	}
	go m.answerInteraction(context.WithoutCancel(ctx), snap, im, promptTool, p.ID, interactions.Kind(p.Kind), p.CallID, p.Payload)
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
	if !approved || answers == nil {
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
