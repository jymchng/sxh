package state

import (
	"slices"
	"testing"
)

func TestMessageCreatedWithItem(t *testing.T) {
	s := loaded(t, 10)
	s.Apply(durable(11, "turn.started", obj{"turn_id": "t1"}))
	ch := s.Apply(withItem(durable(12, "message.created", obj{"item_id": "i1", "turn_id": "t1", "type": ItemUser}), userItem("i1", "t1", 1, "hello")))
	if ch.NewItems != 1 || !slices.Equal(ch.Items, []string{"i1"}) {
		t.Errorf("change = %+v", ch)
	}
	it := s.Item("i1")
	if it == nil || it.Missing || it.Text() != "hello" || it.Rev == 0 {
		t.Fatalf("item = %+v", it)
	}
	// The user message fills in the turn input.
	if s.Turn("t1").Input != "hello" {
		t.Errorf("turn input = %q", s.Turn("t1").Input)
	}
	// message.updated with identical content is a no-op.
	rev := it.Rev
	ch = s.Apply(withItem(durable(13, "message.updated", obj{"item_id": "i1"}), userItem("i1", "t1", 1, "hello")))
	if ch.Any() || it.Rev != rev {
		t.Errorf("identical update: change=%+v rev %d->%d", ch, rev, it.Rev)
	}
	// Changed content bumps the revision but is not a new item.
	ch = s.Apply(withItem(durable(14, "message.updated", obj{"item_id": "i1"}), userItem("i1", "t1", 1, "hello!")))
	if ch.NewItems != 0 || !slices.Equal(ch.Items, []string{"i1"}) || it.Rev == rev || it.Text() != "hello!" {
		t.Errorf("update: change=%+v item=%+v", ch, it)
	}
	if len(s.Items()) != 1 {
		t.Errorf("update duplicated the item: %v", itemIDs(s))
	}
}

func TestMessageCreatedMissingStub(t *testing.T) {
	s := loaded(t, 10)
	s.Apply(withItem(durable(11, "message.created", obj{"item_id": "i1"}), userItem("i1", "t1", 1, "hi")))
	// The fetch failed: the reducer keeps a placeholder in order.
	ch := s.Apply(durable(12, "message.created", obj{"item_id": "i2", "turn_id": "t1", "type": ItemAssistant}))
	if ch.NewItems != 1 {
		t.Errorf("stub change = %+v", ch)
	}
	stub := s.Item("i2")
	if stub == nil || !stub.Missing || stub.Type != ItemAssistant || stub.TurnID != "t1" || stub.SessionID != "ses_1" || !stub.CreatedAt.Equal(at(12)) {
		t.Fatalf("stub = %+v", stub)
	}
	s.Apply(withItem(durable(13, "message.created", obj{"item_id": "i3"}), assistantItem("i3", "t1", 3, "later")))
	if got := itemIDs(s); !slices.Equal(got, []string{"i1", "i3", "i2"}) {
		t.Errorf("stubs sort after sequenced items: %v", got)
	}
	// The record arrives later (message.updated or a refetch): the stub is
	// replaced in place, not added again.
	ch = s.Apply(withItem(durable(14, "message.updated", obj{"item_id": "i2"}), assistantItem("i2", "t1", 2, "found it")))
	if ch.NewItems != 0 || !slices.Equal(ch.Items, []string{"i2"}) {
		t.Errorf("fill change = %+v", ch)
	}
	if it := s.Item("i2"); it.Missing || it.Text() != "found it" || it != stub {
		t.Errorf("filled = %+v", it)
	}
	if got := itemIDs(s); !slices.Equal(got, []string{"i1", "i2", "i3"}) {
		t.Errorf("order after fill = %v", got)
	}
	// A stub never overwrites a known item (snapshot raced ahead).
	if ch := s.Apply(durable(15, "message.created", obj{"item_id": "i1", "type": ItemUser})); ch.Any() || s.Item("i1").Missing {
		t.Errorf("stub over known item: %+v", ch)
	}
	if ch := s.Apply(durable(16, "message.created", obj{})); ch.Any() {
		t.Errorf("no item id: %+v", ch)
	}
}

func TestMessageDelta(t *testing.T) {
	s := loaded(t, 10)
	s.Apply(durable(11, "turn.started", obj{"turn_id": "t1"}))
	s.ApplyEphemeral(ephemeral(20, "message.delta", obj{"turn_id": "t1", "delta": "Let me ", "kind": "thinking"}))
	s.ApplyEphemeral(ephemeral(21, "message.delta", obj{"turn_id": "t1", "delta": "think.", "kind": "thinking"}))
	st := s.Stream("t1")
	// The reasoning that opens a model call counts from the call's
	// start (the turn's, at 11), as Claude Code 2.1.358 does (live,
	// OWN-122: a reply held back 3 s reads `Thought for 3s`); sxh
	// counted from the first reasoning text.
	if st == nil || st.Thinking != "Let me think." || st.Phase != "thinking" || !st.ThinkingStart.Equal(at(11)) || !st.ThinkingEnd.IsZero() {
		t.Fatalf("thinking stream = %+v", st)
	}
	ch := s.ApplyEphemeral(ephemeral(23, "message.delta", obj{"turn_id": "t1", "delta": "Hello"}))
	s.ApplyEphemeral(ephemeral(24, "message.delta", obj{"turn_id": "t1", "delta": " world"}))
	if !ch.Stream || st.Text != "Hello world" || st.Phase != "" || !st.ThinkingEnd.Equal(at(23)) || !st.LastActivity.Equal(at(24)) {
		t.Errorf("text stream = %+v", st)
	}
	// Thinking resumes: a new thinking span starts.
	s.ApplyEphemeral(ephemeral(30, "message.delta", obj{"turn_id": "t1", "delta": " more", "kind": "thinking"}))
	if !st.ThinkingStart.Equal(at(30)) || !st.ThinkingEnd.IsZero() || st.Thinking != "Let me think. more" {
		t.Errorf("resumed thinking = %+v", st)
	}
	// After a tool result the next call's reasoning counts from the
	// result; reasoning after the call's text counts from itself.
	s.Apply(durable(12, "message.created", obj{"item_id": "own122-r1", "turn_id": "t1", "type": ItemToolResult}))
	s.ApplyEphemeral(ephemeral(45, "message.delta", obj{"turn_id": "t1", "delta": "x"}))
	s.Apply(durable(13, "message.created", obj{"item_id": "own122-r2", "turn_id": "t1", "type": ItemToolResult}))
	s.ApplyEphemeral(ephemeral(53, "message.delta", obj{"turn_id": "t1", "delta": "again", "kind": "thinking"}))
	if st = s.Stream("t1"); !st.ThinkingStart.Equal(at(13)) {
		t.Errorf("reasoning after a tool result starts at %v, want %v", st.ThinkingStart, at(13))
	}
	s.ApplyEphemeral(ephemeral(55, "message.delta", obj{"turn_id": "t1", "delta": "text"}))
	s.ApplyEphemeral(ephemeral(58, "message.delta", obj{"turn_id": "t1", "delta": "late", "kind": "thinking"}))
	if !st.ThinkingStart.Equal(at(58)) {
		t.Errorf("reasoning after the call's text starts at %v, want %v", st.ThinkingStart, at(58))
	}
	// Empty deltas and deltas without a turn are ignored.
	rev := st.Rev
	for _, p := range []obj{{"turn_id": "t1", "delta": ""}, {"delta": "x"}} {
		if ch := s.ApplyEphemeral(ephemeral(31, "message.delta", p)); ch.Any() {
			t.Errorf("delta %v = %+v", p, ch)
		}
	}
	if st.Rev != rev {
		t.Error("ignored delta bumped the stream")
	}
	// A delta for a turn the mirror has not seen yet still streams.
	s.ApplyEphemeral(ephemeral(32, "message.delta", obj{"turn_id": "t9", "delta": "early"}))
	if s.Stream("t9") == nil || s.Stream("t9").Text != "early" {
		t.Error("delta before turn.started dropped")
	}
}

func TestLateDeltaIgnored(t *testing.T) {
	s := loaded(t, 10)
	s.Apply(durable(11, "turn.started", obj{"turn_id": "t1"}))
	s.ApplyEphemeral(ephemeral(12, "message.delta", obj{"turn_id": "t1", "delta": "partial"}))
	s.Apply(durable(12, "turn.completed", obj{"turn_id": "t1", "status": TurnCompleted}))
	if s.Stream("t1") != nil {
		t.Fatal("stream survived the end of the turn")
	}
	if ch := s.ApplyEphemeral(ephemeral(14, "message.delta", obj{"turn_id": "t1", "delta": "late"})); ch.Any() {
		t.Errorf("late delta = %+v", ch)
	}
	if s.Stream("t1") != nil {
		t.Error("late delta recreated the stream")
	}
}

func TestAgentThinking(t *testing.T) {
	s := loaded(t, 10)
	s.ApplyEphemeral(ephemeral(20, "agent.thinking", obj{"turn_id": "t1", "delta": "a"}))
	s.ApplyEphemeral(ephemeral(21, "agent.thinking", obj{"turn_id": "t1", "text": "b"}))
	st := s.Stream("t1")
	if st.Thinking != "ab" || st.Phase != "thinking" || !st.ThinkingStart.Equal(at(20)) || !st.LastActivity.Equal(at(21)) {
		t.Errorf("stream = %+v", st)
	}
	if ch := s.ApplyEphemeral(ephemeral(22, "agent.thinking", obj{"delta": "x"})); ch.Any() {
		t.Errorf("no turn id = %+v", ch)
	}
	// Progress ends the thinking span.
	s.ApplyEphemeral(ephemeral(25, "agent.progress", obj{"turn_id": "t1", "phase": "tool_call", "tool": "bash"}))
	if !st.ThinkingEnd.Equal(at(25)) || st.Phase != "tool_call" || st.Tool != "bash" {
		t.Errorf("after progress = %+v", st)
	}
}

func TestDurableItemReplacesStream(t *testing.T) {
	s := loaded(t, 10)
	s.Apply(durable(11, "turn.started", obj{"turn_id": "t1"}))
	s.ApplyEphemeral(ephemeral(12, "message.delta", obj{"turn_id": "t1", "delta": "First part.\n\nSecond"}))
	st := s.Stream("t1")

	// The committed assistant item covers a prefix: the rest stays.
	ch := s.Apply(withItem(durable(12, "message.created", obj{"item_id": "i1"}), assistantItem("i1", "t1", 1, "First part.")))
	if !ch.Stream || st.Text != "Second" {
		t.Errorf("trimmed overlay = %q (change %+v)", st.Text, ch)
	}
	// A committed item that does not match the overlay clears it.
	s.Apply(withItem(durable(13, "message.created", obj{"item_id": "i2"}), assistantItem("i2", "t1", 2, "Something else")))
	if st.Text != "" {
		t.Errorf("mismatched overlay = %q", st.Text)
	}
	// A tool call supersedes preamble text that was never persisted.
	s.ApplyEphemeral(ephemeral(15, "message.delta", obj{"turn_id": "t1", "delta": "I'll run ls"}))
	s.Apply(withItem(durable(14, "message.created", obj{"item_id": "i3"}), callItem("i3", "t1", 3, "c1", "bash")))
	if st.Text != "" {
		t.Errorf("preamble after tool call = %q", st.Text)
	}
	// A reasoning item clears the streamed thinking.
	s.ApplyEphemeral(ephemeral(17, "agent.thinking", obj{"turn_id": "t1", "delta": "hmm"}))
	s.Apply(withItem(durable(15, "message.created", obj{"item_id": "i4"}), item("i4", "t1", ItemReasoning, 4, obj{"summary": "hmm"})))
	if st.Thinking != "" {
		t.Errorf("thinking after reasoning item = %q", st.Thinking)
	}
	if s.Item("i4").ReasoningText() != "hmm" {
		t.Errorf("ReasoningText = %q", s.Item("i4").ReasoningText())
	}
	// A user item leaves the overlay alone.
	s.ApplyEphemeral(ephemeral(19, "message.delta", obj{"turn_id": "t1", "delta": "keep"}))
	if ch := s.Apply(withItem(durable(16, "message.created", obj{"item_id": "i5"}), userItem("i5", "t1", 5, "steer"))); ch.Stream || st.Text != "keep" {
		t.Errorf("user item touched the stream: %q %+v", st.Text, ch)
	}
}

func TestAgentProgressStartsTool(t *testing.T) {
	s := loaded(t, 10)
	s.Apply(durable(11, "turn.started", obj{"turn_id": "t1"}))
	s.Apply(withItem(durable(12, "message.created", obj{"item_id": "i1"}), callItem("i1", "t1", 1, "c1", "bash")))
	rev := s.Item("i1").Rev
	ch := s.ApplyEphemeral(ephemeral(13, "agent.progress", obj{"phase": "tool_call", "tool": "bash", "call_id": "c1"}))
	if ts := s.Tool("c1"); ts == nil || !ts.Running || !ts.StartedAt.Equal(at(13)) {
		t.Errorf("tool = %+v", ts)
	}
	if !slices.Equal(ch.Items, []string{"i1"}) || s.Item("i1").Rev == rev {
		t.Errorf("call not touched: %+v", ch)
	}
	// Without a turn id the progress goes to the active turn.
	if st := s.Stream("t1"); st == nil || st.Phase != "tool_call" {
		t.Errorf("stream = %+v", st)
	}
	s.ApplyEphemeral(ephemeral(14, "agent.progress", obj{"turn_id": "t1", "phase": "awaiting_approval", "approval_id": "a1", "tool": "bash"}))
	if s.Stream("t1").Phase != "awaiting_approval" {
		t.Errorf("phase = %q", s.Stream("t1").Phase)
	}
}

func TestItemAccessors(t *testing.T) {
	it := callItem("i", "t", 1, "c7", "edit")
	if cid, name, args := it.ToolCall(); cid != "c7" || name != "edit" || string(args) != `{"command":"ls"}` {
		t.Errorf("ToolCall = %q %q %s", cid, name, args)
	}
	r := item("r", "t", ItemReasoning, 1, obj{"text": "only text"})
	if r.ReasoningText() != "only text" {
		t.Errorf("ReasoningText fallback = %q", r.ReasoningText())
	}
	bad := Item{Content: []byte("not json")}
	if bad.Text() != "" || bad.ReasoningText() != "" {
		t.Error("bad content should read as empty")
	}
	if cid, _, _ := bad.ToolCall(); cid != "" {
		t.Error("bad content tool call")
	}
}

// TestLateDurableItemKeepsNextCallText: durable events wait for their
// records, so the next model call's message.delta can arrive before the
// tool_call (or assistant_message) item of the previous call. That late
// item must not wipe the text it does not hold (the live order seen in
// TestLiveQueuedSubagentNoticeIsHidden).
func TestLateDurableItemKeepsNextCallText(t *testing.T) {
	s := loaded(t, 10)
	s.Apply(durable(11, "turn.started", obj{"turn_id": "t1"}))
	// Call m1 announces tool call c1; call m2 starts streaming before
	// c1's tool_call item is applied.
	s.ApplyEphemeral(ephemeral(20, "tool.started", obj{"turn_id": "t1", "item_id": "m1", "call_id": "c1", "name": "Agent", "streamed": false}))
	s.ApplyEphemeral(ephemeral(21, "message.delta", obj{"turn_id": "t1", "item_id": "m2", "kind": "text", "delta": "Still working. "}))
	st := s.Stream("t1")
	s.Apply(withItem(durable(12, "message.created", obj{"item_id": "i1"}), callItem("i1", "t1", 1, "c1", "task")))
	if st.Text != "Still working. " {
		t.Fatalf("late tool call of call m1 wiped call m2's text: %q", st.Text)
	}
	// A late assistant item of an earlier call that the text does not
	// start with leaves the text too.
	s.Apply(withItem(durable(13, "message.created", obj{"item_id": "m0"}), assistantItem("m0", "t1", 2, "Earlier words")))
	if st.Text != "Still working. " {
		t.Fatalf("late assistant item of call m0 wiped call m2's text: %q", st.Text)
	}
	// The call's own assistant item replaces the streamed text.
	s.ApplyEphemeral(ephemeral(22, "message.delta", obj{"turn_id": "t1", "item_id": "m2", "kind": "text", "delta": "Done."}))
	s.Apply(withItem(durable(14, "message.created", obj{"item_id": "m2"}), assistantItem("m2", "t1", 3, "Still working. Done.")))
	if st.Text != "" {
		t.Fatalf("own assistant item left %q", st.Text)
	}
	// A tool call of the streaming call still supersedes its preamble.
	s.ApplyEphemeral(ephemeral(23, "message.delta", obj{"turn_id": "t1", "item_id": "m3", "kind": "text", "delta": "I'll run ls"}))
	s.ApplyEphemeral(ephemeral(24, "tool.started", obj{"turn_id": "t1", "item_id": "m3", "call_id": "c2", "name": "bash", "streamed": true}))
	s.Apply(withItem(durable(15, "message.created", obj{"item_id": "i2"}), callItem("i2", "t1", 4, "c2", "bash")))
	if st.Text != "" {
		t.Fatalf("same-call preamble after tool call = %q", st.Text)
	}
}
