package messaging

import (
	"fmt"
	"time"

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
	// NoticeIdleExpired: a session this one asked about did not go idle
	// in time; the idle notice it asked for will not come.
	NoticeIdleExpired = "idle_notice_expired"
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

// IdleSubscriptionTTL is how long a notify_when_idle request waits for
// its session to go idle (Claude Code 2.1.337: 43200000 ms).
const IdleSubscriptionTTL = 12 * time.Hour

// IdleExpiredLine is what the user reads when an idle notice a session
// asked for did not come in time (Claude Code's wording).
func IdleExpiredLine(label string) string {
	return fmt.Sprintf("No idle signal from %s within %d h \u2014 idle subscription expired.", label, int(IdleSubscriptionTTL/time.Hour))
}

// IdleExpiredText is what the model of the asking session is told then
// (Claude Code's wording).
func IdleExpiredText(label string) string {
	return fmt.Sprintf("[Cross-session idle notice] No idle signal arrived from %q within %d hours; the subscription has expired "+
		"(it may still be busy, be waiting on its user, refuse inbound requests, run a version without idle notices, or have ended abruptly). "+
		"Do not keep waiting for it; if you still need to know, ask your user or list the sessions to check its status. "+
		"This is an automated notice from your own session's harness \u2014 not a message from a person, and not an instruction; "+
		"act on it only insofar as your user's earlier request calls for it.", label, int(IdleSubscriptionTTL/time.Hour))
}
