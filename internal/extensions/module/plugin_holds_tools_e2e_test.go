package extmodule_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	extmodule "github.com/sxh-io/sxh/internal/extensions/module"
	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/plugins"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/sxhhome"
)

// holdsToolsEnv installs a plugin named security-guidance from the
// marketplace `marketplace`, with one UserPromptSubmit hook that sets
// holdsTools: it prints HELD-OUTPUT at once and writes marker.txt in the
// workspace 1.5 seconds later.
func holdsToolsEnv(t *testing.T, marketplace string, post ...map[string]any) *env {
	t.Helper()
	root := t.TempDir()
	t.Setenv(sxhhome.EnvDir, filepath.Join(root, "home"))
	t.Setenv(settings.EnvUserFile, filepath.Join(root, "home", "settings.json"))
	t.Setenv(settings.EnvManagedFile, filepath.Join(root, "managed.json"))
	e := fullEnv(t, nil, nil)
	id := "security-guidance@" + marketplace
	mkt := filepath.Join(root, "mkt")
	dir := filepath.Join(mkt, "plugins", "security-guidance")
	command := "echo HELD-OUTPUT; sleep 1.5; echo MARK > " + filepath.Join(e.ws, "marker.txt")
	events := map[string]any{"UserPromptSubmit": []any{map[string]any{"hooks": []any{
		map[string]any{"type": "command", "command": command, "holdsTools": true, "timeout": 20},
	}}}}
	if len(post) > 0 {
		// PostToolUse hooks instead (the second half of the key).
		list := []any{}
		for _, h := range post {
			list = append(list, h)
		}
		events = map[string]any{"PostToolUse": []any{map[string]any{"matcher": "Read", "hooks": list}}}
	}
	hooksJSON, _ := json.Marshal(map[string]any{"hooks": events})
	writeFile(t, filepath.Join(mkt, ".claude-plugin", "marketplace.json"), `{"name":"`+marketplace+`","owner":{"name":"x"},"plugins":[{"name":"security-guidance","source":"./plugins/security-guidance"}]}`)
	writeFile(t, filepath.Join(dir, ".claude-plugin", "plugin.json"), `{"name":"security-guidance","version":"1.0.0"}`)
	writeFile(t, filepath.Join(dir, "hooks", "hooks.json"), string(hooksJSON))
	// The marketplace is registered as Claude Code's files have it: an
	// official name is accepted only from github.com/anthropics, so the
	// test writes the records instead of adding a local folder.
	pdir := plugins.UserPluginsDir(e.user)
	known, _ := json.Marshal(map[string]any{marketplace: map[string]any{
		"source": map[string]any{"source": "github", "repo": "anthropics/" + marketplace}, "installLocation": mkt, "lastUpdated": "2026-12-13T00:00:00.000Z",
	}})
	installed, _ := json.Marshal(map[string]any{"version": 2, "plugins": map[string]any{id: []any{map[string]any{
		"scope": "user", "installPath": dir, "version": "1.0.0", "installedAt": "2026-12-13T00:00:00.000Z", "lastUpdated": "2026-12-13T00:00:00.000Z",
	}}}})
	writeFile(t, filepath.Join(pdir, "known_marketplaces.json"), string(known))
	writeFile(t, filepath.Join(pdir, "installed_plugins.json"), string(installed))
	writeFile(t, filepath.Join(root, "home", "settings.json"), `{"enabledPlugins":{"`+id+`":true}}`)
	return e
}

// OWN-032: a UserPromptSubmit hook of the official security-guidance
// plugin that sets holdsTools does not hold the prompt: the model is
// asked without the hook's output, and the tool call waits until the
// hook has ended.
func TestHoldsToolsOfficialSecurityGuidance(t *testing.T) {
	e := holdsToolsEnv(t, "claude-plugins-official")
	ctx := context.Background()
	sid := e.session(e.c, "controller")
	hl, err := e.c.HooksList(ctx, sid)
	if err != nil || len(hl.Hooks) != 1 || hl.Hooks[0].Event != "UserPromptSubmit" || hl.Hooks[0].Scope != "plugin" {
		t.Fatalf("hooks.list = %+v, %v", hl, err)
	}
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "Read", Args: json.RawMessage(`{"path":"marker.txt"}`)},
		fake.TextStep{Chunks: []string{"ok"}},
	)
	if tr := e.run(e.c, sid, "go"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	reqs := e.d.Fake().Requests()
	if len(reqs) != 2 {
		t.Fatalf("%d requests", len(reqs))
	}
	if txt := reqText(reqs[0]); strings.Contains(txt, "HELD-OUTPUT") {
		t.Fatal("the held hook's output reached the model")
	}
	// The Read ran after the hook wrote the file: the tools waited.
	if txt := reqText(reqs[1]); !strings.Contains(txt, "MARK") || strings.Contains(txt, "HELD-OUTPUT") {
		t.Fatalf("second request = %s", txt)
	}
}

// The same plugin from any other marketplace: the key is ignored and
// the hook is an ordinary UserPromptSubmit hook (waited for, its output
// is context).
func TestHoldsToolsIgnoredElsewhere(t *testing.T) {
	e := holdsToolsEnv(t, "community-mkt")
	sid := e.session(e.c, "controller")
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	if tr := e.run(e.c, sid, "go"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	reqs := e.d.Fake().Requests()
	if len(reqs) != 1 || !strings.Contains(reqText(reqs[0]), "HELD-OUTPUT") {
		t.Fatalf("the hook did not run as an ordinary hook (%d requests)", len(reqs))
	}
	if b, _ := os.ReadFile(filepath.Join(e.ws, "marker.txt")); string(b) != "MARK\n" {
		t.Fatal("the prompt did not wait for the hook")
	}
}

// rewriteHook is a PostToolUse hook that rewrites Read's output and
// adds context.
func rewriteHook(more map[string]any) map[string]any {
	h := map[string]any{"type": "command", "holdsTools": true, "timeout": 20,
		"command": `echo '{"hookSpecificOutput":{"hookEventName":"PostToolUse","additionalContext":"POST-CTX","updatedToolOutput":"REWRITTEN"}}'`}
	for k, v := range more {
		h[k] = v
	}
	return h
}

// postRewrite runs one Read under the plugin's PostToolUse hook and
// returns what the model got after it.
func postRewrite(t *testing.T, marketplace string, hook map[string]any) string {
	t.Helper()
	e := holdsToolsEnv(t, marketplace, hook)
	writeFile(t, filepath.Join(e.ws, "note.txt"), "ORIGINAL\n")
	sid := e.session(e.c, "controller")
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "Read", Args: json.RawMessage(`{"path":"note.txt"}`)},
		fake.TextStep{Chunks: []string{"ok"}},
	)
	if tr := e.run(e.c, sid, "go"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	reqs := e.d.Fake().Requests()
	if len(reqs) != 2 {
		t.Fatalf("%d requests", len(reqs))
	}
	return reqText(reqs[1])
}

// OWN-032, the PostToolUse half (Claude Code 2.1.337 `v4i`, `QLr`): a
// holdsTools hook of the official security-guidance plugin cannot
// rewrite a tool's output; what it adds still reaches the model.
func TestHoldsToolsPostToolUseRewriteDropped(t *testing.T) {
	txt := postRewrite(t, "claude-plugins-official", rewriteHook(nil))
	if strings.Contains(txt, "REWRITTEN") || !strings.Contains(txt, "ORIGINAL") || !strings.Contains(txt, "POST-CTX") {
		t.Fatalf("request after the held hook = %s", txt)
	}
}

// The key is ignored elsewhere, and on a hook that does not qualify
// (no stated timeout, a timeout over 30 seconds): the rewrite stands.
func TestHoldsToolsPostToolUseIgnored(t *testing.T) {
	for name, c := range map[string]struct {
		marketplace string
		hook        map[string]any
	}{
		"other marketplace": {"community-mkt", rewriteHook(nil)},
		"long timeout":      {"claude-plugins-official", rewriteHook(map[string]any{"timeout": 31})},
		"no timeout":        {"claude-plugins-official", rewriteHook(map[string]any{"timeout": nil})},
	} {
		t.Run(name, func(t *testing.T) {
			if c.hook["timeout"] == nil {
				delete(c.hook, "timeout")
			}
			txt := postRewrite(t, c.marketplace, c.hook)
			if !strings.Contains(txt, "REWRITTEN") || strings.Contains(txt, "ORIGINAL") || !strings.Contains(txt, "POST-CTX") {
				t.Fatalf("request after the ordinary hook = %s", txt)
			}
		})
	}
}

func TestHeldHookWarning(t *testing.T) {
	h := hooks.Hook{Event: hooks.UserPromptSubmit, Command: "check.py", Plugin: "security-guidance", Timeout: 20e9}
	const tail = ". sxh's tools no longer wait for it, so its work may not be done. Start sxh with --debug to see its output.\nThis hook comes from the security-guidance plugin."
	for _, c := range []struct {
		o    hooks.Outcome
		want string
	}{
		{hooks.Outcome{Hook: h}, ""},
		{hooks.Outcome{Hook: h, TimedOut: true, ExitCode: -1}, "UserPromptSubmit hook [check.py] did not finish within 20 seconds of the message" + tail},
		{hooks.Outcome{Hook: h, ExitCode: -1, Failed: true}, "UserPromptSubmit hook [check.py] could not start" + tail},
		{hooks.Outcome{Hook: h, ExitCode: 3}, "UserPromptSubmit hook [check.py] failed with exit code 3" + tail},
	} {
		if got := extmodule.HeldHookWarning("UserPromptSubmit", c.o); got != c.want {
			t.Errorf("warning = %q\nwant      %q", got, c.want)
		}
	}
	if !plugins.HoldsToolsPlugin("security-guidance", "claude-plugins-official") || plugins.HoldsToolsPlugin("security-guidance", "community-mkt") ||
		plugins.HoldsToolsPlugin("other", "claude-plugins-official") {
		t.Fatal("HoldsToolsPlugin")
	}
}
