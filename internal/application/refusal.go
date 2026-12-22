package application

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// A turn the model's safeguards ended (agent/refusal.go; OWN-106,
// D354-24).

// MetaErrorRefusal is the metadata key of a failed turn whose response
// was refused: a JSON TurnRefusal (feature turn_error_refusal).
const MetaErrorRefusal = "error_refusal"

// TurnRefusal is what turn.failed says of a refused response.
type TurnRefusal struct {
	Model       string `json:"model"`
	Category    string `json:"category,omitempty"`
	Explanation string `json:"explanation,omitempty"`
	MessageID   string `json:"message_id,omitempty"`
	// Structured: the refused response gave the structured output.
	Structured bool `json:"structured,omitempty"`
	// Replied: the turn had a response before it that was not refused.
	Replied bool `json:"replied,omitempty"`
}

// turnRefusal reads MetaErrorRefusal (nil for none).
func turnRefusal(tr *turn.Turn) *TurnRefusal {
	if tr == nil || tr.Status != turn.Failed || tr.Metadata[MetaErrorRefusal] == "" {
		return nil
	}
	var r TurnRefusal
	if json.Unmarshal([]byte(tr.Metadata[MetaErrorRefusal]), &r) != nil {
		return nil
	}
	return &r
}

// shortModelName names a model as Claude Code's refusal texts do: "Opus
// 5.5" ("" for a model without a name).
func (s *Services) shortModelName(provider, model string) string {
	if _, ok := ccprompt.LookupClaudeModel(model); ok {
		return strings.TrimPrefix(ccprompt.ModelName(model), "Claude ")
	}
	return s.modelDisplay(provider, model)
}

// refusalFeedbackOff are the variables that turn /feedback off (the
// TUI's feedbackOffVars).
var refusalFeedbackOff = []string{"DISABLE_FEEDBACK_COMMAND", "DISABLE_BUG_COMMAND", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC"}

// addressRefusal words a refusal for who reads it: the person at the
// terminal of an interactive session, or a print run.
func (s *Services) addressRefusal(ctx context.Context, sessionID string, r *providers.RefusalInfo) {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return
	}
	if am, _ := s.Module(AgentsModuleName).(*AgentsModule); am != nil {
		if root, err := s.SessionGet(ctx, am.rootOf(ctx, sessionID)); err == nil {
			sess = root
		}
	}
	r.Interactive = sess.Config[ConfigEntrypoint] != EntrypointHeadless && sess.Config[ConfigNonInteractive] != "true"
	r.Feedback = true
	lookup := s.SessionEnvLookup(ctx, sess.ID)
	for _, name := range refusalFeedbackOff {
		if providers.EnvTruthy(lookup, name) {
			r.Feedback = false
		}
	}
}

// withdrawRefused takes the prompt before this turn out of the
// conversation the model sees when the model's safeguards only ever
// refused it: sent again with every request, it would have the next
// prompts refused too. Nothing is withdrawn when the session moved to
// another model or the refused turn did some work first.
func (s *Services) withdrawRefused(ctx context.Context, sess *session.Session, tr *turn.Turn, model string) {
	var prevID string
	if err := s.db.SQL().QueryRowContext(ctx,
		`SELECT turn_id FROM conversation_items WHERE session_id = ? AND turn_id <> ? AND turn_id <> '' AND type = ? ORDER BY seq DESC LIMIT 1`,
		sess.ID, tr.ID, string(conversation.UserMessage)).Scan(&prevID); err != nil {
		return
	}
	prev, err := s.repos.Turns.GetTx(ctx, s.db.SQL(), prevID)
	if err != nil {
		return
	}
	r := turnRefusal(prev)
	if r == nil || r.Replied || r.Model != model {
		return
	}
	if src := prev.Metadata[turn.MetaSource]; src != "" && src != SourceUser {
		return
	}
	raw, _ := json.Marshal(agent.WithdrawnContent(prev.ID))
	item, err := conversation.New(sess.ID, tr.ID, conversation.System, raw)
	if err != nil {
		return
	}
	if err := s.events.CommitMessage(ctx, sess.ID, tr.ID, item); err != nil {
		s.log.Warn("refused prompt not withdrawn", "session", sess.ID, "turn", prev.ID, "err", err)
	}
}
