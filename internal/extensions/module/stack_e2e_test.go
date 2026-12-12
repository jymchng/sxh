package extmodule_test

import (
	"context"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/pkg/client"
)

// TestSkillStacking (EXT-06): commands.render {stack: true} applies the
// skills and commands at the start of the arguments together with the
// first, each with the trailing text as its arguments, as Claude Code
// does for "/a /b text"; a forked skill or an unknown word ends the
// stack; past five stacked commands the rest is passed as arguments
// with Claude Code's notice. Without stack nothing changes.
func TestSkillStacking(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"~/skills/write-tests/SKILL.md": "---\ndescription: Write tests.\neffort: high\n---\nWRITE TESTS FOR $ARGUMENTS\n",
		"~/skills/fix-issue/SKILL.md":   "---\ndescription: Fix an issue.\n---\nFIX ISSUE $ARGUMENTS\n",
		"~/skills/forked/SKILL.md":      "---\ndescription: Forked.\ncontext: fork\n---\nFORKED $ARGUMENTS\n",
		"~/commands/review.md":          "REVIEW $ARGUMENTS\n",
	}
	for _, n := range []string{"s1", "s2", "s3", "s4", "s5", "s6"} {
		files["~/skills/"+n+"/SKILL.md"] = "---\ndescription: " + n + ".\n---\n" + strings.ToUpper(n) + " $ARGUMENTS\n"
	}
	e := newEnv(t, envOpts{files: files})
	ctx := context.Background()
	sid := e.session(e.c, "controller")
	stack := client.RenderOptions{Stack: true}

	r, err := e.c.CommandsRenderWith(ctx, sid, "write-tests", "/fix-issue /review 123", stack)
	if err != nil {
		t.Fatal(err)
	}
	if r.Prompt != "WRITE TESTS FOR 123\n\nFIX ISSUE 123\n\nREVIEW 123" || r.Arguments != "123" || r.Effort != "high" {
		t.Fatalf("stacked render = %+v", r)
	}
	if len(r.Stacked) != 2 || r.Stacked[0].Name != "fix-issue" || r.Stacked[1].Name != "review" || r.Stacked[1].Kind != "command" {
		t.Fatalf("stacked = %+v", r.Stacked)
	}

	// A forked skill is not stacked: it and what follows are arguments.
	r, err = e.c.CommandsRenderWith(ctx, sid, "fix-issue", "/forked /review 7", stack)
	if err != nil || r.Prompt != "FIX ISSUE /forked /review 7" || len(r.Stacked) != 0 {
		t.Fatalf("forked stop = %+v, %v", r, err)
	}
	// Unknown names end the stack too.
	r, err = e.c.CommandsRenderWith(ctx, sid, "fix-issue", "/nope 7", stack)
	if err != nil || r.Prompt != "FIX ISSUE /nope 7" {
		t.Fatalf("unknown stop = %+v, %v", r, err)
	}

	// Five stacked at most.
	r, err = e.c.CommandsRenderWith(ctx, sid, "fix-issue", "/s1 /s2 /s3 /s4 /s5 /s6 go", stack)
	if err != nil || len(r.Stacked) != 5 || r.Arguments != "/s6 go" || !strings.Contains(r.Prompt, "S5 /s6 go") {
		t.Fatalf("capped = %+v, %v", r, err)
	}
	if len(r.Warnings) != 1 || r.Warnings[0] != "Reached the limit of 5 commands in one message · the rest was passed as arguments" {
		t.Fatalf("warnings = %v", r.Warnings)
	}

	// Without stack the arguments are left alone.
	r, err = e.c.CommandsRender(ctx, sid, "write-tests", "/fix-issue 123")
	if err != nil || r.Prompt != "WRITE TESTS FOR /fix-issue 123" || len(r.Stacked) != 0 {
		t.Fatalf("plain render = %+v, %v", r, err)
	}
}
