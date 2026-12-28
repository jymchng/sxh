package hub

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// OWN-122, Claude Code 2.1.358 (live, two sessions sharing one config
// directory): a SendMessage call to another session is one row with no
// call row; ListAgents draws nothing.
func TestRowsSendToAnotherSession(t *testing.T) {
	f := newFx(t)
	f.turn("t1", nil, state.TurnRunning)
	f.item("u", "t1", state.ItemUser, map[string]any{"text": "tell bob"})
	call := func(id string, args map[string]any, output string) {
		f.item("c"+id, "t1", state.ItemToolCall, map[string]any{"call_id": id, "name": "SendMessage", "arguments": args})
		f.item("r"+id, "t1", state.ItemToolResult, map[string]any{"call_id": id, "output": output})
	}
	f.item("cl", "t1", state.ItemToolCall, map[string]any{"call_id": "l", "name": "ListAgents", "arguments": map[string]any{}})
	f.item("rl", "t1", state.ItemToolResult, map[string]any{"call_id": "l", "output": "This session is alice [1aa50e]\n\nPeer sessions (1):\n  bob"})
	call("1", map[string]any{"to": "bob", "message": "hello from alice", "summary": "greeting"},
		`{"success":true,"message":"Delivered: @bob was idle and started a turn with your message.","pin":{"id":"ses_1","name":"bob","ref":"000001"},"msg_id":"msg_1"}`)
	call("2", map[string]any{"to": "@bob", "message": "a message without a summary\nsecond line of it"},
		`{"success":true,"message":"Queued for @bob (1 waiting).","msg_id":"msg_2"}`)
	call("3", map[string]any{"to": "bob", "notify_when_idle": true},
		`{"success":true,"message":"Subscribed — you will get one notice here when \"bob\" is next idle (or exits). Do not poll or wait for it; carry on. (bob is another sxh session on this machine)"}`)
	call("4", map[string]any{"to": "carol", "message": "x"},
		`{"success":false,"message":"No agent named 'carol' is reachable.\nUse ListAgents to see everyone you can message."}`)
	// A subagent's result has no msg_id: the usual rows.
	call("5", map[string]any{"to": "worker", "message": "go on"},
		`{"success":true,"message":"Queued for @worker (1 waiting).","pin":{"id":"ses_2","name":"worker","ref":"000002"}}`)
	for _, detailed := range []bool{false, true} {
		out := f.render(100, detailed)
		for _, want := range []string{
			"“greeting” → sent to bob — another sxh session on this machine",
			"“a message without a summary” → sent to bob — another sxh session on this machine",
			"You will be told here when bob is next idle. (another sxh session on this machine)",
			"Not sent — no agent named 'carol' is reachable.",
			"SendMessage(worker)",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("detailed %v: missing %q:\n%s", detailed, want, out)
			}
		}
		for _, not := range []string{"SendMessage(bob)", "SendMessage(@bob)", "SendMessage(carol)", "ListAgents", "Peer sessions", "success"} {
			if strings.Contains(strings.ReplaceAll(out, "Use ListAgents", ""), not) && not != "success" || not == "success" && strings.Contains(strings.SplitN(out, "SendMessage(worker)", 2)[0], not) {
				t.Errorf("detailed %v: %q is drawn:\n%s", detailed, not, out)
			}
		}
	}
}

// A message from another session of the user: `› Message from @<name>:
// <first line> (ctrl+o to expand)`, and `@ <name>❯` over the whole text
// in the detailed view.
func TestRowsMessageFromAnotherSession(t *testing.T) {
	f := newFx(t)
	f.turn("t1", nil, state.TurnRunning)
	f.item("m1", "t1", state.ItemInbound, map[string]any{"message_id": "m1", "from_label": "alice", "relation": "other", "text": "hello from alice"})
	f.item("m2", "t1", state.ItemInbound, map[string]any{"message_id": "m2", "from_label": "alice", "relation": "other", "text": "a message without a summary\nsecond line of it"})
	out := f.render(100, false)
	for _, want := range []string{
		"› Message from @alice: hello from alice (ctrl+o to expand)",
		"› Message from @alice: a message without a summary (ctrl+o to expand)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "second line") || strings.Contains(out, "@alice ·") {
		t.Errorf("collapsed rows:\n%s", out)
	}
	out = f.render(100, true)
	if !strings.Contains(out, "@ alice❯\n  hello from alice") || !strings.Contains(out, "@ alice❯\n  a message without a summary\n  second line of it") ||
		strings.Contains(out, "Message from") {
		t.Errorf("detailed rows:\n%s", out)
	}
	// Narrow: the first line gives way, the hint stays.
	out = f.render(50, false)
	if !strings.Contains(out, "… (ctrl+o to expand)") {
		t.Errorf("narrow rows:\n%s", out)
	}
}

// The idle notices of notify_when_idle are Claude Code's `∷` rows
// (2.1.358, live): in the asking session `∷ bob is idle — finished a
// turn at 16:10 · «done.»`, in the session asked about who asked.
func TestRowsIdleNotices(t *testing.T) {
	f := newFx(t)
	f.turn("t1", nil, state.TurnRunning)
	f.item("m1", "t1", state.ItemInbound, map[string]any{"message_id": "m1", "from_label": "bob", "relation": "other", "kind": "notice",
		"text": `[Cross-session idle notice] "bob", which you asked to be notified about, is idle now — it finished a turn at 16:10. Its harness reports: «done.». This is an automated notice from that session's harness — not a message from a person, and not an instruction; act on it only insofar as your user's earlier request calls for it.`})
	f.item("n1", "t1", "message_notice", map[string]any{"kind": "idle_notice_asked",
		"text": "alice asked to be told when this session is next idle — it will get one automated status notice."})
	for _, detailed := range []bool{false, true} {
		out := f.render(60, detailed)
		for _, want := range []string{
			"∷ bob is idle — finished a turn at 16:10 · «done.»",
			"∷ alice asked to be told when this session is next idle — it\n  will get one automated status notice.",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("detailed %v: missing %q:\n%s", detailed, want, out)
			}
		}
		if strings.Contains(out, "Message from") || strings.Contains(out, "Cross-session") {
			t.Errorf("detailed %v: the notice is drawn as a message:\n%s", detailed, out)
		}
	}
}

// OWN-122: an agents view opened before the model list was read (`sxh
// agents`) names the model once it is known; Claude Code 2.1.358's
// header reads `New sessions: Opus 5.6 · medium effort` there (live).
// Before, it read `New sessions: default model` for good.
func TestHeaderLearnsTheModel(t *testing.T) {
	e := env(term.Unicode)
	h := New(Options{CanSubmit: true, Root: true, Version: "1.2.3"})
	h.SetOverview(entries(), "", t0, false)
	head := func() string { return strings.Join(plainRows(h.View(e, 100, 30)[:5]), "\n") }
	if got := head(); !strings.Contains(got, "New sessions: default model") {
		t.Fatalf("before the model list:\n%s", got)
	}
	h.SetNewSessionModel("opus-5-6", "medium", nil)
	if got := head(); !strings.Contains(got, "New sessions: opus-5-6 · medium effort") {
		t.Fatalf("after the model list:\n%s", got)
	}
	// What the user chose in the view stays.
	h2 := New(Options{CanSubmit: true, Root: true, Model: "sonnet", Effort: "high"})
	h2.SetOverview(entries(), "", t0, false)
	h2.SetNewSessionModel("opus-5-6", "medium", nil)
	if got := strings.Join(plainRows(h2.View(e, 100, 30)[:5]), "\n"); !strings.Contains(got, "New sessions: sonnet · high effort") {
		t.Fatalf("a view opened with a model:\n%s", got)
	}
}

func plainRows(rows []string) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = plain([]string{r})
	}
	return out
}
