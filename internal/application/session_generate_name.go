package application

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers"
)

// generateNameMax is how much of the conversation the name request reads
// (Claude Code's last 1000 characters).
const generateNameMax = 1000

// SessionGenerateName names a session from its conversation, as Claude
// Code 2.1.337's /rename without a name (Fxn, query source
// rename_generate_name): the text of the user and assistant messages,
// joined by newlines, its last 1000 characters inside <conversation>
// tags, one request on the small, fast model, the answer's "name". The
// name is "" when the session has no conversation yet or the answer has
// no name; the session is not renamed (the client does that).
func (s *Services) SessionGenerateName(ctx context.Context, sessionID string) (string, error) {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return "", err
	}
	var texts []string
	var after int64
	for {
		items, err := s.ConversationList(ctx, sessionID, after, 500)
		if err != nil {
			return "", err
		}
		for _, it := range items {
			after = it.Seq
			if it.Type != conversation.UserMessage && it.Type != conversation.AssistantMessage {
				continue
			}
			var c struct {
				Text string `json:"text"`
			}
			if json.Unmarshal(it.Content, &c) == nil && strings.TrimSpace(c.Text) != "" {
				texts = append(texts, c.Text)
			}
		}
		if len(items) < 500 {
			break
		}
	}
	conv := strings.Join(texts, "\n")
	if conv == "" {
		return "", nil
	}
	if r := []rune(conv); len(r) > generateNameMax {
		conv = string(r[len(r)-generateNameMax:])
	}
	answer, err := s.helperComplete(ctx, sess, providers.Request{
		System:       ccprompt.SessionNameSystem,
		Messages:     []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: ccprompt.SessionNameUser(conv)}}}},
		OutputSchema: json.RawMessage(ccprompt.SessionNameSchema),
		Thinking:     providers.ThinkingDisabled,
	})
	if err != nil {
		s.log.Debug("generate name", "session", sessionID, "error", err.Error())
		return "", nil
	}
	return ccprompt.ParseSessionName(answer), nil
}
