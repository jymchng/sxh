package extmodule_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// EXT-06, CMD-48: "/a /b text" expands /a and the commands stacked after
// it, each with "text" as its arguments (Claude Code 2.1.337
// peelStackedPromptCommands); the conversation keeps the line as typed
// and the model gets every command's tags and prompt. A name that is no
// command, a forked skill and a sixth stacked command end the stack.
func TestStackedCommands(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		".sxh/skills/forked/SKILL.md": "---\nname: forked\ndescription: forked\ncontext: fork\n---\nFORK $ARGUMENTS\n",
	}
	for _, n := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		files[".sxh/commands/"+n+".md"] = "---\ndescription: Command " + n + "\n---\nDo " + strings.ToUpper(n) + " with $ARGUMENTS\n"
	}
	e := newEnv(t, envOpts{trusted: true, files: files})
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	caps, err := e.c.Capabilities(ctx)
	if err != nil || !slices.Contains(caps.Features, "command_stack") {
		t.Fatalf("command_stack not advertised: %v", err)
	}
	render := func(name, args string) *client.RenderedCommand {
		t.Helper()
		r, err := e.c.CommandsRenderWith(ctx, sid, name, args, client.RenderOptions{Invocation: true, Stack: true})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	names := func(r *client.RenderedCommand) string {
		var out []string
		for _, s := range r.Stacked {
			out = append(out, s.Name)
		}
		return strings.Join(out, ",")
	}

	r := render("a", "/b  /c the text")
	if names(r) != "b,c" || r.Arguments != "the text" || r.Prompt != "Do A with the text\n" ||
		r.Stacked[1].Prompt != "Do C with the text\n" || len(r.StackWarnings) != 0 {
		t.Fatalf("stack = %+v", r)
	}
	// Not a command, a forked skill: the rest is the arguments.
	if r := render("a", "/nope /b x"); len(r.Stacked) != 0 || r.Prompt != "Do A with /nope /b x\n" {
		t.Fatalf("unknown name: %+v", r)
	}
	if r := render("a", "/b /forked /c x"); names(r) != "b" || r.Arguments != "/forked /c x" {
		t.Fatalf("forked skill: %+v", r)
	}
	if r := render("a", "text /b"); len(r.Stacked) != 0 || r.Prompt != "Do A with text /b\n" {
		t.Fatalf("a later /name: %+v", r)
	}
	// Five stacked commands at most.
	r6 := render("a", "/b /c /d /e /f /g rest")
	want := fmt.Sprintf("Reached the limit of %d commands in one message \u00b7 the rest was passed as arguments", 5)
	if names(r6) != "b,c,d,e,f" || r6.Arguments != "/g rest" || len(r6.StackWarnings) != 1 || r6.StackWarnings[0] != want {
		t.Fatalf("capped stack = %q %q %q", names(r6), r6.Arguments, r6.StackWarnings)
	}
	// Without stack the arguments are one string, as before.
	if r, err := e.c.CommandsRenderWith(ctx, sid, "a", "/b x", client.RenderOptions{Invocation: true}); err != nil || r.Prompt != "Do A with /b x\n" {
		t.Fatalf("plain render: %+v %v", r, err)
	}

	// The turn.
	e.d.Fake().SetScript(&fake.Script{Fallback: &fake.Rule{Steps: []fake.ScriptStep{{Text: []string{"ok"}}}, Then: "repeat_last"}})
	cmd := &client.SubmitCommand{Name: "a", Args: r.Arguments, Prompt: r.Prompt}
	for _, s := range r.Stacked {
		cmd.Stacked = append(cmd.Stacked, client.StackedCommand{Name: s.Name, Prompt: s.Prompt})
	}
	tr, err := e.c.TurnSubmitWith(ctx, sid, "/a /b  /c the text", client.SubmitOptions{Command: cmd})
	if err != nil {
		t.Fatal(err)
	}
	if tr.Input != "/a /b  /c the text" {
		t.Fatalf("turn input = %q", tr.Input)
	}
	if _, leaked := tr.Metadata["command_stacked"]; leaked {
		t.Fatalf("the stacked prompts are part of the public turn: %v", tr.Metadata)
	}
	if got := e.waitTurn(sid, tr.ID); got.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", got)
	}
	reqs := e.d.Fake().Requests()
	blocks := userBlocks(t, reqs[len(reqs)-1])
	tags := func(n string) string {
		return "<command-message>" + n + "</command-message>\n<command-name>/" + n + "</command-name>\n<command-args>the text</command-args>\n"
	}
	wantBlocks := []string{tags("a"), "Do A with the text\n", tags("b"), "Do B with the text\n", tags("c"), "Do C with the text\n"}
	if !slices.Equal(blocks, wantBlocks) {
		t.Fatalf("user message blocks = %q", blocks)
	}
	// Six stacked commands are refused.
	cmd.Stacked = append(cmd.Stacked, cmd.Stacked...)
	cmd.Stacked = append(cmd.Stacked, cmd.Stacked...)
	if _, err := e.c.TurnSubmitWith(ctx, sid, "/a", client.SubmitOptions{Command: cmd}); err == nil {
		t.Fatal("eight stacked commands were accepted")
	}
}
