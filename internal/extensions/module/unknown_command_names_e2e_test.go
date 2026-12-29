package extmodule_test

import (
	"context"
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
		"~/commands/pc.md":       "---\ndescription: C\n---\nPC\n",
	}, nil)
	sid := e.session(e.c, "admin")
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{Name: "any", Match: ".*", Steps: []fake.ScriptStep{{Text: []string{"ok"}}}}}})
	ctx := context.Background()
	var tr client.Turn
	if err := e.c.Do(ctx, "turn.submit", map[string]any{"session_id": sid, "input": "/zz now", "unknown_command": map[string]any{
		"name": "zz", "available": []string{"d01", "d02", "d03", "d04", "d05", "d06", "same", "bare", "pc", "clear", "help"},
	}}, &tr); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the turn", func() bool {
		var got client.Turn
		return e.c.Do(ctx, "turn.get", map[string]any{"session_id": sid, "turn_id": tr.ID}, &got) == nil && got.Status == "COMPLETED"
	})
	reqs := e.d.Fake().Requests()
	text := reqs[len(reqs)-1].Messages
	var note string
	for _, m := range text {
		if i := strings.Index(m.Text(), "Slash commands available in this session: "); i >= 0 {
			note = m.Text()[i:]
			note = note[:strings.Index(note, ". Treat the message")]
		}
	}
	want := "Slash commands available in this session: /bare, /Has_Upper, /dup, /dup, /same, /pc, and 5 more"
	if note != want {
		t.Fatalf("note:\n%s\nwant:\n%s", note, want)
	}
}
