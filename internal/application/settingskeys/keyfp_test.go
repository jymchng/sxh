package settingskeys_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

// LAUNCH-23: a session's first turn records the fingerprint of its
// provider's API key and still runs (the record once failed the submit
// with a storage version conflict).
func TestFirstTurnRecordsKeyFingerprint(t *testing.T) {
	t.Setenv("SXH_TEST_FP_KEY", "sk-test-key")
	d := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) {
		p := c.Providers.Registry["fake"]
		p.APIKeyEnv = "SXH_TEST_FP_KEY"
		c.Providers.Registry["fake"] = p
	}})
	ws := filepath.Join(d.Dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	c := d.Client(t)
	created, err := c.SessionCreate(ctx, "fp", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	sid := created["id"].(string)
	if _, err := c.SessionAttach(ctx, sid, "controller"); err != nil {
		t.Fatal(err)
	}
	tr, err := c.TurnSubmitWith(ctx, sid, "hello", client.SubmitOptions{})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		got, err := d.App.TurnGet(ctx, sid, tr.ID)
		if err == nil && got.Status.String() == "COMPLETED" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("turn not completed: %v %v", got, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	sess, err := d.App.SessionGet(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	if fp := sess.Config[application.ConfigAPIKeyFingerprint]; len(fp) != 12 {
		t.Fatalf("fingerprint %q", fp)
	}
}
