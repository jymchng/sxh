package interactions

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// Approval of goals the model proposes (set_goal, Claude Code's
// SetGoal): a question interaction the user answers in the client's
// question dialog. Declining, cancelling or letting it expire leaves the
// goal unset.
const (
	goalQuestionHeader = "Goal"
	goalApprove        = "Yes, set this goal"
	goalDecline        = "No"
)

func goalQuestion(condition string) string {
	return "Claude proposes a session goal, a stop check that keeps it working until a separate evaluator confirms the condition is met:\n\n" +
		condition + "\n\nSet this goal? Any current goal ends; /goal clear ends it later."
}

// approveGoal implements application.GoalApprover.
func (m *Module) approveGoal(ctx context.Context, sessionID, turnID, callID, condition string) (bool, error) {
	q := goalQuestion(condition)
	p := QuestionPayload{Questions: []Question{{
		Question: q, Header: goalQuestionHeader,
		Options: []Option{
			{Label: goalApprove, Description: "Set the goal; Claude keeps working until it is met."},
			{Label: goalDecline, Description: "Do not set it. Claude is not told why."},
		},
	}}}
	if err := p.Validate(); err != nil {
		return false, err
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return false, err
	}
	out, err := m.svc.Ask(ctx, Request{SessionID: sessionID, TurnID: turnID, CallID: callID, Kind: KindQuestion, Payload: raw})
	if err != nil {
		return false, err
	}
	if out.State != sqlite.InteractionAnswered {
		return false, nil
	}
	var a QuestionAnswer
	if err := json.Unmarshal(out.Answer, &a); err != nil {
		return false, err
	}
	for _, l := range a.Answers[q].Labels {
		if l == goalApprove {
			return true, nil
		}
	}
	return false, nil
}
