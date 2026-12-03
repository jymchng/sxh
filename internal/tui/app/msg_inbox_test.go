package app

import (
	"strings"
	"testing"
)

// MSG-16: the viewed session's undelivered agent messages are drawn above
// the composer, dim like queued input, re-read on message events; they
// disappear once delivered.
func TestInboxShowsWaitingMessages(t *testing.T) {
	f := tui5Fixture(t)
	pending := []any{
		map[string]any{"message_id": "m2", "from_label": "reviewer", "text": "second\nmore", "kind": "text"},
		map[string]any{"message_id": "m1", "from_label": "api-worker", "text": "ignored", "summary": "tests pass", "kind": "task"},
	}
	f.route(router{"session.messages": func(p map[string]any) (any, error) {
		if p["state"] != "pending" || p["session_id"] != "ses-1" {
			t.Errorf("session.messages params %+v", p)
		}
		return map[string]any{"messages": pending, "queued_messages": len(pending)}, nil
	}})
	f.emit(f.ev("message.received", map[string]any{"message_id": "m2", "from_session_id": "ses-r", "queued_messages": 2}))
	f.has("@api-worker (task) · tests pass", "@reviewer · second", "2 messages waiting")
	scr := f.screen()
	if strings.Index(scr, "@api-worker") > strings.Index(scr, "@reviewer") {
		t.Fatalf("not in arrival order:\n%s", scr)
	}
	f.lacks(RefusedBanner)
	f.checkFrame()
	golden(t, "partx_msg_inbox", f.screen())

	pending = nil
	f.emit(f.ev("message.delivered", map[string]any{"message_id": "m1", "queued_messages": 0}))
	f.lacks("messages waiting")
}

// MSG-04: a child a human stopped shows the banner until a human sends it
// something; the daemon reports the state in session.messages.
func TestInboxRefusedBanner(t *testing.T) {
	f := tui5Fixture(t)
	refused := true
	f.route(router{"session.messages": func(map[string]any) (any, error) {
		return map[string]any{"messages": []any{}, "queued_messages": 0, "agent_messages_refused": refused}, nil
	}})
	f.emit(f.ev("message.received", map[string]any{"message_id": "m1", "queued_messages": 0}))
	f.has(RefusedBanner)
	golden(t, "partx_msg_refused_banner", f.screen())
	refused = false
	f.emit(f.ev("turn.started", map[string]any{"turn_id": "t9", "input": "go on"}))
	f.lacks(RefusedBanner)
}

// Without the session.messages method nothing is read or drawn.
func TestInboxNeedsTheMethod(t *testing.T) {
	f := tui5Fixture(t, "none")
	f.emit(f.ev("message.received", map[string]any{"message_id": "m1", "queued_messages": 1}))
	if n := len(f.link.CallsTo("session.messages")); n != 0 {
		t.Fatalf("session.messages called %d times without the gate", n)
	}
}
