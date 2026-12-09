package sqlite

import (
	"context"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
)

func historySession(t *testing.T, db *DB) *session.Session {
	t.Helper()
	s := session.New("hist", "/tmp/ws")
	if err := (SessionRepo{}).InsertTx(context.Background(), db.inner, s); err != nil {
		t.Fatalf("insert session: %v", err)
	}
	return s
}

func appendUser(t *testing.T, db *DB, sessionID, turnID, text string) *conversation.Item {
	t.Helper()
	it, err := conversation.NewUserMessage(sessionID, turnID, text)
	if err != nil {
		t.Fatal(err)
	}
	if err := (ItemRepo{}).AppendTx(context.Background(), db.inner, it); err != nil {
		t.Fatalf("append: %v", err)
	}
	return it
}

func TestHistoryRewindAndUnrewind(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	s := historySession(t, db)
	repo := HistoryRepo{}
	t1, t2, t3 := domain.NewTurnID(), domain.NewTurnID(), domain.NewTurnID()
	appendUser(t, db, s.ID, t1, "one")
	appendUser(t, db, s.ID, t1, "one-b")
	appendUser(t, db, s.ID, t2, "two")
	appendUser(t, db, s.ID, t3, "three")

	first, last, ok, err := repo.TurnBoundsTx(ctx, db.inner, s.ID, t1)
	if err != nil || !ok || first != 1 || last != 2 {
		t.Fatalf("bounds = %d..%d ok=%v err=%v", first, last, ok, err)
	}
	if _, _, ok, _ := repo.TurnBoundsTx(ctx, db.inner, s.ID, domain.NewTurnID()); ok {
		t.Fatal("unknown turn must have no bounds")
	}

	n, err := repo.RewindTx(ctx, db.inner, s.ID, last, "rw1", time.Now())
	if err != nil || n != 2 {
		t.Fatalf("rewind hid %d, %v", n, err)
	}
	vis, err := repo.VisibleTx(ctx, db.inner, s.ID)
	if err != nil || len(vis) != 2 || vis[1].Seq != 2 {
		t.Fatalf("visible = %d items, %v", len(vis), err)
	}
	all, _ := repo.ListTx(ctx, db.inner, s.ID, 0, 0, true)
	if len(all) != 4 || all[2].RewoundAt == nil || all[2].RewindID != "rw1" || all[0].RewoundAt != nil {
		t.Fatalf("include_rewound listing wrong: %+v", all)
	}
	if page, _ := repo.ListTx(ctx, db.inner, s.ID, 1, 1, true); len(page) != 1 || page[0].Seq != 2 {
		t.Fatalf("paging wrong: %+v", page)
	}
	ids, _ := repo.RewoundIDsTx(ctx, db.inner, s.ID)
	if len(ids) != 2 {
		t.Fatalf("rewound ids = %v", ids)
	}
	if seq, _ := repo.LatestVisibleSeqTx(ctx, db.inner, s.ID); seq != 2 {
		t.Fatalf("latest visible = %d", seq)
	}
	// A second rewind leaves already hidden rows with their first rewind id.
	if n, _ := repo.RewindTx(ctx, db.inner, s.ID, 1, "rw2", time.Now().Add(time.Second)); n != 1 {
		t.Fatalf("second rewind hid %d", n)
	}
	rws, err := repo.RewindsTx(ctx, db.inner, s.ID)
	if err != nil || len(rws) != 2 || rws[0].ID != "rw2" || rws[1].Items != 2 || rws[1].FromSeq != 3 {
		t.Fatalf("rewinds = %+v, %v", rws, err)
	}
	// New items continue the sequence after the hidden ones.
	if it := appendUser(t, db, s.ID, domain.NewTurnID(), "four"); it.Seq != 5 {
		t.Fatalf("seq after rewind = %d", it.Seq)
	}
	if n, _ := repo.UnrewindTx(ctx, db.inner, s.ID, "rw1"); n != 2 {
		t.Fatalf("unrewind restored %d", n)
	}
	if vis, _ := repo.VisibleTx(ctx, db.inner, s.ID); len(vis) != 4 {
		t.Fatalf("visible after unrewind = %d", len(vis))
	}
}

func TestHistoryCopyKeepsSequences(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	src, dst := historySession(t, db), historySession(t, db)
	repo := HistoryRepo{}
	turnID := domain.NewTurnID()
	for _, txt := range []string{"a", "b", "c"} {
		appendUser(t, db, src.ID, turnID, txt)
	}
	items, _ := repo.VisibleTx(ctx, db.inner, src.ID)
	err := db.WithTx(ctx, func(tx *Tx) error {
		for _, it := range items[:2] {
			cp := it
			cp.ID, cp.SessionID = domain.NewItemID(), dst.ID
			if err := repo.InsertCopyTx(ctx, tx, &cp); err != nil {
				return err
			}
		}
		return repo.SetItemSequenceTx(ctx, tx, dst.ID, 2)
	})
	if err != nil {
		t.Fatal(err)
	}
	if it := appendUser(t, db, dst.ID, domain.NewTurnID(), "next"); it.Seq != 3 {
		t.Fatalf("next seq in copy = %d, want 3", it.Seq)
	}
	// Raising to a lower value never moves the counter back.
	if err := repo.SetItemSequenceTx(ctx, db.inner, dst.ID, 1); err != nil {
		t.Fatal(err)
	}
	if it := appendUser(t, db, dst.ID, domain.NewTurnID(), "after"); it.Seq != 4 {
		t.Fatalf("seq = %d, want 4", it.Seq)
	}
}

func TestPendingInputs(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	repo := InputRepo{}
	sid, tid := historySession(t, db).ID, domain.NewTurnID()
	for i, txt := range []string{"first", "second"} {
		in := &PendingInput{ID: domain.NewID("inp"), SessionID: sid, TurnID: tid, Text: txt, CreatedBy: "c1",
			CreatedAt: time.Now().Add(time.Duration(i) * time.Millisecond)}
		if err := repo.InsertTx(ctx, db.inner, in); err != nil {
			t.Fatal(err)
		}
	}
	pend, err := repo.PendingByTurnTx(ctx, db.inner, tid)
	if err != nil || len(pend) != 2 || pend[0].Text != "first" {
		t.Fatalf("pending = %+v, %v", pend, err)
	}
	ok, err := repo.ConsumeTx(ctx, db.inner, pend[0].ID, InputSteered, "itm_x", "", time.Now())
	if err != nil || !ok {
		t.Fatalf("consume = %v, %v", ok, err)
	}
	if ok, _ := repo.ConsumeTx(ctx, db.inner, pend[0].ID, InputQueued, "", "", time.Now()); ok {
		t.Fatal("double consume must report false")
	}
	got, err := repo.GetTx(ctx, db.inner, pend[0].ID)
	if err != nil || got.Outcome != InputSteered || got.ItemID != "itm_x" || got.ConsumedAt == nil {
		t.Fatalf("consumed row = %+v, %v", got, err)
	}
	if bySess, _ := repo.PendingBySessionTx(ctx, db.inner, sid); len(bySess) != 1 || bySess[0].Text != "second" {
		t.Fatalf("by session = %+v", bySess)
	}
	if all, _ := repo.PendingTx(ctx, db.inner); len(all) != 1 {
		t.Fatalf("all pending = %d", len(all))
	}
	if _, err := repo.GetTx(ctx, db.inner, "inp_missing"); err != ErrNotFound {
		t.Fatalf("missing = %v", err)
	}
}

func TestFileSnapshots(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	repo := SnapshotRepo{}
	sid, tid := historySession(t, db).ID, domain.NewTurnID()
	mk := func(path string, seq int64, existed bool) *FileSnapshot {
		s := &FileSnapshot{ID: domain.NewID("fsn"), SessionID: sid, TurnID: tid, CallID: "c", Tool: "Write",
			Path: path, Existed: existed, SHA256: "aa", Size: 3, Mode: 0o644, ItemSeq: seq,
			CreatedAt: time.Now().Add(time.Duration(seq) * time.Millisecond)}
		if err := repo.InsertTx(ctx, db.inner, s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	a1 := mk("a.txt", 2, true)
	a2 := mk("a.txt", 5, true)
	b := mk("b.txt", 5, false)
	if err := repo.SetPostTx(ctx, db.inner, a2.ID, PostFile, "bb"); err != nil {
		t.Fatal(err)
	}
	after, err := repo.ListAfterSeqTx(ctx, db.inner, sid, 2)
	if err != nil || len(after) != 2 || after[0].ID != a2.ID || after[0].PostSHA256 != "bb" || after[1].Existed {
		t.Fatalf("after seq 2 = %+v, %v", after, err)
	}
	latest, err := repo.LatestForPathTx(ctx, db.inner, sid, "a.txt")
	if err != nil || latest.ID != a2.ID || latest.Mode != 0o644 {
		t.Fatalf("latest = %+v, %v", latest, err)
	}
	if err := repo.MarkRestoredTx(ctx, db.inner, []string{a2.ID, b.ID}, "rw", time.Now()); err != nil {
		t.Fatal(err)
	}
	if rest, _ := repo.ListAfterSeqTx(ctx, db.inner, sid, -1); len(rest) != 1 || rest[0].ID != a1.ID {
		t.Fatalf("unconsumed = %+v", rest)
	}
	if byTurn, _ := repo.ListByTurnTx(ctx, db.inner, tid); len(byTurn) != 3 || byTurn[1].RestoredAt == nil {
		t.Fatalf("by turn = %+v", byTurn)
	}
	if n, _ := repo.CountBySessionTx(ctx, db.inner, sid); n != 3 {
		t.Fatalf("count = %d", n)
	}
	if n, err := repo.PruneTx(ctx, db.inner, sid, 1); err != nil || n != 2 {
		t.Fatalf("prune = %d, %v", n, err)
	}
	if left, _ := repo.ListBySessionTx(ctx, db.inner, sid); len(left) != 1 || left[0].ID != b.ID {
		t.Fatalf("after prune = %+v", left)
	}
}

// Claude Code keeps 100 checkpoints per session, one per prompt: the
// snapshot rows of the newest turns stay, those of older turns go.
func TestPruneCheckpointsKeepsTheNewestTurns(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	repo := SnapshotRepo{}
	sid := historySession(t, db).ID
	base := time.Now()
	var turns []string
	for i := 0; i < 5; i++ {
		tr := turn.New(sid, "prompt")
		tr.CreatedAt = base.Add(time.Duration(i) * time.Second)
		if err := (TurnRepo{}).InsertTx(ctx, db.inner, tr); err != nil {
			t.Fatal(err)
		}
		turns = append(turns, tr.ID)
		if i == 3 {
			continue // a turn without file changes is a checkpoint too
		}
		for _, p := range []string{"a.txt", "b.txt"} {
			s := &FileSnapshot{ID: domain.NewID("fsn"), SessionID: sid, TurnID: tr.ID, CallID: "c", Tool: "Write",
				Path: p, Existed: true, SHA256: "aa", ItemSeq: int64(i), CreatedAt: tr.CreatedAt}
			if err := repo.InsertTx(ctx, db.inner, s); err != nil {
				t.Fatal(err)
			}
		}
	}
	// A row of a turn that is not stored is never dropped.
	orphan := &FileSnapshot{ID: domain.NewID("fsn"), SessionID: sid, TurnID: domain.NewTurnID(), Path: "o.txt", CreatedAt: base}
	if err := repo.InsertTx(ctx, db.inner, orphan); err != nil {
		t.Fatal(err)
	}
	if n, err := repo.PruneCheckpointsTx(ctx, db.inner, sid, 0); err != nil || n != 0 {
		t.Fatalf("keep 0 = %d, %v", n, err)
	}
	// The newest three turns are 2, 3 and 4: the rows of 0 and 1 go.
	if n, err := repo.PruneCheckpointsTx(ctx, db.inner, sid, 3); err != nil || n != 4 {
		t.Fatalf("prune = %d, %v", n, err)
	}
	left, _ := repo.ListBySessionTx(ctx, db.inner, sid)
	got := map[string]int{}
	for _, s := range left {
		got[s.TurnID]++
	}
	if len(left) != 5 || got[turns[2]] != 2 || got[turns[4]] != 2 || got[orphan.TurnID] != 1 {
		t.Fatalf("after prune = %v", got)
	}
}
