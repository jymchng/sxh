package daemonlink

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/sxh-io/sxh/internal/testutil/daemontest"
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
