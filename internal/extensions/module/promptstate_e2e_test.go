package extmodule_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/history"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/pkg/client"
)

// TestPreviewCachedEqualsFresh (PERF-DMN-10): the request a session's
// next model call would send (system prompt, tools, user context,
// messages), kept in the session's SessionState, and its context report
// (session.context) are at every step exactly what a build from scratch
// gives (every cache of the daemon dropped), after every kind of change
// of their inputs: settings, skills, MCP
// servers connected, disconnected and changing their tool list, a
// plugin enabled and disabled, the workspace's trust (history's
// TestContextCachedEqualsFresh covers instructions, agents, workflows,
// the permission mode and the model, which need the full daemon). A change that took effect at the next call before
// takes effect at the next call (the cached answer changes at once);
// the cache is used between changes (hits).
func TestPreviewCachedEqualsFresh(t *testing.T) {
	e := newEnv(t, envOpts{trusted: true, files: toolkitFiles(), configure: func(c *config.Config) {
		c.MCP.Servers = map[string]config.MCPServer{"notes": mcpServerConfig()}
		c.Permissions.Rules = append([]config.RuleConfig{{Tools: []string{"mcp__*"}, Effect: "allow"}}, c.Permissions.Rules...)
	}, modules: func() []application.Module { return []application.Module{history.New()} }})
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	app := e.d.App

	type state struct{ preview, context string }
	view := func(p *agent.Preview) string {
		b, _ := json.Marshal(struct {
			Model, System string
			Tools, Msgs   any
		}{p.Model, p.System, p.Tools, p.Messages})
		return string(b)
	}
	read := func() state {
		t.Helper()
		p, err := app.PreviewRequest(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		var rep json.RawMessage
		if err := e.c.Do(ctx, "session.context", map[string]any{"session_id": sid}, &rep); err != nil {
			t.Fatal(err)
		}
		return state{view(p), string(rep)}
	}
	check := func(step string) state {
		t.Helper()
		cached := read()
		hits, _ := application.PromptStateCounters()
		again := read()
		if h, _ := application.PromptStateCounters(); h <= hits {
			t.Errorf("%s: the second read built the preview again (no hit)", step)
		}
		app.DB().ForgetCachedRows()
		app.ForgetSessionStates()
		fresh := read()
		if cached != fresh || again != fresh {
			t.Fatalf("%s: the cached preview or context differs from a fresh one:\ncached %+v\nfresh  %+v", step, cached, fresh)
		}
		return fresh
	}
	// changed: the very next read shows the change (no cache dropped).
	changed := func(step string, before state, has func(state) bool) state {
		t.Helper()
		after := read()
		if after.preview == before.preview || (has != nil && !has(after)) {
			app.DB().ForgetCachedRows()
			app.ForgetSessionStates()
			fresh := read()
			t.Fatalf("%s: the next preview does not show the change (a fresh one shows it: %t):\n%s", step, fresh.preview != after.preview, after.preview)
		}
		return check(step)
	}
	// eventually: a change seen through a watcher or a poll.
	eventually := func(step string, has func(state) bool) state {
		t.Helper()
		for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			if has(read()) {
				return check(step)
			}
		}
		last := read()
		app.ForgetSessionStates()
		fresh := read()
		t.Fatalf("%s: the change never showed (fresh shows it: %t)\ncontext %s", step, has(fresh), last.context)
		return state{}
	}
	// afterTurns: a change the model is told of at its next turn (the
	// skill and agent listings are notices of the conversation).
	afterTurns := func(step string, has func(state) bool) state {
		t.Helper()
		for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"ok"}})
			e.run(e.c, sid, "next")
			if has(read()) {
				return check(step)
			}
		}
		t.Fatalf("%s: the change never showed", step)
		return state{}
	}
	contains := func(s string) func(state) bool {
		return func(st state) bool { return strings.Contains(st.preview+st.context, s) }
	}
	lacks := func(s string) func(state) bool {
		return func(st state) bool { return !strings.Contains(st.preview+st.context, s) }
	}

	check("new session")
	// A first turn: the user context goes with the first user message.
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"hello"}})
	e.run(e.c, sid, "hi")
	cur := check("after a turn")
	// MCP: the configured server connects (its tools join the request).
	cur = eventually("MCP server connected", contains("mcp__notes__echo"))

	// Instructions (CLAUDE.md, rules) are not read in this daemon (no
	// workspace module): history's TestContextCachedEqualsFresh covers
	// them.

	// Skills and agents (watched folders).
	e.write(".claude/skills/deploy/SKILL.md", "---\nname: deploy\ndescription: Deploy the service to staging.\n---\n\nRun make deploy.\n")
	cur = afterTurns("skill added", contains(`"name":"deploy"`))
	// Agents (no agents module here): history's TestContextCachedEqualsFresh.

	// Settings (the poll): a denied tool leaves the request.
	e.write(".claude/settings.local.json", `{"permissions": {"deny": ["WebFetch"]}}`)
	cur = eventually("settings changed", lacks(`"name":"WebFetch"`))

	// MCP: the server's tool list changes (add_tool sends
	// tools/list_changed), then it is disconnected and connected again.
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "mcp__notes__add_tool", Args: json.RawMessage(`{}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	e.run(e.c, sid, "add a tool")
	cur = eventually("MCP tool list changed", contains("mcp__notes__extra"))
	if _, err := e.c.MCPSetEnabled(ctx, sid, "notes", false); err != nil {
		t.Fatal(err)
	}
	cur = changed("MCP server disabled", cur, lacks("mcp__notes__echo"))
	if _, err := e.c.MCPSetEnabled(ctx, sid, "notes", true); err != nil {
		t.Fatal(err)
	}
	cur = eventually("MCP server enabled again", contains("mcp__notes__echo"))

	// A plugin enabled, then disabled.
	rep, err := e.c.PluginValidate(ctx, e.path("~/plugins/toolkit"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.PluginEnable(ctx, client.PluginEnableOptions{SessionID: sid, Name: "toolkit", Scope: "user", Digest: rep.Digest}); err != nil {
		t.Fatal(err)
	}
	cur = afterTurns("plugin enabled", contains("toolkit:review"))
	if _, err := e.c.PluginDisable(ctx, sid, "toolkit", "user"); err != nil {
		t.Fatal(err)
	}
	cur = check("plugin disabled")
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	e.run(e.c, sid, "plugin off")
	cur = check("a turn after the plugin was disabled")

	// The permission mode and the model: history's
	// TestContextCachedEqualsFresh (this daemon has one mode).

	// setTrust changes the stub's answer (the trust routes tell the
	// settings module, as WorkspaceTrustSet does).
	setTrust := func(trusted bool) {
		if trusted {
			e.trust.trust(e.ws)
		} else {
			e.trust.untrust(e.ws)
		}
		app.WorkspaceTrustChanged()
	}
	// The workspace's trust (the stub answers from memory: the key reads
	// it at every call).
	setTrust(false)
	cur = check("workspace untrusted")
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	e.run(e.c, sid, "untrusted now")
	cur = check("a turn in the untrusted workspace")
	setTrust(true)
	cur = check("workspace trusted again")
	_ = cur
}

func (t *trustStub) untrust(path string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.paths, filepath.Clean(path))
}
