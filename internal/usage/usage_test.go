package usage

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

func openDB(t *testing.T) *sqlite.DB {
	t.Helper()
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.Open(context.Background(), fmt.Sprintf("file:sxh_usage_%s?mode=memory&cache=shared", hex.EncodeToString(b[:])), time.Second, 4)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := sqlite.Migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	// Usage rows reference their session.
	for _, id := range []string{"s1", "s2", "s3", "other", "a", "b"} {
		addSession(t, db, id)
	}
	return db
}

// pricer prices only provider "gw" model "priced".
func pricer(_ context.Context, provider, model string) *providers.Pricing {
	if provider == "gw" && model == "priced" {
		return &providers.Pricing{InputPerMTok: 2, OutputPerMTok: 10, CacheReadPerMTok: 0.5, CacheWritePerMTok: 2.5}
	}
	return nil
}

func addSession(t *testing.T, db *sqlite.DB, id string) {
	t.Helper()
	_, err := db.SQL().Exec(`INSERT OR IGNORE INTO sessions (id, name, workspace_path, status, created_at, updated_at) VALUES(?,?,?,?,?,?)`,
		id, id, "/tmp", "IDLE", 1, 1)
	if err != nil {
		t.Fatal(err)
	}
}

func addTurn(t *testing.T, db *sqlite.DB, id, sess string, started, completed *time.Time) {
	t.Helper()
	var s, c any
	if started != nil {
		s = started.UnixNano()
	}
	if completed != nil {
		c = completed.UnixNano()
	}
	_, err := db.SQL().Exec(`INSERT INTO turns (id, session_id, input, status, started_at, completed_at, created_at, updated_at) VALUES(?,?,?,?,?,?,?,?)`,
		id, sess, "hi", "COMPLETED", s, c, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
}

func TestRecordPricedAndUnpriced(t *testing.T) {
	db := openDB(t)
	ctx := context.Background()
	s := New(db.SQL(), pricer)

	rec, err := s.RecordTx(ctx, db.SQL(), Call{
		SessionID: "s1", TurnID: "t1", Iteration: 1, Provider: "gw", Model: "priced",
		InputTokens: 1000, OutputTokens: 100, CacheReadTokens: 4000, CacheWriteTokens: 200, DurationMS: 1500,
	})
	if err != nil {
		t.Fatal(err)
	}
	// 2000 + 1000 + 2000 + 500
	if !rec.Priced || rec.CostMicroUSD != 5500 {
		t.Fatalf("priced call: %+v", rec)
	}
	st := rec.SessionTotals
	if st.Input != 1000 || st.Output != 100 || st.CacheRead != 4000 || st.CacheWrite != 200 || st.APIMS != 1500 || st.Requests != 1 {
		t.Fatalf("session totals: %+v", st)
	}
	if st.CostMicroUSD == nil || *st.CostMicroUSD != 5500 || !st.Priced || st.UnpricedRequests != 0 {
		t.Fatalf("session cost: %+v", st)
	}

	// An unpriced model: no cost for the call, totals flagged partial.
	rec, err = s.RecordTx(ctx, db.SQL(), Call{
		SessionID: "s1", TurnID: "t1", Iteration: 2, Provider: "gw", Model: "mystery",
		InputTokens: 10, OutputTokens: 5, DurationMS: 100,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rec.Priced || rec.CostMicroUSD != 0 {
		t.Fatalf("unpriced call must carry no cost: %+v", rec)
	}
	st = rec.SessionTotals
	if st.Priced || st.UnpricedRequests != 1 || st.Requests != 2 || st.CostMicroUSD == nil || *st.CostMicroUSD != 5500 {
		t.Fatalf("mixed totals: %+v", st)
	}

	// A session with only unpriced calls has no cost field at all.
	rec, err = s.RecordTx(ctx, db.SQL(), Call{SessionID: "s2", TurnID: "t9", Provider: "fake", Model: "fake-model", InputTokens: 7, OutputTokens: 3})
	if err != nil {
		t.Fatal(err)
	}
	if rec.SessionTotals.CostMicroUSD != nil || rec.SessionTotals.Priced {
		t.Fatalf("unpriced session must omit cost: %+v", rec.SessionTotals)
	}
	raw, _ := json.Marshal(rec.SessionTotals)
	if strings.Contains(string(raw), "cost_micro_usd") {
		t.Fatalf("cost_micro_usd must be omitted from JSON: %s", raw)
	}

	// A nil pricer never prices.
	rec, err = New(db.SQL(), nil).RecordTx(ctx, db.SQL(), Call{SessionID: "s3", Provider: "gw", Model: "priced", InputTokens: 1})
	if err != nil || rec.Priced {
		t.Fatalf("nil pricer: %+v %v", rec, err)
	}
	if _, err := s.RecordTx(ctx, db.SQL(), Call{}); err == nil {
		t.Fatal("missing session id must fail")
	}
}

func TestEnrichEventPayload(t *testing.T) {
	db := openDB(t)
	ctx := context.Background()
	s := New(db.SQL(), pricer)
	// The loop's payload after a JSON round trip (numbers as float64) and
	// as built in-process (int64) must both work.
	p1 := map[string]any{
		"turn_id": "t1", "iteration": 1, "provider": "gw", "model": "priced",
		"input_tokens": int64(1000), "output_tokens": int64(100),
		"cache_read_tokens": int64(0), "cache_write_tokens": int64(0),
		"duration_ms": int64(250), "stop_reason": "end_turn",
	}
	if err := s.EnrichEvent(ctx, db.SQL(), "s1", p1); err != nil {
		t.Fatal(err)
	}
	if p1["priced"] != true || p1["cost_micro_usd"] != int64(3000) {
		t.Fatalf("payload: %+v", p1)
	}
	p2 := map[string]any{
		"turn_id": "t1", "iteration": float64(2), "provider": "gw", "model": "other",
		"input_tokens": float64(50), "output_tokens": float64(5), "duration_ms": float64(40),
	}
	if err := s.EnrichEvent(ctx, db.SQL(), "s1", p2); err != nil {
		t.Fatal(err)
	}
	if p2["priced"] != false {
		t.Fatalf("payload: %+v", p2)
	}
	if _, has := p2["cost_micro_usd"]; has {
		t.Fatal("unpriced event must not carry cost_micro_usd")
	}
	raw, err := json.Marshal(p2)
	if err != nil {
		t.Fatal(err)
	}
	var back struct {
		SessionTotals struct {
			Input, Output, Requests int64
			APIMS                   int64  `json:"api_ms"`
			Cost                    *int64 `json:"cost_micro_usd"`
			Priced                  bool
			Unpriced                int64 `json:"unpriced_requests"`
		} `json:"session_totals"`
	}
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	tt := back.SessionTotals
	if tt.Input != 1050 || tt.Output != 105 || tt.Requests != 2 || tt.APIMS != 290 || tt.Cost == nil || *tt.Cost != 3000 || tt.Priced || tt.Unpriced != 1 {
		t.Fatalf("session_totals: %s", raw)
	}
	recs, err := sqlite.UsageRepo{}.ListBySessionTx(ctx, db.SQL(), "s1")
	if err != nil || len(recs) != 2 || recs[0].StopReason != "end_turn" || recs[1].Iteration != 2 || recs[1].Priced {
		t.Fatalf("records: %+v %v", recs, err)
	}
}

func TestRecordRollsBackWithTransaction(t *testing.T) {
	db := openDB(t)
	ctx := context.Background()
	s := New(db.SQL(), pricer)
	boom := fmt.Errorf("boom")
	err := db.WithTx(ctx, func(tx *sqlite.Tx) error {
		if _, err := s.RecordTx(ctx, tx, Call{SessionID: "s1", Provider: "gw", Model: "priced", InputTokens: 5}); err != nil {
			return err
		}
		return boom
	})
	if err != boom {
		t.Fatalf("err = %v", err)
	}
	tot, err := s.SessionTotals(ctx, "s1")
	if err != nil || tot.Requests != 0 {
		t.Fatalf("record must roll back with its transaction: %+v %v", tot, err)
	}
}

func TestSessionReport(t *testing.T) {
	db := openDB(t)
	ctx := context.Background()
	s := New(db.SQL(), pricer)
	now := time.Unix(10_000, 0)
	s.now = func() time.Time { return now }
	addSession(t, db, "s1")
	t0, t1 := now.Add(-100*time.Second), now.Add(-90*time.Second)
	t2 := now.Add(-5 * time.Second)
	addTurn(t, db, "t1", "s1", &t0, &t1) // 10s
	addTurn(t, db, "t2", "s1", &t2, nil) // running: 5s so far
	addTurn(t, db, "t3", "s1", nil, nil) // queued: no wall time

	calls := []Call{
		{SessionID: "s1", TurnID: "t1", Iteration: 1, Provider: "gw", Model: "priced", InputTokens: 100, OutputTokens: 10, DurationMS: 1000},
		{SessionID: "s1", TurnID: "t1", Iteration: 2, Provider: "gw", Model: "priced", InputTokens: 200, OutputTokens: 20, CacheReadTokens: 100, DurationMS: 2000},
		{SessionID: "s1", TurnID: "t2", Iteration: 1, Provider: "fake", Model: "fake-model", InputTokens: 5, OutputTokens: 1, DurationMS: 10},
		{SessionID: "other", TurnID: "tx", Iteration: 1, Provider: "gw", Model: "priced", InputTokens: 999, OutputTokens: 999},
	}
	for _, c := range calls {
		if _, err := s.RecordTx(ctx, db.SQL(), c); err != nil {
			t.Fatal(err)
		}
	}
	rep, err := s.Session(ctx, "s1", false)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Totals.Input != 305 || rep.Totals.Output != 31 || rep.Totals.CacheRead != 100 || rep.Totals.Requests != 3 {
		t.Fatalf("totals: %+v", rep.Totals)
	}
	if rep.APIMS != 3010 || rep.Totals.APIMS != 3010 {
		t.Fatalf("api_ms: %d", rep.APIMS)
	}
	if rep.WallMS != 15_000 {
		t.Fatalf("wall_ms = %d, want 15000 (10s finished + 5s running)", rep.WallMS)
	}
	if len(rep.ByModel) != 2 || rep.ByModel[0].Provider != "fake" || rep.ByModel[0].CostMicroUSD != nil || rep.ByModel[0].Priced {
		t.Fatalf("by_model[0]: %+v", rep.ByModel)
	}
	if m := rep.ByModel[1]; m.Model != "priced" || m.Requests != 2 || m.CostMicroUSD == nil || *m.CostMicroUSD != 200+100+400+200+50 || !m.Priced {
		t.Fatalf("by_model[1]: %+v", m)
	}
	if len(rep.ByTurn) != 2 || rep.ByTurn[0].TurnID != "t1" || rep.ByTurn[0].Requests != 2 || rep.ByTurn[1].TurnID != "t2" {
		t.Fatalf("by_turn: %+v", rep.ByTurn)
	}
	if rep.LinesAdded != nil || rep.LinesRemoved != nil || rep.LinesPartial {
		t.Fatalf("no edits recorded: line counts must be omitted: %+v", rep)
	}
	raw, _ := json.Marshal(rep)
	if strings.Contains(string(raw), "lines_") {
		t.Fatalf("lines must be omitted from JSON: %s", raw)
	}

	// Line changes: known deltas add up; an unknown write flags partial.
	if err := s.RecordLines(ctx, "s1", "t1", "c1", "edit_file", true, 3, 1); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordLines(ctx, "s1", "t1", "c2", "edit_file", true, 2, 2); err != nil {
		t.Fatal(err)
	}
	rep, _ = s.Session(ctx, "s1", false)
	if rep.LinesAdded == nil || *rep.LinesAdded != 5 || *rep.LinesRemoved != 3 || rep.LinesPartial {
		t.Fatalf("lines: %+v", rep)
	}
	if err := s.RecordLines(ctx, "s1", "t2", "c3", "write_file", false, 0, 0); err != nil {
		t.Fatal(err)
	}
	rep, _ = s.Session(ctx, "s1", false)
	if *rep.LinesAdded != 5 || !rep.LinesPartial {
		t.Fatalf("partial lines: %+v", rep)
	}

	// An unknown session reports zeroes, not an error (existence is the
	// route's concern).
	rep, err = s.Session(ctx, "nope", false)
	if err != nil || rep.Totals.Requests != 0 || rep.Totals.CostMicroUSD != nil || len(rep.ByModel) != 0 {
		t.Fatalf("empty report: %+v %v", rep, err)
	}
}

func TestRuntimeReport(t *testing.T) {
	db := openDB(t)
	ctx := context.Background()
	s := New(db.SQL(), pricer)
	repo := sqlite.UsageRepo{}
	old := time.Now().Add(-48 * time.Hour)
	for i, r := range []sqlite.UsageRecord{
		{SessionID: "a", Provider: "gw", Model: "priced", InputTokens: 100, Priced: true, CostMicroUSD: 200, CreatedAt: old},
		{SessionID: "a", Provider: "gw", Model: "priced", InputTokens: 10, Priced: true, CostMicroUSD: 20},
		{SessionID: "b", Provider: "fake", Model: "fake-model", InputTokens: 1},
	} {
		r := r
		if err := repo.InsertTx(ctx, db.SQL(), &r); err != nil {
			t.Fatalf("insert %d: %v", i, err)
		}
	}
	all, err := s.Runtime(ctx, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if all.Totals.Requests != 3 || all.Totals.Input != 111 || all.Sessions != 2 || all.Since != nil || *all.Totals.CostMicroUSD != 220 || all.Totals.Priced {
		t.Fatalf("all: %+v", all)
	}
	since := time.Now().Add(-24 * time.Hour)
	recent, err := s.Runtime(ctx, since)
	if err != nil {
		t.Fatal(err)
	}
	if recent.Totals.Requests != 2 || recent.Totals.Input != 11 || recent.Since == nil || len(recent.ByModel) != 2 {
		t.Fatalf("recent: %+v", recent)
	}
}

func TestLineDelta(t *testing.T) {
	for _, tc := range []struct {
		old, new       string
		added, removed int64
	}{
		{"a\nb\nc", "a\nB\nc", 1, 1},
		{"a\nb\nc\n", "a\nc\n", 0, 1},
		{"x", "x\ny\nz", 2, 0},
		{"", "one\ntwo\n", 2, 0},
		{"same", "same", 0, 0},
		{"a\nb", "c\nd\ne", 3, 2},
	} {
		a, r := LineDelta(tc.old, tc.new)
		if a != tc.added || r != tc.removed {
			t.Errorf("LineDelta(%q,%q) = +%d -%d, want +%d -%d", tc.old, tc.new, a, r, tc.added, tc.removed)
		}
	}
}

func TestParseSince(t *testing.T) {
	now := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	if got, err := ParseSince("", now); err != nil || !got.IsZero() {
		t.Fatalf("empty: %v %v", got, err)
	}
	if got, err := ParseSince("24h", now); err != nil || !got.Equal(now.Add(-24*time.Hour)) {
		t.Fatalf("24h: %v %v", got, err)
	}
	if got, err := ParseSince("7d", now); err != nil || !got.Equal(now.Add(-7*24*time.Hour)) {
		t.Fatalf("7d: %v %v", got, err)
	}
	if got, err := ParseSince("2026-01-01T00:00:00Z", now); err != nil || got.Year() != 2026 || got.Day() != 1 {
		t.Fatalf("rfc3339: %v %v", got, err)
	}
	for _, bad := range []string{"yesterday", "-5h", "0d", "1.5d"} {
		if _, err := ParseSince(bad, now); err == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}
}

// TestPriceMultiplierAndCostBasis (SESS-27): a configured multiplier
// scales the cost, and every per-model row says how it was priced.
func TestPriceMultiplierAndCostBasis(t *testing.T) {
	db := openDB(t)
	ctx := context.Background()
	contracted := func(_ context.Context, provider, model string) *providers.Pricing {
		switch {
		case provider == "gw" && model == "priced":
			return &providers.Pricing{InputPerMTok: 2, OutputPerMTok: 10, CacheReadPerMTok: 0.5, CacheWritePerMTok: 2.5, Multiplier: 0.5}
		case provider == "gw" && model == "list":
			return &providers.Pricing{InputPerMTok: 1}
		}
		return nil
	}
	s := New(db.SQL(), contracted)
	rec, err := s.RecordTx(ctx, db.SQL(), Call{SessionID: "s1", TurnID: "t1", Provider: "gw", Model: "priced",
		InputTokens: 1000, OutputTokens: 100, CacheReadTokens: 4000, CacheWriteTokens: 200})
	if err != nil {
		t.Fatal(err)
	}
	if rec.CostMicroUSD != 2750 { // 5500 at list price, times 0.5
		t.Fatalf("multiplied cost = %d, want 2750", rec.CostMicroUSD)
	}
	for _, c := range []Call{
		{SessionID: "s1", TurnID: "t1", Iteration: 2, Provider: "gw", Model: "list", InputTokens: 10},
		{SessionID: "s1", TurnID: "t1", Iteration: 3, Provider: "gw", Model: "mystery", InputTokens: 10},
	} {
		if _, err := s.RecordTx(ctx, db.SQL(), c); err != nil {
			t.Fatal(err)
		}
	}
	// A model that was unpriced when called and is priced now: partial.
	if _, err := New(db.SQL(), nil).RecordTx(ctx, db.SQL(), Call{SessionID: "s1", TurnID: "t1", Iteration: 4, Provider: "gw", Model: "list", InputTokens: 10}); err != nil {
		t.Fatal(err)
	}
	rep, err := s.Session(ctx, "s1", false)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, m := range rep.ByModel {
		mult := ""
		if m.Multiplier != nil {
			mult = fmt.Sprint(*m.Multiplier)
		}
		got[m.Model] = m.CostBasis + "/" + mult
		if m.CostBasis == CostUnpriced && m.CostMicroUSD != nil {
			t.Fatalf("unpriced row carries a cost: %+v", m)
		}
	}
	want := map[string]string{"priced": "configured/0.5", "list": "partial/", "mystery": "unpriced/"}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("rows %v, want %v", got, want)
		}
	}
	rt, err := s.Runtime(ctx, time.Time{})
	if err != nil || len(rt.ByModel) != 3 || rt.ByModel[0].CostBasis == "" {
		t.Fatalf("runtime rows: %+v %v", rt, err)
	}
}

func TestPublicBaseURLHidesCredentials(t *testing.T) {
	for _, c := range []struct{ typ, in, want string }{
		{"openai", "", "https://api.openai.com/v1"},
		{"anthropic", "", "https://api.anthropic.com"},
		{"fake", "", ""},
		{"openai", "http://localhost:4000/v1/", "http://localhost:4000/v1"},
		{"openai", "https://user:secret@gw.example/v1?key=sk-1#x", "https://gw.example/v1"},
		{"openai", "not a url", ""},
	} {
		if got := publicBaseURL(c.typ, c.in); got != c.want {
			t.Errorf("publicBaseURL(%q, %q) = %q, want %q", c.typ, c.in, got, c.want)
		}
	}
}
