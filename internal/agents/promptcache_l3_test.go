package agents_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/settings"
)

// A subagent's requests cache as the main conversation's (Claude Code
// 2.1.337, captured c6): identity line and rest as two cached system
// blocks, caching on; its lifetime is the definition's
// experimental.cacheTtl, while the parent keeps five minutes.
func TestSubagentPromptCache(t *testing.T) {
	h := start(t)
	if err := os.MkdirAll(h.userDir, 0o755); err != nil {
		t.Fatal(err)
	}
	def := "---\nname: cached\ndescription: Cached.\nexperimental:\n  cacheTtl: 1h\n---\nCACHED AGENT PROMPT\n"
	if err := os.WriteFile(filepath.Join(h.userDir, "cached.md"), []byte(def), 0o644); err != nil {
		t.Fatal(err)
	}
	sid := h.session("p", "controller")
	args, _ := json.Marshal(map[string]any{"description": "go", "prompt": "CHILD", "subagent_type": "cached", "run_in_background": false})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^spawn$", Steps: []fake.ScriptStep{calls(fake.ToolCall{ID: "c1", Name: "Agent", Args: args}), text("done")}},
		{Name: "child", Match: "^CHILD$", Steps: []fake.ScriptStep{text("ok")}},
	}})
	h.waitTurn(sid, h.submit(sid, "spawn"), "COMPLETED")
	h.eventually("child request", func() bool { return len(h.d.Fake().RequestsFor("child")) > 0 })
	child := h.d.Fake().RequestsFor("child")
	if len(child) == 0 {
		t.Fatal("no child request")
	}
	c := child[0]
	// The identity line, the newline between (never sent) and the rest:
	// the second block sent starts with the agent's prompt, without a
	// newline (Claude Code 2.1.351; providers.SubagentBlocks).
	if !strings.Contains(c.System, "CACHED AGENT PROMPT") || len(c.SystemBlocks) != 3 || c.SystemBlocks[0].Kind != providers.SystemIdentity || c.SystemBlocks[1].Kind != providers.SystemGap || !strings.HasPrefix(c.SystemBlocks[2].Text, "CACHED AGENT PROMPT") || providers.JoinSystem(c.SystemBlocks) != c.System {
		t.Fatalf("child system blocks %+v", c.SystemBlocks)
	}
	// A subagent shares its parent's prompt cache key (CACHE-14).
	if c.Cache != (providers.PromptCache{On: true, TTL: providers.CacheTTL1h, Key: sid}) {
		t.Fatalf("child cache %+v", c.Cache)
	}
	if p := h.req("parent", 0).Cache; p != (providers.PromptCache{On: true, TTL: providers.CacheTTL5m, Key: sid}) {
		t.Fatalf("parent cache %+v", p)
	}
}

// subagentPromptCacheTtl: the setting gives the lifetime of subagents'
// requests and wins over the definition's experimental.cacheTtl; the
// main conversation keeps its own (Claude Code's setting of that name).
func TestSubagentPromptCacheTtlSetting(t *testing.T) {
	file := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(file, []byte(`{"subagentPromptCacheTtl":"1h"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(settings.EnvUserFile, file)
	h := start(t)
	if err := os.MkdirAll(h.userDir, 0o755); err != nil {
		t.Fatal(err)
	}
	def := "---\nname: brief\ndescription: Brief.\nexperimental:\n  cacheTtl: 5m\n---\nBRIEF AGENT PROMPT\n"
	if err := os.WriteFile(filepath.Join(h.userDir, "brief.md"), []byte(def), 0o644); err != nil {
		t.Fatal(err)
	}
	sid := h.session("p", "controller")
	args, _ := json.Marshal(map[string]any{"description": "go", "prompt": "CHILD", "subagent_type": "brief", "run_in_background": false})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^spawn$", Steps: []fake.ScriptStep{calls(fake.ToolCall{ID: "c1", Name: "Agent", Args: args}), text("done")}},
		{Name: "child", Match: "^CHILD$", Steps: []fake.ScriptStep{text("ok")}},
	}})
	h.waitTurn(sid, h.submit(sid, "spawn"), "COMPLETED")
	h.eventually("child request", func() bool { return len(h.d.Fake().RequestsFor("child")) > 0 })
	if c := h.d.Fake().RequestsFor("child")[0].Cache; c != (providers.PromptCache{On: true, TTL: providers.CacheTTL1h, Key: sid}) {
		t.Fatalf("child cache %+v, want the setting's 1h", c)
	}
	if p := h.req("parent", 0).Cache; p != (providers.PromptCache{On: true, TTL: providers.CacheTTL5m, Key: sid}) {
		t.Fatalf("parent cache %+v", p)
	}
}
