package server

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/protocol/methods"
	"github.com/sxh-io/sxh/pkg/client"
)

func TestCodedErrorsMapToProtocolErrors(t *testing.T) {
	err := fmt.Errorf("session create: %w", application.NewCodedError(-32006, "untrusted_workspace", map[string]any{"path": "/x"}))
	rpc := MapError(err)
	if rpc.Code != -32006 || rpc.Message != "untrusted_workspace" || rpc.Data.(map[string]any)["path"] != "/x" {
		t.Fatalf("coded error mapped to %+v", rpc)
	}
	// Wrapped together with ErrInvalidConfig the coded error still wins.
	both := fmt.Errorf("%w: k: %w", application.ErrInvalidConfig, application.NewCodedError(-32007, "needs_admin", nil))
	if rpc := MapError(both); rpc.Code != -32007 {
		t.Fatalf("coded+invalid mapped to %+v", rpc)
	}
	if rpc := MapError(errors.New("plain")); rpc.Code == -32006 {
		t.Fatal("plain error mapped to a coded error")
	}
}

func TestRegisterFeaturesKeepsCoreList(t *testing.T) {
	RegisterFeatures("zz_area_feature", "durable_events")
	got := Features()
	for _, want := range []string{"durable_events", "turn_queue", "zz_area_feature"} {
		if !slices.Contains(got, want) {
			t.Fatalf("features %v missing %s", got, want)
		}
	}
	n := 0
	for _, f := range got {
		if f == "durable_events" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("duplicate feature: %v", got)
	}
}

// session.configure accepts any key with a registered validator (JSON
// values as compact text), rejects unknown keys listing the accepted
// ones, and validators see the caller's attachment role.
func TestConfigureGenericKeysAndCaller(t *testing.T) {
	d := newTestDaemon(t)
	ctx := context.Background()
	var mu sync.Mutex
	var roles []attachment.Role
	d.App.RegisterConfigValidator("output_style", func(ctx context.Context, c application.ConfigCheck) error {
		caller, ok := application.CallerFrom(ctx)
		mu.Lock()
		if ok {
			roles = append(roles, caller.Role)
		}
		mu.Unlock()
		if c.Value == "admin-only" && (!ok || caller.Role != attachment.Admin) {
			return application.NewCodedError(-32007, "admin_required", map[string]any{"key": c.Key})
		}
		return nil
	})
	sock := filepath.Join(d.Dir, "cfg.sock")
	ut := NewUnixTransport(d.Srv, sock)
	if err := ut.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ut.Stop(context.Background()) })
	c, err := client.DialUnix(ctx, sock, client.Options{ClientID: "cfg"})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	sess, err := c.SessionCreate(ctx, "cfg", filepath.Join(d.Dir, "ws"), "")
	if err != nil {
		t.Fatal(err)
	}
	sid := sess["id"].(string)
	if _, err := c.SessionAttach(ctx, sid, "controller"); err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	err = c.Do(ctx, methods.SessionConfigure, map[string]any{"session_id": sid, "extensions": []string{"a"}}, &out)
	if err == nil || !strings.Contains(err.Error(), "unknown configuration key") || !strings.Contains(err.Error(), "output_style") {
		t.Fatalf("unknown key must be rejected listing accepted keys: %v", err)
	}
	d.App.RegisterConfigValidator("extensions", func(context.Context, application.ConfigCheck) error { return nil })
	err = c.Do(ctx, methods.SessionConfigure, map[string]any{
		"session_id": sid, "output_style": "terse", "extensions": []string{"a", "b"}, "effort": "xhigh", "model": nil,
	}, &out)
	if err != nil {
		t.Fatal(err)
	}
	cfg := out["config"].(map[string]any)
	if cfg["output_style"] != "terse" || cfg["extensions"] != `["a","b"]` || cfg["effort"] != "xhigh" {
		t.Fatalf("config: %+v", cfg)
	}
	if _, has := cfg["model"]; has {
		t.Fatal("null must mean not given")
	}
	err = c.Do(ctx, methods.SessionConfigure, map[string]any{"session_id": sid, "output_style": "admin-only"}, &out)
	if err == nil || !strings.Contains(err.Error(), "admin_required") {
		t.Fatalf("coded validator error over the protocol: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(roles) == 0 || roles[0] != attachment.Controller {
		t.Fatalf("validator caller roles: %v", roles)
	}
}
