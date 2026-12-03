package sqlite

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain/session"
)

func TestMessageRepoLifecycle(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	var sessions SessionRepo
	var msgs MessageRepo
	a, b := session.New("a", "/tmp/ws"), session.New("b", "/tmp/ws")
	for _, s := range []*session.Session{a, b} {
		if err := sessions.InsertTx(ctx, db.SQL(), s); err != nil {
			t.Fatal(err)
		}
	}
	base := time.Now().UTC()
	m1 := &SessionMessage{ID: "msg_1", FromSessionID: a.ID, FromLabel: "a", ToSessionID: b.ID, Relation: "peer",
		Body: "first", Wake: true, IdempotencyKey: "k1", CreatedAt: base}
	m2 := &SessionMessage{ID: "msg_2", FromSessionID: a.ID, ToSessionID: b.ID, Relation: "peer", Body: "second",
		CreatedAt: base.Add(time.Millisecond)}
	m3 := &SessionMessage{ID: "msg_3", ToSessionID: a.ID, Relation: "client", Body: "relay", CreatedAt: base}
	for _, m := range []*SessionMessage{m1, m2, m3} {
		if err := msgs.InsertTx(ctx, db.SQL(), m); err != nil {
			t.Fatal(err)
		}
	}

	// The idempotency key is unique per sender/recipient pair.
	dup := &SessionMessage{ID: "msg_dup", FromSessionID: a.ID, ToSessionID: b.ID, Body: "again", IdempotencyKey: "k1"}
	if err := msgs.InsertTx(ctx, db.SQL(), dup); err == nil {
		t.Fatal("duplicate idempotency key accepted")
	}
	got, err := msgs.ByIdempotencyTx(ctx, db.SQL(), b.ID, a.ID, "k1")
	if err != nil || got.ID != "msg_1" || !got.Wake || got.State != MessagePending || got.DeliveredAt != nil {
		t.Fatalf("by idempotency: %+v %v", got, err)
	}
	if _, err := msgs.ByIdempotencyTx(ctx, db.SQL(), b.ID, a.ID, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("empty key: %v", err)
	}

	pending, err := msgs.PendingForTx(ctx, db.SQL(), b.ID)
	if err != nil || len(pending) != 2 || pending[0].ID != "msg_1" || pending[1].ID != "msg_2" {
		t.Fatalf("pending order: %+v %v", pending, err)
	}
	counts, err := msgs.PendingCountsTx(ctx, db.SQL())
	if err != nil || counts[b.ID] != 2 || counts[a.ID] != 1 {
		t.Fatalf("counts: %v %v", counts, err)
	}
	wake, err := msgs.SessionsWithPendingWakeTx(ctx, db.SQL())
	if err != nil || len(wake) != 1 || wake[0] != b.ID {
		t.Fatalf("wake sessions: %v %v", wake, err)
	}

	// Delivery is a compare-and-set: only the first caller wins.
	now := time.Now().UTC()
	ok, err := msgs.MarkDeliveredTx(ctx, db.SQL(), "msg_1", "trn_x", "itm_x", 1, now)
	if err != nil || !ok {
		t.Fatalf("deliver: %v %v", ok, err)
	}
	ok, err = msgs.MarkDeliveredTx(ctx, db.SQL(), "msg_1", "trn_y", "itm_y", 1, now)
	if err != nil || ok {
		t.Fatalf("second deliver must lose: %v %v", ok, err)
	}
	got, _ = msgs.GetTx(ctx, db.SQL(), "msg_1")
	if got.State != MessageDelivered || got.DeliveredTurnID != "trn_x" || got.ItemID != "itm_x" || got.DeliveredAt == nil {
		t.Fatalf("delivered row: %+v", got)
	}
	if ok, _ := msgs.MarkFailedTx(ctx, db.SQL(), "msg_1", "late"); ok {
		t.Fatal("a delivered message cannot fail")
	}
	if ok, err := msgs.MarkFailedTx(ctx, db.SQL(), "msg_2", "target_archived"); err != nil || !ok {
		t.Fatalf("fail: %v %v", ok, err)
	}
	if n, _ := msgs.PendingCountTx(ctx, db.SQL(), b.ID); n != 0 {
		t.Fatalf("pending after delivery: %d", n)
	}

	list, err := msgs.ListTx(ctx, db.SQL(), MessageFilter{ToSessionID: b.ID})
	if err != nil || len(list) != 2 || list[0].ID != "msg_2" || list[0].Failure != "target_archived" {
		t.Fatalf("list: %+v %v", list, err)
	}
	list, _ = msgs.ListTx(ctx, db.SQL(), MessageFilter{FromSessionID: a.ID, State: MessageDelivered, Limit: 5})
	if len(list) != 1 || list[0].ID != "msg_1" {
		t.Fatalf("filtered list: %+v", list)
	}

	// Deleting the recipient session removes its inbox (FK cascade), and
	// DeleteBySessionTx covers the sender side.
	if err := msgs.DeleteBySessionTx(ctx, db.SQL(), a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := msgs.GetTx(ctx, db.SQL(), "msg_3"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("msg_3 should be gone: %v", err)
	}
	if _, err := msgs.GetTx(ctx, db.SQL(), "msg_1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("messages sent by the deleted session should be gone: %v", err)
	}
}

func TestMessageRepoRecipientMustExist(t *testing.T) {
	db := openTestDB(t)
	err := MessageRepo{}.InsertTx(context.Background(), db.SQL(), &SessionMessage{ID: "msg_x", ToSessionID: "ses_missing", Body: "x"})
	if err == nil {
		t.Fatal("a message to a missing session was stored")
	}
}
