package extmodule_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// userBlocks are the text blocks of the last user message of a request.
func userBlocks(t *testing.T, req providers.Request) []string {
	t.Helper()
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role != providers.RoleUser {
			continue
		}
		var out []string
		for _, b := range req.Messages[i].Blocks {
			if tb, ok := b.(providers.TextBlock); ok {
				out = append(out, tb.Text)
			}
		}
		return out
	}
	t.Fatal("request without a user message")
	return nil
}

// invoke renders a command for a command turn and submits it.
func (e *env) invoke(sid, name, args string, o client.SubmitOptions) *client.Turn {
	e.t.Helper()
	ctx := context.Background()
	r, err := e.c.CommandsRenderWith(ctx, sid, name, args, client.RenderOptions{Invocation: true})
	if err != nil {
		e.t.Fatal(err)
	}
	line := "/" + name
	if args != "" {
		line += " " + args
	}
	o.Command = &client.SubmitCommand{Name: name, Args: args, Prompt: r.Prompt}
	tr, err := e.c.TurnSubmitWith(ctx, sid, line, o)
	if err != nil {
		e.t.Fatal(err)
	}
	return tr
}

// TestCommandTurnSkill: a skill the user runs as "/my-skill args"
// (turn.submit {command}) keeps the command line in the conversation and
// sends the model Claude Code's structure: one user message of two text
// blocks, the command tags and the skill's prompt starting with its base
// directory (CMD-57; docs/cc-parity/skill-invocation.md).
func TestCommandTurnSkill(t *testing.T) {
	t.Parallel()
	const body = "# My Skill\n\n1. Greet like a pirate.\n2. Mention the target: $ARGUMENTS\n3. End with SKILLMARK.\n"
	e := newEnv(t, envOpts{trusted: true, files: map[string]string{
		".sxh/skills/my-skill/SKILL.md": "---\nname: my-skill\ndescription: Greets a target\n---\n" + body,
		".sxh/commands/x.md":            "---\ndescription: Command x\n---\nReply XMARK $ARGUMENTS\n",
		".sxh/skills/noarg/SKILL.md":    "---\nname: noarg\ndescription: No placeholder\n---\nReply NOARG.\n",
	}})
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	e.d.Fake().SetScript(&fake.Script{Fallback: &fake.Rule{Steps: []fake.ScriptStep{{Text: []string{"ok"}}}, Then: "repeat_last"}})

	tr := e.invoke(sid, "my-skill", "Blackbeard the Great", client.SubmitOptions{})
	if tr.Input != "/my-skill Blackbeard the Great" {
		t.Fatalf("turn input = %q", tr.Input)
	}
	if tr.Metadata["command_name"] != "my-skill" || tr.Metadata["command_args"] != "Blackbeard the Great" {
		t.Fatalf("turn metadata = %v", tr.Metadata)
	}
	if _, leaked := tr.Metadata["command_prompt"]; leaked {
		t.Fatalf("the prompt is part of the public turn: %v", tr.Metadata)
	}
	if got := e.waitTurn(sid, tr.ID); got.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", got)
	}

	// What the model received.
	reqs := e.d.Fake().Requests()
	blocks := userBlocks(t, reqs[len(reqs)-1])
	dir, _ := filepath.EvalSymlinks(filepath.Join(e.ws, ".sxh/skills/my-skill"))
	wantTags := "<command-message>my-skill</command-message>\n<command-name>/my-skill</command-name>\n<command-args>Blackbeard the Great</command-args>\n"
	if len(blocks) != 2 || blocks[0] != wantTags {
		t.Fatalf("user message blocks = %q", blocks)
	}
	wantBody := strings.ReplaceAll(body, "$ARGUMENTS", "Blackbeard the Great")
	if !strings.HasPrefix(blocks[1], "Base directory for this skill: ") || !strings.HasSuffix(blocks[1], "/.sxh/skills/my-skill\n\n"+wantBody) {
		t.Fatalf("prompt block = %q (skill dir %s)", blocks[1], dir)
	}
	if strings.Contains(blocks[1], "Skill: my-skill") {
		t.Fatalf("the prompt repeats the skill name: %q", blocks[1])
	}

	// What the conversation keeps: the command line, then the hidden
	// prompt as a context item.
	items, err := e.c.ConversationHistory(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	var user struct {
		Text    string `json:"text"`
		Command struct {
			Name string `json:"name"`
			Args string `json:"args"`
		} `json:"slash_command"`
	}
	var cctx struct {
		Text   string `json:"text"`
		Source string `json:"source"`
	}
	if len(items) < 3 || items[0].Type != "user_message" || items[1].Type != "context" {
		t.Fatalf("items = %+v", items)
	}
	_ = json.Unmarshal(items[0].Content, &user)
	_ = json.Unmarshal(items[1].Content, &cctx)
	if user.Text != "/my-skill Blackbeard the Great" || user.Command.Name != "my-skill" || user.Command.Args != "Blackbeard the Great" {
		t.Fatalf("user_message = %s", items[0].Content)
	}
	if cctx.Source != "command" || cctx.Text != blocks[1] {
		t.Fatalf("context = %s", items[1].Content)
	}

	// Without arguments there is no <command-args> line; a custom
	// command has no base directory line.
	tr = e.invoke(sid, "x", "", client.SubmitOptions{})
	e.waitTurn(sid, tr.ID)
	reqs = e.d.Fake().Requests()
	blocks = userBlocks(t, reqs[len(reqs)-1])
	if len(blocks) != 2 || blocks[0] != "<command-message>x</command-message>\n<command-name>/x</command-name>\n" || blocks[1] != "Reply XMARK \n" {
		t.Fatalf("custom command blocks = %q", blocks)
	}
	// The earlier command is rebuilt from storage the same way.
	var first []string
	for _, m := range reqs[len(reqs)-1].Messages {
		if m.Role == providers.RoleUser {
			for _, b := range m.Blocks {
				first = append(first, b.(providers.TextBlock).Text)
			}
			break
		}
	}
	if len(first) != 2 || first[0] != wantTags {
		t.Fatalf("history rebuilt as %q", first)
	}

	// Arguments of a template without a placeholder are appended.
	tr = e.invoke(sid, "noarg", "extra words", client.SubmitOptions{})
	e.waitTurn(sid, tr.ID)
	reqs = e.d.Fake().Requests()
	blocks = userBlocks(t, reqs[len(reqs)-1])
	if len(blocks) != 2 || !strings.HasSuffix(blocks[1], "Reply NOARG.\n\n\nARGUMENTS: extra words") {
		t.Fatalf("noarg blocks = %q", blocks)
	}

	// The plain render keeps its header for clients that send the prompt
	// as the user message.
	r, err := e.c.CommandsRender(ctx, sid, "my-skill", "x")
	if err != nil || !strings.HasPrefix(r.Prompt, "Skill: my-skill\nBase directory for this skill: ") {
		t.Fatalf("plain render = %+v, %v", r, err)
	}
}

// TestCommandTurnQueued: a command submitted while a turn runs waits for
// the turn's end (it is not delivered at a tool round), shows as its
// command line in the queue, and can be taken back as that line (CMD-58).
func TestCommandTurnQueued(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{trusted: true, files: map[string]string{
		".sxh/commands/x.md": "---\ndescription: Command x\n---\nReply XMARK $ARGUMENTS\n",
	}})
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	e.d.Fake().SetScript(&fake.Script{
		Rules:    []fake.Rule{{Name: "slow", Match: "^slow$", Steps: []fake.ScriptStep{{FirstTokenDelayMS: 800, Text: []string{"slow done"}}}}},
		Fallback: &fake.Rule{Steps: []fake.ScriptStep{{Text: []string{"ok"}}}, Then: "repeat_last"},
	})
	slow, err := e.c.TurnSubmitWith(ctx, sid, "slow", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	q1 := e.invoke(sid, "x", "one", client.SubmitOptions{Queue: true})
	q2 := e.invoke(sid, "x", "two", client.SubmitOptions{Queue: true})
	if q1.Status != "QUEUED" || q1.Input != "/x one" || q2.Status != "QUEUED" {
		t.Fatalf("queued turns = %+v, %+v", q1, q2)
	}
	queued, err := e.c.TurnQueueList(ctx, sid)
	if err != nil || len(queued) != 2 || queued[0].Input != "/x one" {
		t.Fatalf("queue = %+v, %v", queued, err)
	}
	if _, leaked := queued[0].Metadata["command_prompt"]; leaked {
		t.Fatalf("the prompt is part of the queued turn: %v", queued[0].Metadata)
	}
	// Taking one back gives the command line.
	var back client.Turn
	if err := e.c.Do(ctx, "turn.queue.remove", map[string]any{"turn_id": q2.ID}, &back); err != nil || back.Input != "/x two" {
		t.Fatalf("dequeued = %+v, %v", back, err)
	}
	if got := e.waitTurn(sid, slow.ID); got.Status != "COMPLETED" {
		t.Fatalf("slow turn = %+v", got)
	}
	got := e.waitTurn(sid, q1.ID)
	if got.Status != "COMPLETED" || got.Error != "" {
		t.Fatalf("queued command turn = %+v", got)
	}
	reqs := e.d.Fake().Requests()
	blocks := userBlocks(t, reqs[len(reqs)-1])
	if len(blocks) != 2 || blocks[0] != "<command-message>x</command-message>\n<command-name>/x</command-name>\n<command-args>one</command-args>\n" || blocks[1] != "Reply XMARK one\n" {
		t.Fatalf("queued command blocks = %q", blocks)
	}
}

// TestCommandTurnValidation: turn.submit refuses a command without a
// name or a prompt.
func TestCommandTurnValidation(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{trusted: true})
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	for _, c := range []*client.SubmitCommand{
		{Name: "", Prompt: "p"}, {Name: "x", Prompt: " "}, {Name: "a b", Prompt: "p"}, {Name: "a<b", Prompt: "p"},
	} {
		if _, err := e.c.TurnSubmitWith(ctx, sid, "/x", client.SubmitOptions{Command: c}); rpcCode(err) != -32602 {
			t.Fatalf("command %+v: err = %v", c, err)
		}
	}
	var caps struct {
		Features []string `json:"features"`
	}
	if err := e.c.Do(ctx, "runtime.capabilities", nil, &caps); err != nil || !contains(caps.Features, "command_invocation") {
		t.Fatalf("command_invocation not advertised: %v, %v", caps.Features, err)
	}
}

// TestCommandTurnPromptHook: a UserPromptSubmit hook gets the line the
// user typed as the prompt of a command turn, as in Claude Code, not the
// expanded prompt.
func TestCommandTurnPromptHook(t *testing.T) {
	t.Parallel()
	log := hookLog{t: t, dir: t.TempDir()}
	e := newEnv(t, envOpts{trusted: true,
		files:     map[string]string{".sxh/commands/x.md": "---\ndescription: Command x\n---\nReply XMARK $ARGUMENTS\n"},
		configure: func(c *config.Config) { c.Hooks.UserPromptSubmit = hookList(log.spec("prompt", "", "")) },
	})
	sid := e.session(e.c, "admin")
	e.d.Fake().SetScript(&fake.Script{Fallback: &fake.Rule{Steps: []fake.ScriptStep{{Text: []string{"ok"}}}, Then: "repeat_last"}})
	tr := e.invoke(sid, "x", "hello there", client.SubmitOptions{})
	if got := e.waitTurn(sid, tr.ID); got.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", got)
	}
	got := log.wait("prompt", 1)
	if got[0]["prompt"] != "/x hello there" {
		t.Fatalf("UserPromptSubmit payload = %v", got[0])
	}
}

// A session started with /insights or /team-onboarding is titled from the
// line and the "/" menu's words (Claude Code 2.1.354, live, zst).
func TestPromptCommandTitlesTheSession(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, nil, func(c *config.Config) { on := true; c.Agents.AutoName = &on })
	for name, want := range map[string]string{
		"insights":        "<session>\n/insights now Generate a report analyzing your sxh sessions\n</session>",
		"team-onboarding": "<session>\n/team-onboarding now Help teammates ramp on sxh with a guide from your usage\n</session>",
	} {
		sid := e.session(e.c, "admin")
		if _, err := e.c.TurnSubmitWith(context.Background(), sid, "/"+name+" now",
			client.SubmitOptions{Command: &client.SubmitCommand{Name: name, Args: "now", Prompt: "the prompt"}}); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the title request of /"+name, func() bool {
			return slices.ContainsFunc(e.d.Fake().Requests(), func(r providers.Request) bool {
				return strings.Contains(r.Messages[len(r.Messages)-1].Text(), want)
			})
		})
	}
}

// A session with a main agent (the "agent" setting, --agent) is not
// titled (Claude Code 2.1.354, live, zsys_agent).
func TestMainAgentSessionHasNoTitleRequest(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, nil, func(c *config.Config) { on := true; c.Agents.AutoName = &on })
	if _, err := e.c.WorkspaceTrustSet(context.Background(), e.ws, true); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(e.ws, ".sxh", "settings.json")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(`{"agent":"Explore"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	titled := func(words string) bool {
		return slices.ContainsFunc(e.d.Fake().Requests(), func(r providers.Request) bool {
			return strings.Contains(r.Messages[len(r.Messages)-1].Text(), "<session>\n"+words)
		})
	}
	if tr := e.run(e.c, e.session(e.c, "admin"), "words for the agent"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the title request of a session without one", func() bool {
		e.run(e.c, e.session(e.c, "admin"), "words for nobody")
		return titled("words for nobody")
	})
	if titled("words for the agent") {
		t.Fatal("the session of the agent was titled")
	}
}
