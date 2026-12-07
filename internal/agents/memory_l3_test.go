package agents_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/sxhhome"
)

// MEM-07: a subagent gets the same instruction bundle and memory index as
// its parent (no omitClaudeMd-style skip); a definition with `memory:`
// adds an agent memory scope shared by every run of that agent type.
func TestChildrenShareInstructionsAndAgentMemoryScope(t *testing.T) {
	h := start(t)
	if err := os.WriteFile(filepath.Join(h.ws, "AGENTS.md"), []byte("Project rule: PROJECT-RULE-XYZ\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	def := "---\nname: scribe\ndescription: Takes notes\nmemory: project\n---\nYou take notes.\n"
	if err := os.WriteFile(filepath.Join(h.userDir, "scribe.md"), []byte(def), 0o644); err != nil {
		t.Fatal(err)
	}
	task := func(id, typ, prompt string) fake.ToolCall {
		args, _ := json.Marshal(map[string]any{"description": typ + " run", "prompt": prompt, "subagent_type": typ, "run_in_background": false})
		return fake.ToolCall{ID: id, Name: "Agent", Args: args}
	}
	// Claude Code's place: projects/<slug>/agent-memory/<agent>/ (STORE-14),
	// written with Write as Claude Code's memory is.
	repo, _ := filepath.EvalSymlinks(h.ws)
	agentDir := filepath.Join(h.d.Dir, "projects", sxhhome.ProjectSlug(repo), "agent-memory", "scribe")
	write, _ := json.Marshal(map[string]any{"file_path": filepath.Join(agentDir, "MEMORY.md"), "content": "- [Notes](notes.md) — AGENT-FACT-42\n"})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^go$", Steps: []fake.ScriptStep{
			calls(task("t1", "general-purpose", "PLAIN-KID")), calls(task("t2", "scribe", "SCRIBE-KID")), text("done"),
		}},
		{Name: "plain", Match: "^PLAIN-KID$", Steps: []fake.ScriptStep{text("plain done")}},
		{Name: "scribe", Match: "^SCRIBE-KID$", Steps: []fake.ScriptStep{
			calls(fake.ToolCall{ID: "w1", Name: "Write", Args: write}), text("noted"),
		}},
	}})
	p := h.session("root", "controller")
	h.waitTurn(p, h.submit(p, "go"), "COMPLETED")

	parentSys := h.d.Fake().RequestsFor("parent")[0].System
	plainSys := h.d.Fake().RequestsFor("plain")[0].System
	scribeReqs := h.d.Fake().RequestsFor("scribe")
	for name, sys := range map[string]string{"parent": parentSys, "plain child": plainSys, "scribe child": scribeReqs[0].System} {
		if !strings.Contains(sys, "PROJECT-RULE-XYZ") {
			t.Errorf("%s system prompt lacks the project instructions", name)
		}
		if !strings.Contains(sys, "You have a persistent file-based memory at `") {
			t.Errorf("%s system prompt lacks the memory guidance", name)
		}
	}
	if strings.Contains(parentSys, "Persistent agent memory") || strings.Contains(plainSys, "Persistent agent memory") {
		t.Fatal("agent memory guidance outside an agent with memory:")
	}
	if !strings.Contains(scribeReqs[0].System, "agent type `scribe`") || !strings.Contains(scribeReqs[0].System, agentDir+"/") {
		t.Fatalf("scribe lacks its agent scope:\n%s", scribeReqs[0].System)
	}
	if got := toolResultText(scribeReqs[1].Messages[len(scribeReqs[1].Messages)-1]); strings.Contains(strings.ToLower(got), "error") {
		t.Fatalf("memory write in the agent scope: %q", got)
	}
	if _, err := os.Stat(filepath.Join(agentDir, "MEMORY.md")); err != nil {
		t.Fatalf("agent memory file not under <data_dir>/projects/<slug>/agent-memory/scribe/: %v", err)
	}

	// A later run of the same agent type sees what an earlier run saved.
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "again", Match: "^again$", Steps: []fake.ScriptStep{calls(task("t3", "scribe", "SCRIBE-2")), text("ok")}},
		{Name: "scribe2", Match: "^SCRIBE-2$", Steps: []fake.ScriptStep{text("ok")}},
	}})
	h.waitTurn(p, h.submit(p, "again"), "COMPLETED")
	if sys := h.d.Fake().RequestsFor("scribe2")[0].System; !strings.Contains(sys, "AGENT-FACT-42") {
		t.Fatalf("second scribe run does not see the agent scope's files:\n%s", sys)
	}
	// The definition lists its memory mode.
	var defs struct {
		Definitions []map[string]any `json:"definitions"`
	}
	if err := h.c.Do(h.ctx, "agent.definitions.list", map[string]any{"session_id": p}, &defs); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, d := range defs.Definitions {
		if d["name"] == "scribe" && d["memory"] == "project" && d["warnings"] == nil {
			found = true
		}
	}
	if !found {
		t.Fatalf("definitions %+v", defs.Definitions)
	}
}
