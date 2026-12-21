package extmodule_test

import (
	"context"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/sxhhome"
)

// TestManagedPluginsWhereOnlyManagedHooksRun: Claude Code 2.1.353.
// allowManagedHooksOnly runs "only hooks from managed settings and from
// plugins that managed settings enable"; safe mode disables "a
// person's installed plugins […]; built-in plugins and the
// organization's managed plugins load regardless"; --bare skips the
// hooks of installed plugins, but "the hooks of your organization's
// managed plugins are unaffected". corp@local-mkt is enabled by managed
// enabledPlugins, mine@local-mkt by the user.
func TestManagedPluginsWhereOnlyManagedHooksRun(t *testing.T) {
	root := t.TempDir()
	t.Setenv(sxhhome.EnvDir, filepath.Join(root, "home"))
	managed := filepath.Join(root, "managed.json")
	t.Setenv(settings.EnvUserFile, filepath.Join(root, "home", "settings.json"))
	t.Setenv(settings.EnvManagedFile, managed)
	mkt := filepath.Join(root, "mkt")
	writeFile(t, filepath.Join(mkt, ".claude-plugin", "marketplace.json"), `{"name":"local-mkt","owner":{"name":"me"},"plugins":[
	 {"name":"corp","source":"./plugins/corp"},{"name":"mine","source":"./plugins/mine"}]}`)
	for _, n := range []string{"corp", "mine"} {
		dir := filepath.Join(mkt, "plugins", n)
		writeFile(t, filepath.Join(dir, ".claude-plugin", "plugin.json"), `{"name":"`+n+`","version":"1.0.0"}`)
		writeFile(t, filepath.Join(dir, "skills", "s", "SKILL.md"), "---\ndescription: "+n+"\n---\nbody\n")
		writeFile(t, filepath.Join(dir, "hooks", "hooks.json"), mustJSON(map[string]any{"hooks": map[string]any{"UserPromptSubmit": ccHook("true " + n)}}))
	}
	managedDoc := func(extra string) {
		writeFile(t, managed, `{"enabledPlugins":{"corp@local-mkt":true}`+extra+`}`)
	}
	managedDoc("")

	e := fullEnv(t, nil, nil)
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	if err := e.c.Do(ctx, "plugin.marketplace.add", map[string]any{"session_id": sid, "source": mkt}, nil); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"corp@local-mkt", "mine@local-mkt"} {
		if err := e.c.Do(ctx, "plugin.install", map[string]any{"session_id": sid, "plugin": id}, nil); err != nil {
			t.Fatal(err)
		}
	}
	view := func(sid string) string {
		t.Helper()
		sl, err := e.c.SkillsList(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, s := range sl.Skills {
			if strings.HasSuffix(s.Name, ":s") {
				out = append(out, s.Name)
			}
		}
		hl, err := e.c.HooksList(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range hl.Hooks {
			if h.Scope == "plugin" {
				out = append(out, "hook "+strings.TrimPrefix(h.Command, "true "))
			}
		}
		sort.Strings(out)
		return strings.Join(out, ", ")
	}
	session := func(mode string) string {
		s := e.session(e.c, "admin")
		if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": s, "reduced_mode": mode}, nil); err != nil {
			t.Fatal(err)
		}
		return s
	}
	if got, want := view(sid), "corp:s, hook corp, hook mine, mine:s"; got != want {
		t.Fatalf("an ordinary session: %q, want %q", got, want)
	}
	if got, want := view(session("safe")), "corp:s, hook corp"; got != want {
		t.Fatalf("safe mode: %q, want %q", got, want)
	}
	bare := session("bare")
	if got := view(bare); strings.Contains(got, "hook mine") || !strings.Contains(got, "hook corp") {
		t.Fatalf("bare mode: %q, want corp's hook alone", got)
	}
	managedDoc(`,"allowManagedHooksOnly":true`)
	if got, want := eventually(func() string { return view(sid) }, "corp:s, hook corp, mine:s"), "corp:s, hook corp, mine:s"; got != want {
		t.Fatalf("allowManagedHooksOnly: %q, want %q", got, want)
	}
	// The managed plugin's hook runs.
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	if tr := e.run(e.c, sid, "hello"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	var ran []string
	for _, ev := range e.events(sid, "hook.executed") {
		ran = append(ran, ev["scope"].(string))
	}
	if strings.Join(ran, ",") != "plugin" {
		t.Fatalf("hooks that ran: %v", ran)
	}
}
