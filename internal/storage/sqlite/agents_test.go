package sqlite

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain/session"
)

func TestAgentRepoRuns(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	var sessions SessionRepo
	var repo AgentRepo
	parent, c1, c2 := session.New("parent", "/tmp/ws"), session.New("c1", "/tmp/ws"), session.New("c2", "/tmp/ws")
	for _, s := range []*session.Session{parent, c1, c2} {
		if err := sessions.InsertTx(ctx, db.SQL(), s); err != nil {
			t.Fatal(err)
		}
	}
	base := time.Now().UTC()
	for i, c := range []*session.Session{c1, c2} {
		run := &SubagentRun{ChildSessionID: c.ID, ParentSessionID: parent.ID, ParentTurnID: "trn_p", ParentCallID: "call_" + c.Name,
			ChildTurnID: "trn_" + c.Name, Description: "do " + c.Name, SubagentType: "general-purpose", Background: i == 1,
			StartedAt: base.Add(time.Duration(i) * time.Millisecond)}
		if err := repo.InsertRunTx(ctx, db.SQL(), run); err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.InsertRunTx(ctx, db.SQL(), &SubagentRun{ChildSessionID: c1.ID, ParentSessionID: parent.ID}); err == nil {
		t.Fatal("a child session can have only one run row")
	}
	runs, err := repo.RunsByParentTx(ctx, db.SQL(), parent.ID)
	if err != nil || len(runs) != 2 || runs[0].ChildSessionID != c1.ID || !runs[1].Background || runs[0].Status != RunRunning || runs[0].Runs != 1 {
		t.Fatalf("runs: %+v %v", runs, err)
	}
	if n, _ := repo.RunningCountTx(ctx, db.SQL(), parent.ID); n != 2 {
		t.Fatalf("running count: %d", n)
	}

	// Finishing is a compare-and-set on (running, child turn).
	if ok, _ := repo.FinishRunTx(ctx, db.SQL(), c1.ID, "trn_other", RunCompleted, "x", "", base); ok {
		t.Fatal("a completion for another turn must not finish the run")
	}
	ok, err := repo.FinishRunTx(ctx, db.SQL(), c1.ID, "trn_c1", RunCompleted, "done", "", base.Add(time.Second))
	if err != nil || !ok {
		t.Fatalf("finish: %v %v", ok, err)
	}
	if ok, _ := repo.FinishRunTx(ctx, db.SQL(), c1.ID, "trn_c1", RunFailed, "", "late", base); ok {
		t.Fatal("second finish must lose")
	}
	got, err := repo.GetRunTx(ctx, db.SQL(), c1.ID)
	if err != nil || got.Status != RunCompleted || got.ResultPreview != "done" || got.CompletedAt == nil {
		t.Fatalf("finished run: %+v %v", got, err)
	}
	if n, _ := repo.RunningCountTx(ctx, db.SQL(), ""); n != 1 {
		t.Fatalf("running count after finish: %d", n)
	}
	running, _ := repo.RunsByStatusTx(ctx, db.SQL(), RunRunning)
	if len(running) != 1 || running[0].ChildSessionID != c2.ID {
		t.Fatalf("running: %+v", running)
	}

	// A finished child resumed by a message runs again.
	if ok, _ := repo.RestartRunTx(ctx, db.SQL(), c2.ID, "trn_new", base, true); ok {
		t.Fatal("a running run cannot be restarted")
	}
	_ = repo.SetRunStoppedByTx(ctx, db.SQL(), c1.ID, "client")
	if ok, err := repo.RestartRunTx(ctx, db.SQL(), c1.ID, "trn_c1b", base.Add(2*time.Second), true); err != nil || !ok {
		t.Fatalf("restart: %v %v", ok, err)
	}
	got, _ = repo.GetRunTx(ctx, db.SQL(), c1.ID)
	if got.Status != RunRunning || got.Runs != 2 || got.ChildTurnID != "trn_c1b" || got.CompletedAt != nil || got.StoppedBy != "" || got.ResultPreview != "" {
		t.Fatalf("restarted run: %+v", got)
	}
	// An empty turn id finishes whatever turn is current (recovery).
	if ok, _ := repo.FinishRunTx(ctx, db.SQL(), c1.ID, "", RunInterrupted, "", "daemon restart", base); !ok {
		t.Fatal("finish without a turn id failed")
	}
	if _, err := repo.GetRunTx(ctx, db.SQL(), "ses_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing run: %v", err)
	}
	all, _ := repo.AllRunsTx(ctx, db.SQL())
	if len(all) != 2 {
		t.Fatalf("all runs: %d", len(all))
	}
}

func TestAgentRepoAggregates(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	var sessions SessionRepo
	var repo AgentRepo
	a, b, c := session.New("a", "/tmp/ws"), session.New("b", "/tmp/ws"), session.New("c", "/tmp/ws")
	for _, s := range []*session.Session{a, b, c} {
		if err := sessions.InsertTx(ctx, db.SQL(), s); err != nil {
			t.Fatal(err)
		}
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.SQL().ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	ev := func(id, sess, typ string, seq int64, at int64, payload string) {
		exec(`INSERT INTO events (id, session_id, type, sequence, occurred_at, payload) VALUES(?,?,?,?,?,?)`, id, sess, typ, seq, at, payload)
	}
	ev("evt_1", a.ID, "usage.recorded", 1, 100, `{"input_tokens":10,"output_tokens":2,"cache_read_tokens":4,"cache_write_tokens":1,"priced":true,"cost_micro_usd":250}`)
	ev("evt_2", a.ID, "usage.recorded", 2, 200, `{"input_tokens":5,"output_tokens":3}`)
	ev("evt_3", a.ID, "turn.completed", 3, 300, `{}`)
	ev("evt_4", b.ID, "usage.recorded", 1, 150, `{"input_tokens":7,"output_tokens":1}`)

	usage, err := repo.UsageBySessionTx(ctx, db.SQL(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if u := usage[a.ID]; u.InputTokens != 15 || u.OutputTokens != 5 || u.CacheReadTokens != 4 || u.CacheWriteTokens != 1 || u.ModelCalls != 2 ||
		u.CostMicroUSD != 250 || u.UnpricedCalls != 1 {
		t.Fatalf("usage a: %+v", u)
	}
	if _, ok := usage[c.ID]; ok {
		t.Fatal("a session without usage events must be absent, not zero")
	}
	usage, _ = repo.UsageBySessionTx(ctx, db.SQL(), []string{b.ID, c.ID})
	if len(usage) != 1 || usage[b.ID].InputTokens != 7 {
		t.Fatalf("filtered usage: %+v", usage)
	}

	at, ok, err := repo.LastEventTimeTx(ctx, db.SQL(), a.ID)
	if err != nil || !ok || at.UnixNano() != 300 {
		t.Fatalf("last event: %v %v %v", at, ok, err)
	}
	if _, ok, _ := repo.LastEventTimeTx(ctx, db.SQL(), c.ID); ok {
		t.Fatal("no events expected for c")
	}

	turnRow := func(id, sess, status string, created int64, meta string) {
		exec(`INSERT INTO turns (id, session_id, input, status, created_at, updated_at, metadata) VALUES(?,?,?,?,?,?,?)`,
			id, sess, "in", status, created, created, meta)
	}
	turnRow("trn_1", a.ID, "COMPLETED", 10, `{}`)
	turnRow("trn_2", a.ID, "RUNNING", 20, `{"source":"message"}`)
	turnRow("trn_3", a.ID, "QUEUED", 30, `{}`)
	turnRow("trn_4", a.ID, "QUEUED", 40, `{}`)
	turnRow("trn_5", b.ID, "FAILED", 15, `{}`)
	latest, err := repo.LatestTurnsTx(ctx, db.SQL())
	if err != nil {
		t.Fatal(err)
	}
	if l := latest[a.ID]; l.TurnID != "trn_2" || l.Status != "RUNNING" || l.Source != "message" {
		t.Fatalf("latest a: %+v", l)
	}
	if l := latest[b.ID]; l.TurnID != "trn_5" || l.Source != "" {
		t.Fatalf("latest b: %+v", l)
	}
	if _, ok := latest[c.ID]; ok {
		t.Fatal("c has no turns")
	}
	queued, err := repo.QueuedTurnCountsTx(ctx, db.SQL())
	if err != nil || queued[a.ID] != 2 || len(queued) != 1 {
		t.Fatalf("queued: %v %v", queued, err)
	}

	appr := func(id, sess, state string) {
		exec(`INSERT INTO approvals (id, session_id, turn_id, tool, operation, state, created_at, updated_at, expires_at) VALUES(?,?,?,?,?,?,?,?,?)`,
			id, sess, "trn_2", "Bash", "execute", state, 1, 1, 2)
	}
	appr("apr_1", a.ID, "PENDING")
	appr("apr_2", a.ID, "APPROVED")
	appr("apr_3", b.ID, "PENDING")
	pending, err := repo.PendingApprovalCountsTx(ctx, db.SQL())
	if err != nil || pending[a.ID] != 1 || pending[b.ID] != 1 || len(pending) != 2 {
		t.Fatalf("pending approvals: %v %v", pending, err)
	}
}
