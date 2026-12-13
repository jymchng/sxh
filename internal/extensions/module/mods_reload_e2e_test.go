package extmodule_test

import (
	"context"
	"strings"
	"testing"

	_ "github.com/sxh-io/sxh/internal/mods/wire"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// 22:23 (Claude Code: "an installed mod is switched like any plugin;
// /reload-plugins re-reads"): a mod switched off in an open session
// stops at the next /reload-plugins (extensions.reload), and one
// switched on loads then; before the reload the open session keeps the
// set it has.
func TestModSwitchedOffStopsOnReload(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, map[string]string{
		"~/plugins/gp/plugin.json":       `{"name":"gp","version":"0.1.0"}`,
		"~/plugins/gp/hooks/hooks.json":  `{"modules":["./register.ts"]}`,
		"~/plugins/gp/hooks/register.ts": "export const register = on => {\n  on('prompt.submit', ($, e, next) => next({ ...e, text: e.text + ' [gp-mod]' }))\n}\n",
	}, nil)
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "any", Match: ".*", Then: "repeat_last", Steps: []fake.ScriptStep{{Text: []string{"ok"}}}},
	}})
	rep, err := e.c.PluginValidate(ctx, e.user+"/plugins/gp")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.PluginEnable(ctx, client.PluginEnableOptions{SessionID: sid, Name: "gp", Scope: "user", Digest: rep.Digest}); err != nil {
		t.Fatal(err)
	}
	suffixed := func(prompt string) bool {
		t.Helper()
		if tr := e.run(e.c, sid, prompt); tr.Status != "COMPLETED" {
			t.Fatalf("turn = %+v", tr)
		}
		reqs := e.d.Fake().RequestsFor("any")
		return strings.Contains(reqText(reqs[len(reqs)-1]), prompt+" [gp-mod]")
	}
	if !suffixed("one") {
		t.Fatal("the enabled plugin's mod did not run")
	}
	if _, err := e.c.PluginDisable(ctx, sid, "gp", "user"); err != nil {
		t.Fatal(err)
	}
	if !suffixed("two") {
		t.Fatal("the switch applied before /reload-plugins")
	}
	if _, err := e.c.ExtensionsReload(ctx, sid); err != nil {
		t.Fatal(err)
	}
	if suffixed("three") {
		t.Fatal("a mod switched off still runs after /reload-plugins")
	}
	if _, err := e.c.PluginEnable(ctx, client.PluginEnableOptions{SessionID: sid, Name: "gp", Scope: "user", Digest: rep.Digest}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.ExtensionsReload(ctx, sid); err != nil {
		t.Fatal(err)
	}
	if !suffixed("four") {
		t.Fatal("a mod switched on does not run after /reload-plugins")
	}
}
