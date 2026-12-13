package main

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// answeringLink is a FakeLink whose generic Call accepts interaction
// answers.
type answeringLink struct {
	*daemonlink.FakeLink
}

func (l answeringLink) Call(ctx context.Context, method string, params, result any) error {
	_ = l.FakeLink.Call(ctx, method, params, result) // records the call
	return nil
}

type syncBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func itemEvent(l *daemonlink.FakeLink, id, typ string, content any) state.Event {
	raw, _ := json.Marshal(content)
	e := l.Event("message.created", map[string]any{"item_id": id, "turn_id": "t1", "type": typ})
	e.Item = &state.Item{ID: id, SessionID: "ses-1", TurnID: "t1", Type: typ, Seq: e.Sequence, Content: raw, CreatedAt: e.OccurredAt}
	return e
}

// TestLinearPipe drives the linear path the way a screen reader or a pipe
// does (A11Y-03): plain lines in, plain labelled lines out, approvals and
// questions answered by typing numbers, no escape sequences, no
// animation.
func TestLinearPipe(t *testing.T) {
	fake := daemonlink.NewFake()
	fake.Caps = daemonlink.CapabilitiesFrom("0.0.0-fake", nil, []string{"durable_events", "approvals", "tools", "interactions", "permission_grants"})
	fake.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-1", Name: "pipe", Status: "ACTIVE"}}
	fake.SubmitFn = func(sid, input string, _ daemonlink.SubmitOptions) (state.Turn, error) {
		return state.Turn{ID: "t1", SessionID: sid, Status: state.TurnPending, Input: input}, nil
	}
	link := answeringLink{fake}
	in, typing := io.Pipe()
	out := &syncBuf{}
	code := make(chan int, 1)
	go func() {
		code <- runLinear(context.Background(), link, "ses-1", daemonlink.RoleApprover, term.Caps{Linear: true, LinearReason: "pipe"}, in, out)
	}()
	waitFor(t, "stream", fake.Streaming)
	say := func(s string) { _, _ = io.WriteString(typing, s+"\n") }
	see := func(s string) {
		t.Helper()
		waitFor(t, "output "+strings.TrimSpace(s), func() bool { return strings.Contains(out.String(), s) })
	}

	say("count the files")
	waitFor(t, "submit", func() bool { return len(fake.CallsTo("turn.submit")) == 1 })

	start := time.Unix(1_800_000_000, 0).UTC()
	st := fake.Event("turn.started", map[string]any{"turn_id": "t1"})
	st.Turn = &state.Turn{ID: "t1", SessionID: "ses-1", Status: state.TurnRunning, StartedAt: &start}
	fake.Emit(st,
		itemEvent(fake, "u1", state.ItemUser, map[string]any{"text": "count the files"}),
		itemEvent(fake, "c1", state.ItemToolCall, map[string]any{"call_id": "k1", "name": "Bash", "arguments": map[string]any{"command": "ls | wc -l\x1b]0;evil\x07"}}),
		fake.Event("permission.requested", map[string]any{"approval_id": "a1", "turn_id": "t1", "call_id": "k1", "tool": "Bash", "state": "PENDING", "scopes": []string{"once", "session"}}))
	see("Type 1-3 and Enter")
	say("9")
	see(`warning: "9" isn't an option. Enter a number between 1 and 3.`)
	say("2")
	waitFor(t, "decision", func() bool { return len(fake.CallsTo("permission.decide")) == 1 })
	if d := fake.CallsTo("permission.decide")[0].Args[1].(daemonlink.Decision); !d.Approve || d.Scope != "session" {
		t.Fatalf("decision %+v", d)
	}

	fake.Emit(fake.Event("permission.approved", map[string]any{"approval_id": "a1", "state": "APPROVED"}),
		itemEvent(fake, "r1", state.ItemToolResult, map[string]any{"call_id": "k1", "output": "42\n"}),
		itemEvent(fake, "q1", "question", map[string]any{"interaction_id": "int_1", "kind": "question", "state": "PENDING",
			"questions": []map[string]any{{"question": "Count hidden files too?", "options": []map[string]any{{"label": "Yes"}, {"label": "No"}}}}}))
	see("Question: Count hidden files too?")
	say("2")
	waitFor(t, "answer", func() bool { return len(fake.CallsTo("interaction.answer")) == 1 })
	p := fake.CallsTo("interaction.answer")[0].Args[0].(map[string]any)
	if p["interaction_id"] != "int_1" || p["idempotency_key"] == "" {
		t.Fatalf("answer params %v", p)
	}
	if got, _ := json.Marshal(p["answer"]); string(got) != `{"answers":{"Count hidden files too?":"No"}}` {
		t.Fatalf("answer %s", got)
	}

	end := start.Add(41 * time.Second)
	done := fake.Event("turn.completed", map[string]any{"turn_id": "t1", "status": state.TurnCompleted})
	done.Turn = &state.Turn{ID: "t1", Status: state.TurnCompleted, StartedAt: &start, CompletedAt: &end}
	fake.Emit(itemEvent(fake, "a2", state.ItemAssistant, map[string]any{"text": "There are 42 files."}), done)
	see("status: done in 41s")
	_ = typing.Close() // end of input: the program exits once nothing runs
	select {
	case c := <-code:
		if c != exitOK {
			t.Fatalf("exit %d", c)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("linear mode did not exit at end of input")
	}

	got := out.String()
	for _, want := range []string{
		"[Screen Reader Mode: on via pipe]\n",
		"you: count the files\n",
		"tool: Bash(ls | wc -l)\n",
		"Permission Required: Bash(ls | wc -l)\n  1. Yes\n  2. Yes, and don't ask again for this command this session\n  3. No\n",
		"result: 42\n",
		"  1. Yes\n  2. No\n  3. Type something else\n",
		"assistant: There are 42 files.\n",
		"status: done in 41s\a\n",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	if strings.ContainsAny(got, "\x1b\r") {
		t.Fatalf("escape sequence or carriage return in linear output: %q", got)
	}
	if strings.Contains(got, "AskUserQuestion") {
		t.Fatal("the question tool call is not printed (the question speaks for it)")
	}
}
