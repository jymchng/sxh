package daemontest_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

func TestHarnessRunsTurnsAndSurvivesRestart(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	d.Fake().SetSteps(fake.TextStep{Chunks: []string{"hello"}})
	c := d.Client(t)
	created, err := c.SessionCreate(ctx, "h", filepath.Join(d.Dir, "ws"), "")
	if err != nil {
		t.Fatal(err)
	}
	sid := created["id"].(string)
	if _, err := c.SessionAttach(ctx, sid, "controller"); err != nil {
		t.Fatal(err)
	}
	tr, err := c.TurnSubmitWith(ctx, sid, "hi", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	waitStatus(t, d, sid, tr.ID, "COMPLETED")

	d.Restart(t)
	select {
	case <-c.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("old client not disconnected by Restart")
	}
	c2 := d.Client(t)
	sess, err := c2.SessionGet(ctx, sid)
	if err != nil || sess.ID != sid {
		t.Fatalf("session after restart: %v %+v", err, sess)
	}
}

func waitStatus(t *testing.T, d *daemontest.Daemon, sid, turnID, want string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		tr, err := d.App.TurnGet(context.Background(), sid, turnID)
		if err == nil && tr.Status.String() == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("turn %s never reached %s", turnID, want)
}
