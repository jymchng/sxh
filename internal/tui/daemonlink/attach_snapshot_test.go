package daemonlink

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/internal/testutil/rpccount"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// PERF-WIRE-16: Attach loads the snapshot with one session.snapshot
// {tail_items: -1}; the state it loads is the one the older five calls
// (events.latest, session.get, conversation.history, turn.list,
// permission.list) load, which the link keeps for daemons without
// session_snapshot_tail.
func TestAttachOneCallEqualsFiveCalls(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{SessionSockets: true})
	ctx := context.Background()
	link, err := Dial(ctx, Options{Socket: d.Socket, ClientID: "attach-one"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = link.Close() }()
	ws := filepath.Join(d.Dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	info, err := link.CreateSession(ctx, "attach", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	seedHistory(t, d, info.ID, 40)
	one, err := link.Attach(ctx, info.ID, RoleController)
	if err != nil {
		t.Fatal(err)
	}
	if link.noSnapshotAll.Load() {
		t.Fatal("the daemon's session.snapshot was not used")
	}
	link.noSnapshotAll.Store(true)
	five, err := link.Attach(ctx, info.ID, RoleController)
	if err != nil {
		t.Fatal(err)
	}
	if len(one.Items) != 40 {
		t.Fatalf("one call: %d items", len(one.Items))
	}
	if !reflect.DeepEqual(one, five) {
		t.Errorf("the one-call snapshot differs from the five calls:\none:  %+v\nfive: %+v", one.Session, five.Session)
	}
}

// PERF-HIST-05, -08 (PERF-GUARD): AttachTail loads the newest items in
// one session.snapshot; the pages OlderItems returns, put in front,
// make the mirror a full attach loads. AttachOnly loads no history (a
// launch's configuration steps, PERF-HIST-04) and a held attachment of
// the same role is not asked again. Without session_snapshot_tail the
// tail attach is the full one.
func TestAttachTailPagesToTheFullHistory(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{SessionSockets: true})
	ctx := context.Background()
	counter := rpccount.New()
	t.Cleanup(counter.Close)
	link, err := Dial(ctx, Options{Socket: d.Socket, ClientID: "attach-tail", Dial: counter.Dial})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = link.Close() }()
	ws := filepath.Join(d.Dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	info, err := link.CreateSession(ctx, "tail", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	seedHistory(t, d, info.ID, 450)

	counter.Reset()
	if err := link.AttachOnly(ctx, info.ID, RoleController); err != nil {
		t.Fatal(err)
	}
	if err := link.AttachOnly(ctx, info.ID, RoleController); err != nil {
		t.Fatal(err)
	}
	c := counter.Counts()
	if c["session.snapshot"]+c["conversation.history"]+c["conversation.list"] != 0 {
		t.Fatalf("AttachOnly loaded history: %v", c)
	}
	attaches := c["session.attach"]

	counter.Reset()
	snap, err := link.AttachTail(ctx, info.ID, RoleController, 100)
	if err != nil {
		t.Fatal(err)
	}
	c = counter.Counts()
	if c["session.snapshot"] != 1 || c["conversation.history"]+c["turn.list"]+c["permission.list"]+c["events.latest"] != 0 {
		t.Fatalf("the tail attach is one session.snapshot: %v", c)
	}
	if attaches > c["session.attach"] {
		t.Fatalf("the second AttachOnly attached again (%d attaches, one attach takes %d)", attaches, c["session.attach"])
	}
	if len(snap.Items) != 100 || !snap.HasMore || snap.FirstSeq != snap.Items[0].Seq {
		t.Fatalf("tail: %d items, has_more %v, first_seq %d", len(snap.Items), snap.HasMore, snap.FirstSeq)
	}
	s := state.New()
	s.Load(snap)
	pages := 0
	for s.HasOlder() {
		p, err := link.OlderItems(ctx, info.ID, s.OlderBefore(), 100)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := s.Prepend(p, s.HistoryGen()); !ok {
			t.Fatal("page not applied")
		}
		if pages++; pages > 10 {
			t.Fatal("the pages never end")
		}
	}
	full, err := link.Attach(ctx, info.ID, RoleController)
	if err != nil {
		t.Fatal(err)
	}
	ref := state.New()
	ref.Load(full)
	got, want := s.Export(), ref.Export()
	got.Cursor, want.Cursor = 0, 0
	if !reflect.DeepEqual(ids(got), ids(want)) {
		t.Fatalf("the paged mirror differs from a full attach:\n%v\n%v", ids(got), ids(want))
	}

	// An older daemon: the full attach (PERF-HIST-08).
	link.noSnapshotAll.Store(true)
	old, err := link.AttachTail(ctx, info.ID, RoleController, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(old.Items) != 450 || old.HasMore {
		t.Fatalf("without the feature: %d items, has_more %v", len(old.Items), old.HasMore)
	}
}

// ids describes a snapshot by its records' ids, contents and order.
func ids(s state.Snapshot) []string {
	var out []string
	for _, it := range s.Items {
		out = append(out, fmt.Sprintf("item %s %d %s %s", it.ID, it.Seq, it.TurnID, it.Content))
	}
	turns := map[string]bool{}
	for _, t := range s.Turns {
		turns[t.ID+" "+string(t.Status)] = true
	}
	for k := range turns {
		out = append(out, "turn "+k)
	}
	sort.Strings(out[len(s.Items):])
	for _, a := range s.Approvals {
		out = append(out, "approval "+a.ID)
	}
	return out
}
