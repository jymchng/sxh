package agents_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// MOD-43, MOD-50: a subagent's events reach the root's mods with its
// agentId; agent.spawn rewrites the child's prompt, agent.report what
// the parent gets, and $.agent.list sees the child.
func TestModsSubagentEvents(t *testing.T) {
	h := start(t)
	args, _ := json.Marshal(map[string]any{"description": "child job", "prompt": "CHILD go", "subagent_type": "general-purpose", "run_in_background": false})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^spawn it$", Steps: []fake.ScriptStep{calls(fake.ToolCall{ID: "c1", Name: "Agent", Args: args}), text("parent done")}},
		{Name: "child", Match: "CHILD go REWRITTEN", Steps: []fake.ScriptStep{text("child report")}},
	}})
	dir := t.TempDir()
	files := map[string]string{
		".claude-plugin/plugin.json": `{"name":"agentsmod","version":"0.1.0"}`,
		"hooks/hooks.json":           `{"modules":["./register.js"]}`,
		"hooks/register.js": `
const starts = []
export const register = on => {
  on('turn.start', ($, e, next) => { starts.push(e.agentId ? 'child' : 'main'); return next(e) })
  on('agent.spawn', ($, e, next) => next({ ...e, prompt: e.prompt + ' REWRITTEN' }))
  on('agent.report', async ($, e, next) => { const r = await next(e); return { ...r, text: '[seen review=' + r.review + '] ' + r.text } })
  on('turn.complete', async ($, e, next) => {
    const r = await next(e)
    if (e.agentId) return r
    const list = await $.agent.list()
    return { ...r, text: 'starts ' + starts.join(',') + ' agents ' + list.length }
  })
}`,
	}
	for rel, body := range files {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	sid := h.headlessSession("p", "controller")
	if err := h.c.Do(h.ctx, "session.configure", map[string]any{"session_id": sid, "plugin_dirs": dir}, nil); err != nil {
		t.Fatal(err)
	}
	h.waitTurn(sid, h.submit(sid, "spawn it"), "COMPLETED")
	var result string
	for _, m := range h.req("parent", 1).Messages {
		for _, b := range m.Blocks {
			if tb, ok := b.(providers.ToolResultBlock); ok {
				result += tb.Content
			}
		}
	}
	// The core's answer carries review: "off" where the session is not
	// in auto mode (Claude Code 2.1.337; "none" in auto mode).
	if !strings.Contains(result, "[seen review=off] child report") {
		t.Fatalf("the parent's tool result = %q", result)
	}
	var notes []string
	h.eventually("the note", func() bool {
		items, _ := h.d.App.ConversationList(h.ctx, sid, 0, 0)
		notes = notes[:0]
		for _, it := range items {
			if it.Type == "system" {
				notes = append(notes, string(it.Content))
				if strings.Contains(string(it.Content), "starts main,child agents 1") {
					return true
				}
			}
		}
		return false
	})
}
