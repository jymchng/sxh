package permissions

import (
	"context"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/permission"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/tools"
)

// D353-33 (Claude Code 2.1.353): calls waiting at a prompt are checked
// again when the session's mode changes; what the new mode allows runs
// without an answer, and a prompt the new mode still raises stays.
func TestModeChangeAnswersWaitingCalls(t *testing.T) {
	svc, db, _ := newTestService(t, 5*time.Second, config.DefaultPermissionRules(), nil)
	ctx := context.Background()
	sess := session.New("s", "/work/proj")
	if err := (sqlite.SessionRepo{}).InsertTx(ctx, db.SQL(), sess); err != nil {
		t.Fatal(err)
	}
	classified := 0
	svc.SetClassifier(func(context.Context, ClassifyRequest) (ClassifyResult, error) {
		classified++
		return ClassifyResult{}, nil
	})
	call := func(tool, resource string, fx ...tools.Effect) <-chan bool {
		out := make(chan bool, 1)
		req := tools.CheckRequest{SessionID: sess.ID, TurnID: "trn_" + hexStr(), Tool: tool, Resource: resource, Effects: fx, CallID: "call-" + tool + "-" + resource}
		go func() {
			ok, _, _ := svc.Check(ctx, req)
			out <- ok
		}()
		return out
	}
	edit := call("Edit", "/work/proj/a.go", tools.EffectWrite)
	shell := call("Bash", "make deploy", tools.EffectShell)
	critical := call("Bash", "rm -rf /", tools.EffectShell)
	pending := func() int {
		list, _ := svc.List(ctx, sess.ID, "PENDING")
		return len(list)
	}
	deadline := time.Now().Add(5 * time.Second)
	for pending() != 3 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if pending() != 3 {
		t.Fatalf("%d prompts, want 3", pending())
	}
	// Nothing changed: the prompts stay.
	svc.ModeChanged(ctx, sess.ID)
	if pending() != 3 {
		t.Fatalf("an unchanged mode closed prompts: %d left", pending())
	}

	cur, err := (sqlite.SessionRepo{}).GetTx(ctx, db.SQL(), sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	cur.Config = map[string]string{SessionConfigKey: string(ModeAuto)}
	cur.Touch()
	if err := (sqlite.SessionRepo{}).UpdateTx(ctx, db.SQL(), cur); err != nil {
		t.Fatal(err)
	}
	svc.ModeChanged(ctx, sess.ID)
	for name, ch := range map[string]<-chan bool{"edit": edit, "shell": shell} {
		select {
		case ok := <-ch:
			if !ok {
				t.Errorf("%s: refused after the switch to auto mode", name)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: still waits at its prompt after the switch to auto mode", name)
		}
	}
	if classified != 1 {
		t.Errorf("classifier calls: %d, want 1 (the shell command)", classified)
	}
	// The confirmation of a critical removal asks in every mode.
	list, _ := svc.List(ctx, sess.ID, "PENDING")
	if len(list) != 1 || list[0].Resource != "rm -rf /" {
		t.Fatalf("pending after the switch: %+v", list)
	}
	all, _ := svc.List(ctx, sess.ID, "")
	withdrawn := 0
	for _, p := range all {
		if p.State == permission.Cancelled && p.ResolutionNote == ReasonModeChanged {
			withdrawn++
		}
	}
	if withdrawn != 2 {
		t.Errorf("%d prompts withdrawn for the mode change, want 2", withdrawn)
	}
	if _, err := svc.Decide(ctx, list[0].ID, "alice", false, ""); err != nil {
		t.Fatal(err)
	}
	if ok := <-critical; ok {
		t.Fatal("the refused removal ran")
	}
}
