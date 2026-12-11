package server_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/pkg/client"
)

// CMD-110: /clear (session.create {cleared_from}) keeps what Claude Code
// 2.1.341 keeps as process state: the old session's configuration (effort,
// the directories /add-dir added), its running background processes
// ("1 shell · ↓ to manage" stays), and one hub row (the old session is
// overview `cleared` and the new one names it in `cleared_from`).
func TestClearCarriesProcessesConfigAndOneRow(t *testing.T) {
	e := startE1(t, nil)
	ctx := context.Background()
	extra := filepath.Join(e.d.Dir, "extra")
	if err := os.MkdirAll(extra, 0o755); err != nil {
		t.Fatal(err)
	}
	high := "high"
	if _, err := e.c.SessionConfigure(ctx, e.sid, client.ConfigureOptions{Effort: &high}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.SessionAddDir(ctx, e.sid, extra); err != nil {
		t.Fatal(err)
	}
	p, err := e.c.ProcessStart(ctx, e.sid, "sleep 30", client.ProcessStartOptions{Name: "srv"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = e.c.ProcessStop(context.Background(), p.ID, "") })

	var created map[string]any
	if err := e.c.Do(ctx, "session.create", map[string]any{"name": "e1-clear", "workspace_path": e.ws, "cleared_from": e.sid}, &created); err != nil {
		t.Fatal(err)
	}
	to := created["id"].(string)

	sess, err := e.c.SessionGet(ctx, to)
	if err != nil {
		t.Fatal(err)
	}
	if sess.Config["effort"] != "high" || sess.Config["workspace_roots"] == "" || sess.Metadata["cleared_from"] != e.sid {
		t.Fatalf("new session config %v metadata %v", sess.Config, sess.Metadata)
	}
	moved, err := e.c.ProcessList(ctx, client.ProcessListOptions{SessionID: to})
	if err != nil || len(moved) != 1 || moved[0].ID != p.ID || !moved[0].Running() {
		t.Fatalf("new session processes: %+v %v", moved, err)
	}
	left, err := e.c.ProcessList(ctx, client.ProcessListOptions{SessionID: e.sid})
	if err != nil || len(left) != 0 {
		t.Fatalf("old session processes: %+v %v", left, err)
	}
	ov, err := e.c.SessionOverview(ctx, client.OverviewOptions{})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]client.OverviewEntry{}
	for _, s := range ov.Sessions {
		seen[s.SessionID] = s
	}
	if !seen[e.sid].Cleared || seen[to].Cleared {
		t.Fatalf("overview: old %+v new %+v", seen[e.sid], seen[to])
	}
}
