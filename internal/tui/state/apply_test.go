package state

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
)

// orderLog records the sequences the "test.order" reducer saw.
var (
	orderMu  sync.Mutex
	orderLog []int64
)

func init() {
	Register("test.order", func(s *Session, e Event) Change {
		orderMu.Lock()
		orderLog = append(orderLog, e.Sequence)
		orderMu.Unlock()
		return Change{Session: true}
	})
	// A custom event type handled entirely outside the core reducers,
	// keeping its state in Ext (the seam TUI-2..6 extensions use).
	Register("test.todo.added", func(s *Session, e Event) Change {
		var p struct {
			Todo string `json:"todo"`
		}
		_ = e.Decode(&p)
		list, _ := s.Ext("test.todos").([]string)
		s.SetExt("test.todos", append(list, p.Todo))
		return Change{Session: true}
	})
	// Two reducers on one type run in registration order and merge.
	Register("test.double", func(s *Session, e Event) Change {
		s.SetExt("test.double", "first")
		return Change{Turns: true}
	})
	Register("test.double", func(s *Session, e Event) Change {
		if s.Ext("test.double") == "first" {
			s.SetExt("test.double", "first+second")
		}
		return Change{Usage: true}
	})
	RegisterLoadHook(func(s *Session, snap Snapshot) {
		n, _ := s.Ext("test.loads").(int)
		s.SetExt("test.loads", n+1)
		s.SetExt("test.lastLoadCursor", snap.Cursor)
	})
}

func takeOrder() []int64 {
	orderMu.Lock()
	defer orderMu.Unlock()
	out := orderLog
	orderLog = nil
	return out
}

func TestLoadThenApply(t *testing.T) {
	s := New()
	if s.Loaded() || s.Cursor() != 0 || len(s.Items()) != 0 {
		t.Fatal("new session not empty")
	}
	snap := baseSnapshot(5)
	snap.Turns = []Turn{
		{ID: "t2", SessionID: "ses_1", Status: TurnRunning, CreatedAt: at(3)},
		{ID: "t1", SessionID: "ses_1", Status: TurnCompleted, Input: "hi", CreatedAt: at(1)},
	}
	snap.Items = []Item{
		assistantItem("i2", "t1", 2, "hello"),
		userItem("i3", "t2", 3, "again"),
		userItem("i1", "t1", 1, "hi"),
	}
	snap.Approvals = []Approval{{ID: "a1", TurnID: "t2", Tool: "bash", State: ApprovalPending, CreatedAt: at(4)}}
	snap.Workers = []Worker{{ID: "w2", Status: "IDLE"}, {ID: "w1", Status: "BUSY"}}
	snap.Session.CurrentTurnID = "t2"
	snap.Session.Config["permission_mode"] = "plan"

	ch := s.Load(snap)
	if !ch.Reset || !ch.Session || !ch.Turns || !ch.Approvals || !ch.Workers || !ch.Any() {
		t.Errorf("Load change = %+v", ch)
	}
	if !s.Loaded() || s.ID() != "ses_1" || s.Cursor() != 5 || s.Info().Name != "demo" {
		t.Errorf("loaded: id=%q cursor=%d info=%+v", s.ID(), s.Cursor(), s.Info())
	}
	if got := itemIDs(s); !slices.Equal(got, []string{"i1", "i2", "i3"}) {
		t.Errorf("items not in seq order: %v", got)
	}
	var turnIDs []string
	for _, tr := range s.Turns() {
		turnIDs = append(turnIDs, tr.ID)
	}
	if !slices.Equal(turnIDs, []string{"t1", "t2"}) {
		t.Errorf("turns not in creation order: %v", turnIDs)
	}
	if a := s.ActiveTurn(); a == nil || a.ID != "t2" {
		t.Errorf("ActiveTurn = %+v", a)
	}
	if p := s.PendingApprovals(); len(p) != 1 || p[0].ID != "a1" {
		t.Errorf("PendingApprovals = %+v", p)
	}
	if w := s.Workers(); len(w) != 2 || w[0].ID != "w1" || w[1].ID != "w2" {
		t.Errorf("Workers not sorted: %+v", w)
	}
	if s.Provider() != "anthropic" || s.Model() != "m-1" || s.PermissionMode() != "plan" {
		t.Errorf("provider=%q model=%q mode=%q", s.Provider(), s.Model(), s.PermissionMode())
	}
	if u := s.LastUserItem(); u == nil || u.ID != "i3" {
		t.Errorf("LastUserItem = %+v", u)
	}
	if s.Ext("test.lastLoadCursor") != int64(5) {
		t.Errorf("load hook did not run: %v", s.Ext("test.lastLoadCursor"))
	}

	// Apply continues from the snapshot's cursor.
	ch = s.Apply(withItem(durable(6, "message.created", obj{"item_id": "i4", "turn_id": "t2", "type": ItemAssistant}),
		assistantItem("i4", "t2", 4, "done")))
	if ch.NewItems != 1 || !slices.Equal(ch.Items, []string{"i4"}) || ch.Duplicate || ch.Gap != nil {
		t.Errorf("apply change = %+v", ch)
	}
	if s.Cursor() != 6 || s.Item("i4") == nil || s.Item("i4").Text() != "done" {
		t.Errorf("after apply: cursor=%d item=%+v", s.Cursor(), s.Item("i4"))
	}
	// The snapshot already covered sequence 5.
	if ch := s.Apply(durable(5, "test.order", nil)); !ch.Duplicate || ch.Any() {
		t.Errorf("seq at the snapshot cursor = %+v", ch)
	}

	// A second Load replaces the mirror but keeps extension data.
	s.SetExt("keep", "me")
	loads := s.Ext("test.loads").(int)
	s.Load(baseSnapshot(40))
	if len(s.Items()) != 0 || len(s.Turns()) != 0 || s.Approval("a1") != nil || s.Cursor() != 40 {
		t.Errorf("reload kept old state: items=%d turns=%d", len(s.Items()), len(s.Turns()))
	}
	if s.Ext("keep") != "me" || s.Ext("test.loads") != loads+1 {
		t.Errorf("extension data lost on reload")
	}
	// A nil config in the snapshot is usable.
	snap = baseSnapshot(1)
	snap.Session.Config = nil
	s.Load(snap)
	if s.PermissionMode() != "" || s.Info().Config == nil {
		t.Error("nil config not normalised")
	}
}

func TestDuplicateIgnored(t *testing.T) {
	s := loaded(t, 10)
	e := withItem(durable(11, "message.created", obj{"item_id": "i1", "turn_id": "t1", "type": ItemUser}), userItem("i1", "t1", 1, "hi"))
	if ch := s.Apply(e); ch.NewItems != 1 {
		t.Fatalf("first apply = %+v", ch)
	}
	before := dump(s)
	rev := s.Item("i1").Rev
	for _, seq := range []int64{11, 10, 3} {
		e.Sequence = seq
		ch := s.Apply(e)
		if !ch.Duplicate || ch.Any() || ch.NewItems != 0 {
			t.Errorf("seq %d: change = %+v", seq, ch)
		}
	}
	if after := dump(s); after != before {
		t.Errorf("duplicate changed state:\n%s\nvs\n%s", before, after)
	}
	if s.Item("i1").Rev != rev {
		t.Error("duplicate bumped the item revision")
	}
}

func TestGapBuffersAndDrainsInOrder(t *testing.T) {
	takeOrder()
	s := loaded(t, 10)
	ch := s.Apply(durable(12, "test.order", nil))
	if ch.Gap == nil || *ch.Gap != (Gap{After: 10, Got: 12}) || ch.Any() {
		t.Fatalf("gap change = %+v", ch)
	}
	if s.Cursor() != 10 || len(takeOrder()) != 0 {
		t.Fatal("event past the gap was applied")
	}
	if g := s.PendingGap(); g == nil || *g != (Gap{After: 10, Got: 12}) {
		t.Errorf("PendingGap = %+v", g)
	}
	ch = s.Apply(durable(14, "test.order", nil))
	if ch.Gap == nil || *ch.Gap != (Gap{After: 10, Got: 12}) {
		t.Errorf("second gap = %+v", ch.Gap)
	}
	if ch := s.Apply(durable(12, "test.order", nil)); !ch.Duplicate {
		t.Errorf("re-delivered buffered event = %+v", ch)
	}
	// Filling 11 drains 11, 12; 14 still waits for 13.
	ch = s.Apply(durable(11, "test.order", nil))
	if got := takeOrder(); !slices.Equal(got, []int64{11, 12}) {
		t.Errorf("drain order = %v", got)
	}
	if s.Cursor() != 12 || ch.Gap == nil || *ch.Gap != (Gap{After: 12, Got: 14}) || !ch.Session {
		t.Errorf("after partial fill: cursor=%d change=%+v", s.Cursor(), ch)
	}
	ch = s.Apply(durable(13, "test.order", nil))
	if got := takeOrder(); !slices.Equal(got, []int64{13, 14}) {
		t.Errorf("drain order = %v", got)
	}
	if s.Cursor() != 14 || ch.Gap != nil || s.PendingGap() != nil {
		t.Errorf("after fill: cursor=%d gap=%+v pending=%+v", s.Cursor(), ch.Gap, s.PendingGap())
	}
}

func TestGapDrainsRealEvents(t *testing.T) {
	s := loaded(t, 10)
	s.Apply(withItem(durable(13, "message.created", obj{"item_id": "i2"}), assistantItem("i2", "t1", 2, "hello")))
	s.Apply(durable(14, "turn.completed", obj{"turn_id": "t1", "status": TurnCompleted}))
	if s.Item("i2") != nil || s.Turn("t1") != nil {
		t.Fatal("buffered events leaked into the mirror")
	}
	s.Apply(durable(11, "turn.started", obj{"turn_id": "t1"}))
	if s.Turn("t1").Status != TurnRunning || s.PendingGap() == nil {
		t.Fatalf("turn after 11 = %+v", s.Turn("t1"))
	}
	ch := s.Apply(withItem(durable(12, "message.created", obj{"item_id": "i1"}), userItem("i1", "t1", 1, "hi")))
	if ch.NewItems != 2 || !ch.Turns || ch.Gap != nil {
		t.Errorf("drain change = %+v", ch)
	}
	if got := itemIDs(s); !slices.Equal(got, []string{"i1", "i2"}) {
		t.Errorf("items = %v", got)
	}
	if s.Turn("t1").Status != TurnCompleted || s.Cursor() != 14 {
		t.Errorf("turn=%s cursor=%d", s.Turn("t1").Status, s.Cursor())
	}
}

func TestSkipGap(t *testing.T) {
	takeOrder()
	s := loaded(t, 10)
	s.Apply(durable(15, "test.order", nil))
	s.Apply(durable(13, "test.order", nil))
	if s.SkipGap(); s.Cursor() != 15 || s.PendingGap() != nil {
		t.Fatalf("after SkipGap: cursor=%d gap=%+v", s.Cursor(), s.PendingGap())
	}
	if got := takeOrder(); !slices.Equal(got, []int64{13, 15}) {
		t.Errorf("SkipGap order = %v", got)
	}
	// Late arrival of a skipped sequence is a duplicate now.
	if ch := s.Apply(durable(14, "test.order", nil)); !ch.Duplicate {
		t.Errorf("skipped seq re-delivered = %+v", ch)
	}
	if ch := s.Apply(durable(16, "test.order", nil)); ch.Duplicate || ch.Gap != nil || s.Cursor() != 16 {
		t.Errorf("next after skip = %+v cursor=%d", ch, s.Cursor())
	}
	if ch := s.SkipGap(); ch.Any() {
		t.Errorf("SkipGap with no gap = %+v", ch)
	}
	takeOrder()
}

func TestFreshSessionAcceptsFirstSequence(t *testing.T) {
	// With no cursor yet (nothing loaded) the first event is not a gap.
	s := New()
	if ch := s.Apply(durable(7, "turn.started", obj{"turn_id": "t1"})); ch.Gap != nil || s.Cursor() != 7 {
		t.Errorf("first event: change=%+v cursor=%d", ch, s.Cursor())
	}
}

func TestEphemeralDoesNotMoveCursor(t *testing.T) {
	s := loaded(t, 10)
	s.Apply(durable(11, "turn.started", obj{"turn_id": "t1"}))
	ch := s.Apply(ephemeral(12, "message.delta", obj{"turn_id": "t1", "delta": "hi"}))
	if !ch.Stream || s.Cursor() != 11 {
		t.Errorf("ephemeral via Apply: change=%+v cursor=%d", ch, s.Cursor())
	}
	// Ephemeral events are never deduplicated by sequence.
	s.ApplyEphemeral(ephemeral(13, "message.delta", obj{"turn_id": "t1", "delta": "hi"}))
	if got := s.Stream("t1").Text; got != "hihi" {
		t.Errorf("stream = %q", got)
	}
}

// turnStream is one full turn as the daemon emits it today, starting
// after a snapshot at cursor 10: queued, started, a bash call that needs
// approval (signalled with turn.completed{status}), the result, the answer
// and usage.
func turnStream() []Event {
	return []Event{
		durable(11, "turn.queued", obj{"turn_id": "t1", "position": 1}),
		durable(12, "turn.started", obj{"turn_id": "t1"}),
		withItem(durable(13, "message.created", obj{"item_id": "i1", "turn_id": "t1", "type": ItemUser}), userItem("i1", "t1", 1, "list files")),
		durable(14, "agent.started", obj{"turn_id": "t1", "provider": "anthropic", "model": "m-2"}),
		withItem(durable(15, "message.created", obj{"item_id": "i2", "turn_id": "t1", "type": ItemToolCall}), callItem("i2", "t1", 2, "c1", "bash")),
		durable(16, "permission.requested", obj{"approval_id": "a1", "turn_id": "t1", "tool": "bash", "resource": "ls",
			"state": ApprovalPending, "expires_at": at(300).UnixNano(), "call_id": "c1", "input": obj{"command": "ls"}}),
		durable(17, "turn.completed", obj{"turn_id": "t1", "status": TurnWaitingForApproval}),
		durable(18, "permission.approved", obj{"approval_id": "a1", "turn_id": "t1", "tool": "bash", "state": ApprovalApproved,
			"resolved_by": "cli:ana", "note": "fine"}),
		durable(19, "turn.completed", obj{"turn_id": "t1", "status": TurnRunning}),
		durable(20, "tool.execution.started", obj{"tool": "bash", "turn_id": "t1", "call_id": "c1"}),
		durable(21, "tool.execution.completed", obj{"tool": "bash", "turn_id": "t1", "call_id": "c1", "duration_ms": 42}),
		withItem(durable(22, "message.created", obj{"item_id": "i3", "turn_id": "t1", "type": ItemToolResult}),
			resultItem("i3", "t1", 3, "c1", obj{"output": "a\nb", "is_error": false})),
		withItem(durable(23, "message.created", obj{"item_id": "i4", "turn_id": "t1", "type": ItemAssistant}), assistantItem("i4", "t1", 4, "Two files.")),
		durable(24, "usage.recorded", obj{"turn_id": "t1", "provider": "anthropic", "model": "m-2", "input_tokens": 100,
			"output_tokens": 20, "cache_read_tokens": 5, "cache_write_tokens": 1, "duration_ms": 900}),
		durable(25, "turn.completed", obj{"turn_id": "t1", "status": TurnCompleted, "result": "Two files."}),
	}
}

func TestFullTurnStream(t *testing.T) {
	s := loaded(t, 10)
	applyAll(t, s, turnStream()...)
	tr := s.Turn("t1")
	if tr.Status != TurnCompleted || tr.Input != "list files" || tr.Result != "Two files." || tr.CompletedAt == nil {
		t.Errorf("turn = %+v", tr)
	}
	if s.ActiveTurn() != nil || s.Info().CurrentTurnID != "" {
		t.Error("completed turn still active")
	}
	a := s.Approval("a1")
	if a.State != ApprovalApproved || a.CallID != "c1" || a.ResolvedBy != "cli:ana" || a.ResolutionNote != "fine" {
		t.Errorf("approval = %+v", a)
	}
	ts := s.Tool("c1")
	if ts.Running || ts.Failed || ts.DurationMs != 42 || ts.ApprovalID != "a1" || !ts.StartedAt.Equal(at(20)) || !ts.EndedAt.Equal(at(21)) {
		t.Errorf("tool = %+v", ts)
	}
	if r := s.ToolResult("c1"); r == nil || r.ID != "i3" {
		t.Errorf("ToolResult = %+v", r)
	}
	if u := s.Usage(); !u.Known || u.Input != 100 || u.Output != 20 || u.Calls != 1 {
		t.Errorf("usage = %+v", u)
	}
	if s.Model() != "m-2" || tr.Model != "m-2" || tr.Provider != "anthropic" {
		t.Errorf("model: session %q turn %q/%q", s.Model(), tr.Provider, tr.Model)
	}
	if got := itemIDs(s); !slices.Equal(got, []string{"i1", "i2", "i3", "i4"}) {
		t.Errorf("items = %v", got)
	}
}

func TestApplyTwiceIsIdentical(t *testing.T) {
	s := loaded(t, 10)
	applyAll(t, s, turnStream()...)
	want := dump(s)
	for _, e := range turnStream() {
		if ch := s.Apply(e); !ch.Duplicate || ch.Any() {
			t.Errorf("re-apply seq %d (%s) = %+v", e.Sequence, e.Type, ch)
		}
	}
	if got := dump(s); got != want {
		t.Errorf("state changed on re-apply:\n--- want\n%s--- got\n%s", want, got)
	}
}

func TestReplayAcrossBoundaryIsIdentical(t *testing.T) {
	ref := loaded(t, 10)
	applyAll(t, ref, turnStream()...)
	want := dump(ref)

	// Reconnect: the stream is replayed from a cursor before the last
	// applied event, so 14..17 arrive twice.
	evs := turnStream()
	for k := 1; k < len(evs); k++ {
		s := loaded(t, 10)
		applyAll(t, s, evs[:k]...)
		applyAll(t, s, evs[max(0, k-4):]...)
		if got := dump(s); got != want {
			t.Fatalf("replay boundary after %d events differs:\n--- want\n%s--- got\n%s", k, want, got)
		}
	}

	// Re-attach: a snapshot taken mid-turn, then the whole stream again
	// (everything at or below the snapshot cursor is a duplicate).
	for k := 1; k < len(evs); k++ {
		mid := loaded(t, 10)
		applyAll(t, mid, evs[:k]...)
		snap := Snapshot{Session: mid.Info(), Cursor: mid.Cursor()}
		for _, it := range mid.Items() {
			snap.Items = append(snap.Items, *it)
		}
		for _, tr := range mid.Turns() {
			snap.Turns = append(snap.Turns, *tr)
		}
		for _, id := range mid.apprOrder {
			snap.Approvals = append(snap.Approvals, *mid.approvals[id])
		}
		s := New()
		s.Load(snap)
		applyAll(t, s, evs...)
		if got, want := durableDump(s), durableDump(ref); got != want {
			t.Fatalf("snapshot at seq %d then replay differs:\n--- want\n%s--- got\n%s", mid.Cursor(), want, got)
		}
	}
}

// durableDump is the part of the mirror a snapshot carries (items, turns,
// approvals): tool timing and usage come only from events.
func durableDump(s *Session) string {
	var out []string
	for _, it := range s.Items() {
		out = append(out, it.ID+" "+it.Type+" "+string(it.Content))
	}
	for _, tr := range s.Turns() {
		out = append(out, tr.ID+" "+tr.Status+" "+tr.Input+" "+tr.Result+" "+tp(tr.CompletedAt))
	}
	for _, id := range s.apprOrder {
		a := s.approvals[id]
		out = append(out, a.ID+" "+a.State+" "+a.CallID+" "+a.ResolvedBy+" "+a.ResolutionNote+" "+tp(a.ResolvedAt))
	}
	out = append(out, fmt.Sprintf("cursor=%d current=%q", s.Cursor(), s.Info().CurrentTurnID))
	return strings.Join(out, "\n") + "\n"
}

func TestRegisterSeam(t *testing.T) {
	s := loaded(t, 10)
	s.Apply(durable(11, "test.todo.added", obj{"todo": "write tests"}))
	s.Apply(durable(12, "test.todo.added", obj{"todo": "fix bugs"}))
	if got, _ := s.Ext("test.todos").([]string); !slices.Equal(got, []string{"write tests", "fix bugs"}) {
		t.Errorf("custom reducer state = %v", got)
	}
	ch := s.Apply(durable(13, "test.double", nil))
	if !ch.Turns || !ch.Usage || s.Ext("test.double") != "first+second" {
		t.Errorf("two reducers: change=%+v ext=%v", ch, s.Ext("test.double"))
	}
	// An unknown durable type is reported but still advances the cursor,
	// so it can never hold back later events as a gap.
	ch = s.Apply(durable(14, "brand.new.type", obj{"x": 1}))
	if !ch.Unhandled || ch.Any() || s.Cursor() != 14 {
		t.Errorf("unknown type: change=%+v cursor=%d", ch, s.Cursor())
	}
	if ch := s.Apply(durable(15, "test.order", nil)); ch.Gap != nil || s.Cursor() != 15 {
		t.Errorf("after unknown type: %+v", ch)
	}
	takeOrder()
}

func TestHandledEventTypes(t *testing.T) {
	got := HandledEventTypes()
	if !sort.StringsAreSorted(got) {
		t.Errorf("not sorted: %v", got)
	}
	// Every daemon event type the TUI consumes (or explicitly ignores).
	want := []string{
		"session.created", "session.updated", "session.paused", "session.resumed", "session.archived",
		"session.completed", "session.failed", "session.config_changed",
		"turn.started", "turn.completed", "turn.failed", "turn.cancelled", "turn.interrupted",
		"turn.status_changed", "turn.queued", "turn.dequeued",
		"agent.started", "agent.completed", "agent.failed", "agent.thinking", "agent.progress",
		"message.created", "message.updated", "message.delta",
		"tool.execution.started", "tool.execution.completed", "tool.execution.failed", "tool.output", "tool.started",
		"permission.requested", "permission.approved", "permission.denied", "permission.expired", "permission.cancelled",
		"usage.recorded", "worker.started", "worker.stopped", "worker.failed", "worker.recovered",
		"checkpoint.taken", "artifact.stored", "worker.heartbeat", "process.output",
		"test.order", "test.todo.added",
		"workflow.started", "workflow.progress", "workflow.ended",
		"instructions.loaded",
	}
	for _, typ := range want {
		if _, ok := slices.BinarySearch(got, typ); !ok {
			t.Errorf("no reducer for %q", typ)
		}
	}
}

func TestChangeMergeAndAny(t *testing.T) {
	a := Change{Items: []string{"i1"}, NewItems: 1, Duplicate: true}
	b := Change{Items: []string{"i2"}, NewItems: 2, Turns: true, Duplicate: true, Gap: &Gap{After: 1, Got: 3}}
	m := a.Merge(b)
	if !slices.Equal(m.Items, []string{"i1", "i2"}) || m.NewItems != 3 || !m.Turns || !m.Duplicate || m.Gap == nil || !m.Any() {
		t.Errorf("Merge = %+v", m)
	}
	if m := (Change{Duplicate: true}).Merge(Change{}); m.Duplicate {
		t.Error("Duplicate must be AND-ed: a real change is not a duplicate")
	}
	if (Change{Duplicate: true, Unhandled: true, Gap: &Gap{}}).Any() {
		t.Error("Any() true without a visible change")
	}
	for _, c := range []Change{{Usage: true}, {Conn: true}, {Reset: true}, {Stream: true}, {Workers: true}, {Approvals: true}, {Session: true}} {
		if !c.Any() {
			t.Errorf("%+v.Any() = false", c)
		}
	}
}

func TestEventAtAndDecode(t *testing.T) {
	e := durable(3, "x", obj{"a": 1})
	if !e.At().Equal(at(3)) {
		t.Errorf("At = %v", e.At())
	}
	// OccurredAt wins over the receive time when both are set.
	e.Received = at(99)
	if !e.At().Equal(at(3)) {
		t.Errorf("At with both = %v", e.At())
	}
	e2 := ephemeral(9, "y", nil)
	if !e2.At().Equal(at(9)) {
		t.Errorf("ephemeral At = %v, want receive time", e2.At())
	}
	if !(Event{}).At().IsZero() {
		t.Error("At of an event with no times should be zero")
	}
	var v struct{ A int }
	if err := e.Decode(&v); err != nil || v.A != 1 {
		t.Errorf("Decode = %+v %v", v, err)
	}
	if err := e2.Decode(&v); err != nil {
		t.Errorf("Decode(empty payload) = %v", err)
	}
}
