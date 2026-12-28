package application

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

// EndConversation (Claude Code 2.1.358 with the server flag
// tengu_umber_kestrel, which a third-party provider never gets; live,
// captures/cc-2.1.358/flags/end-conversation.txt). sxh has it behind
// SXH_END_CONVERSATION, off by default (OWN-033, OWN-122).
//
//   - The tool is offered to the main conversation of a session driven
//     from the terminal. A print run (-p) does not get it, and a call
//     there is answered "… is disabled for this session, in subagents as
//     well as here." (unavailableText). Subagents never get it
//     (SubagentWithheldTools). With tool search on it is deferred and the
//     system prompt names it (ccprompt.EndConversationDeferred).
//   - The first call of a turn ends nothing: its result asks the model to
//     confirm and repeats the tool's description. A call in a later turn
//     asks again (the confirmation does not carry over).
//   - The second call of the same turn ends the conversation: its result
//     is "Claude has ended this chat.", the turn ends there, and the
//     turn's last message is the notice TextConversationEnded, an API
//     error message (error invalid_request, api_error
//     conversation_ended) the terminal draws in a box.
//   - From then on no request is sent for the session: every prompt, in
//     the terminal, after --resume or --continue and under -p (which
//     exits 1 with terminal_reason conversation_ended), is answered by
//     the same notice. /clear starts a new conversation.
const (
	// EnvEndConversation offers the tool (settings "env" or the
	// process environment).
	EnvEndConversation = "SXH_END_CONVERSATION"
	// TextConversationEnded is Claude Code's notice.
	TextConversationEnded = "Claude ended this conversation. Start a new session (or /clear) to continue."
	// APIErrorConversationEnded is the notice's apiError.
	APIErrorConversationEnded = "conversation_ended"

	endConversationConfirm = "Re-read the EndConversation tool guidance below. Confirm this conversation meets those criteria and that you are certain you want to end it. If so, call EndConversation again immediately to actually end the conversation. Otherwise, continue the conversation instead.\n\n---\n"
	endConversationDone    = "Claude has ended this chat."
	// endConversationFork is sxh's wording for a call outside the main
	// conversation (Claude Code's description: "In a forked task the
	// tool does nothing"; its result there was not captured).
	endConversationFork = "EndConversation does nothing in a forked task: only the main conversation can be ended, from the main conversation."
)

// errConversationEnded ends a turn of a conversation the model ended.
var errConversationEnded = errors.New("conversation ended by the model")

// endConversationAsked holds, per session, the turn whose first
// EndConversation call asked for confirmation.
var endConversationAsked sync.Map

// endConversationOn reports whether the session's main conversation is
// offered the tool.
func (s *Services) endConversationOn(ctx context.Context, sess *session.Session) bool {
	if sess == nil || sess.Kind == session.KindSubagent {
		return false
	}
	if sess.Config[ConfigEntrypoint] == EntrypointHeadless || sess.Config[ConfigNonInteractive] == "true" {
		return false
	}
	return providers.EnvTruthy(s.sessionLookup(ctx, sess), EnvEndConversation)
}

// endConversationTools offers the tool to a session that gets it.
func (s *Services) endConversationTools(info builtin.SessionInfo) []tools.Tool {
	if info.SessionID == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sess, err := s.SessionGet(ctx, info.SessionID)
	if err != nil || !s.endConversationOn(ctx, sess) {
		return nil
	}
	return []tools.Tool{builtin.NewEndConversationTool(s.endConversation)}
}

// endConversation runs an EndConversation call.
func (s *Services) endConversation(ctx context.Context) tools.Result {
	cc, ok := tools.CallFrom(ctx)
	if !ok || cc.SessionID == "" {
		return tools.Result{Output: endConversationFork, IsError: true}
	}
	sess, err := s.SessionGet(ctx, cc.SessionID)
	if err != nil || sess.Kind == session.KindSubagent {
		return tools.Result{Output: endConversationFork, IsError: true}
	}
	if asked, _ := endConversationAsked.Load(cc.SessionID); asked != cc.TurnID || cc.TurnID == "" {
		endConversationAsked.Store(cc.SessionID, cc.TurnID)
		return tools.Result{Output: endConversationConfirm + builtin.EndConversationDescription, Data: map[string]any{"ended": false}}
	}
	endConversationAsked.Delete(cc.SessionID)
	at := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := s.askActor(ctx, cc.SessionID, msgUpdateSession{Merge: map[string]string{session.MetaEndedByModel: at}}); err != nil {
		return tools.Result{Output: "EndConversation failed: " + err.Error(), IsError: true}
	}
	return tools.Result{Output: endConversationDone, Data: map[string]any{"ended": true, agent.DataEndsTurn: true}}
}

// conversationEnded reports whether the model ended the session's
// conversation (read anew: the mark is set during a turn).
func (s *Services) conversationEnded(ctx context.Context, sessionID string) bool {
	sess, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), sessionID)
	return err == nil && sess != nil && sess.Metadata[session.MetaEndedByModel] != ""
}

// conversationEndedMessage is the API error message of a turn of an
// ended conversation.
func conversationEndedMessage() *providers.APIErrorMessage {
	return &providers.APIErrorMessage{Text: TextConversationEnded, Error: "invalid_request", APIError: APIErrorConversationEnded}
}
