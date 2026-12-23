// Package settingskeys_test runs the settings keys of Claude Code 2.1.337
// against a daemon (daemontest). It is its own package because daemontest
// registers every module, which the application package tests must not get.
package settingskeys_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/goals"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workspace"
	"github.com/sxh-io/sxh/pkg/client"
)

// keysHarness runs one turn in a session created with inline (flag)
// settings and returns the model request it produced.
type keysHarness struct {
	t   *testing.T
	d   *daemontest.Daemon
	c   *client.Client
	ws  string
	dir string
}

// startKeys starts a daemon with hermetic user and managed settings
// files; managed is written to the managed file when not nil.
func startKeys(t *testing.T, managed string, configure ...func(*config.Config)) *keysHarness {
	t.Helper()
	dir := t.TempDir()
	t.Setenv(settings.EnvUserFile, filepath.Join(dir, "user-settings.json"))
	mf := filepath.Join(dir, "managed-settings.json")
	t.Setenv(settings.EnvManagedFile, mf)
	if managed != "" {
		if err := os.WriteFile(mf, []byte(managed), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	d := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Agents.UserDir = filepath.Join(dir, "agents")
		for _, f := range configure {
			f(c)
		}
	}})
	ws := filepath.Join(d.Dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	return &keysHarness{t: t, d: d, c: d.Client(t, client.Options{ClientID: "owner"}), ws: ws, dir: dir}
}

// session creates a session whose flag settings are flag (nil = none).
func (h *keysHarness) session(flag map[string]any) string {
	h.t.Helper()
	params := map[string]any{"name": "s", "workspace_path": h.ws}
	if flag != nil {
		params["settings"] = flag
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := h.c.Do(context.Background(), "session.create", params, &created); err != nil {
		h.t.Fatal(err)
	}
	if _, err := h.c.SessionAttach(context.Background(), created.ID, "controller"); err != nil {
		h.t.Fatal(err)
	}
	return created.ID
}

// turn runs one turn answered by steps (a text reply when empty) and
// returns the first model request of the turn.
func (h *keysHarness) turn(sid, input string, steps ...fake.Step) providers.Request {
	h.t.Helper()
	if len(steps) == 0 {
		steps = []fake.Step{fake.TextStep{Chunks: []string{"ok"}}}
	}
	before := len(h.d.Fake().Requests())
	h.d.Fake().SetSteps(steps...)
	tr, err := h.c.TurnSubmitWith(context.Background(), sid, input, client.SubmitOptions{})
	if err != nil {
		h.t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		got, err := h.d.App.TurnGet(context.Background(), sid, tr.ID)
		if err == nil {
			switch got.Status.String() {
			case "COMPLETED", "FAILED", "CANCELLED", "INTERRUPTED":
				return h.firstRequest(before)
			}
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("turn %s never finished", tr.ID)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (h *keysHarness) firstRequest(before int) providers.Request {
	h.t.Helper()
	reqs := h.d.Fake().Requests()
	if len(reqs) <= before {
		h.t.Fatal("no model request")
	}
	return reqs[before]
}

// reqText is the system prompt and every message of a request: the
// instruction files and the memory index reach the model in the user
// context (the first user message), as in Claude Code 2.1.337.
func reqText(r providers.Request) string {
	var b strings.Builder
	b.WriteString(r.System)
	for _, m := range r.Messages {
		b.WriteString("\n" + m.Text())
	}
	return b.String()
}

func toolNames(r providers.Request) map[string]bool {
	out := map[string]bool{}
	for _, d := range r.Tools {
		out[d.Name] = true
	}
	return out
}

// claudeMd: the managed settings' text joins the prompt as managed
// memory; claudeMdExcludes keeps a project CLAUDE.md out.
func TestSettingsClaudeMdAndExcludes(t *testing.T) {
	h := startKeys(t, `{"claudeMd": "Always answer in French."}`)
	if err := os.WriteFile(filepath.Join(h.ws, "CLAUDE.md"), []byte("project rule XYZ"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := h.turn(h.session(nil), "hi")
	if !strings.Contains(reqText(r), "Always answer in French.") || !strings.Contains(reqText(r), "organization-managed policy instructions") {
		t.Fatalf("managed claudeMd missing from the prompt:\n%s", reqText(r))
	}
	if !strings.Contains(reqText(r), "project rule XYZ") {
		t.Fatal("project CLAUDE.md missing")
	}
	r = h.turn(h.session(map[string]any{"claudeMdExcludes": []any{"**/ws/CLAUDE.md"}}), "hi")
	if strings.Contains(reqText(r), "project rule XYZ") {
		t.Fatal("excluded CLAUDE.md still loaded")
	}
	if !strings.Contains(reqText(r), "Always answer in French.") {
		t.Fatal("the managed text cannot be excluded")
	}
}

// autoMemoryEnabled false: no memory section.
// autoMemoryDirectory moves the project memory; a project-settings value
// is ignored.
func TestSettingsAutoMemory(t *testing.T) {
	h := startKeys(t, "")
	r := h.turn(h.session(nil), "hi")
	if !strings.Contains(reqText(r), "# Memory") {
		t.Fatal("memory missing by default")
	}
	r = h.turn(h.session(map[string]any{"autoMemoryEnabled": false}), "hi")
	if strings.Contains(reqText(r), "# Memory") {
		t.Fatal("memory still offered with autoMemoryEnabled false")
	}

	custom := filepath.Join(h.dir, "mem")
	if err := os.MkdirAll(custom, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(custom, "MEMORY.md"), []byte("- custom index line"), 0o644); err != nil {
		t.Fatal(err)
	}
	r = h.turn(h.session(map[string]any{"autoMemoryDirectory": custom}), "hi")
	if !strings.Contains(reqText(r), "custom index line") {
		t.Fatalf("custom memory directory not used:\n%s", reqText(r))
	}
	if err := os.MkdirAll(filepath.Join(h.ws, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.ws, ".claude", "settings.json"), []byte(`{"autoMemoryDirectory": "`+custom+`"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	r = h.turn(h.session(nil), "hi")
	if strings.Contains(reqText(r), "custom index line") {
		t.Fatal("autoMemoryDirectory from the project settings must be ignored")
	}
}

// plansDirectory puts the session's plan file under the project root.
func TestSettingsPlansDirectory(t *testing.T) {
	h := startKeys(t, "")
	sid := h.session(map[string]any{"plansDirectory": "docs/plans"})
	var plan struct {
		Path string `json:"path"`
	}
	if err := h.c.Do(context.Background(), "plan.update", map[string]any{"session_id": sid, "content": "# Plan"}, &plan); err != nil {
		t.Fatal(err)
	}
	// The file is named with Claude Code's plan slug (PROMPT-20).
	wantDir := filepath.Join(h.ws, "docs", "plans")
	if real, err := filepath.EvalSymlinks(wantDir); err == nil {
		wantDir = real
	}
	if got, _ := filepath.EvalSymlinks(plan.Path); filepath.Dir(got) != wantDir || filepath.Ext(got) != ".md" {
		t.Fatalf("plan at %s, want a .md file in %s", plan.Path, wantDir)
	}
	// Outside the project: the default directory.
	sid = h.session(map[string]any{"plansDirectory": "../out"})
	if err := h.c.Do(context.Background(), "plan.update", map[string]any{"session_id": sid, "content": "# Plan"}, &plan); err != nil {
		t.Fatal(err)
	}
	// (The plan's random slug may itself contain "out", as
	// robust-sprouting-volcano does: look at the directory only.)
	if strings.HasPrefix(plan.Path, h.ws) || filepath.Base(filepath.Dir(plan.Path)) == "out" {
		t.Fatalf("plan at %s", plan.Path)
	}
}

// fileCheckpointingEnabled: the user's false applies to an interactive
// session only; the administrator's false applies to every session.
func TestSettingsFileCheckpointingEnabled(t *testing.T) {
	h := startKeys(t, "")
	ctx := context.Background()
	interactive := func(flag map[string]any) string {
		params := map[string]any{"name": "s", "workspace_path": h.ws, "interactive": true, "settings": flag}
		var created struct {
			ID string `json:"id"`
		}
		if err := h.c.Do(ctx, "session.create", params, &created); err != nil {
			t.Fatal(err)
		}
		return created.ID
	}
	if !h.d.App.FileCheckpointingEnabled(ctx, h.session(nil)) {
		t.Fatal("off by default")
	}
	if h.d.App.FileCheckpointingEnabled(ctx, interactive(map[string]any{"fileCheckpointingEnabled": false})) {
		t.Fatal("interactive session: false ignored")
	}
	if !h.d.App.FileCheckpointingEnabled(ctx, h.session(map[string]any{"fileCheckpointingEnabled": false})) {
		t.Fatal("program session: only the administrator's false applies")
	}
	m := startKeys(t, `{"fileCheckpointingEnabled": false}`)
	if m.d.App.FileCheckpointingEnabled(ctx, m.session(nil)) {
		t.Fatal("managed false ignored")
	}
}

// todoFeatureEnabled false: the task tools (opted in) are not offered.
func TestSettingsTodoFeatureEnabled(t *testing.T) {
	h := startKeys(t, "", func(c *config.Config) { c.Tools.OptIn = []string{"TaskCreate"} })
	if !toolNames(h.turn(h.session(nil), "hi"))["TaskCreate"] {
		t.Fatal("TaskCreate missing by default")
	}
	// Claude Code's "Enable the todo / task tracking panel": false hides
	// the client's panel only; the model keeps the tools (owner decision
	// 2026-12-08).
	if !toolNames(h.turn(h.session(map[string]any{"todoFeatureEnabled": false}), "hi"))["TaskCreate"] {
		t.Fatal("TaskCreate not offered with todoFeatureEnabled false")
	}
}

// agent: the main thread runs as the named definition: its prompt
// replaces the base prompt and its tools restrict the session's.
func TestSettingsMainThreadAgent(t *testing.T) {
	h := startKeys(t, "")
	dir := filepath.Join(h.dir, "agents")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	def := "---\nname: reviewer\ndescription: Reviews code\ntools: Read, Grep\n---\nYou are the REVIEWER agent.\n"
	if err := os.WriteFile(filepath.Join(dir, "reviewer.md"), []byte(def), 0o644); err != nil {
		t.Fatal(err)
	}
	// Both definitions exist before the first session: agent folders are
	// held as first read until the watcher reports a change or a reload
	// (Claude Code; OWN-064), so a file written after it is not seen yet.
	starter := "---\nname: starter\ndescription: Starts\ninitialPrompt: KICKOFF-TEXT\n---\nYou start.\n"
	if err := os.WriteFile(filepath.Join(dir, "starter.md"), []byte(starter), 0o644); err != nil {
		t.Fatal(err)
	}
	r := h.turn(h.session(map[string]any{"agent": "reviewer"}), "hi")
	if !strings.HasPrefix(r.System, "You are sxh, a CLI for Claude.\nYou are the REVIEWER agent.") {
		t.Fatalf("agent prompt does not replace the base prompt:\n%s", r.System)
	}
	names := toolNames(r)
	if !names["Read"] || names["Bash"] || names["Write"] {
		t.Fatalf("tools not restricted: %v", names)
	}
	// initialPrompt (Claude Code): prepended to the session's first
	// prompt, not to later ones.
	sid := h.session(map[string]any{"agent": "starter"})
	if got := r2text(h.turn(sid, "first")); !strings.Contains(got, "KICKOFF-TEXT\n\nfirst") {
		t.Fatalf("initialPrompt not prepended: %q", got)
	}
	if got := r2text(h.turn(sid, "second")); strings.Contains(got, "KICKOFF-TEXT\n\nsecond") {
		t.Fatalf("initialPrompt prepended twice: %q", got)
	}
	// Unknown agent: default behaviour.
	r = h.turn(h.session(map[string]any{"agent": "nobody"}), "hi")
	if strings.Contains(r.System, "REVIEWER") || !toolNames(r)["Bash"] {
		t.Fatal("unknown agent changed the session")
	}
}

func gitInit(t *testing.T, dir string, files ...string) {
	t.Helper()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	run("init", "-q")
	for _, f := range files {
		p := filepath.Join(dir, f)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, []byte(f), 0o644)
	}
	run("add", ".")
	run("commit", "-qm", "init")
}

// worktree.sparsePaths and worktree.symlinkDirectories shape the
// worktree EnterWorktree makes.
func TestSettingsWorktreeSparseAndSymlinks(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	h := startKeys(t, "")
	gitInit(t, h.ws, "a/x.txt", "b/y.txt")
	if err := os.MkdirAll(filepath.Join(h.ws, "deps"), 0o755); err != nil {
		t.Fatal(err)
	}
	sid := h.session(map[string]any{"worktree": map[string]any{"sparsePaths": []any{"a"}, "symlinkDirectories": []any{"deps"}, "baseRef": "head"},
		"permissions": map[string]any{"allow": []any{"EnterWorktree"}}})
	args, _ := json.Marshal(map[string]string{"name": "w1"})
	h.turn(sid, "go", fake.ToolCallStep{CallID: "c1", Tool: "EnterWorktree", Args: args}, fake.TextStep{Chunks: []string{"done"}})
	real, _ := filepath.EvalSymlinks(h.ws)
	wt := filepath.Join(real, builtin.WorktreeDir, "w1")
	if _, err := os.Stat(filepath.Join(wt, "a", "x.txt")); err != nil {
		reqs := h.d.Fake().Requests()
		t.Fatalf("worktree missing: %v\n%+v", err, reqs[len(reqs)-1].Messages[len(reqs[len(reqs)-1].Messages)-1])
	}
	if _, err := os.Stat(filepath.Join(wt, "b")); err == nil {
		t.Fatal("sparse checkout ignored")
	}
	if fi, err := os.Lstat(filepath.Join(wt, "deps")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("deps not linked")
	}
}

// worktree.bgIsolation: a background session cannot write in the shared
// checkout until it isolates; "none" lifts the guard.
func TestSettingsWorktreeBgIsolation(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	h := startKeys(t, "")
	gitInit(t, h.ws, "a.txt")
	write := func(flag map[string]any, extra ...string) providers.Request {
		sid := h.session(flag)
		changes := map[string]any{"session_id": sid, "background": "true"}
		for i := 0; i+1 < len(extra); i += 2 {
			changes[extra[i]] = extra[i+1]
		}
		if err := h.c.Do(context.Background(), "session.configure", changes, nil); err != nil {
			t.Fatal(err)
		}
		args, _ := json.Marshal(map[string]string{"file_path": filepath.Join(h.ws, "new.txt"), "content": "x"})
		h.turn(sid, "go", fake.ToolCallStep{CallID: "w1", Tool: "Write", Args: args}, fake.TextStep{Chunks: []string{"done"}})
		reqs := h.d.Fake().Requests()
		return reqs[len(reqs)-1]
	}
	allow := map[string]any{"permissions": map[string]any{"allow": []any{"Write"}}}
	r := write(allow)
	if !strings.Contains(fmt.Sprint(r.Messages[len(r.Messages)-1]), "This background session hasn't isolated its changes yet") {
		t.Fatalf("write not blocked: %+v", r.Messages[len(r.Messages)-1])
	}
	if _, err := os.Stat(filepath.Join(h.ws, "new.txt")); err == nil {
		t.Fatal("file written")
	}
	// hubfollow: a shared dispatch of an agents view is a background
	// session with bg_isolation "none" (feature session_bg_isolation).
	r = write(allow, "bg_isolation", "none")
	if _, err := os.Stat(filepath.Join(h.ws, "new.txt")); err != nil {
		t.Fatalf("bg_isolation none: write refused: %+v", r.Messages[len(r.Messages)-1])
	}
	_ = os.Remove(filepath.Join(h.ws, "new.txt"))
	if err := h.c.Do(context.Background(), "session.configure", map[string]any{"session_id": h.session(allow), "bg_isolation": "elsewhere"}, nil); err == nil {
		t.Fatal("bg_isolation accepted an unknown value")
	}
	r = write(map[string]any{"permissions": allow["permissions"], "worktree": map[string]any{"bgIsolation": "none"}})
	if _, err := os.Stat(filepath.Join(h.ws, "new.txt")); err != nil {
		t.Fatalf("bgIsolation none: write refused: %+v", r.Messages[len(r.Messages)-1])
	}
}

// D353-61 (Claude Code 2.1.353, captures cc-2.1.353/bg-no-commits): a
// background session in a repository with no commits edits the folder
// itself after EnterWorktree finds no commit, until the first commit.
func TestSettingsWorktreeBgNoCommits(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	h := startKeys(t, "")
	cmd := exec.Command("git", "init", "-q")
	cmd.Dir = h.ws
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %s", out)
	}
	sid := h.session(map[string]any{"permissions": map[string]any{"allow": []any{"Write", "Bash", "EnterWorktree"}}})
	if err := h.c.Do(context.Background(), "session.configure", map[string]any{"session_id": sid, "background": "true"}, nil); err != nil {
		t.Fatal(err)
	}
	call := func(id, tool string, in map[string]string) fake.Step {
		args, _ := json.Marshal(in)
		return fake.ToolCallStep{CallID: id, Tool: tool, Args: args}
	}
	write := func(id, name string) fake.Step {
		return call(id, "Write", map[string]string{"file_path": filepath.Join(h.ws, name), "content": name})
	}
	h.turn(sid, "go",
		write("w1", "one.txt"),
		call("e1", "EnterWorktree", map[string]string{"name": "wt"}),
		write("w2", "two.txt"),
		call("b1", "Bash", map[string]string{"command": "git -c user.name=t -c user.email=t@t add -A . && git -c user.name=t -c user.email=t@t commit -qm first && echo committed"}),
		write("w3", "three.txt"),
		fake.TextStep{Chunks: []string{"done"}})
	reqs := h.d.Fake().Requests()
	all := fmt.Sprint(reqs[len(reqs)-1].Messages)
	for _, want := range []string{"This background session hasn't isolated its changes yet", workspace.NoCommitsInPlaceText, "committed"} {
		if !strings.Contains(all, want) {
			t.Fatalf("missing %q in %s", want, all)
		}
	}
	for name, there := range map[string]bool{"one.txt": false, "two.txt": true, "three.txt": false} {
		if _, err := os.Stat(filepath.Join(h.ws, name)); (err == nil) != there {
			t.Fatalf("%s written = %v, want %v", name, err == nil, there)
		}
	}
	if strings.Contains(all, "No worktree was made: ") {
		t.Fatalf("prefix kept: %s", all)
	}
}

// bashEditDiffEnabled: a shell command's working-tree changes are
// recorded on its tool_result item; a project true alone does not turn
// the diff on in the default mode.
func TestSettingsBashEditDiff(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	t.Setenv("CLAUDE_CODE_BASH_EDIT_DIFF", "")
	os.Unsetenv("CLAUDE_CODE_BASH_EDIT_DIFF")
	h := startKeys(t, "")
	gitInit(t, h.ws, "a.txt")
	run := func(flag map[string]any, cmd string) map[string]any {
		sid := h.session(flag)
		args, _ := json.Marshal(map[string]string{"command": cmd})
		h.turn(sid, "go", fake.ToolCallStep{CallID: "s1", Tool: "Bash", Args: args}, fake.TextStep{Chunks: []string{"done"}})
		list, err := h.d.App.ConversationList(context.Background(), sid, 0, 1000)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range list {
			if it.Type == conversation.ToolResult {
				var c map[string]any
				_ = json.Unmarshal(it.Content, &c)
				return c
			}
		}
		t.Fatal("no tool result")
		return nil
	}
	allow := map[string]any{"allow": []any{"Bash"}}
	// A PostToolUse hook receives the changed files in tool_response.
	hookOut := filepath.Join(t.TempDir(), "post.json")
	hook := map[string]any{"PostToolUse": []any{map[string]any{"matcher": "*",
		"hooks": []any{map[string]any{"type": "command", "command": "cat > " + hookOut}}}}}
	c := run(map[string]any{"permissions": allow, "bashEditDiffEnabled": true, "hooks": hook}, "printf 'one\\ntwo\\n' > a.txt && echo new > b.txt")
	raw, err := os.ReadFile(hookOut)
	if err != nil || !strings.Contains(string(raw), `"bashEditDiff"`) || !strings.Contains(string(raw), "b.txt") {
		t.Fatalf("PostToolUse input has no bashEditDiff (%v): %.300s", err, raw)
	}
	d, ok := c["bashEditDiff"].(map[string]any)
	if !ok {
		t.Fatalf("no bashEditDiff: %v", c)
	}
	changed := fmt.Sprint(d["changedFiles"])
	if !strings.Contains(changed, "a.txt") || !strings.Contains(changed, "b.txt") || !strings.Contains(fmt.Sprint(d["createdFiles"]), "b.txt") {
		t.Fatalf("diff: %v", d)
	}
	if files, _ := d["files"].([]any); len(files) != 2 {
		t.Fatalf("files: %v", d["files"])
	}
	// OWN-022: a plain git command that moves the working tree is not
	// diffed; its result says so (Claude Code's skipped).
	c = run(map[string]any{"permissions": allow, "bashEditDiffEnabled": true}, "git checkout .")
	if d, _ := c["bashEditDiff"].(map[string]any); d["skipped"] != true || len(d) != 3 {
		t.Fatalf("git checkout .: bashEditDiff %v", c["bashEditDiff"])
	}
	if err := os.MkdirAll(filepath.Join(h.ws, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.ws, ".claude", "settings.json"), []byte(`{"bashEditDiffEnabled": true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	c = run(map[string]any{"permissions": allow}, "echo again >> a.txt")
	if _, ok := c["bashEditDiff"]; ok {
		t.Fatal("a project true turned the diff on in the default mode")
	}
}

// modelProposedGoals: SetGoal sets a goal directly in "auto"
// with ask_user false; "alwaysAsk" asks the user; "disabled" withholds
// the goal tools. The tools are behind goals.model_tools, off by default
// as Claude Code 2.1.346's gate (knowledge 01:20).
func TestSettingsModelProposedGoals(t *testing.T) {
	h := startKeys(t, "", func(c *config.Config) { c.Goals.ModelTools = true })
	ctx := context.Background()
	interactive := func(flag map[string]any) string {
		var created struct {
			ID string `json:"id"`
		}
		params := map[string]any{"name": "s", "workspace_path": h.ws, "interactive": true, "settings": flag}
		if err := h.c.Do(ctx, "session.create", params, &created); err != nil {
			t.Fatal(err)
		}
		if _, err := h.c.SessionAttach(ctx, created.ID, "controller"); err != nil {
			t.Fatal(err)
		}
		if _, err := h.c.SessionConfigure(ctx, created.ID, client.ConfigureOptions{PermissionMode: client.String("default")}); err != nil {
			t.Fatal(err)
		}
		return created.ID
	}
	setArgs, _ := json.Marshal(map[string]any{"condition": "go test ./... exits 0", "ask_user": false})

	sid := interactive(nil)
	r := h.turn(sid, "go", fake.ToolCallStep{CallID: "g1", Tool: "SetGoal", Args: setArgs}, fake.TextStep{Chunks: []string{"ok"}})
	if n := toolNames(r); !n["SetGoal"] || !n["GetGoal"] || !n["PauseGoal"] {
		t.Fatalf("goal tools missing: %v", n)
	}
	g, err := application.GoalsOf(h.d.App).Get(ctx, sid)
	if err != nil || g.Condition != "go test ./... exits 0" {
		t.Fatalf("goal not set directly: %+v %v", g, err)
	}
	_, _ = application.GoalsOf(h.d.App).Clear(ctx, sid, "")

	sid = interactive(map[string]any{"modelProposedGoals": "disabled"})
	if n := toolNames(h.turn(sid, "hi")); n["SetGoal"] || n["PauseGoal"] {
		t.Fatal("goal tools offered while disabled")
	}

	// alwaysAsk: the proposal waits for the user's answer.
	sid = interactive(map[string]any{"modelProposedGoals": "alwaysAsk"})
	h.d.Fake().SetSteps(fake.ToolCallStep{CallID: "g2", Tool: "SetGoal", Args: setArgs}, fake.TextStep{Chunks: []string{"ok"}})
	tr, err := h.c.TurnSubmitWith(ctx, sid, "go", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var interaction string
	var question string
	deadline := time.Now().Add(20 * time.Second)
	for interaction == "" && time.Now().Before(deadline) {
		envs, _ := h.d.App.EventsReplay(ctx, sid, 0, 1000, []string{"interaction.requested"})
		for _, e := range envs {
			var p struct {
				ID      string `json:"interaction_id"`
				Payload struct {
					Questions []struct {
						Question string `json:"question"`
					} `json:"questions"`
				} `json:"payload"`
			}
			_ = json.Unmarshal(e.Payload, &p)
			interaction = p.ID
			if len(p.Payload.Questions) > 0 {
				question = p.Payload.Questions[0].Question
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if interaction == "" {
		t.Fatal("no approval asked in alwaysAsk")
	}
	if _, err := h.c.InteractionAnswer(ctx, interaction, map[string]any{"answers": map[string]any{question: "Yes, set this goal"}}, ""); err != nil {
		t.Fatal(err)
	}
	for time.Now().Before(deadline) {
		if got, err := h.d.App.TurnGet(ctx, sid, tr.ID); err == nil && got.Status.String() == "COMPLETED" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if g, err := application.GoalsOf(h.d.App).Get(ctx, sid); err != nil || g.Condition != "go test ./... exits 0" {
		t.Fatalf("approved goal not set: %+v %v", g, err)
	}
}

// doneMeansMerged adds its section to the system prompt.
func TestSettingsDoneMeansMerged(t *testing.T) {
	h := startKeys(t, "")
	if strings.Contains(h.turn(h.session(nil), "hi").System, "# Done means merged") {
		t.Fatal("section without the setting")
	}
	if !strings.Contains(h.turn(h.session(map[string]any{"doneMeansMerged": true}), "hi").System, application.DoneMeansMergedSection) {
		t.Fatal("section missing")
	}
}

// r2text is the text of a request's messages.
func r2text(r providers.Request) string {
	var b strings.Builder
	for _, m := range r.Messages {
		b.WriteString(m.Text())
		b.WriteString("\n")
	}
	return b.String()
}

// Knowledge 01:20: Claude Code 2.1.346 offers SetGoal, GetGoal and
// PauseGoal neither inline nor deferred (its gate is a server flag), so
// sxh does not offer them by default; /goal still sets a goal.
func TestGoalToolsAreNotOfferedByDefault(t *testing.T) {
	h := startKeys(t, "")
	ctx := context.Background()
	var created struct {
		ID string `json:"id"`
	}
	if err := h.c.Do(ctx, "session.create", map[string]any{"name": "s", "workspace_path": h.ws, "interactive": true}, &created); err != nil {
		t.Fatal(err)
	}
	if _, err := h.c.SessionAttach(ctx, created.ID, "controller"); err != nil {
		t.Fatal(err)
	}
	n := toolNames(h.turn(created.ID, "hi"))
	for _, name := range []string{"SetGoal", "GetGoal", "PauseGoal"} {
		if n[name] {
			t.Fatalf("%s offered without goals.model_tools: %v", name, n)
		}
	}
	var listed struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := h.c.Do(ctx, "tools.list", map[string]any{}, &listed); err != nil {
		t.Fatal(err)
	}
	for _, tl := range listed.Tools {
		if tl.Name == "SetGoal" || tl.Name == "GetGoal" || tl.Name == "PauseGoal" {
			t.Fatalf("tools.list has %s without goals.model_tools", tl.Name)
		}
	}
	if _, err := application.GoalsOf(h.d.App).Set(ctx, goals.SetSpec{SessionID: created.ID, Condition: "go test ./... exits 0", SetBy: "user", NoStart: true}); err != nil {
		t.Fatalf("/goal must still set a goal: %v", err)
	}
	if g, err := application.GoalsOf(h.d.App).Get(ctx, created.ID); err != nil || g.Condition != "go test ./... exits 0" {
		t.Fatalf("goal: %+v %v", g, err)
	}
}
