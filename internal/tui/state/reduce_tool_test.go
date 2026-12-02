package state

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// toolSession has turn t1 running with two bash calls (c1, c2) and one
// edit call (c3), cursor at 14.
func toolSession(t *testing.T) *Session {
	t.Helper()
	s := loaded(t, 10)
	applyAll(t, s,
		durable(11, "turn.started", obj{"turn_id": "t1"}),
		withItem(durable(12, "message.created", obj{"item_id": "i1"}), callItem("i1", "t1", 1, "c1", "bash")),
		withItem(durable(13, "message.created", obj{"item_id": "i2"}), callItem("i2", "t1", 2, "c2", "bash")),
		withItem(durable(14, "message.created", obj{"item_id": "i3"}), callItem("i3", "t1", 3, "c3", "edit")),
	)
	if s.Cursor() != 14 {
		t.Fatalf("setup cursor = %d", s.Cursor())
	}
	return s
}

func TestToolExecutionByCallID(t *testing.T) {
	s := toolSession(t)
	rev := s.Item("i1").Rev
	ch := s.Apply(durable(15, "tool.execution.started", obj{"tool": "bash", "turn_id": "t1", "call_id": "c1", "resource": "ls"}))
	ts := s.Tool("c1")
	if ts == nil || !ts.Running || !ts.StartedAt.Equal(at(15)) || ts.CallID != "c1" {
		t.Fatalf("started = %+v", ts)
	}
	if !slices.Equal(ch.Items, []string{"i1"}) || s.Item("i1").Rev == rev {
		t.Errorf("call not invalidated: %+v", ch)
	}
	s.Apply(durable(16, "tool.execution.completed", obj{"tool": "bash", "turn_id": "t1", "call_id": "c1", "duration_ms": 1234}))
	if ts.Running || ts.Failed || ts.DurationMs != 1234 || !ts.EndedAt.Equal(at(16)) {
		t.Errorf("completed = %+v", ts)
	}
	s.Apply(durable(17, "tool.execution.started", obj{"tool": "bash", "turn_id": "t1", "call_id": "c2"}))
	s.Apply(durable(18, "tool.execution.failed", obj{"tool": "bash", "turn_id": "t1", "call_id": "c2", "duration_ms": 5}))
	if ts := s.Tool("c2"); ts.Running || !ts.Failed {
		t.Errorf("failed = %+v", ts)
	}
	s.Apply(durable(19, "tool.execution.started", obj{"tool": "edit", "turn_id": "t1", "call_id": "c3"}))
	s.Apply(durable(20, "tool.execution.completed", obj{"tool": "edit", "turn_id": "t1", "call_id": "c3", "is_error": true}))
	if ts := s.Tool("c3"); !ts.Failed {
		t.Errorf("completed with is_error = %+v", ts)
	}
	// Unknown call ids and unknown tools change nothing.
	if ch := s.Apply(durable(21, "tool.execution.completed", obj{"tool": "bash", "turn_id": "t1", "call_id": "nope"})); ch.Any() {
		t.Errorf("unknown call = %+v", ch)
	}
}

// Today's audit events have no call_id (contract D22 adds it): they match
// the newest open call of the same tool in the turn.
func TestToolExecutionWithoutCallID(t *testing.T) {
	s := toolSession(t)
	s.Apply(durable(15, "tool.execution.started", obj{"tool": "bash", "turn_id": "t1"}))
	if !s.Tool("c2").Running || (s.Tool("c1") != nil && s.Tool("c1").Running) {
		t.Fatalf("started matched the wrong call: c1=%+v c2=%+v", s.Tool("c1"), s.Tool("c2"))
	}
	// The result is committed before the audit completion arrives.
	s.Apply(withItem(durable(16, "message.created", obj{"item_id": "r2"}), resultItem("r2", "t1", 4, "c2", "ok")))
	if s.Tool("c2").Running {
		t.Error("result did not stop the tool")
	}
	ch := s.Apply(durable(17, "tool.execution.completed", obj{"tool": "bash", "turn_id": "t1", "duration_ms": 77}))
	if ts := s.Tool("c2"); ts.DurationMs != 77 || ts.EndedAt.IsZero() || !slices.Equal(ch.Items, []string{"i2"}) {
		t.Errorf("completion after result: %+v change %+v", ts, ch)
	}
	// c1 has no result and never ran: the next bash start picks it.
	s.Apply(durable(18, "tool.execution.started", obj{"tool": "bash", "turn_id": "t1"}))
	if !s.Tool("c1").Running {
		t.Errorf("c1 = %+v", s.Tool("c1"))
	}
	// Another tool in another turn does not match.
	if ch := s.Apply(durable(19, "tool.execution.started", obj{"tool": "edit", "turn_id": "t9"})); ch.Any() {
		t.Errorf("other turn matched: %+v", ch)
	}
}

func TestToolStartedEphemeralAndResultGuard(t *testing.T) {
	s := toolSession(t)
	s.ApplyEphemeral(ephemeral(30, "tool.started", obj{"call_id": "c3", "name": "edit"}))
	if ts := s.Tool("c3"); !ts.Running || !ts.StartedAt.Equal(at(30)) {
		t.Errorf("tool.started = %+v", ts)
	}
	s.Apply(withItem(durable(15, "message.created", obj{"item_id": "r1"}), resultItem("r1", "t1", 4, "c1", "done")))
	// A start that arrives after the result (late audit) is ignored.
	if ch := s.Apply(durable(16, "tool.execution.started", obj{"tool": "bash", "turn_id": "t1", "call_id": "c1"})); ch.Any() || s.Tool("c1").Running {
		t.Errorf("start after result: %+v %+v", ch, s.Tool("c1"))
	}
}

func TestToolOutputTail(t *testing.T) {
	s := toolSession(t)
	ch := s.ApplyEphemeral(ephemeral(30, "tool.output", obj{"call_id": "c1", "stream": "stdout", "chunk": "line 1\n"}))
	s.ApplyEphemeral(ephemeral(31, "tool.output", obj{"call_id": "c1", "stream": "stderr", "chunk": "line 2\n"}))
	if got := s.Tool("c1").Tail; got != "line 1\nline 2\n" {
		t.Errorf("tail = %q", got)
	}
	if !slices.Equal(ch.Items, []string{"i1"}) {
		t.Errorf("change = %+v", ch)
	}
	// Output for a call the mirror has not seen is kept for later.
	if ch := s.ApplyEphemeral(ephemeral(32, "tool.output", obj{"call_id": "c9", "chunk": "x"})); ch.Any() || s.Tool("c9").Tail != "x" {
		t.Errorf("unknown call output: %+v", ch)
	}
	if ch := s.ApplyEphemeral(ephemeral(33, "tool.output", obj{"call_id": "c1", "chunk": ""})); ch.Any() {
		t.Errorf("empty chunk = %+v", ch)
	}
	// The tail is capped at TailCap, keeping the newest bytes.
	big := strings.Repeat("a", TailCap-3) + "END"
	s.ApplyEphemeral(ephemeral(34, "tool.output", obj{"call_id": "c1", "chunk": big}))
	tail := s.Tool("c1").Tail
	if len(tail) != TailCap || !strings.HasSuffix(tail, "END") {
		t.Errorf("capped tail len=%d suffix=%q", len(tail), tail[len(tail)-3:])
	}
	// Trimming never leaves a broken UTF-8 sequence at the front.
	s.ApplyEphemeral(ephemeral(35, "tool.output", obj{"call_id": "c2", "chunk": strings.Repeat("é", TailCap)}))
	s.ApplyEphemeral(ephemeral(36, "tool.output", obj{"call_id": "c2", "chunk": "x"}))
	tail = s.Tool("c2").Tail
	if !utf8.ValidString(tail) || len(tail) > TailCap || !strings.HasSuffix(tail, "éx") {
		t.Errorf("multibyte tail: valid=%v len=%d", utf8.ValidString(tail), len(tail))
	}
	// Live output refreshes the turn's activity clock (stall detection).
	s.ApplyEphemeral(ephemeral(40, "message.delta", obj{"turn_id": "t1", "delta": "x"}))
	s.ApplyEphemeral(ephemeral(45, "tool.output", obj{"call_id": "c1", "chunk": "more"}))
	if got := s.Stream("t1").LastActivity; !got.Equal(at(45)) {
		t.Errorf("LastActivity = %v", got)
	}
}

func TestTurnEndStopsRunningTools(t *testing.T) {
	s := toolSession(t)
	s.Apply(durable(15, "tool.execution.started", obj{"tool": "bash", "turn_id": "t1", "call_id": "c1"}))
	rev := s.Item("i1").Rev
	s.Apply(durable(16, "turn.interrupted", obj{"turn_id": "t1"}))
	ts := s.Tool("c1")
	if ts.Running || !ts.EndedAt.Equal(at(16)) || s.Item("i1").Rev == rev {
		t.Errorf("tool after interrupt = %+v", ts)
	}
}

func TestToolResultShapes(t *testing.T) {
	cases := []struct {
		name    string
		content obj
		out     string
		isErr   bool
	}{
		{"plain string", obj{"call_id": "c", "output": "hello"}, "hello", false},
		{"plain string with is_error", obj{"call_id": "c", "output": "denied", "is_error": true}, "denied", true},
		{"nested (daemon today)", obj{"call_id": "c", "output": obj{"output": "nested", "is_error": false}}, "nested", false},
		{"nested error", obj{"call_id": "c", "output": obj{"output": "exit 1", "is_error": true}}, "exit 1", true},
		{"double nested", obj{"call_id": "c", "output": obj{"output": obj{"output": "deep", "is_error": true}}}, "deep", true},
		{"object without output", obj{"call_id": "c", "output": obj{"files": []string{"a"}}}, `{"files":["a"]}`, false},
		{"number", obj{"call_id": "c", "output": 42}, "42", false},
		{"missing", obj{"call_id": "c"}, "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			it := item("r", "t1", ItemToolResult, 1, c.content)
			cid, out, isErr := it.ToolResult()
			if cid != "c" || out != c.out || isErr != c.isErr {
				t.Errorf("ToolResult = %q %q %v, want c %q %v", cid, out, isErr, c.out, c.isErr)
			}
		})
	}
	// The mirror marks the call failed from a nested is_error.
	s := toolSession(t)
	rev := s.Item("i1").Rev
	s.Apply(withItem(durable(15, "message.created", obj{"item_id": "r1"}),
		resultItem("r1", "t1", 4, "c1", obj{"output": "boom", "is_error": true})))
	if ts := s.Tool("c1"); ts == nil || ts.Running || !ts.Failed {
		t.Errorf("tool after nested error result = %+v", ts)
	}
	if s.ToolResult("c1") == nil || s.ToolCallItem("c1").ID != "i1" || s.Item("i1").Rev == rev {
		t.Error("result not linked to its call")
	}
	s.Apply(withItem(durable(16, "message.created", obj{"item_id": "r2"}), resultItem("r2", "t1", 5, "c2", "fine")))
	if ts := s.Tool("c2"); ts.Failed {
		t.Errorf("plain result marked failed: %+v", ts)
	}
}
