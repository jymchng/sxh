package state

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"reflect"
	"slices"
	"testing"
)

// TestChangeTypedEvents (PERF-TUI-11): an Apply reports what it did as
// typed events: items appended, items changed in place (each once, at
// its newest revision, also those a reducer touched without listing them
// in Items: a call when its result arrives), turns ended, and a rewind
// that took items out as Restructured.
func TestChangeTypedEvents(t *testing.T) {
	s := New()
	s.Load(baseSnapshot(0))
	ch := s.Apply(withItem(durable(1, "message.created", obj{"item_id": "c1"}), callItem("c1", "t1", 1, "call_1", "Bash")))
	if !slices.Equal(ch.Appended, []string{"c1"}) || len(ch.Changed) != 0 {
		t.Fatalf("call created: appended %v changed %v", ch.Appended, ch.Changed)
	}
	ch = s.Apply(ephemeral(2, "tool.output", obj{"call_id": "call_1", "chunk": "x\n"}))
	if len(ch.Appended) != 0 || len(ch.Changed) != 1 || ch.Changed[0] != (ItemChange{ID: "c1", Rev: s.Item("c1").Rev}) {
		t.Fatalf("output chunk: appended %v changed %v", ch.Appended, ch.Changed)
	}
	ch = s.Apply(withItem(durable(2, "message.created", obj{"item_id": "r1"}), resultItem("r1", "t1", 2, "call_1", "ok")))
	if !slices.Equal(ch.Appended, []string{"r1"}) || len(ch.Changed) != 1 || ch.Changed[0].ID != "c1" {
		t.Fatalf("result: appended %v changed %v (the call is touched)", ch.Appended, ch.Changed)
	}
	ch = s.Apply(durable(3, "turn.completed", obj{"turn_id": "t1", "status": TurnCompleted}))
	if !slices.Equal(ch.TurnsEnded, []string{"t1"}) {
		t.Fatalf("turn end: ended %v", ch.TurnsEnded)
	}
	ch = s.Apply(durable(4, "session.rewound", obj{"mode": "conversation", "boundary_seq": 1}))
	if !ch.Restructured || ch.Reset {
		t.Fatalf("rewind: restructured %v reset %v", ch.Restructured, ch.Reset)
	}
}

// TestJournal: a reader at a position gets every change since, and is
// told to rebuild after a Load, a rewind or a reorder, or when it fell
// further behind than the journal keeps.
func TestJournal(t *testing.T) {
	s := New()
	s.Load(baseSnapshot(0))
	pos := s.JournalPos()
	s.Apply(withItem(durable(1, "message.created", obj{"item_id": "u1"}), userItem("u1", "t1", 1, "hi")))
	s.Apply(withItem(durable(2, "message.created", obj{"item_id": "a1"}), assistantItem("a1", "t1", 2, "yo")))
	e, next, ok := s.Journal(pos)
	if !ok || len(e) != 2 || !e[0].Added() || e[0].Pos != 0 || e[1].Pos != 1 || e[1].Turn != "t1" {
		t.Fatalf("entries %+v ok %v", e, ok)
	}
	if e, _, ok := s.Journal(next); !ok || len(e) != 0 {
		t.Fatalf("nothing new: %+v %v", e, ok)
	}
	// A local notice (no sequence) at the end; a durable item after it
	// goes before it, without a sort.
	s.PutLocalItem(&Item{ID: "n1", Type: ItemSystem, Content: mustJSON(obj{"text": "note"})})
	s.Apply(withItem(durable(3, "message.created", obj{"item_id": "a2"}), assistantItem("a2", "t1", 3, "more")))
	e, next, ok = s.Journal(next)
	if !ok || len(e) != 2 || e[0].Pos != 2 || e[1].Pos != 2 {
		t.Fatalf("insert before the notice: %+v %v", e, ok)
	}
	if ids := itemIDs(s); !slices.Equal(ids, []string{"u1", "a1", "a2", "n1"}) {
		t.Fatalf("order %v", ids)
	}
	// A Load starts over: even an up-to-date reader rebuilds.
	s.Load(baseSnapshot(3))
	if _, _, ok := s.Journal(next); ok {
		t.Fatal("a reader read on after a Load")
	}
	pos = s.JournalPos()
	for i := 0; i < journalMax+10; i++ {
		s.Touch(&Item{ID: "x"})
	}
	if _, _, ok := s.Journal(pos); ok {
		t.Fatal("a reader read on past the journal's bound")
	}
}

// TestInsertKeepsSortOrder: items arriving in any order sit where a
// stable sort by sequence (stubs without one last) puts them.
func TestInsertKeepsSortOrder(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	for round := 0; round < 200; round++ {
		s := New()
		s.Load(baseSnapshot(0))
		var want []*Item
		for i := 0; i < 30; i++ {
			seq := int64(r.Intn(20))
			if r.Intn(4) == 0 {
				seq = 0
			}
			it := &Item{ID: fmt.Sprintf("i%d", i), Seq: seq, Type: ItemSystem, Content: mustJSON(obj{"text": "x"})}
			s.upsertItem(it)
			want = append(want, it)
		}
		s.sortItems()
		got := s.Items()
		ref := slices.Clone(want)
		sortLikeItems(ref)
		if !slices.Equal(got, ref) {
			t.Fatalf("round %d: order %v, want %v", round, ids(got), ids(ref))
		}
	}
}

func sortLikeItems(list []*Item) {
	slices.SortStableFunc(list, func(a, b *Item) int {
		switch {
		case a.Seq == b.Seq:
			return 0
		case a.Seq == 0:
			return 1
		case b.Seq == 0:
			return -1
		case a.Seq < b.Seq:
			return -1
		}
		return 1
	})
}

func ids(list []*Item) []string {
	var out []string
	for _, it := range list {
		out = append(out, fmt.Sprintf("%s/%d", it.ID, it.Seq))
	}
	return out
}


// TestActiveTurnCached: without a current turn, ActiveTurn finds the
// newest running turn, and follows every status change.
func TestActiveTurnCached(t *testing.T) {
	s := New()
	snap := baseSnapshot(0)
	snap.Turns = []Turn{{ID: "t1", Status: TurnCompleted, CreatedAt: at(1)}, {ID: "t2", Status: TurnRunning, CreatedAt: at(2)}, {ID: "t3", Status: TurnCompleted, CreatedAt: at(3)}}
	s.Load(snap)
	if a := s.ActiveTurn(); a == nil || a.ID != "t2" {
		t.Fatalf("active %v", a)
	}
	s.Apply(durable(1, "turn.completed", obj{"turn_id": "t2", "status": TurnCompleted}))
	if a := s.ActiveTurn(); a != nil {
		t.Fatalf("active %v after the end", a.ID)
	}
	s.Apply(durable(2, "turn.queued", obj{"turn_id": "t4", "position": 1}))
	if a := s.ActiveTurn(); a != nil {
		t.Fatalf("a queued turn is active: %v", a.ID)
	}
	s.Apply(durable(3, "turn.status_changed", obj{"turn_id": "t4", "to": TurnWaitingForApproval}))
	s.info.CurrentTurnID = ""
	if a := s.ActiveTurn(); a == nil || a.ID != "t4" {
		t.Fatalf("active %v", a)
	}
}

// TestDecodedRecords (PERF-TUI-10): a tool call and result are decoded
// once when they arrive; reading them again decodes nothing; a new
// content decodes again; the one-pass decode gives what decoding each
// group of fields alone gives, also for contents with fields of the
// wrong type.
func TestDecodedRecords(t *testing.T) {
	s := New()
	s.Load(baseSnapshot(0))
	d0 := DecodeCount()
	s.Apply(withItem(durable(1, "message.created", obj{"item_id": "c1"}), callItem("c1", "t1", 1, "call_1", "Bash")))
	s.Apply(withItem(durable(2, "message.created", obj{"item_id": "r1"}), resultItem("r1", "t1", 2, "call_1", obj{"output": "ok", "is_error": false, "exit_code": 3})))
	if n := DecodeCount() - d0; n != 2 {
		t.Fatalf("%d decodes on arrival, want 2", n)
	}
	for i := 0; i < 5; i++ {
		s.Item("c1").ToolCall()
		s.Item("r1").ToolResult()
		s.Touch(s.Item("c1"))
	}
	if n := DecodeCount() - d0; n != 2 {
		t.Fatalf("%d decodes after reads, want 2", n)
	}
	if r := s.Item("r1").ResultInfo(); r.CallID != "call_1" || r.Output != "ok" || r.ExitCode == nil || *r.ExitCode != 3 {
		t.Fatalf("result %+v", r)
	}
	for _, c := range []string{
		`{"call_id":"a","output":{"output":"x","is_error":true,"exit_code":2,"data":{"memory":"read"}},"truncated":true,"full_size":9,"artifact":{"id":"art"}}`,
		`{"call_id":"a","output":"<tool_use_error>no</tool_use_error>","is_error":true,"exit_code":1,"cwd":"/w","bashEditDiff":{"files":[{"filePath":"a"}]}}`,
		`{"call_id":"a","output":"x","exit_code":"bad","data":{"memory":"write"}}`,
		`{"call_id":"a","output":{"exit_code":"bad"},"interrupted":true}`,
		`{"call_id":"a","output":7,"timeout_ms":"x","auto_mode":{"decision":"allowed","reason":"r"}}`,
		`{"call_id":"a","output":{"data":"x"},"data":{"memory":"search"},"edit":{"path":"p"},"read":{"type":"text"},"notebook":{"cell_id":"c"}}`,
		`not json`,
		`{"call_id":1}`,
	} {
		got := decodeResult(json.RawMessage(c))
		want := decodeResultApart(json.RawMessage(c))
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s:\n got %+v\nwant %+v", c, got, want)
		}
	}
}

// decodeResultApart decodes each group of fields alone (the rules before
// the one-pass decode).
func decodeResultApart(content json.RawMessage) *ToolResultInfo {
	r := &ToolResultInfo{}
	r.CallID, r.Output, r.IsError = decodeToolResult(content)
	r.ExitCode = decodeExitCode(content)
	r.Memory = decodeMemory(content)
	_ = json.Unmarshal(content, &r.Shell)
	var x resultExtras
	if json.Unmarshal(content, &x) == nil {
		r.setExtras(&x)
	}
	r.Shown = r.Output
	if r.IsError {
		r.Shown = stripToolUseError(r.Output)
	}
	return r
}
