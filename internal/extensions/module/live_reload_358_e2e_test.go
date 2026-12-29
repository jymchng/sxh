package extmodule_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// Claude Code 2.1.358 (live in a terminal, cases sk12 to sk14): while a
// session runs, a skill whose description changes is listed again with
// the skills that joined; one whose body alone changes is not; a name
// the model gets wrong is answered with the nearest one.
func TestLiveReloadListsChangedLinesAndSuggests(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, map[string]string{
		".sxh/skills/one/SKILL.md": "---\ndescription: First description of one\n---\nONE BODY v1\n",
		"~/skills/utwo/SKILL.md":   "---\ndescription: User two\n---\nUTWO\n",
	}, nil)
	ctx := context.Background()
	if _, err := e.c.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
		t.Fatal(err)
	}
	sid := e.session(e.c, "admin")
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "near", Match: "^near$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{skillCall("n1", "two", ""), skillCall("n2", "ONE", ""), skillCall("n3", "o", ""), skillCall("n4", "xyz", "")}},
			{Text: []string{"done"}},
		}},
		{Name: "any", Match: ".*", Steps: []fake.ScriptStep{{Text: []string{"ok"}}}},
	}})
	// later are the system messages after the first one of the last
	// request: what was sent since the session's first listing.
	later := func(input string) string {
		t.Helper()
		if tr := e.run(e.c, sid, input); tr.Status != "COMPLETED" {
			t.Fatalf("turn = %+v", tr)
		}
		reqs := e.d.Fake().Requests()
		var out []string
		for _, m := range reqs[len(reqs)-1].Messages {
			if m.Role == providers.RoleSystem && strings.Contains(m.Text(), "The following skills are available") {
				out = append(out, m.Text())
			}
		}
		if len(out) == 0 {
			t.Fatalf("no listing after %q", input)
		}
		if !strings.Contains(out[0], "- one: First description of one") {
			t.Fatalf("the first listing: %s", out[0])
		}
		return strings.Join(out[1:], "\n==\n")
	}
	if got := later("first"); got != "" {
		t.Fatalf("a second listing at the start: %s", got)
	}
	e.write(".sxh/skills/one/SKILL.md", "---\ndescription: First description of one\n---\nONE BODY v2\n")
	waitFor(t, "the body's change to be read", func() bool {
		r, err := e.c.CommandsRender(ctx, sid, "one", "")
		return err == nil && strings.Contains(r.Prompt, "ONE BODY v2")
	})
	if got := later("second"); got != "" {
		t.Fatalf("a body change was listed: %s", got)
	}
	e.write(".sxh/skills/one/SKILL.md", "---\ndescription: Changed description of one\n---\nONE BODY v3\n")
	e.write(".sxh/skills/two2/SKILL.md", "---\ndescription: Made later\n---\nTWO\n")
	waitFor(t, "the changed description", func() bool {
		return skillMap(t, e, sid)["one"].Description == "Changed description of one" && skillMap(t, e, sid)["two2"].Name != ""
	})
	want := "The following skills are available for use with the Skill tool:\n\n- one: Changed description of one\n- two2: Made later"
	if got := later("third"); got != want {
		t.Fatalf("after the change:\n%s\nwant:\n%s", got, want)
	}
	if got := later("fourth"); got != want {
		t.Fatalf("listed twice:\n%s", got)
	}

	if tr := e.run(e.c, sid, "near"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	reqs := e.d.Fake().RequestsFor("near")
	txt := strings.NewReplacer(`\u003c`, "<", `\u003e`, ">").Replace(reqText(reqs[len(reqs)-1]))
	for _, w := range []string{
		"<tool_use_error>Unknown skill: two. Did you mean utwo?</tool_use_error>", // as near as two2, and listed first
		"<tool_use_error>Unknown skill: ONE</tool_use_error>",
		"<tool_use_error>Unknown skill: o. Did you mean one?</tool_use_error>",
		"<tool_use_error>Unknown skill: xyz</tool_use_error>",
	} {
		if !strings.Contains(txt, w) {
			t.Fatalf("lacks %q:\n%s", w, txt)
		}
	}
}

// A Skill call that loads a custom command says so in its result
// (`skill_command`), a skill's does not: Claude Code 2.1.358 shows the
// first as `Skill(/latecmd)` (live, case sk12).
func TestSkillResultMarksACommand(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, map[string]string{
		"~/skills/utwo/SKILL.md": "---\ndescription: User two\n---\nUTWO\n",
		"~/commands/latecmd.md":  "---\ndescription: A command\n---\nLATE\n",
	}, nil)
	sid := e.session(e.c, "admin")
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{Name: "calls", Match: "^calls$", Steps: []fake.ScriptStep{
		{ToolCalls: []fake.ToolCall{skillCall("k1", "latecmd", ""), skillCall("k2", "utwo", "")}},
		{Text: []string{"done"}},
	}}}})
	if tr := e.run(e.c, sid, "calls"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	items, err := e.c.ConversationHistory(context.Background(), sid)
	if err != nil {
		t.Fatal(err)
	}
	marked := map[string]bool{}
	seen := 0
	for _, it := range items {
		var c struct {
			CallID  string `json:"call_id"`
			Output  any    `json:"output"`
			Command bool   `json:"skill_command"`
		}
		if it.Type != "tool_result" || json.Unmarshal(it.Content, &c) != nil {
			continue
		}
		seen++
		marked[c.CallID] = c.Command
	}
	if seen != 2 || !marked["k1"] || marked["k2"] {
		t.Fatalf("results %d, marks %v", seen, marked)
	}
}
