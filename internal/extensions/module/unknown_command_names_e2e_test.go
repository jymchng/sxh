package extmodule_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// The unknown-command note names a skill as its frontmatter does: a
// name written twice comes twice, a written name that is not made of
// ASCII letters, digits and "._:-" is left out, and a skill without one
// keeps its folder's name (Claude Code 2.1.358, live, cases sk3 and
// sk15).
func TestUnknownCommandNoteNames(t *testing.T) {
	t.Parallel()
	skill := func(name string) string { return "---\nname: " + name + "\ndescription: D\n---\nB\n" }
	e := fullEnv(t, map[string]string{
		"~/skills/d01/SKILL.md":  skill("Has_Upper"),
		"~/skills/d02/SKILL.md":  skill("x/y"),
		"~/skills/d03/SKILL.md":  skill("ünï"),
		"~/skills/d04/SKILL.md":  skill("with space"),
		"~/skills/d05/SKILL.md":  skill("dup"),
		"~/skills/d06/SKILL.md":  skill("dup"),
		"~/skills/same/SKILL.md": skill("same"),
		"~/skills/bare/SKILL.md": "---\ndescription: D\n---\nB\n",
		// (a folder with a space: only the model can call it)
		"~/skills/With Space/SKILL.md": "---\ndescription: D\n---\nB\n",
		"~/commands/pc.md":             "---\ndescription: C\n---\nPC\n",
	}, nil)
	sid := e.session(e.c, "admin")
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{Name: "any", Match: ".*", Steps: []fake.ScriptStep{{Text: []string{"ok"}}}}}})
	ctx := context.Background()
	// What a client lists: every skill and command of the listing but
	// the one only the model can call, and two commands of its own.
	if tr := e.run(e.c, sid, "hi"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	avail := []string{"clear", "help"}
	for _, m := range e.d.Fake().Requests()[0].Messages {
		if !strings.Contains(m.Text(), "The following skills are available") {
			continue
		}
		for _, l := range strings.Split(m.Text(), "\n") {
			if name, _, ok := strings.Cut(strings.TrimPrefix(l, "- "), ":"); ok && strings.HasPrefix(l, "- ") {
				if name, _, _ = strings.Cut(name, " ("); name != "With Space" {
					avail = append(avail, name)
				}
			}
		}
	}
	var tr client.Turn
	if err := e.c.Do(ctx, "turn.submit", map[string]any{"session_id": sid, "input": "/zz now", "unknown_command": map[string]any{
		"name": "zz", "available": avail,
	}}, &tr); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the turn", func() bool {
		var got client.Turn
		return e.c.Do(ctx, "turn.get", map[string]any{"session_id": sid, "turn_id": tr.ID}, &got) == nil && got.Status == "COMPLETED"
	})
	reqs := e.d.Fake().Requests()
	var note string
	for _, m := range reqs[len(reqs)-1].Messages {
		if i := strings.Index(m.Text(), "Slash commands available in this session: "); i >= 0 {
			note = m.Text()[i:]
			note = note[:strings.Index(note, ". Treat the message")]
		}
	}
	if !strings.HasPrefix(note, "Slash commands available in this session: /bare, /Has_Upper, /dup, /dup, /same, /pc, /") {
		t.Fatalf("note:\n%s", note)
	}
	for _, not := range []string{"/d0", "x/y", "ünï", "with space", "With Space", "/proactive"} {
		if strings.Contains(note, not) {
			t.Errorf("%q is named:\n%s", not, note)
		}
	}
	// The skill only the model can call counts among the others.
	named := strings.Count(note, ", /") + 1
	if want := fmt.Sprintf(", and %d more", len(avail)+1-named); !strings.HasSuffix(note, want) {
		t.Fatalf("want %q at the end of:\n%s", want, note)
	}
}
