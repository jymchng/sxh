package daemonlink

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
)

// turn.submit waits for the turn's start, which can take longer than
// other calls (UserPromptSubmit hooks, a print run's MCP servers still
// connecting): it has its own bound, SubmitTimeout, above the daemon's.
// With the bound of other calls the client gave up ("sxh-daemon did not
// answer in time") while the daemon went on to run the turn.
func TestSubmitWaitsForASlowTurnStart(t *testing.T) {
	if SubmitTimeout <= 10*time.Second+application.TurnStartHookTimeout {
		t.Fatalf("SubmitTimeout %s is not above the daemon's bound of a turn start", SubmitTimeout)
	}
	d := daemontest.Start(t, daemontest.Options{SessionSockets: true})
	const slow = 3 * time.Second
	d.App.RegisterTurnStartHook(func(ctx context.Context, _ application.TurnStart) (application.TurnStartDecision, error) {
		select {
		case <-time.After(slow):
		case <-ctx.Done():
		}
		return application.TurnStartDecision{}, nil
	})
	link, err := Dial(context.Background(), Options{Socket: d.Socket, ClientID: "submit-timeout", RPCTimeout: 2 * time.Second, SubmitTimeout: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = link.Close() })
	ws := filepath.Join(d.Dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sess, err := link.CreateSession(ctx, "slow", ws, "k1")
	if err != nil {
		t.Fatal(err)
	}
	if err := AttachOnly(ctx, link, sess.ID, RoleController); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	tr, err := link.Submit(ctx, sess.ID, "hello", SubmitOptions{IdempotencyKey: "k2"})
	if err != nil {
		t.Fatalf("turn.submit after %s: %v", time.Since(start), err)
	}
	if tr.ID == "" || time.Since(start) < slow {
		t.Fatalf("turn %q after %s: the start was not waited for", tr.ID, time.Since(start))
	}
	// Other calls keep the short bound.
	if link.opts.RPCTimeout != 2*time.Second {
		t.Fatalf("RPCTimeout = %s", link.opts.RPCTimeout)
	}
}
