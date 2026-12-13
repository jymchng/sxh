package application_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	_ "github.com/sxh-io/sxh/internal/mods/wire"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/settings"
)

const guardedMod = `
export const register = on => {
  on('prompt.submit', ($, e, next) => next({ ...e, text: e.text + ' [gp]' }))
  on('prompt.compose', async ($, e, next) => {
    const r = await next(e)
    return { sections: [...r.sections, { id: 'mine', text: '\n# Mine\nALWAYS SAY MOO\n', scope: 'session' }] }
  })
}`

// guardRun runs one prompt in a session with the mod and returns the
// user message as recorded, the request's system prompt and the
// transcript's system rows.
func guardRun(t *testing.T, managed string, config map[string]string) (user, system string, rows []string) {
	t.Helper()
	if managed != "" {
		f := filepath.Join(t.TempDir(), "managed-settings.json")
		if err := os.WriteFile(f, []byte(managed), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv(settings.EnvManagedFile, f)
	}
	app := newServicesWith(t, nil)
	f := fakeOf(t, app)
	f.SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	cfg := map[string]string{"plugin_dirs": modPlugin(t, "gp", guardedMod)}
	for k, v := range config {
		cfg[k] = v
	}
	sess, err := app.SessionCreateWith(context.Background(), application.CreateOptions{
		Name: "mods", WorkspacePath: filepath.Join(t.TempDir(), "ws"), Config: cfg,
	})
	if err != nil {
		t.Fatal(err)
	}
	tr, err := app.TurnSubmit(context.Background(), sess.ID, "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	modsWaitTurn(t, app, sess.ID, tr.ID)
	reqs := f.Requests()
	if len(reqs) == 0 {
		t.Fatal("no request")
	}
	msgs := userMessages(t, app, sess.ID)
	if len(msgs) != 1 {
		t.Fatalf("user messages = %q", msgs)
	}
	rows = itemTexts(t, app, sess.ID, conversation.System)
	for _, e := range modsEvents(t, app, sess.ID, "mods.notice") {
		p, _ := e["plugin"].(string)
		x, _ := e["text"].(string)
		rows = append(rows, p+": "+x)
	}
	return msgs[0], reqs[0].System, rows
}

// TestModsGuard (22:90, Claude Code's cc-plugin-sec-default@builtin):
// without managed settings the guard is not seated and a person's mod
// runs every hook; on a machine with managed settings its hooks on the
// guarded events (prompt.compose) are passed over while the others
// (prompt.submit) run; allowManagedModsOnly, from managed settings or
// switched on by an embedding app's --managed-settings, leaves the mod
// out with the row Claude Code shows.
func TestModsGuard(t *testing.T) {
	const row = "gp: hooks module left out by cc-plugin-sec-default"
	has := func(rows []string) bool {
		for _, r := range rows {
			if strings.Contains(r, row) {
				return true
			}
		}
		return false
	}
	t.Run("not seated", func(t *testing.T) {
		user, system, rows := guardRun(t, "", nil)
		if user != "hi [gp]" || !strings.Contains(system, "ALWAYS SAY MOO") || has(rows) {
			t.Fatalf("user %q, moo %v, rows %q", user, strings.Contains(system, "ALWAYS SAY MOO"), rows)
		}
	})
	t.Run("inline managed settings alone do not seat it", func(t *testing.T) {
		user, system, _ := guardRun(t, "", map[string]string{application.ConfigManagedSettings: `{"env":{"X":"1"}}`})
		if user != "hi [gp]" || !strings.Contains(system, "ALWAYS SAY MOO") {
			t.Fatalf("user %q, moo %v", user, strings.Contains(system, "ALWAYS SAY MOO"))
		}
	})
	t.Run("seated by managed settings", func(t *testing.T) {
		user, system, rows := guardRun(t, `{"cleanupPeriodDays": 30}`, nil)
		if user != "hi [gp]" || strings.Contains(system, "ALWAYS SAY MOO") || has(rows) {
			t.Fatalf("user %q, moo %v, rows %q", user, strings.Contains(system, "ALWAYS SAY MOO"), rows)
		}
	})
	t.Run("allowManagedModsOnly", func(t *testing.T) {
		user, system, rows := guardRun(t, `{"pluginConfigs":{"cc-plugin-sec-default@builtin":{"options":{"allowManagedModsOnly":true}}}}`, nil)
		if user != "hi" || strings.Contains(system, "ALWAYS SAY MOO") || !has(rows) {
			t.Fatalf("user %q, moo %v, rows %q", user, strings.Contains(system, "ALWAYS SAY MOO"), rows)
		}
	})
	t.Run("allowManagedModsOnly from --managed-settings", func(t *testing.T) {
		user, _, rows := guardRun(t, "", map[string]string{
			application.ConfigManagedSettings: `{"pluginConfigs":{"cc-plugin-sec-default@builtin":{"options":{"allowManagedModsOnly":true}}}}`})
		if user != "hi" || !has(rows) {
			t.Fatalf("user %q, rows %q", user, rows)
		}
	})
	t.Run("managed prependPlugins without the guard", func(t *testing.T) {
		user, system, _ := guardRun(t, `{"prependPlugins":["other@org"]}`, nil)
		if user != "hi [gp]" || !strings.Contains(system, "ALWAYS SAY MOO") {
			t.Fatalf("user %q, moo %v", user, strings.Contains(system, "ALWAYS SAY MOO"))
		}
	})
	t.Run("managed prependPlugins listing the guard", func(t *testing.T) {
		_, system, _ := guardRun(t, `{"prependPlugins":["sec-default@builtin"]}`, nil)
		if strings.Contains(system, "ALWAYS SAY MOO") {
			t.Fatal("the guard listed in prependPlugins is not seated")
		}
	})
}
