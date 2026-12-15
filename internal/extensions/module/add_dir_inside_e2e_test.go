package extmodule_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// jsonText is s as it reads inside a JSON string.
func jsonText(s string) string {
	b, _ := json.Marshal(s)
	return strings.Trim(string(b), `"`)
}

// TestAddDirInsideLoadsSkillsCommandsAgents (CMD-114, CMD-115): as in
// Claude Code 2.1.341, /add-dir of a folder inside the working directory
// loads its skills, commands and agents for the session (a second time
// reports them already included), and so does an additional directory
// outside it. The next request lists only the new skills and commands,
// and the new agent types ("Tools: All tools" for a file's agent without
// tools); the "/" menu (commands.list) and the agent types have them.
// Safe mode and a session without the project setting source load
// nothing.
func TestAddDirInsideLoadsSkillsCommandsAgents(t *testing.T) {
	t.Parallel()
	other := t.TempDir()
	for p, body := range map[string]string{
		".claude/commands/othercmd.md": "---\ndescription: Other command.\n---\nOTHER-CMD\n",
		".claude/agents/otheragent.md": "---\nname: otheragent\ndescription: Other agent.\n---\nYou are other.\n",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(other, p)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(other, p), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	e := fullEnv(t, map[string]string{
		".claude/skills/top/SKILL.md":          "---\ndescription: Top.\n---\nTOP-BODY\n",
		".claude/commands/topcmd.md":           "---\ndescription: Top command.\n---\nTOP-CMD\n",
		"sub/.claude/skills/subskill/SKILL.md": "---\ndescription: Sub skill.\n---\nSUB-BODY\n",
		"sub/.claude/commands/subcmd.md":       "---\ndescription: Sub command.\n---\nSUB-CMD\n",
		"sub/.claude/agents/subagent.md":       "---\nname: subagent\ndescription: Sub agent.\n---\nYou are sub.\n",
	}, nil)
	ctx := context.Background()
	if _, err := e.c.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "first", Match: "^first$", Steps: []fake.ScriptStep{{Text: []string{"one"}}}},
		{Name: "second", Match: "^second$", Steps: []fake.ScriptStep{{Text: []string{"two"}}}},
		{Name: "third", Match: "^third$", Steps: []fake.ScriptStep{{Text: []string{"three"}}}},
	}})
	sid := e.session(e.c, "admin")
	if tr := e.run(e.c, sid, "first"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	first := reqText(e.d.Fake().RequestsFor("first")[0])
	// The project's commands are listed with its skills, before the
	// bundled ones.
	if !strings.Contains(first, jsonText("- top: Top.\n- topcmd: Top command.\n")) {
		t.Fatalf("the first listing: %.1500s", first[strings.Index(first, "The following skills"):])
	}
	if strings.Contains(first, "Sub skill.") || strings.Contains(first, "Sub agent.") {
		t.Fatal("the sub folder loaded before /add-dir")
	}

	sub := filepath.Join(e.ws, "sub")
	var r client.WorkspaceRoots
	if err := e.c.Do(ctx, "session.add_dir", map[string]any{"session_id": sid, "path": sub, "check": true}, &r); err != nil || r.Added != "" || r.Inside != "" {
		t.Fatalf("check of an inside folder: %+v %v", r, err)
	}
	got, err := e.c.SessionAddDir(ctx, sid, sub)
	if err != nil || got.Inside != sub || !slices.Equal(got.Loads, []string{"skills", "agents"}) || got.Included || got.Added != "" {
		t.Fatalf("add_dir sub: %+v %v", got, err)
	}
	again, err := e.c.SessionAddDir(ctx, sid, sub+"/")
	if err != nil || again.Inside != sub || !again.Included {
		t.Fatalf("add_dir sub again: %+v %v", again, err)
	}

	cmds, err := e.c.CommandsList(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]string{}
	for _, c := range cmds.Commands {
		names[c.Name] = c.Description
	}
	if names["subskill"] != "Sub skill." || names["subcmd"] != "Sub command." {
		t.Fatalf("the menu after /add-dir: %v", names)
	}
	defs, err := e.c.AgentDefinitions(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(defs.Definitions, func(d client.AgentDefinition) bool { return d.Name == "subagent" }) {
		t.Fatalf("agent types after /add-dir: %+v", defs.Definitions)
	}

	if tr := e.run(e.c, sid, "second"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	second := reqText(e.d.Fake().RequestsFor("second")[0])
	for _, want := range []string{
		"New agent types are now available for the Agent tool:\n- subagent: Sub agent. (Tools: All tools)",
		"The following skills are available for use with the Skill tool:\n\n- subskill: Sub skill.\n- subcmd: Sub command.",
	} {
		if !strings.Contains(second, jsonText(want)) {
			t.Fatalf("the second request lacks %q", want)
		}
	}
	if n := strings.Count(second, jsonText("- top: Top.")); n != 1 {
		t.Fatalf("the update repeats the listing: %d", n)
	}
	// OWN-069: the counts are durable events of the turn, agent types
	// first, between its prompt and its answer: a client draws
	// "⎿  1 agent type available" / "⎿  2 skills available" right under
	// the prompt, on resume too.
	page, err := e.c.EventsReplay(ctx, sid, 0, 1000, "message.created", "agents.announced", "skills.announced")
	if err != nil {
		t.Fatal(err)
	}
	var turn string
	var order []string
	for _, ev := range page.Events {
		var p struct {
			Type   string `json:"type"`
			TurnID string `json:"turn_id"`
			Count  int    `json:"count"`
		}
		if err := client.DecodePayload(ev, &p); err != nil {
			t.Fatal(err)
		}
		switch {
		case ev.Type != "message.created":
			turn = p.TurnID
			order = append(order, fmt.Sprintf("%s %d", ev.Type, p.Count))
		case p.Type == "user_message" || p.Type == "assistant_message":
			order = append(order, p.TurnID+" "+p.Type)
		}
	}
	if got := strings.Join(order, ", "); turn == "" || !strings.Contains(got, turn+" user_message, agents.announced 1, skills.announced 2, "+turn+" assistant_message") {
		t.Fatalf("the announcements' place: %s", got)
	}

	// An additional directory outside brings its commands and agents too.
	if _, err := e.c.SessionAddDir(ctx, sid, other); err != nil {
		t.Fatal(err)
	}
	if tr := e.run(e.c, sid, "third"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	third := reqText(e.d.Fake().RequestsFor("third")[0])
	// Only the added directory: the environment is not sent again.
	if env := jsonText("# Environment update\n - Additional working directories added:\n  - "+other) + `"`; !strings.Contains(third, env) {
		t.Fatalf("the third request lacks the environment update %s", env)
	}
	for _, want := range []string{
		"New agent types are now available for the Agent tool:\n- otheragent: Other agent. (Tools: All tools)",
		"The following skills are available for use with the Skill tool:\n\n- othercmd: Other command.",
	} {
		if !strings.Contains(third, jsonText(want)) {
			t.Fatalf("the third request lacks %q", want)
		}
	}

	// Safe mode, and a session without the project setting source:
	// nothing loads.
	for _, cfg := range []map[string]any{{"reduced_mode": "safe"}, {"setting_sources": "user"}} {
		s2 := e.session(e.c, "admin")
		cfg["session_id"] = s2
		if err := e.c.Do(ctx, "session.configure", cfg, nil); err != nil {
			t.Fatal(err)
		}
		got, err := e.c.SessionAddDir(ctx, s2, sub)
		if err != nil || got.Inside != sub || len(got.Loads) != 0 || got.Included {
			t.Fatalf("%v: %+v %v", cfg, got, err)
		}
	}
}
