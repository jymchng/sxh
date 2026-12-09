package extmodule_test

import (
	"context"
	"encoding/json"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/pkg/client"
)

// TestSkillVariables: a skill's "${CLAUDE_*}" variables, its named
// arguments and the "\$" escape are substituted as Claude Code 2.1.339
// does (EXT-04): the session id, the skill directory, the project
// directory; plugin variables stay as written outside a plugin. A
// command file gets the same, without a skill directory.
func TestSkillVariables(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{trusted: true, files: map[string]string{
		".claude/skills/vars/SKILL.md": "---\ndescription: Vars.\narguments: [who, what]\n---\nS=${CLAUDE_SESSION_ID} D=${CLAUDE_SKILL_DIR} P=${CLAUDE_PROJECT_DIR} R=${CLAUDE_PLUGIN_ROOT} W=$who X=$what E=\\$who\n",
		".claude/commands/cv.md":       "---\ndescription: Cv.\narguments: who\n---\nS=${CLAUDE_SESSION_ID} D=${CLAUDE_SKILL_DIR} P=${CLAUDE_PROJECT_DIR} W=$who\n",
	}})
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	r, err := e.c.CommandsRenderWith(ctx, sid, "vars", "ann", client.RenderOptions{Invocation: true})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(e.ws, ".claude", "skills", "vars")
	want := "S=" + sid + " D=" + dir + " P=" + e.ws + " R=${CLAUDE_PLUGIN_ROOT} W=ann X= E=$who\n"
	if !strings.HasSuffix(r.Prompt, "\n\n"+want) {
		t.Fatalf("skill prompt = %q, want suffix %q", r.Prompt, want)
	}
	r, err = e.c.CommandsRenderWith(ctx, sid, "cv", "bob", client.RenderOptions{Invocation: true})
	if err != nil {
		t.Fatal(err)
	}
	if want := "S=" + sid + " D=${CLAUDE_SKILL_DIR} P=" + e.ws + " W=bob\n"; r.Prompt != want {
		t.Fatalf("command prompt = %q, want %q", r.Prompt, want)
	}
}

// TestSkillTurnModelAndTools: what a skill's frontmatter sets for the
// turn that runs it, as Claude Code 2.1.339 does (captured from `claude
// -p /skill`: the request's model is the skill's): the model of the
// turn's requests, allowed-tools allowed without a prompt and
// disallowed-tools denied while the turn runs. The same holds once the
// model loads the skill with the Skill tool, and ends with the turn
// (EXT-04; owner decision 2026-12-09, question 7).
func TestSkillTurnModelAndTools(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, map[string]string{
		"~/skills/mdl/SKILL.md":   "---\ndescription: Model.\nmodel: skill-model-9\nallowed-tools: Bash(touch:*)\ndisallowed-tools: Read\n---\nMDL-BODY\n",
		"~/skills/plain/SKILL.md": "---\ndescription: Plain.\n---\nPLAIN-BODY\n",
		"notes.txt":               "hello\n",
	}, nil)
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	made := func(n string) bool {
		_, err := os.Stat(filepath.Join(e.ws, n))
		return err == nil
	}
	touch := func(id, n string) fake.ToolCall {
		args, _ := json.Marshal(map[string]any{"command": "touch " + n})
		return fake.ToolCall{ID: id, Name: "Bash", Args: args}
	}
	read := fake.ToolCall{ID: "r1", Name: "Read", Args: json.RawMessage(`{"file_path":"` + filepath.Join(e.ws, "notes.txt") + `"}`)}
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		// The user runs /mdl: the model touches a file and reads one.
		{Name: "user", Match: "MDL-BODY", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{touch("t1", "by-user-skill"), read}},
			{Text: []string{"done"}},
		}},
		// The model loads mdl, then does the same.
		{Name: "model", Match: "^load it$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{skillCall("s1", "mdl", "")}},
			{ToolCalls: []fake.ToolCall{touch("t2", "by-model-skill"), read}},
			{Text: []string{"done"}},
		}},
		// A later plain turn: the session's model and rules again.
		{Name: "later", Match: "^later$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{read}},
			{Text: []string{"done"}},
		}},
	}})

	tr := e.invoke(sid, "mdl", "", client.SubmitOptions{})
	if got := e.waitTurn(sid, tr.ID); got.Status != "COMPLETED" || !made("by-user-skill") {
		t.Fatalf("/mdl turn = %+v (touched %v)", got, made("by-user-skill"))
	}
	reqs := e.d.Fake().RequestsFor("user")
	if len(reqs) != 2 || reqs[0].Model != "skill-model-9" || reqs[1].Model != "skill-model-9" {
		t.Fatalf("/mdl requests: %d, models %q", len(reqs), reqs[0].Model)
	}
	if txt := reqText(reqs[1]); !strings.Contains(txt, "denied") || strings.Contains(txt, "hello") {
		t.Fatalf("Read was not denied by disallowed-tools: %.600s", txt[max(0, len(txt)-600):])
	}

	tr2, err := e.c.TurnSubmitWith(ctx, sid, "load it", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := e.waitTurn(sid, tr2.ID); got.Status != "COMPLETED" || !made("by-model-skill") {
		t.Fatalf("model-loaded turn = %+v (touched %v)", got, made("by-model-skill"))
	}
	reqs = e.d.Fake().RequestsFor("model")
	if len(reqs) != 3 || reqs[0].Model == "skill-model-9" || reqs[1].Model != "skill-model-9" || reqs[2].Model != "skill-model-9" {
		t.Fatalf("model-loaded requests: %d", len(reqs))
	}
	if txt := reqText(reqs[2]); !strings.Contains(txt, "denied") {
		t.Fatalf("Read was not denied after the Skill tool loaded the skill: %.600s", txt[max(0, len(txt)-600):])
	}

	tr3, err := e.c.TurnSubmitWith(ctx, sid, "later", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	e.waitTurn(sid, tr3.ID)
	reqs = e.d.Fake().RequestsFor("later")
	if len(reqs) != 2 || reqs[0].Model == "skill-model-9" {
		t.Fatalf("later requests: %d, model %q", len(reqs), reqs[0].Model)
	}
	if txt := reqText(reqs[1]); !strings.Contains(txt, "hello") {
		t.Fatalf("Read still denied after the skill's turn: %.600s", txt[max(0, len(txt)-600):])
	}
	if l, _ := e.c.PermissionList(ctx, client.ApprovalListOptions{SessionID: sid, State: "PENDING"}); len(l) != 0 {
		t.Fatalf("pending approvals: %+v", l)
	}
}
