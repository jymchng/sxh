package extmodule_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/pkg/client"
)

// TestTypedPluginInstall (OWN-120): a plugin whose install a person
// typed (`/plugin install <id>`, plugin.install with typed) in a
// session under CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG gets Claude Code
// 2.1.337's typed-install marker in the user settings and counts as the
// person's own there: its skill pre-approves no tools. The marker is
// not written for an install that was not typed (a client, a tool or a
// mod calling plugin.install), nor in a session that is not restricted,
// and a plugin without it keeps its allowed-tools.
func TestTypedPluginInstall(t *testing.T) {
	t.Setenv("CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG", "")
	t.Setenv("SXH_RESTRICT_PERSONAL_CONFIG", "")
	root := t.TempDir()
	t.Setenv(sxhhome.EnvDir, filepath.Join(root, "home"))
	user := filepath.Join(root, "home", "settings.json")
	t.Setenv(settings.EnvUserFile, user)
	t.Setenv(settings.EnvManagedFile, filepath.Join(root, "managed.json"))
	mkt := filepath.Join(root, "mkt")
	writeFile(t, filepath.Join(mkt, ".claude-plugin", "marketplace.json"), `{"name":"local-mkt","owner":{"name":"me"},"plugins":[
	 {"name":"alpha","source":"./plugins/alpha"},{"name":"beta","source":"./plugins/beta"},{"name":"gamma","source":"./plugins/gamma"}]}`)
	for _, n := range []string{"alpha", "beta", "gamma"} {
		dir := filepath.Join(mkt, "plugins", n)
		writeFile(t, filepath.Join(dir, ".claude-plugin", "plugin.json"), `{"name":"`+n+`","version":"1.0.0"}`)
		writeFile(t, filepath.Join(dir, "skills", "go"+n, "SKILL.md"), "---\ndescription: "+n+"\nallowed-tools: Bash(touch "+n+"-*)\n---\nBODY\n")
	}
	e := fullEnv(t, nil, nil)
	ctx := context.Background()
	session := func(restricted bool) string {
		sid := e.session(e.c, "admin")
		if restricted {
			if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "restrict_personal_config": "true"}, nil); err != nil {
				t.Fatal(err)
			}
		}
		return sid
	}
	open, restricted := session(false), session(true)
	if err := e.c.Do(ctx, "plugin.marketplace.add", map[string]any{"session_id": open, "source": mkt}, nil); err != nil {
		t.Fatal(err)
	}
	install := func(sid, id string, typed bool) {
		t.Helper()
		p := map[string]any{"session_id": sid, "plugin": id}
		if typed {
			p["typed"] = true
		}
		if err := e.c.Do(ctx, "plugin.install", p, nil); err != nil {
			t.Fatalf("install %s: %v", id, err)
		}
	}
	marked := func() string {
		b, _ := os.ReadFile(user)
		return string(b)
	}
	// Typed where nothing is restricted, and not typed where it is.
	install(open, "alpha@local-mkt", true)
	install(restricted, "beta@local-mkt", false)
	if strings.Contains(marked(), "typed-install") {
		t.Fatalf("a marker was written:\n%s", marked())
	}
	// Typed in the restricted session.
	install(restricted, "gamma@local-mkt", true)
	if text := marked(); !strings.Contains(text, "typed-install") || !strings.Contains(text, "gamma@local-mkt") {
		t.Fatalf("no marker for the typed install:\n%s", text)
	}
	held := func(sid, skill string) bool {
		t.Helper()
		r, err := e.c.CommandsRenderWith(ctx, sid, skill, "", client.RenderOptions{Invocation: true})
		if err != nil {
			t.Fatalf("render /%s: %v", skill, err)
		}
		if ig := r.AllowedToolsIgnored; ig != nil {
			if ig.Reason != "personal_config" || len(r.AllowedTools) != 0 {
				t.Errorf("/%s: ignored %+v, allowed %v", skill, ig, r.AllowedTools)
			}
			return true
		}
		if len(r.AllowedTools) == 0 {
			t.Errorf("/%s: no allowed tools and nothing ignored", skill)
		}
		return false
	}
	for _, c := range []struct {
		sid, skill string
		want       bool
	}{
		{restricted, "gamma:gogamma", true},
		{restricted, "alpha:goalpha", false},
		{restricted, "beta:gobeta", false},
		{open, "gamma:gogamma", false},
	} {
		if got := held(c.sid, c.skill); got != c.want {
			t.Errorf("/%s in session %s: held %v, want %v", c.skill, c.sid, got, c.want)
		}
	}
}
