package extmodule_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

func commandMap(list *client.CommandList) map[string]client.CommandInfo {
	out := map[string]client.CommandInfo{}
	for _, c := range list.Commands {
		out[c.Name] = c
	}
	return out
}

// TestCustomCommands: discovery in .sxh/, .claude/ and the user
// directory, dir:name namespacing, precedence with shadowing reported,
// frontmatter, and rendering ($0.., $ARGUMENTS, literal !`cmd`).
func TestCustomCommands(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{trusted: true, files: map[string]string{
		".sxh/commands/review.md": "---\ndescription: Review a PR\nargument-hint: [pr] [focus]\n" +
			"allowed-tools: Read, Grep\nmodel: big-model\n---\nReview PR $0 focusing on $1. All: $ARGUMENTS\n",
		".sxh/commands/git/commit.md":  "Commit with message: $ARGUMENTS\n",
		".claude/commands/fix.md":      "Fix it. Context: !`git status`\n",
		".claude/commands/review.md":   "shadowed\n",
		"~/commands/standup.md":        "# Write a standup\nKeep it short.\n",
		"~/commands/bad name.md":       "invalid\n",
		".sxh/commands/.hidden/x.md":   "ignored\n",
		"~/skills/standup/SKILL.md":    "---\ndescription: clashes with the command\n---\nbody\n",
		".sxh/commands/notes/today.md": "---\ndescription: Today's notes\n---\nnotes\n",
	}})
	ctx := context.Background()
	sid := e.session(e.c, "controller")

	list, err := ownCommands(e.c.CommandsList(ctx, sid))
	if err != nil {
		t.Fatal(err)
	}
	if !list.Trusted || list.Off {
		t.Fatalf("state = %+v", list.ExtensionState)
	}
	cmds := commandMap(list)
	var names []string
	for _, c := range own(list) {
		names = append(names, c.Name)
	}
	if strings.Join(names, ",") != "fix,git:commit,notes:today,review,standup" {
		t.Fatalf("commands = %v", names)
	}
	if c := cmds["review"]; c.Kind != "command" || c.Scope != "project" || c.Source != ".sxh" || c.Description != "Review a PR" ||
		c.ArgumentHint != "[pr] [focus]" || c.Model != "big-model" || strings.Join(c.AllowedTools, ",") != "Read,Grep" {
		t.Fatalf("review = %+v", c)
	}
	if c := cmds["fix"]; c.Source != ".claude" || c.Scope != "project" {
		t.Fatalf("fix = %+v", c)
	}
	if c := cmds["standup"]; c.Kind != "skill" || c.Scope != "user" || c.Description != "clashes with the command" {
		t.Fatalf("standup = %+v (the skill wins over the command, as in Claude Code)", c)
	}
	probs := mustJSON(list.Problems)
	for _, want := range []string{"shadowed", "invalid command name"} {
		if !strings.Contains(probs, want) {
			t.Fatalf("problems %s lack %q", probs, want)
		}
	}

	r, err := e.c.CommandsRender(ctx, sid, "review", `42 "error handling"`)
	if err != nil {
		t.Fatal(err)
	}
	if r.Prompt != "Review PR 42 focusing on error handling. All: 42 \"error handling\"\n" || r.Model != "big-model" || len(r.AllowedTools) != 2 || r.ShellExpansion {
		t.Fatalf("render review = %+v", r)
	}
	r, err = e.c.CommandsRender(ctx, sid, "/git:commit", "fix the bug")
	if err != nil || r.Prompt != "Commit with message: fix the bug\n" {
		t.Fatalf("render git:commit = %+v %v", r, err)
	}
	r, err = e.c.CommandsRender(ctx, sid, "fix", "")
	if err != nil || !r.ShellExpansion || !strings.Contains(r.Prompt, "!`git status`") {
		t.Fatalf("render fix = %+v %v", r, err)
	}
	r, err = e.c.CommandsRender(ctx, sid, "standup", "for monday")
	if err != nil || !strings.HasSuffix(r.Prompt, "ARGUMENTS: for monday") {
		t.Fatalf("render standup = %+v %v", r, err)
	}
	if _, err := e.c.CommandsRender(ctx, sid, "nope", ""); rpcCode(err) != -32001 {
		t.Fatalf("render unknown: %v", err)
	}
	if _, err := e.c.CommandsList(ctx, "sess_missing"); rpcCode(err) != -32001 {
		t.Fatalf("list on unknown session: %v", err)
	}
}

// TestSkillTool: the skill index reaches the system prompt, the model
// loads a skill with the skill tool (durable skill.loaded), hidden
// skills stay out of the model's reach, and /name renders a skill.
func TestSkillTool(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{files: map[string]string{
		"~/skills/greeter/SKILL.md": "---\nname: greeter\ndescription: Greets people warmly. Use when asked to greet.\n" +
			"argument-hint: [name]\n---\nGREETER-BODY: greet $ARGUMENTS with enthusiasm.\n",
		"~/skills/greeter/scripts/wave.sh": "echo wave\n",
		"~/skills/hidden/SKILL.md":         "---\ndescription: Only for humans.\ndisable-model-invocation: true\n---\nHIDDEN-BODY\n",
		"~/skills/internal/SKILL.md":       "---\ndescription: Model only.\nuser-invocable: false\n---\nINTERNAL-BODY\n",
	}})
	ctx := context.Background()
	sid := e.session(e.c, "controller")

	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "s1", Tool: "Skill", Args: json.RawMessage(`{"name":"greeter"}`)},
		fake.ToolCallStep{CallID: "s2", Tool: "Skill", Args: json.RawMessage(`{"name":"hidden"}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	if tr := e.run(e.c, sid, "greet bob"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	reqs := e.d.Fake().Requests()
	if len(reqs) != 3 {
		t.Fatalf("requests = %d", len(reqs))
	}
	sys := modelContext(reqs[0])
	if !strings.Contains(sys, "The following skills are available for use with the Skill tool:") || !strings.Contains(sys, "- greeter: Greets people warmly.") ||
		!strings.Contains(sys, "- internal: Model only.") || strings.Contains(sys, "hidden") {
		t.Fatalf("skill index = %s", sys)
	}
	if !contains(toolNames(reqs[0]), "Skill") {
		t.Fatal("skill tool not offered")
	}
	if txt := reqText(reqs[1]); !strings.Contains(txt, "GREETER-BODY") || !strings.Contains(txt, "Base directory for this skill") {
		t.Fatalf("skill body not returned: %s", txt)
	}
	if txt := reqText(reqs[2]); strings.Contains(txt, "HIDDEN-BODY") || !strings.Contains(txt, `Skill hidden cannot be used with Skill tool due to disable-model-invocation`) {
		t.Fatalf("hidden skill was loadable: %s", txt)
	}
	loaded := e.events(sid, "skill.loaded")
	if len(loaded) != 1 || loaded[0]["name"] != "greeter" || loaded[0]["call_id"] != "s1" || !strings.HasSuffix(loaded[0]["path"].(string), "SKILL.md") {
		t.Fatalf("skill.loaded = %v", loaded)
	}

	sl, err := e.c.SkillsList(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	skills := map[string]client.SkillInfo{}
	for _, s := range sl.Skills {
		skills[s.Name] = s
	}
	if g := skills["greeter"]; !g.ModelInvocable || !g.UserInvocable || g.EstimatedTokens == 0 || g.Scope != "user" || g.ArgumentHint != "[name]" {
		t.Fatalf("greeter = %+v", g)
	}
	if h := skills["hidden"]; h.ModelInvocable || !h.UserInvocable {
		t.Fatalf("hidden = %+v", h)
	}
	if i := skills["internal"]; !i.ModelInvocable || i.UserInvocable {
		t.Fatalf("internal = %+v", i)
	}

	cl, err := ownCommands(e.c.CommandsList(ctx, sid))
	if err != nil {
		t.Fatal(err)
	}
	cmds := commandMap(cl)
	if cmds["greeter"].Kind != "skill" || cmds["hidden"].Kind != "skill" {
		t.Fatalf("skills as commands = %+v", cl.Commands)
	}
	if _, ok := cmds["internal"]; ok {
		t.Fatal("user-invocable: false skill listed as a command")
	}
	r, err := e.c.CommandsRender(ctx, sid, "greeter", "Bob")
	if err != nil {
		t.Fatal(err)
	}
	if r.Kind != "skill" || !strings.Contains(r.Prompt, "GREETER-BODY: greet Bob with enthusiasm.") || !strings.Contains(r.Prompt, "Base directory for this skill:") {
		t.Fatalf("render skill = %+v", r)
	}

	// /reload-skills picks up a new skill now.
	e.write("~/skills/fresh/SKILL.md", "---\ndescription: New one.\n---\nFRESH\n")
	rl, err := e.c.ExtensionsReload(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	// Four of the workspace; bundled skills are not counted.
	if rl.Counts.Skills != 4 {
		t.Fatalf("reload counts = %+v", rl.Counts)
	}
}

// TestUntrustedWorkspace: project extensions of an untrusted workspace
// are not loaded (no project commands, skills, hooks or MCP servers);
// extensions.preview lists them without running anything; project
// operations are refused with untrusted_workspace. Trusting the
// workspace loads them.
func TestUntrustedWorkspace(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		".sxh/commands/proj.md":             "project command\n",
		".claude/skills/projskill/SKILL.md": "---\ndescription: project skill\n---\nbody\n",
		".sxh/settings.json":                `{"hooks":{"UserPromptSubmit":[{"command":"echo project hook blocks >&2; exit 2"}]}}`,
		".mcp.json":                         mustJSON(map[string]any{"mcpServers": map[string]any{"proj": mcpServerJSON()}}),
		".sxh/plugins/pp/plugin.json":       `{"name":"pp","description":"project plugin"}`,
		"~/commands/mine.md":                "user command\n",
	}
	e := newEnv(t, envOpts{files: files})
	ctx := context.Background()
	sid := e.session(e.c, "admin")

	cl, err := ownCommands(e.c.CommandsList(ctx, sid))
	if err != nil {
		t.Fatal(err)
	}
	if cl.Trusted || len(own(cl)) != 1 || own(cl)[0].Name != "mine" {
		t.Fatalf("untrusted commands = %+v", cl)
	}
	if sl, _ := e.c.SkillsList(ctx, sid); len(ownSkills(sl.Skills)) != 0 {
		t.Fatalf("untrusted skills = %+v", ownSkills(sl.Skills))
	}
	if hl, _ := e.c.HooksList(ctx, sid); len(hl.Hooks) != 0 {
		t.Fatalf("untrusted hooks = %+v", hl.Hooks)
	}
	if ml, _ := e.c.MCPList(ctx, sid); len(ml.Servers) != 0 {
		t.Fatalf("untrusted servers = %+v", ml.Servers)
	}
	if pl, _ := e.c.PluginList(ctx, sid); pl.Trusted || len(pl.Plugins) != 0 {
		t.Fatalf("untrusted plugins = %+v", pl)
	}
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	if tr := e.run(e.c, sid, "hello"); tr.Status != "COMPLETED" {
		t.Fatalf("project hook ran in an untrusted workspace: %+v", tr)
	}
	if n := len(e.events(sid, "hook.executed")); n != 0 {
		t.Fatalf("hook.executed in an untrusted workspace: %d", n)
	}
	if n := len(e.events(sid, "mcp.server_approval_required")); n != 0 {
		t.Fatal("approval asked for a server of an untrusted workspace")
	}

	pv, err := e.c.ExtensionsPreview(ctx, sid, "")
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{}
	for _, en := range pv.Entries {
		kinds[en.Kind] = en.Name
	}
	if pv.Trusted || !pv.RunsCode || kinds["command"] != "proj" || kinds["skill"] != "projskill" ||
		kinds["hook"] != "UserPromptSubmit" || kinds["mcp_server"] != "proj" || kinds["plugin"] != "pp" {
		t.Fatalf("preview = %+v", pv)
	}
	if pv2, err := e.c.ExtensionsPreview(ctx, "", e.ws); err != nil || len(pv2.Entries) != len(pv.Entries) {
		t.Fatalf("preview by path = %+v %v", pv2, err)
	}
	if _, err := e.c.ExtensionsPreview(ctx, "", "relative/path"); rpcCode(err) != -32602 {
		t.Fatalf("preview relative path: %v", err)
	}

	if _, err := e.c.MCPApprove(ctx, sid, "proj", true, false); rpcCode(err) != -32006 {
		t.Fatalf("approve in untrusted workspace: %v", err)
	}
	if _, err := e.c.PluginEnable(ctx, client.PluginEnableOptions{SessionID: sid, Name: "pp", Scope: "project"}); rpcCode(err) != -32006 {
		t.Fatalf("project plugin enable in untrusted workspace: %v", err)
	}

	// Trusting the workspace loads the project scope.
	e.trust.trust(e.ws)
	if _, err := e.c.ExtensionsReload(ctx, sid); err != nil {
		t.Fatal(err)
	}
	cl, _ = ownCommands(e.c.CommandsList(ctx, sid))
	if !cl.Trusted || len(cl.Commands) != 3 {
		t.Fatalf("trusted commands = %+v", cl.Commands)
	}
	tr := e.run(e.c, sid, "hello again")
	if tr.Status != "CANCELLED" || !strings.Contains(tr.Error, "project hook blocks") {
		t.Fatalf("project hook did not run once trusted: %+v", tr)
	}
}

// TestNoTrustModuleMeansUntrusted: without a trust module every
// workspace is untrusted.
func TestNoTrustModuleMeansUntrusted(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{noTrustModule: true, files: map[string]string{
		".sxh/commands/proj.md": "project command\n",
	}})
	sid := e.session(e.c, "controller")
	cl, err := ownCommands(e.c.CommandsList(context.Background(), sid))
	if err != nil {
		t.Fatal(err)
	}
	if cl.Trusted || len(own(cl)) != 0 {
		t.Fatalf("commands without a trust module = %+v", cl)
	}
}

// TestExtensionsOff: session config extensions=off (bare mode) loads no
// extension of either scope.
func TestExtensionsOff(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{
		trusted: true,
		files: map[string]string{
			"~/commands/mine.md":       "user command\n",
			"~/skills/s/SKILL.md":      "---\ndescription: a skill\n---\nbody\n",
			".sxh/commands/proj.md":    "project command\n",
			"~/plugins/x/plugin.json":  `{"name":"x"}`,
			".sxh/settings.json":       `{"hooks":{"Stop":[{"command":"true"}]}}`,
			".sxh/skills/ps/SKILL.md":  "---\ndescription: project skill\n---\nbody\n",
			".claude/commands/fix.md":  "fix\n",
			".sxh/commands/sub/a.md":   "a\n",
			".sxh/commands/sub/b.md":   "b\n",
			".sxh/commands/sub/c/d.md": "d\n",
		},
		configure: func(c *config.Config) {
			c.Hooks.UserPromptSubmit = hookList(config.HookSpec{Command: "echo user hook blocks >&2; exit 2"})
			c.MCP.Servers = map[string]config.MCPServer{"test": mcpServerConfig()}
		},
	})
	ctx := context.Background()
	sid := e.session(e.c, "controller")
	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "extensions": "maybe"}, nil); rpcCode(err) != -32602 {
		t.Fatalf("invalid extensions value: %v", err)
	}
	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "extensions": "off"}, nil); err != nil {
		t.Fatal(err)
	}

	cl, err := ownCommands(e.c.CommandsList(ctx, sid))
	if err != nil {
		t.Fatal(err)
	}
	if !cl.Off || len(cl.Commands) != 0 {
		t.Fatalf("commands when off = %+v", cl)
	}
	if sl, _ := e.c.SkillsList(ctx, sid); !sl.Off || len(sl.Skills) != 0 {
		t.Fatalf("skills when off = %+v", sl)
	}
	if hl, _ := e.c.HooksList(ctx, sid); !hl.Off || len(hl.Hooks) != 0 {
		t.Fatalf("hooks when off = %+v", hl)
	}
	if ml, _ := e.c.MCPList(ctx, sid); !ml.Off || len(ml.Servers) != 0 {
		t.Fatalf("mcp when off = %+v", ml)
	}
	if _, err := e.c.CommandsRender(ctx, sid, "mine", ""); rpcCode(err) != -32001 {
		t.Fatalf("render when off: %v", err)
	}

	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	if tr := e.run(e.c, sid, "hello"); tr.Status != "COMPLETED" {
		t.Fatalf("a hook ran with extensions off: %+v", tr)
	}
	req := e.d.Fake().Requests()[0]
	for _, n := range toolNames(req) {
		if n == "Skill" || strings.HasPrefix(n, "mcp__") {
			t.Fatalf("extension tool %s offered with extensions off", n)
		}
	}
	if strings.Contains(modelContext(req), "The following skills are available for use with the Skill tool:") {
		t.Fatal("skill index injected with extensions off")
	}

	// Back on: everything returns.
	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "extensions": "on"}, nil); err != nil {
		t.Fatal(err)
	}
	if cl, _ := ownCommands(e.c.CommandsList(ctx, sid)); cl.Off || len(cl.Commands) == 0 {
		t.Fatalf("commands when on = %+v", cl)
	}
}
