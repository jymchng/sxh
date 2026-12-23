package agents_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

func effortTaskCall(id, description, typ string, effort any) fake.ToolCall {
	m := map[string]any{"description": description, "prompt": "EFFORT " + description, "run_in_background": false}
	if typ != "" {
		m["subagent_type"] = typ
	}
	if effort != nil {
		m["effort"] = effort
	}
	args, _ := json.Marshal(m)
	return fake.ToolCall{ID: id, Name: "Agent", Args: args}
}

// AGENT-19: a subagent's effort is the task call's `effort`, else its
// definition's `effort` frontmatter, else agents.subagent_effort, else
// the parent's; an unknown level in the call is refused. The effective
// level reaches shell commands as SXH_EFFORT.
func TestSubagentEffortPrecedence(t *testing.T) {
	h := start(t, func(c *config.Config) { c.Agents.SubagentEffort = "high" })
	def := "---\nname: lowbot\ndescription: a frugal helper\neffort: low\n---\nBe brief.\n"
	if err := os.WriteFile(filepath.Join(h.userDir, "lowbot.md"), []byte(def), 0o644); err != nil {
		t.Fatal(err)
	}
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^go$", Steps: []fake.ScriptStep{
			calls(effortTaskCall("c1", "by definition", "lowbot", nil)),
			calls(effortTaskCall("c2", "by call", "", "max")),
			calls(effortTaskCall("c3", "by config", "", nil)),
			calls(effortTaskCall("c4", "bad level", "", "turbo")),
			text("done"),
		}},
		{Name: "child", Match: "^EFFORT", Then: "repeat_last", Steps: []fake.ScriptStep{text("ok")}},
	}})
	sid := h.headlessSession("p", "controller")
	tid := h.submit(sid, "go")
	h.waitTurn(sid, tid, "COMPLETED")

	want := map[string]string{"by definition": "low", "by call": "max", "by config": "high"}
	kids := h.children(sid)
	if len(kids) != 3 {
		t.Fatalf("children = %d, want 3 (the bad level must not spawn)", len(kids))
	}
	for _, id := range kids {
		s, err := h.c.SessionGet(h.ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if got := s.Config["effort"]; got != want[s.Name] {
			t.Errorf("%s: effort %q, want %q", s.Name, got, want[s.Name])
		}
	}
	reqs := h.d.Fake().RequestsFor("parent")
	if got := lastToolResult(reqs[len(reqs)-1]); !strings.HasPrefix(got, "<tool_use_error>InputValidationError: ") || !strings.Contains(got, `"effort"`) {
		t.Fatalf("bad level result: %q", got)
	}
	started := h.events(sid, "subagent.started")
	if len(started) != 3 || payload(started[1])["effort"] != "max" {
		t.Fatalf("subagent.started effort: %v", started)
	}

	// SXH_EFFORT in a command of a child.
	var low string
	for _, id := range kids {
		if s, _ := h.c.SessionGet(h.ctx, id); s.Name == "by definition" {
			low = id
		}
	}
	if _, err := h.c.SessionAttach(h.ctx, low, "controller"); err != nil {
		t.Fatal(err)
	}
	p, err := h.c.ProcessStart(h.ctx, low, `echo "effort=$SXH_EFFORT"`, client.ProcessStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var out string
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) && !strings.Contains(out, "effort=") {
		if l, err := h.c.ProcessLogs(h.ctx, p.ID, client.ProcessLogsOptions{}); err == nil {
			out = l.Chunk
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !strings.Contains(out, "effort=low") {
		t.Fatalf("process output %q", out)
	}
}

// AGENT-19: a fork runs at the caller's effort, as Claude Code 2.1.337
// (HBr skips the subagent default for a fork): neither the call's
// `effort` nor agents.subagent_effort applies to it.
func TestForkRunsAtTheCallersEffort(t *testing.T) {
	h := start(t, func(c *config.Config) { c.Agents.SubagentEffort = "high" })
	args, _ := json.Marshal(map[string]any{"description": "fork job", "prompt": "FORKEFFORT go", "subagent_type": "fork", "effort": "max"})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^fork it$", Steps: []fake.ScriptStep{
			calls(fake.ToolCall{ID: "f1", Name: "Agent", Args: args}), text("forked"),
		}},
		{Name: "child", Match: "FORKEFFORT go$", Steps: []fake.ScriptStep{text("fork report")}},
		{Name: "notice", Match: "<summary>Agent \"", Then: "repeat_last", Steps: []fake.ScriptStep{text("noted")}},
	}})
	sid := h.session("p", "controller")
	low := "low"
	if _, err := h.c.SessionConfigure(h.ctx, sid, client.ConfigureOptions{Effort: &low}); err != nil {
		t.Fatal(err)
	}
	h.waitTurn(sid, h.submit(sid, "fork it"), "COMPLETED")
	kids := h.children(sid)
	if len(kids) != 1 {
		t.Fatalf("children = %d", len(kids))
	}
	s, err := h.c.SessionGet(h.ctx, kids[0])
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Config["effort"]; got != "low" {
		t.Fatalf("fork effort %q, want the caller's low", got)
	}
	if started := h.events(sid, "subagent.started"); len(started) != 1 || payload(started[0])["effort"] != "low" {
		t.Fatalf("subagent.started %v", started)
	}
}
