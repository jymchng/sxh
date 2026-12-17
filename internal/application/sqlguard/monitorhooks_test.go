package sqlguard

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
)

// The Monitor tool's hooks (the push module's description suffix, the
// agents module's ends-with-caller check) belong to the daemon whose
// modules registered them. They were a process-wide list that every
// daemon started in the process appended to, so a later daemon called the
// hooks of every earlier one, closed or not, at every model call: each
// read its session row outside any session state, which made
// TestSQLCountGuard count 1-2 extra session rows per tool call once other
// tests of its package had started daemons (PERF-GUARD-02). (Here, not
// in internal/application: importing daemontest there would load every
// registered area into that package's own tests.)
func TestMonitorHooksBelongToTheirDaemon(t *testing.T) {
	ctx := context.Background()
	var first, second atomic.Int64
	d1 := daemontest.Start(t, daemontest.Options{})
	d1.App.RegisterMonitorPromptSuffix(func(string) string { first.Add(1); return "" })
	d1.App.RegisterMonitorEndsWithCaller(func(context.Context, string) bool { first.Add(1); return false })
	d1.Stop()

	d2 := daemontest.Start(t, daemontest.Options{})
	d2.App.RegisterMonitorPromptSuffix(func(string) string { second.Add(1); return "" })
	sess, err := d2.App.SessionCreate(ctx, "hooks", filepath.Join(d2.Dir, "ws"), "")
	if err != nil {
		t.Fatal(err)
	}
	d2.Fake().SetSteps(fake.TextStep{Chunks: []string{"done"}})
	tr, err := d2.App.TurnSubmit(ctx, sess.ID, "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		got, err := d2.App.TurnGet(ctx, sess.ID, tr.ID)
		if err == nil && got.Status.String() == "COMPLETED" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("turn %s did not complete", tr.ID)
		}
	}
	if n := first.Load(); n != 0 {
		t.Errorf("the second daemon called the first daemon's Monitor hooks %d times", n)
	}
	if second.Load() == 0 {
		t.Error("the second daemon never called its own Monitor description hook")
	}
}
