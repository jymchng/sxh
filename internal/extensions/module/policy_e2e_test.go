package extmodule_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/plugins"
	"github.com/sxh-io/sxh/pkg/client"
)

// TestPluginManagedAllowList: a managed policy restricts which plugins
// may be enabled. A refused enable names the policy; plugin.list shows
// the policy and each plugin's verdict; a plugin enabled before the
// policy stops loading; disabling stays possible (EXT-14).
func TestPluginManagedAllowList(t *testing.T) {
	t.Parallel()
	policy := filepath.Join(t.TempDir(), plugins.PolicyFileName)
	e := newEnv(t, envOpts{policyFile: policy, files: map[string]string{
		"~/plugins/good/plugin.json":     `{"name":"good"}`,
		"~/plugins/good/commands/go.md":  "go\n",
		"~/plugins/other/plugin.json":    `{"name":"other"}`,
		"~/plugins/other/commands/oh.md": "oh\n",
	}})
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	setPolicy := func(doc string) {
		t.Helper()
		if err := os.WriteFile(policy, []byte(doc), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := e.c.ExtensionsReload(ctx, sid); err != nil {
			t.Fatal(err)
		}
	}
	plugin := func(name string) client.Plugin {
		t.Helper()
		pl, err := e.c.PluginList(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range pl.Plugins {
			if p.Name == name {
				return p
			}
		}
		t.Fatalf("plugin %s not listed", name)
		return client.Plugin{}
	}
	enable := func(name string) error {
		_, err := e.c.PluginEnable(ctx, client.PluginEnableOptions{SessionID: sid, Name: name, Scope: "user"})
		return err
	}

	// Without a policy file nothing is restricted and nothing is reported.
	if pl, _ := e.c.PluginList(ctx, sid); pl.Policy != nil || pl.Plugins[0].Policy != "" {
		t.Fatalf("no policy expected: %+v", pl)
	}
	if err := enable("other"); err != nil {
		t.Fatal(err)
	}
	if cl, _ := ownCommands(e.c.CommandsList(ctx, sid)); len(cl.Commands) != 1 {
		t.Fatalf("other's command should load: %+v", cl.Commands)
	}

	// The allow-list arrives: only "good" may be enabled.
	setPolicy(`{"strictKnownPlugins":["good"]}`)
	pl, err := e.c.PluginList(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	if pl.Policy == nil || pl.Policy.Source != policy || !pl.Policy.AllowList || strings.Join(pl.Policy.Allowed, ",") != "good" {
		t.Fatalf("policy = %+v", pl.Policy)
	}
	// "other" was enabled before the policy: it is blocked and unloaded.
	o := plugin("other")
	if o.Status != "blocked" || o.Policy != "blocked" || !strings.Contains(o.PolicyReason, "not on the managed allow-list") ||
		!strings.Contains(o.PolicyReason, policy) {
		t.Fatalf("other = %+v", o)
	}
	if cl, _ := ownCommands(e.c.CommandsList(ctx, sid)); len(cl.Commands) != 0 {
		t.Fatalf("a blocked plugin must not load: %+v", cl.Commands)
	}
	if g := plugin("good"); g.Status != "disabled" || g.Policy != "allowed" {
		t.Fatalf("good = %+v", g)
	}

	// Enabling a plugin that is not on the list is refused and the error
	// names the policy.
	err = enable("other")
	var re *client.RPCError
	if !errors.As(err, &re) || re.Code != -32030 || re.Message != "plugin_blocked_by_policy" {
		t.Fatalf("enable other: %v", err)
	}
	data, _ := re.Data.(map[string]any)
	if data["plugin"] != "other" || data["policy"] != policy || !strings.Contains(data["reason"].(string), "strictKnownPlugins in "+policy) {
		t.Fatalf("refusal data = %v", data)
	}
	if err := enable("good"); err != nil {
		t.Fatalf("enable good: %v", err)
	}
	if cl, _ := ownCommands(e.c.CommandsList(ctx, sid)); len(cl.Commands) != 1 || cl.Commands[0].Name != "good:go" {
		t.Fatalf("commands = %+v", cl.Commands)
	}

	// A digest pin: content other than the pinned one is refused.
	setPolicy(`{"strictKnownPlugins":["good@0000"]}`)
	if g := plugin("good"); g.Status != "blocked" || !strings.Contains(g.PolicyReason, "different content digest") {
		t.Fatalf("pinned good = %+v", g)
	}
	setPolicy(`{"strictKnownPlugins":["good@` + plugin("good").Digest + `"]}`)
	if g := plugin("good"); g.Status != "enabled" || g.Policy != "allowed" {
		t.Fatalf("good pinned to its digest = %+v", g)
	}

	// The block-list wins; a blocked plugin can still be disabled.
	setPolicy(`{"strictKnownPlugins":["good","other"],"blockedPlugins":["good"]}`)
	if g := plugin("good"); g.Status != "blocked" || !strings.Contains(g.PolicyReason, "blockedPlugins") {
		t.Fatalf("block-listed good = %+v", g)
	}
	if rpcCode(enable("good")) != -32030 {
		t.Fatal("a block-listed plugin must not be enabled")
	}
	if p, err := e.c.PluginDisable(ctx, sid, "good", "user"); err != nil || p.Status != "disabled" || p.Policy != "blocked" {
		t.Fatalf("disable a blocked plugin = %+v %v", p, err)
	}
	if err := enable("other"); err != nil {
		t.Fatalf("other is on the list now: %v", err)
	}

	// A broken policy file fails closed and is reported.
	setPolicy(`{broken`)
	pl, _ = e.c.PluginList(ctx, sid)
	if pl.Policy == nil || pl.Policy.Error == "" || plugin("other").Status != "blocked" {
		t.Fatalf("broken policy = %+v", pl.Policy)
	}
	if !strings.Contains(mustJSON(pl.Problems)+mustJSON(mustList(t, e, sid)), "managed plugin policy") {
		t.Fatal("the broken policy is not reported as a problem")
	}

	// Removing the file lifts the restriction.
	if err := os.Remove(policy); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.ExtensionsReload(ctx, sid); err != nil {
		t.Fatal(err)
	}
	if o := plugin("other"); o.Status != "enabled" || o.Policy != "" {
		t.Fatalf("after removing the policy: %+v", o)
	}
}

// mustList returns the problems of commands.list (the snapshot's).
func mustList(t *testing.T, e *env, sid string) any {
	t.Helper()
	cl, err := e.c.CommandsList(context.Background(), sid)
	if err != nil {
		t.Fatal(err)
	}
	return cl.Problems
}
