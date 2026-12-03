package messaging

import (
	"fmt"

	"github.com/sxh-io/sxh/internal/domain/conversation"
)

// NoticeItemType is the conversation item of a messaging notice shown to
// the user of a session (never sent to the model): the loop guard paused
// agent messages to it, or it sent an idle notice a sender asked for.
const NoticeItemType conversation.ItemType = "message_notice"

func init() { conversation.RegisterItemType(NoticeItemType) }

// Notice kinds (NoticeContent.Kind).
const (
	// NoticeLoopGuard: an agent's message to this session was refused by
	// the loop guard; the user is asked to continue.
	NoticeLoopGuard = "loop_guard"
	// NoticeIdleSent: this session went idle and told a sender who asked
	// (notify_when_idle).
	NoticeIdleSent = "idle_notice_sent"
)

// NoticeContent is the content of a message_notice item.
type NoticeContent struct {
	Kind string `json:"kind"`
	// Text is the line the client shows.
	Text string `json:"text"`
	// MessageID is the message the notice is about.
	MessageID string `json:"message_id,omitempty"`
	// PeerSessionID and PeerLabel name the other session (the refused
	// sender, or the session that asked for the idle notice).
	PeerSessionID string `json:"peer_session_id,omitempty"`
	PeerLabel     string `json:"peer_label,omitempty"`
}

// LoopGuardNoticeText is the user-facing loop guard notice.
func LoopGuardNoticeText(from string, hops int) string {
	return fmt.Sprintf("Agent messages paused: %s tried to send another message after %d agent-to-agent messages "+
		"without input from you. Send a message to this session to continue.", from, hops)
}

// IdleNoticeText is the text of an idle notice: who went idle and the
// one-line status of its last turn.
func IdleNoticeText(who, status, last string) string {
	s := fmt.Sprintf("%s is idle (last turn %s)", who, status)
	if last = Preview(last); last != "" {
		s += ": " + last
	}
	return s
}
