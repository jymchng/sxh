package server_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
)

// OWN-100: session.keys.set takes the provider key variables of the
// launching shell (approver only), shell.status names them (key_env),
// the feature is advertised, and no answer, event or log line holds a
// value.
func TestSessionKeysSetRoute(t *testing.T) {
	const shellKey = "sk-test-route-shell-7777"
	d := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Providers.Registry["gw"] = config.ProviderConfig{Type: "openai", Model: "m", BaseURL: "http://127.0.0.1:9/v1", APIKeyEnv: "TEST_ROUTE_GW_KEY"}
	}})
	ctx := context.Background()
	ws := filepath.Join(d.Dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	c := d.Client(t)
	caps, err := c.Capabilities(ctx)
	if err != nil || !caps.Has("session_keys") {
		t.Fatalf("feature session_keys: %v", err)
	}
	if spec, ok := d.Server.Spec("session.keys.set"); !ok || string(spec.Role) != "approver" {
		t.Fatalf("session.keys.set role %q", spec.Role)
	}
	st, err := c.ShellStatus(ctx, "")
	if err != nil || !slices.Contains(st.KeyEnv, "TEST_ROUTE_GW_KEY") {
		t.Fatalf("key_env = %v (%v)", st, err)
	}
	created, err := c.SessionCreate(ctx, "k", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	sid := created["id"].(string)
	if _, err := c.SessionAttach(ctx, sid, "controller"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SessionKeysSet(ctx, sid, map[string]string{"TEST_ROUTE_GW_KEY": shellKey}); err == nil || !strings.Contains(err.Error(), "approver role required") {
		t.Fatalf("controller session.keys.set: %v", err)
	}
	if _, err := c.SessionAttach(ctx, sid, "approver"); err != nil {
		t.Fatal(err)
	}
	res, err := c.SessionKeysSet(ctx, sid, map[string]string{"TEST_ROUTE_GW_KEY": shellKey, "HOME": "/x"})
	if err != nil || strings.Join(res.Keys, ",") != "TEST_ROUTE_GW_KEY" || strings.Join(res.Ignored, ",") != "HOME" {
		t.Fatalf("session.keys.set: %+v %v", res, err)
	}
	ks, err := c.Keys(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var withSession json.RawMessage
	if err := c.Do(ctx, "runtime.keys", map[string]any{"session_id": sid}, &withSession); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(withSession), `"shell":true`) {
		t.Fatalf("runtime.keys for the session: %s", withSession)
	}
	evs, _ := d.App.EventsReplay(ctx, sid, 0, 10000, nil)
	raw, _ := json.Marshal(evs)
	all, _ := json.Marshal(ks)
	if strings.Contains(string(raw), shellKey) || strings.Contains(string(all), shellKey) || strings.Contains(string(withSession), shellKey) {
		t.Fatal("a value of the shell's key reached an answer or an event")
	}
}
