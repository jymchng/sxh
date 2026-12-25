package permissions

import (
	"context"
	"testing"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/tools"
)

// OWN-120: at the ask proactivity level (Claude Code's --proactivity
// ask) a file edit raises its prompt in auto mode too, for the session
// and for its subagents; other levels and other tools are untouched.
func TestAskLevelKeepsEditPromptInAutoMode(t *testing.T) {
	svc, db, _, _ := autoService(t)
	ctx := context.Background()
	mk := func(level, parent string) *session.Session {
		sess := session.New("s", "/work/proj")
		sess.Config = map[string]string{SessionConfigKey: string(ModeAuto)}
		if level != "" {
			sess.Config[ProactivityConfigKey] = level
		}
		sess.ParentSessionID = parent
		if err := (sqlite.SessionRepo{}).InsertTx(ctx, db.SQL(), sess); err != nil {
			t.Fatal(err)
		}
		return sess
	}
	edit := func(sess *session.Session, tool string) tools.CheckRequest {
		return tools.CheckRequest{SessionID: sess.ID, TurnID: "trn_" + hexStr(), Tool: tool,
			Resource: "/work/proj/main.go", Effects: []tools.Effect{tools.EffectWrite}, CallID: "c" + hexStr()}
	}
	for _, level := range []string{"", "default", "proactive"} {
		if ok, reason, err := svc.Check(ctx, edit(mk(level, ""), "Edit")); err != nil || !ok {
			t.Fatalf("level %q: an edit in auto mode: ok=%v reason=%q err=%v", level, ok, reason, err)
		}
	}
	ask := mk("ask", "")
	child := mk("", ask.ID)
	for _, c := range []struct {
		sess *session.Session
		tool string
	}{{ask, "Edit"}, {ask, "Write"}, {ask, "NotebookEdit"}, {child, "Edit"}} {
		id, done := askFor(t, svc, edit(c.sess, c.tool))
		if _, err := svc.Decide(ctx, id, "alice", true, ""); err != nil {
			t.Fatal(err)
		}
		if !<-done {
			t.Fatalf("%s: the approved edit did not run", c.tool)
		}
	}
	t.Setenv(EnvDisableProactivity, "1")
	if ok, _, err := svc.Check(ctx, edit(ask, "Edit")); err != nil || !ok {
		t.Fatalf("with levels off: ok=%v err=%v", ok, err)
	}
}
