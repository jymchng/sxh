package sqlite

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestGrantRepo(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	repo := GrantRepo{}
	past := now().Add(-time.Minute)
	grants := []*Grant{
		{ID: "grt_1", Scope: GrantScopeSession, SessionID: "ses_a", ToolPattern: "execute_shell", ResourcePattern: "npm *", Effect: "allow", CreatedBy: "c1", SourceApprovalID: "apr_1"},
		{ID: "grt_2", Scope: GrantScopeWorkspace, WorkspacePath: "/w", ToolPattern: "edit_file", Effect: "allow"},
		{ID: "grt_3", Scope: GrantScopeSession, SessionID: "ses_b", ToolPattern: "x", Effect: "deny"},
		{ID: "grt_4", Scope: GrantScopeWorkspace, WorkspacePath: "/w", ToolPattern: "old", Effect: "allow", ExpiresAt: &past},
	}
	for _, g := range grants {
		if err := repo.InsertTx(ctx, db.SQL(), g); err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.InsertTx(ctx, db.SQL(), &Grant{ID: "grt_bad", Scope: "global", ToolPattern: "x", Effect: "allow"}); err == nil {
		t.Fatal("invalid scope accepted")
	}
	got, err := repo.ActiveForTx(ctx, db.SQL(), "ses_a", "/w")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != "grt_1" || got[1].ID != "grt_2" {
		t.Fatalf("active grants: %+v", got)
	}
	if got[0].ResourcePattern != "npm *" || got[0].SourceApprovalID != "apr_1" || got[0].CreatedBy != "c1" || got[0].CreatedAt.IsZero() {
		t.Fatalf("round trip: %+v", got[0])
	}
	dup, err := repo.FindTx(ctx, db.SQL(), &Grant{Scope: GrantScopeSession, SessionID: "ses_a", ToolPattern: "execute_shell", ResourcePattern: "npm *", Effect: "allow"})
	if err != nil || dup == nil || dup.ID != "grt_1" {
		t.Fatalf("find: %+v %v", dup, err)
	}
	if none, err := repo.FindTx(ctx, db.SQL(), &Grant{Scope: GrantScopeWorkspace, WorkspacePath: "/w", ToolPattern: "old", Effect: "allow"}); err != nil || none != nil {
		t.Fatalf("expired grant found: %+v %v", none, err)
	}
	g, err := repo.GetTx(ctx, db.SQL(), "grt_4")
	if err != nil || g.ExpiresAt == nil {
		t.Fatalf("get: %+v %v", g, err)
	}
	if err := repo.DeleteTx(ctx, db.SQL(), "grt_2"); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeleteTx(ctx, db.SQL(), "grt_2"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
	if _, err := repo.GetTx(ctx, db.SQL(), "grt_2"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get deleted: %v", err)
	}
	if n, err := repo.DeleteSessionTx(ctx, db.SQL(), "ses_b"); err != nil || n != 1 {
		t.Fatalf("delete session grants: %d %v", n, err)
	}
}

func TestApprovalDetailRepo(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	repo := ApprovalDetailRepo{}
	d, err := repo.GetTx(ctx, db.SQL(), "apr_missing")
	if err != nil || d.Title != "" || string(d.GrantOptions) != "[]" || string(d.Applied) != "{}" || d.Effects == nil {
		t.Fatalf("missing detail: %+v %v", d, err)
	}
	in := &ApprovalDetail{ApprovalID: "apr_1", Title: "Bash command", Risk: "high", Reason: "r",
		Effects: []string{"shell"}, GrantOptions: json.RawMessage(`[{"scope":"once"}]`)}
	if err := repo.PutTx(ctx, db.SQL(), in); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetAppliedTx(ctx, db.SQL(), "apr_1", json.RawMessage(`{"scope":"session"}`)); err != nil {
		t.Fatal(err)
	}
	d, err = repo.GetTx(ctx, db.SQL(), "apr_1")
	if err != nil {
		t.Fatal(err)
	}
	if d.Title != "Bash command" || d.Risk != "high" || d.Reason != "r" || len(d.Effects) != 1 ||
		string(d.GrantOptions) != `[{"scope":"once"}]` || string(d.Applied) != `{"scope":"session"}` {
		t.Fatalf("detail: %+v", d)
	}
	// Applied on an approval without details creates the row.
	if err := repo.SetAppliedTx(ctx, db.SQL(), "apr_2", json.RawMessage(`not json`)); err != nil {
		t.Fatal(err)
	}
	if d, _ := repo.GetTx(ctx, db.SQL(), "apr_2"); string(d.Applied) != "{}" {
		t.Fatalf("invalid applied stored: %s", d.Applied)
	}
}

func TestInteractionRepo(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	repo := InteractionRepo{}
	exp := now().Add(time.Hour)
	a := &Interaction{ID: "int_1", SessionID: "ses_a", TurnID: "trn_1", CallID: "c1", Kind: "question",
		Payload: json.RawMessage(`{"questions":[]}`), State: InteractionPending, ItemID: "itm_1", CreatedAt: now(), ExpiresAt: &exp}
	b := &Interaction{ID: "int_2", SessionID: "ses_a", Kind: "plan", State: InteractionPending, CreatedAt: now().Add(time.Millisecond)}
	for _, in := range []*Interaction{a, b} {
		if err := repo.InsertTx(ctx, db.SQL(), in); err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.InsertTx(ctx, db.SQL(), &Interaction{ID: "int_bad", SessionID: "s", Kind: "poll", State: InteractionPending, CreatedAt: now()}); err == nil {
		t.Fatal("invalid kind accepted")
	}
	got, err := repo.GetTx(ctx, db.SQL(), "int_1")
	if err != nil || got.Kind != "question" || got.ExpiresAt == nil || got.ResolvedAt != nil || len(got.Answer) != 0 || got.CallID != "c1" {
		t.Fatalf("get: %+v %v", got, err)
	}
	if _, err := repo.GetTx(ctx, db.SQL(), "int_x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	list, err := repo.ListTx(ctx, db.SQL(), "ses_a", InteractionPending)
	if err != nil || len(list) != 2 || list[0].ID != "int_2" {
		t.Fatalf("list: %+v %v", list, err)
	}
	at := now()
	got.State, got.Answer, got.AnsweredBy, got.IdempotencyKey, got.ResolvedAt = InteractionAnswered, json.RawMessage(`{"answers":{}}`), "cli", "k1", &at
	if err := repo.ResolveTx(ctx, db.SQL(), got); err != nil {
		t.Fatal(err)
	}
	// The second resolution loses.
	got.State = InteractionCancelled
	if err := repo.ResolveTx(ctx, db.SQL(), got); !errors.Is(err, ErrNotFound) {
		t.Fatalf("double resolve: %v", err)
	}
	again, _ := repo.GetTx(ctx, db.SQL(), "int_1")
	if again.State != InteractionAnswered || string(again.Answer) != `{"answers":{}}` || again.AnsweredBy != "cli" || again.ResolvedAt == nil || again.IdempotencyKey != "k1" {
		t.Fatalf("resolved: %+v", again)
	}
	if list, _ := repo.ListTx(ctx, db.SQL(), "", InteractionPending); len(list) != 1 {
		t.Fatalf("pending after resolve: %d", len(list))
	}
	if list, _ := repo.ListTx(ctx, db.SQL(), "ses_other", ""); len(list) != 0 {
		t.Fatalf("other session: %d", len(list))
	}
	if err := repo.SetItemContentTx(ctx, db.SQL(), "itm_none", json.RawMessage(`{bad`)); err == nil {
		t.Fatal("invalid item content accepted")
	}
	if err := repo.SetItemContentTx(ctx, db.SQL(), "itm_none", json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
}

func TestTrustRepo(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	repo := TrustRepo{}
	if _, err := repo.GetTx(ctx, db.SQL(), "/w"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	if err := repo.SetTx(ctx, db.SQL(), &TrustRecord{Path: "/w", Trusted: true, DecidedBy: "c1"}); err != nil {
		t.Fatal(err)
	}
	r, err := repo.GetTx(ctx, db.SQL(), "/w")
	if err != nil || !r.Trusted || r.DecidedBy != "c1" || r.DecidedAt.IsZero() {
		t.Fatalf("get: %+v %v", r, err)
	}
	if err := repo.SetTx(ctx, db.SQL(), &TrustRecord{Path: "/w", Trusted: false, DecidedBy: "c2"}); err != nil {
		t.Fatal(err)
	}
	if r, _ := repo.GetTx(ctx, db.SQL(), "/w"); r.Trusted || r.DecidedBy != "c2" {
		t.Fatalf("replace: %+v", r)
	}
	if err := repo.DeleteTx(ctx, db.SQL(), "/w"); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetTx(ctx, db.SQL(), "/w"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
}
