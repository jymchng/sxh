package sqlite

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain/permission"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
)

func TestSessionLineageRoundTripAndFilters(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	repo := SessionRepo{}
	parent := session.New("parent", "/ws/a")
	child := session.New("child", "/ws/a")
	child.Lineage = session.Lineage{Kind: session.KindSubagent, ParentSessionID: parent.ID, ParentTurnID: "trn_x", ParentCallID: "call_1"}
	fork := session.New("fork", "/ws/b")
	fork.Lineage = session.Lineage{Kind: session.KindFork, ParentSessionID: parent.ID, ForkedFromTurnID: "trn_y"}
	legacy := session.New("legacy", "/ws/b")
	legacy.Kind = "" // pre-0002 callers: stored as primary
	for _, s := range []*session.Session{parent, child, fork, legacy} {
		if err := repo.InsertTx(ctx, db.SQL(), s); err != nil {
			t.Fatal(err)
		}
	}
	got, err := repo.GetTx(ctx, db.SQL(), child.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Lineage != child.Lineage {
		t.Fatalf("lineage = %+v, want %+v", got.Lineage, child.Lineage)
	}
	if l, _ := repo.GetTx(ctx, db.SQL(), legacy.ID); l.Kind != session.KindPrimary {
		t.Fatalf("default kind = %q", l.Kind)
	}
	// Updates never touch lineage.
	got.Name = "renamed"
	got.Touch()
	got.ParentSessionID = "ses_tampered"
	if err := repo.UpdateTx(ctx, db.SQL(), got); err != nil {
		t.Fatal(err)
	}
	if again, _ := repo.GetTx(ctx, db.SQL(), child.ID); again.ParentSessionID != parent.ID || again.Name != "renamed" {
		t.Fatalf("after update: %+v", again)
	}

	count := func(f SessionFilter) int {
		list, err := repo.ListFilteredTx(ctx, db.SQL(), f)
		if err != nil {
			t.Fatal(err)
		}
		return len(list)
	}
	if n := count(SessionFilter{ParentSessionID: parent.ID}); n != 2 {
		t.Fatalf("children = %d", n)
	}
	if n := count(SessionFilter{Kind: "subagent"}); n != 1 {
		t.Fatalf("subagents = %d", n)
	}
	if n := count(SessionFilter{WorkspacePath: "/ws/b"}); n != 2 {
		t.Fatalf("workspace /ws/b = %d", n)
	}
	if n := count(SessionFilter{WorkspacePath: "/ws/b", Kind: "primary", Statuses: []string{"CREATED"}}); n != 1 {
		t.Fatalf("combined = %d", n)
	}
}

func TestApprovalContextRoundTrip(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	sess := session.New("s", "/ws")
	if err := (SessionRepo{}).InsertTx(ctx, db.SQL(), sess); err != nil {
		t.Fatal(err)
	}
	p := permission.NewRequest(sess.ID, "trn_1", "execute_shell", "execute", "", "agent", time.Minute)
	p.Input = json.RawMessage(`{"command":"rm -rf build"}`)
	p.CallID = "call_7"
	p.Summary = "rm -rf build"
	if err := (ApprovalRepo{}).InsertTx(ctx, db.SQL(), p); err != nil {
		t.Fatal(err)
	}
	got, err := (ApprovalRepo{}).GetTx(ctx, db.SQL(), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if string(got.Input) != `{"command":"rm -rf build"}` || got.CallID != "call_7" || got.Summary != "rm -rf build" {
		t.Fatalf("context lost: %+v", got)
	}
	// Missing input is stored as {} (never NULL / invalid JSON).
	q := permission.NewRequest(sess.ID, "trn_1", "read_file", "execute", "a", "agent", time.Minute)
	if err := (ApprovalRepo{}).InsertTx(ctx, db.SQL(), q); err != nil {
		t.Fatal(err)
	}
	if got, _ := (ApprovalRepo{}).GetTx(ctx, db.SQL(), q.ID); string(got.Input) != `{}` {
		t.Fatalf("empty input = %q", got.Input)
	}
}

func TestQueuedTurnQueries(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	sess := session.New("s", "/ws")
	if err := (SessionRepo{}).InsertTx(ctx, db.SQL(), sess); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for i := 0; i < 3; i++ {
		tr := turn.New(sess.ID, "queued")
		_ = tr.Transition(turn.Queued)
		if err := (TurnRepo{}).InsertTx(ctx, db.SQL(), tr); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, tr.ID)
	}
	running := turn.New(sess.ID, "running")
	_ = running.Transition(turn.Running)
	_ = (TurnRepo{}).InsertTx(ctx, db.SQL(), running)

	q, err := (TurnRepo{}).QueuedBySessionTx(ctx, db.SQL(), sess.ID)
	if err != nil || len(q) != 3 {
		t.Fatalf("queued = %d, %v", len(q), err)
	}
	for i := range ids {
		if q[i].ID != ids[i] {
			t.Fatalf("dequeue order broken at %d", i)
		}
	}
	sids, err := (TurnRepo{}).SessionsWithQueuedTx(ctx, db.SQL())
	if err != nil || len(sids) != 1 || sids[0] != sess.ID {
		t.Fatalf("sessions with queue = %v, %v", sids, err)
	}
	active, _ := (TurnRepo{}).ActiveTx(ctx, db.SQL())
	if len(active) != 1 {
		t.Fatalf("QUEUED turns must not count as active: %d", len(active))
	}
}
