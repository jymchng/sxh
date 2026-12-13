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
// returns what the model got last.
func postRewrite(t *testing.T, marketplace string, hook map[string]any) string {
	t.Helper()
	e := holdsToolsEnv(t, marketplace, hook)
	writeFile(t, filepath.Join(e.ws, "note.txt"), "ORIGINAL\n")
	sid := e.session(e.c, "controller")
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "Read", Args: json.RawMessage(`{"path":"note.txt"}`)},
		fake.TextStep{Chunks: []string{"ok"}},
		fake.TextStep{Chunks: []string{"ok"}},
	)
	if tr := e.run(e.c, sid, "go"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	reqs := e.d.Fake().Requests()
	if len(reqs) < 2 || len(reqs) > 3 {
		t.Fatalf("%d requests", len(reqs))
	}
	return reqText(reqs[len(reqs)-1])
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

// The key is ignored elsewhere, on a hook that does not qualify (no
// stated timeout, a timeout over 30 seconds), and where Claude Code's
// gate `bNe()` is off (`oH()`: no telemetry, flags off, another
// provider than Anthropic's API): the rewrite stands.
func TestHoldsToolsPostToolUseIgnored(t *testing.T) {
	for name, c := range map[string]struct {
		marketplace string
		hook        map[string]any
		env         string
	}{
		"other marketplace":  {"community-mkt", rewriteHook(nil), ""},
		"long timeout":       {"claude-plugins-official", rewriteHook(map[string]any{"timeout": 31}), ""},
		"no timeout":         {"claude-plugins-official", rewriteHook(map[string]any{"timeout": nil}), ""},
		"telemetry off":      {"claude-plugins-official", rewriteHook(nil), "DISABLE_TELEMETRY"},
		"feature flags off":  {"claude-plugins-official", rewriteHook(nil), "CLAUDE_CODE_DISABLE_FEATURE_FLAGS"},
		"third-party switch": {"claude-plugins-official", rewriteHook(nil), "CLAUDE_CODE_USE_BEDROCK"},
	} {
		t.Run(name, func(t *testing.T) {
			if c.env != "" {
				t.Setenv(c.env, "1")
			}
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

// heldPostEnv runs a Read, then the given steps, under a held
// PostToolUse hook that sleeps a second and then runs `then`.
func heldPostEnv(t *testing.T, then string, steps ...fake.Step) (*env, []string) {
	t.Helper()
	e := holdsToolsEnv(t, "claude-plugins-official", map[string]any{
		"type": "command", "holdsTools": true, "timeout": 20, "command": "sleep 1; " + then,
	})
	writeFile(t, filepath.Join(e.ws, "note.txt"), "ORIGINAL\n")
	// The Write of the last test runs without a prompt.
	writeFile(t, os.Getenv(settings.EnvUserFile), `{"enabledPlugins":{"security-guidance@claude-plugins-official":true},"permissions":{"allow":["Write"]}}`)
	sid := e.session(e.c, "controller")
	e.d.Fake().SetSteps(append([]fake.Step{fake.ToolCallStep{CallID: "c1", Tool: "Read", Args: json.RawMessage(`{"path":"note.txt"}`)}}, steps...)...)
	if tr := e.run(e.c, sid, "go"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	var texts []string
	for _, r := range e.d.Fake().Requests() {
		texts = append(texts, reqText(r))
	}
	return e, texts
}

// OWN-046 (Claude Code 2.1.337 `bNe`, `dh`): the request after the
// tool is sent while the held hook runs; the hook adds nothing, so the
// reply is kept and the request is sent once.
func TestHoldsToolsEarlySendKept(t *testing.T) {
	_, reqs := heldPostEnv(t, "true", fake.TextStep{Chunks: []string{"KEPT"}}, fake.TextStep{Chunks: []string{"unused"}})
	if len(reqs) != 2 {
		t.Fatalf("%d requests, want 2", len(reqs))
	}
}

// The hook adds context: the early reply is dropped and the request is
// sent again with the context.
func TestHoldsToolsEarlySendContextResends(t *testing.T) {
	_, reqs := heldPostEnv(t, `echo '{"hookSpecificOutput":{"hookEventName":"PostToolUse","additionalContext":"HELD-CTX"}}'`,
		fake.TextStep{Chunks: []string{"DROPPED"}}, fake.TextStep{Chunks: []string{"ok"}})
	if len(reqs) != 3 {
		t.Fatalf("%d requests, want 3", len(reqs))
	}
	if strings.Contains(reqs[1], "HELD-CTX") || !strings.Contains(reqs[2], "HELD-CTX") || strings.Contains(reqs[2], "DROPPED") {
		t.Fatalf("early request = %s\nresent request = %s", reqs[1], reqs[2])
	}
}

// The hook blocks (exit 2): the same, with its blocking error.
func TestHoldsToolsEarlySendBlockResends(t *testing.T) {
	_, reqs := heldPostEnv(t, "echo HELD-BLOCK >&2; exit 2",
		fake.TextStep{Chunks: []string{"DROPPED"}}, fake.TextStep{Chunks: []string{"ok"}})
	if len(reqs) != 3 {
		t.Fatalf("%d requests, want 3", len(reqs))
	}
	if strings.Contains(reqs[1], "HELD-BLOCK") || !strings.Contains(reqs[2], "hook blocking error") || !strings.Contains(reqs[2], "HELD-BLOCK") {
		t.Fatalf("resent request = %s", reqs[2])
	}
}

// No tool of the early reply runs before the hook ends: the hook looks
// for the file the next tool call writes.
func TestHoldsToolsEarlySendNoToolBeforeHookEnds(t *testing.T) {
	e, reqs := heldPostEnv(t, "test -e b.txt && echo RAN > early.txt; true",
		fake.ToolCallStep{CallID: "c2", Tool: "Write", Args: json.RawMessage(`{"path":"b.txt","content":"b"}`)},
		fake.TextStep{Chunks: []string{"ok"}}, fake.TextStep{Chunks: []string{"ok"}})
	if len(reqs) != 3 {
		t.Fatalf("%d requests, want 3", len(reqs))
	}
	if _, err := os.Stat(filepath.Join(e.ws, "early.txt")); err == nil {
		t.Fatal("the Write ran before the held hook ended")
	}
	if b, err := os.ReadFile(filepath.Join(e.ws, "b.txt")); err != nil || string(b) != "b" {
		t.Fatalf("the Write did not run: %v", err)
	}
}
