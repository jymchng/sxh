package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

func openDB(t *testing.T, path string) *sqlite.DB {
	t.Helper()
	db, err := sqlite.Open(context.Background(), path, 5*time.Second, 4)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := sqlite.Migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestApprovalsPersistPerWorkspace(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sxh.db")
	db := openDB(t, path)
	now := time.Now()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(SetApproval(ctx, db.SQL(), Approval{Workspace: "/w1", Server: "db", Fingerprint: "f1", Approved: true, DecidedBy: "c1", DecidedAt: now}))
	must(SetApproval(ctx, db.SQL(), Approval{Workspace: "/w1", Server: "web", Fingerprint: "f2", Approved: false, DecidedAt: now}))
	must(SetApproval(ctx, db.SQL(), Approval{Workspace: "/w2", Server: AllServers, Approved: true, DecidedAt: now}))
	// A new decision replaces the old one.
	must(SetApproval(ctx, db.SQL(), Approval{Workspace: "/w1", Server: "db", Fingerprint: "f9", Approved: true, DecidedBy: "c2", DecidedAt: now}))

	// A write inside a rolled-back transaction leaves no trace.
	_ = db.WithTx(ctx, func(tx *sqlite.Tx) error {
		must(SetApproval(ctx, tx, Approval{Workspace: "/w1", Server: "ghost", Approved: true, DecidedAt: now}))
		return context.Canceled
	})

	db.Close()
	db = openDB(t, path) // survives a restart

	w1, err := Approvals(ctx, db.SQL(), "/w1")
	must(err)
	if len(w1) != 2 || !w1["db"].Approved || w1["db"].Fingerprint != "f9" || w1["db"].DecidedBy != "c2" || w1["web"].Approved {
		t.Fatalf("w1 = %+v", w1)
	}
	if w1["db"].DecidedAt.UnixNano() != now.UnixNano() {
		t.Fatalf("decided_at = %v", w1["db"].DecidedAt)
	}
	w2, _ := Approvals(ctx, db.SQL(), "/w2")
	if len(w2) != 1 || !w2[AllServers].Approved {
		t.Fatalf("w2 = %+v", w2)
	}
	must(DeleteApproval(ctx, db.SQL(), "/w1", "web"))
	if w1, _ = Approvals(ctx, db.SQL(), "/w1"); len(w1) != 1 {
		t.Fatalf("after delete: %+v", w1)
	}
}

func TestServerSwitchAndPluginStates(t *testing.T) {
	ctx := context.Background()
	db := openDB(t, filepath.Join(t.TempDir(), "sxh.db"))
	now := time.Now()
	if err := SetServerDisabled(ctx, db.SQL(), "/w1", "db", true, "c1", now); err != nil {
		t.Fatal(err)
	}
	if err := SetServerDisabled(ctx, db.SQL(), "/w1", "web", true, "c1", now); err != nil {
		t.Fatal(err)
	}
	if err := SetServerDisabled(ctx, db.SQL(), "/w1", "web", false, "c1", now); err != nil {
		t.Fatal(err)
	}
	off, err := DisabledServers(ctx, db.SQL(), "/w1")
	if err != nil || len(off) != 1 || !off["db"] {
		t.Fatalf("disabled = %v, %v", off, err)
	}
	if off, _ := DisabledServers(ctx, db.SQL(), "/w2"); len(off) != 0 {
		t.Fatalf("other workspace = %v", off)
	}

	if _, ok, err := GetPluginState(ctx, db.SQL(), UserScope, "toolkit"); ok || err != nil {
		t.Fatalf("unset plugin state: ok=%v err=%v", ok, err)
	}
	if err := SetPluginState(ctx, db.SQL(), PluginState{ScopeKey: UserScope, Name: "toolkit", Enabled: true, Digest: "d1", UpdatedBy: "c1", UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := SetPluginState(ctx, db.SQL(), PluginState{ScopeKey: "/w1", Name: "toolkit", Enabled: false, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	s, ok, err := GetPluginState(ctx, db.SQL(), UserScope, "toolkit")
	if err != nil || !ok || !s.Enabled || s.Digest != "d1" || s.UpdatedBy != "c1" {
		t.Fatalf("state = %+v ok=%v err=%v", s, ok, err)
	}
	all, err := PluginStates(ctx, db.SQL(), "/w1")
	if err != nil || len(all) != 1 || all["toolkit"].Enabled {
		t.Fatalf("project states = %+v, %v", all, err)
	}
}
