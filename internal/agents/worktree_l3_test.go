package agents_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/workspace"
	"github.com/sxh-io/sxh/internal/workspace/wtlock"
)

// gitRepo makes dir a git repository with one commit.
func gitRepo(t *testing.T, dir string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	if err := os.WriteFile(filepath.Join(dir, "README"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"add", "README"},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "init"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

func gitBranches(t *testing.T, dir string) string {
	t.Helper()
	cmd := exec.Command("git", "branch", "--list")
	cmd.Dir = dir
	out, _ := cmd.CombinedOutput()
	return string(out)
}

func toolCall(id, name string, args map[string]any) fake.ToolCall {
	raw, _ := json.Marshal(args)
	return fake.ToolCall{ID: id, Name: name, Args: raw}
}

// allTools allows every tool these tests call.
func allowTools(c *config.Config) {
	c.Permissions.Rules = []config.RuleConfig{{Tools: []string{
		"EnterWorktree", "ExitWorktree", "Write", "Bash", "task",
	}, Effect: "allow"}}
}

// allToolResults concatenates every tool result the fake model was sent.
func allToolResults(f *fake.Fake) string {
	var b strings.Builder
	for _, r := range f.Requests() {
		for _, m := range r.Messages {
			b.WriteString(toolResultText(m))
		}
	}
	return b.String()
}

func realPath(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// TOOL-50..TOOL-52: EnterWorktree moves the session into a new worktree
// (workspace root, shell cwd, file tools) within the same turn and the
// next; ExitWorktree refuses to remove a worktree holding work without
// discard_changes, then moves the session back and removes worktree and
// branch.
func TestEnterExitWorktreeMovesSession(t *testing.T) {
	h := start(t, allowTools)
	gitRepo(t, h.ws)
	root := realPath(t, h.ws)
	wt := filepath.Join(root, ".sxh-worktrees", "feat")
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "in", Match: "^go in$", Steps: []fake.ScriptStep{
			calls(toolCall("e1", "EnterWorktree", map[string]any{"name": "feat"})), // the Claude Code name is an alias
			calls(toolCall("s1", "Bash", map[string]any{"command": "pwd"})),
			calls(toolCall("w1", "Write", map[string]any{"path": "new.txt", "content": "x\n"})),
			calls(toolCall("e2", "EnterWorktree", map[string]any{"name": "other"})),
			text("in"),
		}},
		{Name: "again", Match: "^again$", Steps: []fake.ScriptStep{
			calls(toolCall("s2", "Bash", map[string]any{"command": "pwd"})),
			text("again"),
		}},
		{Name: "out", Match: "^go out$", Steps: []fake.ScriptStep{
			calls(toolCall("x1", "ExitWorktree", map[string]any{"action": "remove"})),
			calls(toolCall("x2", "ExitWorktree", map[string]any{"action": "remove", "discard_changes": true})),
			calls(toolCall("s3", "Bash", map[string]any{"command": "pwd"})),
			calls(toolCall("x3", "ExitWorktree", map[string]any{"action": "keep"})),
			text("out"),
		}},
	}})
	sid := h.session("wt", "controller")
	h.waitTurn(sid, h.submit(sid, "go in"), "COMPLETED")

	sess, err := h.d.App.SessionGet(h.ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	if sess.WorkspacePath != wt {
		t.Fatalf("workspace after enter = %q, want %q", sess.WorkspacePath, wt)
	}
	if _, err := os.Stat(filepath.Join(wt, "new.txt")); err != nil {
		t.Fatalf("Write after the move did not land in the worktree: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "new.txt")); err == nil {
		t.Fatal("Write after the move landed in the original checkout")
	}
	res := allToolResults(h.d.Fake())
	for _, want := range []string{
		"Created worktree at \u201c" + wt + "\u201d on branch \u201cworktree-feat\u201d. The session is now working in the worktree.",
		wt + "\n", // pwd in the same turn
		"Already in a worktree session. Pass `path` to switch into another existing worktree",
	} {
		if !strings.Contains(res, want) {
			t.Fatalf("missing %q in tool results:\n%s", want, res)
		}
	}
	if !strings.Contains(gitBranches(t, root), "worktree-feat") {
		t.Fatalf("branch missing: %s", gitBranches(t, root))
	}
	if ev := h.events(sid, "workspace.moved"); len(ev) != 1 || payload(ev[0])["workspace_path"] != wt || payload(ev[0])["action"] != "enter" {
		t.Fatalf("workspace.moved: %+v", ev)
	}

	// The session's lock: Claude Code 2.1.358's form, with sxh's name.
	if reason, locked := wtlock.State(h.ctx, root, wt); !locked || !strings.HasPrefix(reason, "sxh session feat (pid ") {
		t.Fatalf("the worktree's lock after EnterWorktree: %q %v", reason, locked)
	}

	// The next turn runs in the worktree too.
	h.waitTurn(sid, h.submit(sid, "again"), "COMPLETED")
	if n := strings.Count(allToolResults(h.d.Fake()), wt+"\n"); n < 2 {
		t.Fatalf("the next turn's shell did not start in the worktree (%d)", n)
	}

	h.waitTurn(sid, h.submit(sid, "go out"), "COMPLETED")
	// ExitWorktree with action remove took the locked worktree away
	// (git refuses a locked one: the lock was released first).
	if _, err := os.Stat(wt); err == nil {
		t.Fatal("ExitWorktree remove left the locked worktree")
	}
	if out, _ := exec.Command("git", "-C", root, "worktree", "list", "--porcelain").CombinedOutput(); strings.Contains(string(out), wt) {
		t.Fatalf("the worktree is still registered:\n%s", out)
	}
	res = allToolResults(h.d.Fake())
	for _, want := range []string{
		"Worktree has 1 uncommitted file. Removing will discard this work permanently. Confirm with the user, then re-invoke with discard_changes: true",
		"Exited and removed worktree at \u201c" + wt + "\u201d. Discarded 1 uncommitted file. Session is now back in \u201c" + root + "\u201d.",
		root + "\n",
		"No-op: there is no active EnterWorktree session to exit.",
	} {
		if !strings.Contains(res, want) {
			t.Fatalf("missing %q in tool results:\n%s", want, res)
		}
	}
	// The same facts as an object (Claude Code 2.1.358, live, 2026-12-30:
	// stream-json's tool_use_result).
	var facts strings.Builder
	for _, it := range h.items(sid) {
		b, _ := json.Marshal(it.Content)
		facts.Write(b)
	}
	for _, want := range []string{
		`"worktreeBranch":"worktree-feat","worktreePath":"` + wt + `"}`,
		`"action":"remove","discardedCommits":0,"discardedFiles":1,"message":"Exited and removed worktree at `,
		`"originalCwd":"` + root + `","originalCwdMissing":false,"removed":true,"restoredCwd":"` + root + `","worktreeBranch":"worktree-feat","worktreePath":"` + wt + `"}`,
	} {
		if !strings.Contains(facts.String(), want) {
			t.Errorf("missing %s in:\n%s", want, facts.String())
		}
	}
	sess, _ = h.d.App.SessionGet(h.ctx, sid)
	if sess.WorkspacePath != root || sess.Config["shell.cwd"] != "" || sess.Config["worktree.session"] != "" {
		t.Fatalf("after exit: workspace %q config %v", sess.WorkspacePath, sess.Config)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatalf("worktree still on disk: %v", err)
	}
	if strings.Contains(gitBranches(t, root), "worktree-feat") {
		t.Fatalf("branch not deleted: %s", gitBranches(t, root))
	}
	if ev := h.events(sid, "workspace.moved"); len(ev) != 2 || payload(ev[1])["workspace_path"] != root || payload(ev[1])["action"] != "exit" {
		t.Fatalf("workspace.moved: %+v", ev)
	}
}

// TOOL-51: EnterWorktree with path enters a registered worktree, refuses
// one git does not list, and ExitWorktree keeps a worktree it did not
// make (remove is refused).
func TestEnterExistingWorktreeByPath(t *testing.T) {
	h := start(t, allowTools)
	gitRepo(t, h.ws)
	root := realPath(t, h.ws)
	other := filepath.Join(h.d.Dir, "other-wt")
	cmd := exec.Command("git", "worktree", "add", "-q", "-b", "side", other)
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	other = realPath(t, other)
	if out, err := exec.Command("git", "-C", root, "worktree", "add", "-q", "-b", "side2", other+"2").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	link := filepath.Join(root, ".sxh-worktrees", "lk")
	mkdirAll(t, filepath.Dir(link))
	if err := os.Symlink(other, link); err != nil {
		t.Fatal(err)
	}
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{Name: "p", Match: "^go$", Steps: []fake.ScriptStep{
		calls(toolCall("e0", "EnterWorktree", map[string]any{"name": "a", "path": other})),
		calls(toolCall("e1", "EnterWorktree", map[string]any{"name": "bad/../x"})),
		calls(toolCall("e2", "EnterWorktree", map[string]any{"path": h.d.Dir})),
		calls(toolCall("e4", "EnterWorktree", map[string]any{"path": link})),
		calls(toolCall("e3", "EnterWorktree", map[string]any{"path": other})),
		calls(toolCall("e5", "EnterWorktree", map[string]any{"path": other + "2"})),
		calls(toolCall("x1", "ExitWorktree", map[string]any{"action": "remove", "discard_changes": true})),
		calls(toolCall("x2", "ExitWorktree", map[string]any{"action": "keep"})),
		text("done"),
	}}}})
	sid := h.session("p", "approver")
	tid := h.submit(sid, "go")
	// A worktree outside .sxh-worktrees/ is asked about though a rule
	// allows the tool.
	asked := 0
	for h.waitTurn(sid, tid, "WAITING_FOR_APPROVAL", "COMPLETED") != "COMPLETED" {
		aps, err := h.d.App.ApprovalsList(h.ctx, sid, "PENDING")
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range aps {
			asked++
			if a.Tool != "EnterWorktree" {
				t.Fatalf("approval: %+v", a)
			}
			if _, err := h.c.Approve(h.ctx, a.ID, ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	if asked != 4 {
		t.Fatalf("asked %d times", asked)
	}
	res := allToolResults(h.d.Fake())
	for _, want := range []string{
		"Provide at most one of `name` or `path`, not both.",
		`Invalid worktree name \"bad/../x\": must not contain \".\" or \"..\" path segments`, // a validation issue (2.1.358)
		"is not a registered worktree of " + root,
		"Cannot enter worktree: " + link + " is not under " + filepath.Dir(link) + ". Switching from this session is limited to worktrees managed by sxh (created under .sxh-worktrees/ of this repository).",
		"Cannot enter worktree: " + other + "2 is not under " + filepath.Dir(link) + ".",
		"Entered worktree at \u201c" + other + "\u201d on branch \u201cside\u201d.",
		"This session is not the owner of the worktree at " + other,
		"Exited worktree. Your work is preserved at \u201c" + other + "\u201d on branch \u201cside\u201d. Session is now back in \u201c" + root + "\u201d.",
	} {
		if !strings.Contains(res, want) {
			t.Fatalf("missing %q in tool results:\n%s", want, res)
		}
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatalf("existing worktree removed: %v", err)
	}
	if sess, _ := h.d.App.SessionGet(h.ctx, sid); sess.WorkspacePath != root {
		t.Fatalf("workspace %q", sess.WorkspacePath)
	}
}

// TOOL-53: task with isolation "worktree" runs the child in its own
// worktree; an unchanged worktree is removed when the child ends, one
// with work is kept and named in the result; "remote" is refused.
func TestTaskIsolationWorktree(t *testing.T) {
	h := start(t, allowTools)
	gitRepo(t, h.ws)
	root := realPath(t, h.ws)
	iso := func(id, prompt string) fake.ToolCall {
		return toolCall(id, "Agent", map[string]any{"description": prompt, "prompt": prompt, "isolation": "worktree", "run_in_background": false})
	}
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^go$", Steps: []fake.ScriptStep{
			calls(toolCall("r1", "Agent", map[string]any{"description": "r", "prompt": "R", "isolation": "remote"})),
			calls(iso("t1", "CLEAN")),
			calls(iso("t2", "DIRTY")),
			text("done"),
		}},
		{Name: "clean", Match: "^CLEAN$", Steps: []fake.ScriptStep{
			calls(toolCall("p1", "Bash", map[string]any{"command": "pwd"})),
			// The worktree tools refuse an isolated agent, as Claude Code.
			calls(toolCall("p2", "ExitWorktree", map[string]any{"action": "keep"})),
			calls(toolCall("p3", "EnterWorktree", map[string]any{"name": "more"})),
			text("clean ok"),
		}},
		{Name: "dirty", Match: "^DIRTY$", Steps: []fake.ScriptStep{
			calls(toolCall("w1", "Write", map[string]any{"path": "work.txt", "content": "w\n"})),
			text("dirty ok"),
		}},
	}})
	sid := h.headlessSession("p", "controller")
	h.waitTurn(sid, h.submit(sid, "go"), "COMPLETED")
	res := allToolResults(h.d.Fake())
	for _, want := range []string{
		"ExitWorktree cannot be called from a subagent with a cwd override (isolation: \"worktree\" or explicit cwd) — it would mutate the parent session's process-wide working directory. This agent is already isolated; use Bash with `cd` for directory changes within it.",
		"EnterWorktree cannot create a worktree from a subagent with a cwd override (isolation: \"worktree\" or explicit cwd) — it would mutate the parent session's process-wide working directory. To switch this agent into an existing worktree managed by sxh (under .sxh-worktrees/ of this repository), call EnterWorktree with `path`. To work in any other directory, spawn an Agent with `cwd` set to it.",
	} {
		if !strings.Contains(res, want) {
			t.Fatalf("missing %q in:\n%s", want, res)
		}
	}
	if !strings.Contains(res, "Cannot launch remote agent:") {
		t.Fatalf("remote not refused:\n%s", res)
	}
	kids := h.children(sid)
	if len(kids) != 2 {
		t.Fatalf("children: %v", kids)
	}
	paths := map[string]string{}
	for _, id := range kids {
		c, err := h.d.App.SessionGet(h.ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(c.WorkspacePath, filepath.Join(root, ".sxh-worktrees", "agent-")) {
			t.Fatalf("child %s workspace %q is not an agent worktree", c.Name, c.WorkspacePath)
		}
		paths[c.Name] = c.WorkspacePath
	}
	if !strings.Contains(res, paths["CLEAN"]+"\n") {
		t.Fatalf("clean child's shell did not run in its worktree:\n%s", res)
	}
	if _, err := os.Stat(paths["CLEAN"]); !os.IsNotExist(err) {
		t.Fatalf("unchanged worktree kept: %v", err)
	}
	if _, err := os.Stat(filepath.Join(paths["DIRTY"], "work.txt")); err != nil {
		t.Fatalf("changed worktree removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "work.txt")); err == nil {
		t.Fatal("isolated child wrote into the shared checkout")
	}
	branch := "worktree-" + filepath.Base(paths["DIRTY"])
	if !strings.Contains(res, "worktreePath: "+paths["DIRTY"]+"\nworktreeBranch: "+branch) {
		t.Fatalf("kept worktree not named in the result:\n%s", res)
	}
	if strings.Contains(res, "worktreePath: "+paths["CLEAN"]) {
		t.Fatalf("removed worktree named in the result:\n%s", res)
	}
	if b := gitBranches(t, root); strings.Contains(b, filepath.Base(paths["CLEAN"])) || !strings.Contains(b, branch) {
		t.Fatalf("branches: %s", b)
	}
	// AGENT-15: subagent.started names the branch; agent.worktree says
	// what the worktree holds (AGENT-07: clients ask before stopping).
	branches := map[string]bool{}
	for _, e := range h.events(sid, "subagent.started") {
		p := payload(e)
		b, _ := p["worktree_branch"].(string)
		if b == "" || p["worktree_path"] == "" {
			t.Fatalf("subagent.started without the worktree: %v", p)
		}
		branches[b] = true
	}
	if !branches[branch] || len(branches) != 2 {
		t.Fatalf("started branches %v, want %s", branches, branch)
	}
	for _, id := range kids {
		c, _ := h.d.App.SessionGet(h.ctx, id)
		wt, err := h.d.App.Agents().Worktree(h.ctx, id)
		if err != nil || !wt.Isolated {
			t.Fatalf("agent.worktree %s: %+v %v", c.Name, wt, err)
		}
		switch c.Name {
		case "DIRTY":
			if !wt.Exists || wt.Files != 1 || wt.Commits != 0 || wt.Branch != branch || wt.Path != paths["DIRTY"] {
				t.Fatalf("dirty worktree: %+v", wt)
			}
		default:
			if wt.Exists || wt.Files != 0 {
				t.Fatalf("removed worktree: %+v", wt)
			}
		}
	}
	if wt, err := h.d.App.Agents().Worktree(h.ctx, sid); err != nil || wt.Isolated {
		t.Fatalf("the parent is not isolated: %+v %v", wt, err)
	}
}

// TestLiveWorktree drives EnterWorktree and ExitWorktree with a live
// model (opt-in: SXH_LIVE_OPENAI=1; SXH_LIVE_BASE_URL, SXH_LIVE_MODEL and
// SXH_LIVE_API_KEY default to the local gateway).
func TestLiveWorktree(t *testing.T) {
	if os.Getenv("SXH_LIVE_OPENAI") != "1" {
		t.Skip("set SXH_LIVE_OPENAI=1 to run live provider tests")
	}
	get := func(k, def string) string {
		if v := os.Getenv(k); v != "" {
			return v
		}
		return def
	}
	t.Setenv("SXH_LIVE_KEY_FOR_TEST", get("SXH_LIVE_API_KEY", "dummy"))
	h := start(t, allowTools, func(c *config.Config) {
		c.Providers.Registry["live"] = config.ProviderConfig{
			Type: "openai", Model: get("SXH_LIVE_MODEL", "gpt-6-luna"), BaseURL: get("SXH_LIVE_BASE_URL", "http://localhost:4000/v1"),
			APIKeyEnv: "SXH_LIVE_KEY_FOR_TEST", Timeout: config.Duration(3 * time.Minute),
		}
		c.Providers.Default = "live"
	})
	gitRepo(t, h.ws)
	root := realPath(t, h.ws)
	wt := filepath.Join(root, ".sxh-worktrees", "live-wt")
	sid := h.session("live", "controller")
	turn := func(input string) {
		t.Helper()
		id := h.submit(sid, input)
		deadline := time.Now().Add(4 * time.Minute)
		for time.Now().Before(deadline) {
			tr, err := h.d.App.TurnGet(h.ctx, sid, id)
			if err == nil && tr.Status.Terminal() {
				if tr.Status.String() != "COMPLETED" {
					t.Fatalf("turn ended %s: %s", tr.Status, tr.Error)
				}
				t.Logf("turn result: %s", tr.Result)
				return
			}
			time.Sleep(200 * time.Millisecond)
		}
		t.Fatal("turn did not end")
	}
	turn("Work in a worktree named live-wt (use the EnterWorktree tool). Then create the file hello.txt containing hi with Write, and run pwd with Bash. Report the pwd output.")
	if sess, _ := h.d.App.SessionGet(h.ctx, sid); sess.WorkspacePath != wt {
		t.Fatalf("workspace %q, want %q", sess.WorkspacePath, wt)
	}
	if _, err := os.Stat(filepath.Join(wt, "hello.txt")); err != nil {
		t.Fatalf("hello.txt not in the worktree: %v", err)
	}
	turn("I'm done with the worktree: exit it and remove it, and yes, discard its changes (I confirm).")
	if sess, _ := h.d.App.SessionGet(h.ctx, sid); sess.WorkspacePath != root {
		t.Fatalf("workspace after exit %q, want %q", sess.WorkspacePath, root)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatalf("worktree still there: %v", err)
	}
}

// TOOL-72: ExitWorktree remove refuses while a background process runs in
// the worktree (Claude Code's "Nothing was removed: task … is still
// running"), unless discard_changes is set.
func TestExitWorktreeRefusesWhileTaskRuns(t *testing.T) {
	h := start(t, allowTools)
	gitRepo(t, h.ws)
	root := realPath(t, h.ws)
	wt := filepath.Join(root, ".sxh-worktrees", "busy")
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "go", Match: "^go$", Steps: []fake.ScriptStep{
			calls(toolCall("e1", "EnterWorktree", map[string]any{"name": "busy"})),
			calls(toolCall("b1", "Bash", map[string]any{"command": "sleep 120", "run_in_background": true})),
			calls(toolCall("x1", "ExitWorktree", map[string]any{"action": "remove"})),
			calls(toolCall("x2", "ExitWorktree", map[string]any{"action": "remove", "discard_changes": true})),
			text("done"),
		}},
	}})
	sid := h.session("busy", "controller")
	h.waitTurn(sid, h.submit(sid, "go"), "COMPLETED")
	res := allToolResults(h.d.Fake())
	for _, want := range []string{
		"Nothing was removed: task ",
		"is still running and may be working in this worktree",
		"Exited and removed worktree at \u201c" + wt,
	} {
		if !strings.Contains(res, want) {
			t.Fatalf("missing %q in tool results:\n%s", want, res)
		}
	}
}

// D352-17: ExitWorktree remove keeps a worktree that has a disk or
// folder mounted inside it, with Claude Code 2.1.353's text (captures
// cc-2.1.353/worktree-mount): no reason, the paths in curly quotes.
func TestExitWorktreeKeepsAMountedWorktree(t *testing.T) {
	h := start(t, allowTools)
	gitRepo(t, h.ws)
	root := realPath(t, h.ws)
	wt := filepath.Join(root, ".sxh-worktrees", "mnt")
	t.Cleanup(workspace.SetMountPointsForTest("/", filepath.Join(wt, "m")))
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "go", Match: "^go$", Steps: []fake.ScriptStep{
			calls(toolCall("e1", "EnterWorktree", map[string]any{"name": "mnt"})),
			calls(toolCall("x1", "ExitWorktree", map[string]any{"action": "remove", "discard_changes": true})),
			text("done"),
		}},
	}})
	sid := h.session("mnt", "controller")
	h.waitTurn(sid, h.submit(sid, "go"), "COMPLETED")
	want := "Exited worktree but could not remove it. It is kept at \u201c" + wt + "\u201d. Session is now back in \u201c" + root + "\u201d."
	if res := allToolResults(h.d.Fake()); !strings.Contains(res, want) {
		t.Fatalf("missing %q in tool results:\n%s", want, res)
	}
	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("the worktree was removed: %v", err)
	}
}

// TERM-24: a session started in a worktree with `sxh -w --tmux` records
// its tmux session; ExitWorktree leaves it running and names it on keep,
// and kills it on remove, as Claude Code (2.1.337 ExitWorktree:
// "Tmux session <name> is still running; reattach with `tmux attach -t`
// and that name.", and `tmux kill-session -t <name>`).
func TestExitWorktreeAndTmuxSession(t *testing.T) {
	h := start(t, allowTools)
	gitRepo(t, h.ws)
	// A tmux that records its arguments.
	bin := t.TempDir()
	log := filepath.Join(bin, "tmux.log")
	if err := os.WriteFile(filepath.Join(bin, "tmux"), []byte("#!/bin/sh\necho \"$@\" >> "+log+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "keep", Match: "^keep$", Steps: []fake.ScriptStep{
			calls(toolCall("k1", "ExitWorktree", map[string]any{"action": "keep"})), text("kept"),
		}},
		{Name: "remove", Match: "^remove$", Steps: []fake.ScriptStep{
			calls(toolCall("r1", "ExitWorktree", map[string]any{"action": "remove"})), text("removed"),
		}},
	}})
	open := func(name string) (string, string) {
		t.Helper()
		var r struct {
			ID       string `json:"id"`
			Worktree struct {
				Path string `json:"path"`
			} `json:"worktree"`
		}
		if err := h.c.Do(h.ctx, "session.create_worktree", map[string]any{
			"name": name, "workspace_path": h.ws, "idempotency_key": "k-" + name, "worktree": map[string]any{"name": name},
		}, &r); err != nil {
			t.Fatal(err)
		}
		if _, err := h.c.SessionAttach(h.ctx, r.ID, "controller"); err != nil {
			t.Fatal(err)
		}
		if err := h.c.Do(h.ctx, "session.update", map[string]any{"session_id": r.ID, "merge_metadata": map[string]string{"tmux_session": "repo_worktree-" + name}}, nil); err != nil {
			t.Fatal(err)
		}
		return r.ID, r.Worktree.Path
	}

	sid, wt := open("one")
	h.waitTurn(sid, h.submit(sid, "keep"), "COMPLETED")
	res := allToolResults(h.d.Fake())
	if want := "Exited worktree. Your work is preserved at \u201c" + wt + "\u201d on branch \u201csxh/one\u201d. Session is now back in \u201c" + realPath(t, h.ws) + "\u201d. Tmux session repo_worktree-one is still running; reattach with `tmux attach -t` and that name."; !strings.Contains(res, want) {
		t.Fatalf("missing %q in:\n%s", want, res)
	}
	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("kept worktree is gone: %v", err)
	}
	if b, _ := os.ReadFile(log); len(b) != 0 {
		t.Fatalf("keep ran tmux: %s", b)
	}
	sess, err := h.d.App.SessionGet(h.ctx, sid)
	if err != nil || sess.WorkspacePath != realPath(t, h.ws) || sess.Metadata["tmux_session"] != "" {
		t.Fatalf("session after keep: %v %+v", err, sess)
	}

	sid, wt = open("two")
	// A lock on the branch's ref makes git refuse to delete it: the
	// result says so (Claude Code 2.1.351's ExitWorktree text).
	lock := filepath.Join(realPath(t, h.ws), ".git", "refs", "heads", "sxh", "two.lock")
	if err := os.WriteFile(lock, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	h.waitTurn(sid, h.submit(sid, "remove"), "COMPLETED")
	_ = os.Remove(lock)
	if res := allToolResults(h.d.Fake()); !strings.Contains(res, "Exited and removed worktree at \u201c"+wt+"\u201d.") || !strings.Contains(res, application.BranchNotDeletedText("sxh/two")) {
		t.Fatalf("remove: %s", res)
	}
	if _, err := os.Stat(wt); err == nil {
		t.Fatal("the worktree was not removed")
	}
	if b, _ := os.ReadFile(log); strings.TrimSpace(string(b)) != "kill-session -t repo_worktree-two" {
		t.Fatalf("tmux calls: %q", b)
	}

	// merge_metadata takes only the keys a client owns.
	if err := h.c.Do(h.ctx, "session.update", map[string]any{"session_id": sid, "merge_metadata": map[string]string{"worktree_path": "/x"}}, nil); err == nil {
		t.Fatal("merge_metadata accepted a daemon key")
	}
}

// Claude Code 2.1.337's ExitWorktree refuses `remove`, even with
// discard_changes, while another live session works in the worktree.
func TestExitWorktreeRefusesWhileAnotherSessionIsThere(t *testing.T) {
	h := start(t, allowTools)
	gitRepo(t, h.ws)
	root := realPath(t, h.ws)
	wt := filepath.Join(root, ".sxh-worktrees", "shared")
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "enter", Match: "^enter$", Steps: []fake.ScriptStep{
			calls(toolCall("e1", "EnterWorktree", map[string]any{"name": "shared"})),
			text("in"),
		}},
		{Name: "leave", Match: "^leave$", Steps: []fake.ScriptStep{
			calls(toolCall("x1", "ExitWorktree", map[string]any{"action": "remove", "discard_changes": true})),
			text("refused"),
		}},
		{Name: "again", Match: "^again$", Steps: []fake.ScriptStep{
			calls(toolCall("x2", "ExitWorktree", map[string]any{"action": "remove", "discard_changes": true})),
			text("gone"),
		}},
	}})
	sid := h.session("owner", "controller")
	h.waitTurn(sid, h.submit(sid, "enter"), "COMPLETED")
	// Another session, with a client attached, works in the worktree.
	created, err := h.c.SessionCreate(h.ctx, "visitor", wt, "")
	if err != nil {
		t.Fatal(err)
	}
	other := created["id"].(string)
	if _, err := h.c.SessionAttach(h.ctx, other, "controller"); err != nil {
		t.Fatal(err)
	}
	h.waitTurn(sid, h.submit(sid, "leave"), "COMPLETED")
	want := "Another sxh session (session " + other + ") is running in this worktree, though it may be idle, so this tool will not remove " + wt + ", even with discard_changes. If the user ends that session, call this tool again. Otherwise use action: \"keep\" to return to " + root + ". Tell the user which session is using the worktree."
	if res := allToolResults(h.d.Fake()); !strings.Contains(res, want) {
		t.Fatalf("missing the refusal in:\n%s", res)
	}
	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("the worktree was removed: %v", err)
	}
	// Its client leaves: a session nobody is attached to and that runs
	// nothing does not hold the worktree.
	if err := h.c.Detach(h.ctx, other); err != nil {
		t.Fatal(err)
	}
	h.waitTurn(sid, h.submit(sid, "again"), "COMPLETED")
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatalf("the worktree is still there: %v", err)
	}
}

// A session that leaves a worktree another live session still works in
// leaves the lock in place; the last one out releases it.
func TestExitWorktreeKeepsTheLockForAnotherSession(t *testing.T) {
	h := start(t, allowTools)
	gitRepo(t, h.ws)
	root := realPath(t, h.ws)
	wt := filepath.Join(root, ".sxh-worktrees", "shared")
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "enter", Match: "^enter$", Steps: []fake.ScriptStep{
			calls(toolCall("e1", "EnterWorktree", map[string]any{"name": "shared"})),
			text("in"),
		}},
		{Name: "leave", Match: "^leave$", Steps: []fake.ScriptStep{
			calls(toolCall("x1", "ExitWorktree", map[string]any{"action": "keep"})),
			text("out"),
		}},
	}})
	first := h.session("first", "controller")
	h.waitTurn(first, h.submit(first, "enter"), "COMPLETED")
	second := h.session("second", "controller")
	h.waitTurn(second, h.submit(second, "enter"), "COMPLETED")
	locked := func() bool {
		_, l := wtlock.State(h.ctx, root, wt)
		return l
	}
	if !locked() {
		t.Fatal("not locked after two sessions entered")
	}
	h.waitTurn(first, h.submit(first, "leave"), "COMPLETED")
	if !locked() {
		t.Fatal("the first session's exit released the lock while the second is still in the worktree")
	}
	h.waitTurn(second, h.submit(second, "leave"), "COMPLETED")
	if locked() {
		t.Fatal("the last session's exit left the lock")
	}
}

// A session told that its directory is no git repository is refused a
// worktree also after `git init` there: Claude Code 2.1.358 looks once
// (live, auto-worktree's first run), and what the environment said
// stands (announcedRepo).
func TestEnterWorktreeAfterGitInitMidSession(t *testing.T) {
	h := start(t, allowTools)
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "hello", Match: "^hello$", Steps: []fake.ScriptStep{text("hi")}},
		{Name: "enter", Match: "^enter$", Steps: []fake.ScriptStep{
			calls(toolCall("e1", "EnterWorktree", map[string]any{"name": "late"})),
			text("done"),
		}},
	}})
	sid := h.session("late", "controller")
	h.waitTurn(sid, h.submit(sid, "hello"), "COMPLETED")
	gitRepo(t, h.ws)
	h.waitTurn(sid, h.submit(sid, "enter"), "COMPLETED")
	res := allToolResults(h.d.Fake())
	if !strings.Contains(res, "Cannot create a worktree: not in a git repository and no WorktreeCreate hooks are configured.") {
		t.Fatalf("EnterWorktree after git init answered:\n%s", res)
	}
	if _, err := os.Stat(filepath.Join(realPath(t, h.ws), ".sxh-worktrees", "late")); err == nil {
		t.Fatal("a worktree was made")
	}
}

// Claude Code 2.1.358 (live, 2026-12-30): no subagent makes a worktree
// or leaves one, whatever kind it is and whatever the folder; one that
// runs in the repository's main folder cannot switch to an existing one,
// one in a folder below it can; an isolated one stays in its own; a path
// outside the managed folder is refused before anybody is asked.
func TestSubagentWorktreeRefusals(t *testing.T) {
	agentRun := func(t *testing.T, h *harness, agent map[string]any, kid ...fake.ScriptStep) string {
		t.Helper()
		in := map[string]any{"description": "d", "prompt": "KID", "run_in_background": false}
		for k, v := range agent {
			in[k] = v
		}
		h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
			{Name: "p", Match: "^go$", Steps: []fake.ScriptStep{calls(toolCall("t1", "Agent", in)), text("done")}},
			{Name: "k", Match: "KID", Steps: append(kid, text("kid ok"))},
		}})
		sid := h.headlessSession("p", "controller")
		h.waitTurn(sid, h.submit(sid, "go"), "COMPLETED")
		return allToolResults(h.d.Fake())
	}
	const pinned = "<tool_use_error>EnterWorktree cannot create a worktree from a subagent with a cwd override"
	check := func(t *testing.T, res string, want, not []string) {
		t.Helper()
		for _, w := range want {
			if !strings.Contains(res, w) {
				t.Errorf("missing %q in:\n%s", w, res)
			}
		}
		for _, n := range not {
			if strings.Contains(res, n) {
				t.Errorf("%q in:\n%s", n, res)
			}
		}
	}
	t.Run("no repository", func(t *testing.T) {
		h := start(t, allowTools)
		res := agentRun(t, h, nil,
			calls(toolCall("a", "EnterWorktree", map[string]any{})),
			calls(toolCall("b", "EnterWorktree", map[string]any{"path": h.ws})),
			calls(toolCall("c", "ExitWorktree", map[string]any{"action": "keep"})))
		check(t, res, []string{
			pinned, "To work in a different directory (including a worktree), spawn an Agent with `cwd` set to it.",
			"<tool_use_error>Cannot enter worktree: the current directory is not in a git repository.",
			"<tool_use_error>ExitWorktree cannot be called from a subagent with a cwd override",
		}, []string{"no WorktreeCreate hooks"})
	})
	add := func(t *testing.T, h *harness) (root, wt string) {
		gitRepo(t, h.ws)
		root = realPath(t, h.ws)
		wt = filepath.Join(root, ".sxh-worktrees", "wt")
		if out, err := exec.Command("git", "-C", root, "worktree", "add", "-q", "-b", "wt", wt).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
		return root, wt
	}
	t.Run("main folder", func(t *testing.T) {
		h := start(t, allowTools)
		root, wt := add(t, h)
		res := agentRun(t, h, map[string]any{"name": "bob"},
			calls(toolCall("a", "EnterWorktree", map[string]any{"name": "mine"})),
			calls(toolCall("b", "EnterWorktree", map[string]any{"path": root})),
			calls(toolCall("c", "EnterWorktree", map[string]any{"path": wt})))
		check(t, res, []string{
			pinned,
			"<tool_use_error>Cannot enter worktree: an agent can only switch to an existing one under .sxh-worktrees/ of this repository. Work there by full path instead.",
			"Cannot enter worktree: the current working directory " + root + " is the repository root, not an isolated worktree",
		}, []string{"Created worktree", "Entered worktree"})
		if _, err := os.Stat(filepath.Join(root, ".sxh-worktrees", "mine")); err == nil {
			t.Error("a worktree was made")
		}
	})
	t.Run("isolated", func(t *testing.T) {
		h := start(t, allowTools)
		root, wt := add(t, h)
		res := agentRun(t, h, map[string]any{"isolation": "worktree"},
			calls(toolCall("a", "EnterWorktree", map[string]any{"path": wt})),
			calls(toolCall("b", "Bash", map[string]any{"command": "pwd"})))
		check(t, res, []string{
			"Entering \u201c" + wt + "\u201d would not give this agent write access there, so the switch was not made. This agent is isolated in the worktree " + root + "/.sxh-worktrees/agent-",
			", so its writes are limited to that folder. This path is in a different worktree (" + wt + "). Edit the copy of this file under ",
		}, []string{"Entered worktree"})
	})
	t.Run("in a worktree", func(t *testing.T) {
		h := start(t, allowTools)
		root, wt := add(t, h)
		wt2 := filepath.Join(root, ".sxh-worktrees", "wt2")
		if out, err := exec.Command("git", "-C", root, "worktree", "add", "-q", "-b", "wt2", wt2).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
		h.ws = wt
		res := agentRun(t, h, nil,
			calls(toolCall("a", "EnterWorktree", map[string]any{"path": wt})),
			calls(toolCall("c", "EnterWorktree", map[string]any{"path": wt2})),
			calls(toolCall("d", "Bash", map[string]any{"command": "pwd"})))
		check(t, res, []string{
			"Cannot enter worktree: " + wt + " is the current working directory.",
			"Entered worktree at \u201c" + wt2 + "\u201d on branch \u201cwt2\u201d. This agent's working directory and write access now point at the worktree; the previous directory was left untouched.",
		}, []string{"Use ExitWorktree"})
	})
}

// EnterWorktree of a path that is no worktree, where nothing asks first
// (Claude Code 2.1.358 in bypassPermissions, live, 2026-12-30).
func TestEnterWorktreePathTexts(t *testing.T) {
	h := start(t, func(c *config.Config) { c.Permissions.AllowBypass = true })
	gitRepo(t, h.ws)
	root := realPath(t, h.ws)
	kept, far := filepath.Join(root, ".sxh-worktrees"), realPath(t, t.TempDir())
	for _, d := range []string{kept + "/plain", root + "/sub"} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := exec.Command("git", "-C", root, "worktree", "add", "-q", "-b", "wt", kept+"/wt").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if err := os.Symlink(far, kept+"/link"); err != nil {
		t.Fatal(err)
	}
	enter := func(paths ...string) (steps []fake.ScriptStep) {
		for _, p := range paths {
			steps = append(steps, calls(toolCall("c"+p, "EnterWorktree", map[string]any{"path": p})))
		}
		return steps
	}
	steps := enter(kept+"/none", root, kept+"/plain", root+"/sub", kept+"/link", kept+"/wt", far, kept+"/link")
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{Name: "p", Match: "^go$", Steps: append(steps, text("done"))}}})
	sid := h.headlessSession("p", "controller")
	h.setMode(sid, "bypassPermissions")
	h.waitTurn(sid, h.submit(sid, "go"), "COMPLETED")
	res := allToolResults(h.d.Fake())
	notUnder := " is not under " + kept + ". Switching from this session is limited to worktrees managed by sxh (created under .sxh-worktrees/ of this repository)."
	for _, want := range []string{
		"Cannot enter worktree: " + kept + "/none: ENOENT: no such file or directory, realpath '" + kept + "/none'",
		"Cannot enter worktree: " + root + " is the main working tree, not a linked worktree.",
		"Cannot enter worktree: " + kept + "/plain is not a linked worktree of " + root + ".",
		"Cannot enter worktree: " + root + "/sub is not a registered worktree of " + root + ". Run 'git -C " + root + " worktree list' to see registered worktrees.",
		"Cannot enter worktree: " + kept + "/link" + notUnder,
		"Entered worktree at \u201c" + kept + "/wt\u201d",
		"Cannot enter worktree: " + far + notUnder,
	} {
		if !strings.Contains(res, want) {
			t.Errorf("missing %q in:\n%s", want, res)
		}
	}
}
