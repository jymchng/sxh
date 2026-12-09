package permissions

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/tools"
)

// TestCommandAllowedTools: a command turn's allowedTools rules allow
// matching calls of the turn and of the subagents it starts, while the
// turn runs (Claude Code 2.1.337's command permissions, /statusline).
func TestCommandAllowedTools(t *testing.T) {
	svc, db, _ := newTestService(t, 10*time.Second, config.DefaultPermissionRules(), nil)
	ctx := context.Background()
	sess := storedSession(t, db, "/work/proj")
	tr := turn.New(sess.ID, "/statusline")
	tr.Metadata = map[string]string{turn.MetaCommandName: "statusline", turn.MetaCommandAllowedTools: "Read(~/**)\nEdit(~/.sxh/settings.json)"}
	tr.Status = turn.Running
	if err := (sqlite.TurnRepo{}).InsertTx(ctx, db.SQL(), tr); err != nil {
		t.Fatal(err)
	}
	settings := filepath.Join(svc.home, ".sxh", "settings.json")
	edit := func(sid, tid string) Verdict {
		t.Helper()
		_, v, err := svc.evaluate(ctx, tools.CheckRequest{SessionID: sid, TurnID: tid, Tool: "Edit", Resource: settings,
			Effects: []tools.Effect{tools.EffectWrite}, Path: &tools.PathInfo{Given: settings, Abs: settings, Real: settings}})
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if v := edit(sess.ID, tr.ID); v.Effect != Allow {
		t.Fatalf("the command turn: %+v", v)
	}
	if v := edit(sess.ID, "trn_other"); v.Effect == Allow {
		t.Fatalf("another turn: %+v", v)
	}
	// A subagent started by the turn.
	child := session.New("c", "/work/proj")
	child.Kind, child.ParentSessionID, child.ParentTurnID = session.KindSubagent, sess.ID, tr.ID
	if err := (sqlite.SessionRepo{}).InsertTx(ctx, db.SQL(), child); err != nil {
		t.Fatal(err)
	}
	if v := edit(child.ID, "trn_child"); v.Effect != Allow {
		t.Fatalf("the subagent: %+v", v)
	}
	// Once the turn ended the rules no longer apply.
	tr.Status = turn.Completed
	if err := (sqlite.TurnRepo{}).UpdateTx(ctx, db.SQL(), tr); err != nil {
		t.Fatal(err)
	}
	if v := edit(sess.ID, tr.ID); v.Effect == Allow {
		t.Fatalf("after the turn: %+v", v)
	}
}
