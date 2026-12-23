package agents_test

// L3 test of session-to-session messaging between unrelated sessions
// (owner request 2026-12-03, Claude Code 2.1.335 parity): every live
// session is addressable, ListAgents lists the others with relation
// "other", the message drains at the receiver's next tool round and the
// receiver answers with "@reply". No gating (owner decision D13).

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/messaging"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

func TestUnrelatedRootSessionsTalk(t *testing.T) {
	h := start(t)
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "b-work", Match: "^work$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "b1", Name: "ListAgents"}}, Hold: "b-hold"},
		}},
		{Name: "b-inbox", Match: "ping from alpha", Steps: []fake.ScriptStep{
			calls(sendTool("b2", map[string]any{"to": "@reply", "text": "pong from beta"})), text("replied"),
		}},
		{Name: "a-find", Match: "^find beta$", Steps: []fake.ScriptStep{
			calls(fake.ToolCall{ID: "a1", Name: "ListAgents"}),
			calls(sendTool("a2", map[string]any{"to": "beta", "text": "ping from alpha"})),
			text("sent"),
		}},
		{Name: "a-pong", Match: "pong from beta", Steps: []fake.ScriptStep{text("got pong")}},
	}})
	a := h.session("Alpha", "controller")
	b := h.session("Beta", "controller")

	// Beta is busy in a tool round.
	bt := h.submit(b, "work")
	ctx, cancel := context.WithTimeout(h.ctx, 15*time.Second)
	defer cancel()
	if err := h.d.Fake().WaitHeld(ctx, "b-hold"); err != nil {
		t.Fatal(err)
	}
	// Alpha lists Beta (no tree relation, no allow-list) and sends.
	at := h.submit(a, "find beta")
	h.waitTurn(a, at, "COMPLETED")
	reqs := h.d.Fake().RequestsFor("a-find")
	if len(reqs) < 2 {
		t.Fatalf("a-find requests %d", len(reqs))
	}
	listed := lastToolResult(reqs[1])
	for _, want := range []string{"This session is alpha [", "\n\nPeer sessions (1):\n  beta [" + messaging.Ref(b) + "]  ·  interactive  ·  running  ·  started "} {
		if !strings.Contains(listed, want) {
			t.Fatalf("ListAgents lacks %q:\n%s", want, listed)
		}
	}
	sent := h.events(a, "message.sent")
	if len(sent) != 1 || payload(sent[0])["to_session_id"] != b || payload(sent[0])["outcome"] != "queued" {
		t.Fatalf("message.sent %v", sent)
	}

	// Beta reads it at its next tool round, framed with relation other,
	// and answers with @reply; Alpha wakes with the answer.
	h.d.Fake().Release("b-hold")
	h.waitTurn(b, bt, "COMPLETED")
	inbox := h.d.Fake().RequestsFor("b-inbox")
	if len(inbox) == 0 {
		t.Fatal("beta never saw the message")
	}
	framed := inbox[0].Messages[len(inbox[0].Messages)-1].Text()
	// PROMPT-23: Claude Code's peer framing, mid-turn with the reply hint.
	if !strings.HasPrefix(framed, "<system-reminder>\nAnother Claude session sent a message while you were working:\n<cross-session-message from=\""+a+"\"") || !strings.Contains(framed, "\nping from alpha\n</cross-session-message>") ||
		!strings.HasSuffix(framed, "(reply via SendMessage to the `from=` address).\n</system-reminder>") || !strings.Contains(framed, "This came from another Claude session") {
		t.Fatalf("framing: %s", framed)
	}
	in, err := h.c.SessionMessages(h.ctx, b, client.MessagesOptions{})
	if err != nil || len(in.Messages) != 1 || in.Messages[0].Relation != "other" || in.Messages[0].State != "delivered" {
		t.Fatalf("beta inbox %v %+v", err, in)
	}
	orig := in.Messages[0].MessageID
	h.eventually("alpha receives the reply", func() bool { return len(h.d.Fake().RequestsFor("a-pong")) > 0 })
	reply := h.req("a-pong", 0)
	last := reply.Messages[len(reply.Messages)-1].Text()
	if !strings.Contains(last, `<cross-session-message from="`+b+`"`) || strings.Contains(last, orig) {
		t.Fatalf("reply framing: %s", last)
	}

	// session.peers lists the other session too.
	p, err := h.c.SessionPeers(h.ctx, a)
	if err != nil || len(p.Peers) != 1 || p.Peers[0].SessionID != b || p.Peers[0].Relation != "other" || p.Peers[0].Workspace != h.ws {
		t.Fatalf("peers %v %+v", err, p)
	}
}

// Colliding names get a short [ref]: the bare name is refused as
// ambiguous, "name [ref]" reaches the one session.
func TestCollidingNamesUseRefs(t *testing.T) {
	h := start(t)
	a := h.session("Caller", "controller")
	t1 := h.session("Twin", "controller")
	t2 := h.session("Twin", "controller")
	_, err := h.sendRaw(map[string]any{"from_session_id": a, "to": "twin", "text": "hello"})
	if reason, _ := client.MessageRefusal(err); reason != "ambiguous_target" || !strings.Contains(err.Error(), "["+t1[len(t1)-6:]+"]") {
		t.Fatalf("ambiguous: %v", err)
	}
	var p struct {
		Peers []struct {
			SessionID string `json:"session_id"`
			Ref       string `json:"ref"`
		} `json:"peers"`
	}
	if err := h.c.Do(h.ctx, "session.peers", map[string]any{"session_id": a}, &p); err != nil {
		t.Fatal(err)
	}
	refs := map[string]string{}
	for _, e := range p.Peers {
		refs[e.SessionID] = e.Ref
	}
	if refs[t1] == "" || refs[t2] == "" || refs[t1] == refs[t2] {
		t.Fatalf("refs %v", refs)
	}
	r, err := h.sendRaw(map[string]any{"from_session_id": a, "to": "twin [" + refs[t2] + "]", "text": "hello"})
	if err != nil || r["to_session_id"] != t2 {
		t.Fatalf("name [ref]: %v %v", err, r)
	}
}
