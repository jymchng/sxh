package application

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

// modsAsk is the core of $.ui.ask's tool.call of AskUserQuestion: the
// engine's own question dialog, raised for the session. It answers the
// tool.call result {result: {answers: {[question]: label}}}.
func (s *Services) modsAsk(ctx context.Context, sessionID string, e host.Value) (host.Value, error) {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	reg, _, err := s.sessionExecutor(sess, sess.CurrentTurnID)
	if err != nil {
		return nil, err
	}
	t, err := reg.Get(builtin.ToolAskUserQuestion)
	if err != nil {
		return nil, &host.Refusal{Reason: `$.tool.call: no tool named "AskUserQuestion" in this session`}
	}
	in, _ := jsrt.Field(e, "input")
	raw, err := json.Marshal(jsrt.Plain(in))
	if err != nil {
		return nil, err
	}
	callID := jsrt.StringField(e, "tool_use_id")
	cctx := tools.WithCall(ctx, tools.CallContext{SessionID: sessionID, TurnID: sess.CurrentTurnID, CallID: callID, Tool: builtin.ToolAskUserQuestion})
	res, err := t.Execute(cctx, raw)
	if err != nil {
		return nil, err
	}
	if res.IsError {
		return nil, fmt.Errorf("%s", res.Output)
	}
	answers := jsrt.NewObject()
	if a, ok := res.Data["answers"].(json.RawMessage); ok {
		var qa struct {
			Answers map[string]any `json:"answers"`
		}
		_ = json.Unmarshal(a, &qa)
		for q, v := range qa.Answers {
			answers.Set(q, answerLabel(v))
		}
	}
	return jsrt.NewObject("result", jsrt.NewObject("answers", answers)), nil
}

// answerLabel renders one answer as the labels chosen, comma-joined.
func answerLabel(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []any:
		var parts []string
		for _, p := range x {
			parts = append(parts, answerLabel(p))
		}
		return strings.Join(parts, ", ")
	case map[string]any:
		for _, k := range []string{"label", "labels", "other", "text", "value"} {
			if y, ok := x[k]; ok {
				return answerLabel(y)
			}
		}
	}
	return fmt.Sprint(v)
}

// askOne asks the person one question with the engine's question
// dialog (AskUserQuestion) and answers the label picked.
func (s *Services) askOne(ctx context.Context, sessionID, callID, question, header string, labels []string) (string, error) {
	opts := make([]any, 0, len(labels))
	for _, l := range labels {
		opts = append(opts, jsrt.NewObject("label", l))
	}
	q := jsrt.NewObject("question", question, "header", header, "options", opts, "multiSelect", false)
	e := jsrt.NewObject("input", jsrt.NewObject("questions", []any{q}), "tool_use_id", callID)
	res, err := s.modsAsk(ctx, sessionID, e)
	if err != nil {
		return "", err
	}
	r, _ := jsrt.Field(res, "result")
	a, _ := jsrt.Field(r, "answers")
	return jsrt.StringField(a, question), nil
}

func sprintf(format string, args ...any) string { return fmt.Sprintf(format, args...) }
