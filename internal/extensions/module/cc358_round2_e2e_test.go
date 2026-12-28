package extmodule_test

import (
	"context"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// TestSkillNamesAndOrder358 follows Claude Code 2.1.358 (live, capture
// cc-2.1.358/extensions-runtime, cases sk1 to sk3): a skill is named by
// its folder and listed with its frontmatter name beside it; the user's
// skills come before the commands; the Skill tool finds a skill by
// either name and answers under the name it was given; an empty name,
// a plugin-less name and a command called again have their own texts;
// and what a command's prompt mentions with "@" is attached.
func TestSkillNamesAndOrder358(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, map[string]string{
		"~/skills/zeta/SKILL.md":             "---\ndescription: User zeta\n---\nZETA-BODY\n",
		"~/skills/Named/SKILL.md":            "---\nname: other-name\ndescription: Folder Named\n---\nNAMED-BODY\n",
		"~/skills/alpha/SKILL.md":            "---\nname: has space\ndescription: User alpha\n---\nALPHA-BODY\n",
		"~/commands/mmm.md":                  "---\ndescription: Command mmm\n---\nMMM $ARGUMENTS\n",
		"~/commands/Bcd.md":                  "---\ndescription: Command Bcd\n---\nBCD see @note.txt\n",
		"~/plugins/plug/plugin.json":         `{"name":"plug"}`,
		"~/plugins/plug/skills/psk/SKILL.md": "---\ndescription: Plugin skill\n---\nPSK-BODY data=${CLAUDE_PLUGIN_DATA}\n",
	}, nil)
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	if _, err := e.c.PluginEnable(ctx, client.PluginEnableOptions{SessionID: sid, Name: "plug", Scope: "user"}); err != nil {
		t.Fatal(err)
	}
	e.write("note.txt", "NOTE-CONTENT\n")
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "names", Match: "^names$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{skillCall("n1", "other-name", "")}},
			{ToolCalls: []fake.ToolCall{skillCall("n2", "Named", "")}},
			{ToolCalls: []fake.ToolCall{skillCall("n3", "has space", "")}},
			{ToolCalls: []fake.ToolCall{skillCall("n4", "", "")}},
			{ToolCalls: []fake.ToolCall{skillCall("n5", "psk", "")}},
			{ToolCalls: []fake.ToolCall{skillCall("n6", "plug:psk", "")}},
			{Text: []string{"done"}},
		}},
		{Name: "again", Match: "^again$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{skillCall("a1", "mmm", "one")}},
			{ToolCalls: []fake.ToolCall{skillCall("a2", "mmm", "two")}},
			{ToolCalls: []fake.ToolCall{skillCall("a3", "mmm", "two")}},
			{Text: []string{"done"}},
		}},
		{Name: "typed", Match: "Bcd", Steps: []fake.ScriptStep{{Text: []string{"ok"}}}},
	}})
	for _, p := range []string{"names", "again"} {
		if tr := e.run(e.c, sid, p); tr.Status != "COMPLETED" {
			t.Fatalf("turn %s = %+v", p, tr)
		}
	}

	// The listing: the user's skills by folder without regard to case,
	// then the commands, then the plugin's skill.
	reqs := e.d.Fake().RequestsFor("names")
	first := reqText(reqs[0])
	at := func(s string) int {
		i := strings.Index(first, s)
		if i < 0 {
			t.Fatalf("the first request lacks %q", s)
		}
		return i
	}
	order := []int{at(`- alpha: User alpha\n`), at(`- Named (other-name): Folder Named\n`), at(`- zeta: User zeta\n`),
		at(`- Bcd: Command Bcd\n`), at(`- mmm: Command mmm\n`), at(`- plug:psk: Plugin skill\n`)}
	for i := 1; i < len(order); i++ {
		if order[i-1] >= order[i] {
			t.Errorf("listing order: entry %d comes after entry %d", i-1, i)
		}
	}

	// The Skill tool's answers, call by call.
	results := map[string]string{}
	follow := map[string]string{}
	last := reqs[len(reqs)-1]
	for _, m := range last.Messages {
		for i, b := range m.Blocks {
			if tr, ok := b.(providers.ToolResultBlock); ok {
				results[tr.CallID] = tr.Content
				if i+1 < len(m.Blocks) {
					if tb, ok := m.Blocks[i+1].(providers.TextBlock); ok {
						follow[tr.CallID] = tb.Text
					}
				}
			}
		}
	}
	for id, want := range map[string]string{
		"n1": "Launching skill: other-name",
		"n2": "Launching skill: Named",
		"n3": "Launching skill: has space",
		"n4": "<tool_use_error>Invalid skill format: </tool_use_error>",
		"n5": "<tool_use_error>Unknown skill: psk. Did you mean plug:psk? Invoke it by that full name.</tool_use_error>",
		"n6": "Launching skill: plug:psk",
	} {
		if results[id] != want {
			t.Errorf("%s: %q, want %q", id, results[id], want)
		}
	}
	if !strings.Contains(follow["n1"], "NAMED-BODY") || follow["n2"] != "Skill /Named is already loaded above; instructions unchanged." || !strings.Contains(follow["n3"], "ALPHA-BODY") {
		t.Errorf("follow-ups: %q / %q / %q", follow["n1"], follow["n2"], follow["n3"])
	}
	// A plugin of no marketplace keeps its data under "<name>-inline".
	if !strings.Contains(follow["n6"], "/plugins/data/plug-inline\n") {
		t.Errorf("plugin data folder: %q", follow["n6"])
	}

	// A command called again: the note with other arguments, the short
	// line with the same ones.
	reqs = e.d.Fake().RequestsFor("again")
	follow = map[string]string{}
	for _, m := range reqs[len(reqs)-1].Messages {
		for i, b := range m.Blocks {
			if tr, ok := b.(providers.ToolResultBlock); ok && i+1 < len(m.Blocks) {
				if tb, ok := m.Blocks[i+1].(providers.TextBlock); ok {
					follow[tr.CallID] = tb.Text
				}
			}
		}
	}
	if follow["a1"] != "MMM one\n" ||
		follow["a2"] != "(Re-invocation of /mmm \u2014 the skill instructions were previously loaded; the arguments or dynamic output below are new.)\n\nMMM two\n" ||
		follow["a3"] != "Skill /mmm is already loaded above; instructions unchanged. Arguments: two" {
		t.Errorf("again: %q / %q / %q", follow["a1"], follow["a2"], follow["a3"])
	}

	// A typed name in lower case finds the folder with capitals, and the
	// result names the command as it is.
	r, err := e.c.CommandsRenderWith(ctx, sid, "bcd", "", client.RenderOptions{Invocation: true})
	if err != nil || r.Name != "Bcd" {
		t.Fatalf("render bcd: %+v, %v", r, err)
	}
	if r, err := e.c.CommandsRenderWith(ctx, sid, "other-name", "", client.RenderOptions{Invocation: true}); err != nil || r.Name != "Named" {
		t.Fatalf("render other-name: %+v, %v", r, err)
	}
	// The file a command's prompt mentions is read before its tags.
	if tr := e.invoke(sid, "Bcd", "", client.SubmitOptions{}); tr.Status != "COMPLETED" && tr.Status != "RUNNING" && tr.Status != "QUEUED" {
		t.Fatalf("command turn = %+v", tr)
	}
	waitFor(t, "the command's request", func() bool { return len(e.d.Fake().RequestsFor("typed")) > 0 })
	typed := e.d.Fake().RequestsFor("typed")[0]
	var texts []string
	for _, m := range typed.Messages {
		for _, b := range m.Blocks {
			if tb, ok := b.(providers.TextBlock); ok {
				texts = append(texts, tb.Text)
			}
		}
	}
	all := strings.Join(texts, "\x00")
	called := strings.Index(all, "Called the Read tool with the following input: {\"file_path\":\""+e.path("note.txt")+"\"}")
	result := strings.Index(all, "NOTE-CONTENT")
	tags := strings.Index(all, "<command-name>/Bcd</command-name>")
	if called < 0 || result < called || tags < result {
		t.Errorf("mention of a command's prompt: called %d result %d tags %d in %q", called, result, tags, all)
	}
}
