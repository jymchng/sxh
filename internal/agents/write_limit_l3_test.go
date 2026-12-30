package agents_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

const sharedCopy = "Edit the worktree copy of this file instead of the shared-checkout path."

func gitAt(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func isThere(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// Claude Code 2.1.358 (live, 2026-12-30): Write, Edit and NotebookEdit of
// an agent isolated in a worktree, and of an agent below it, stay out of
// the shared checkout and of the other worktrees, allow rules or not;
// reads, shell commands and files outside the repository do not.
func TestIsolatedAgentWriteLimit(t *testing.T) {
	h := start(t, allowTools)
	gitRepo(t, h.ws)
	root := realPath(t, h.ws)
	other := filepath.Join(root, ".sxh-worktrees", "other")
	gitAt(t, root, "worktree", "add", "-q", "-b", "other", other)
	out := realPath(t, t.TempDir())
	writes := func(id string) fake.ScriptStep {
		return calls(
			toolCall(id+"1", "Write", map[string]any{"file_path": root + "/shared.txt", "content": "x"}),
			toolCall(id+"2", "Edit", map[string]any{"file_path": root + "/missing.txt", "old_string": "a", "new_string": "b"}),
			toolCall(id+"3", "NotebookEdit", map[string]any{"notebook_path": root + "/n.ipynb", "new_source": "b"}),
			toolCall(id+"4", "Write", map[string]any{"file_path": other + "/x.txt", "content": "x"}),
			toolCall(id+"5", "Write", map[string]any{"file_path": out + "/" + id + ".txt", "content": "x"}),
			toolCall(id+"6", "Write", map[string]any{"file_path": "own-" + id + ".txt", "content": "x"}),
			toolCall(id+"7", "Bash", map[string]any{"command": "cat " + other + "/.git > /dev/null && git worktree list --porcelain | grep locked && touch " + root + "/by-shell-" + id}))
	}
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "p", Match: "^go$", Steps: []fake.ScriptStep{calls(toolCall("t1", "Agent", map[string]any{"description": "d", "prompt": "KID", "isolation": "worktree", "run_in_background": false})), text("done")}},
		{Name: "k", Match: "^KID$", Steps: []fake.ScriptStep{writes("k"), calls(toolCall("t2", "Agent", map[string]any{"description": "d", "prompt": "DEEP", "run_in_background": false})), text("kid ok")}},
		{Name: "d", Match: "^DEEP$", Steps: []fake.ScriptStep{writes("d"), text("deep ok")}},
	}})
	sid := h.headlessSession("p", "controller")
	h.waitTurn(sid, h.submit(sid, "go"), "COMPLETED")
	res := allToolResults(h.d.Fake())
	kid, err := h.d.App.SessionGet(h.ctx, h.children(sid)[0])
	if err != nil {
		t.Fatal(err)
	}
	own := kid.WorkspacePath
	lead := "<tool_use_error>This agent is isolated in the worktree " + own
	for _, want := range []string{
		lead + ". " + sharedCopy + "</tool_use_error>",
		lead + ", so its writes are limited to that folder. This path is in a different worktree (" + other + "). Edit the copy of this file under " + own + " instead.</tool_use_error>",
		// The worktree is locked while the agent runs.
		"locked sxh agent " + filepath.Base(own) + " (pid ",
	} {
		if !strings.Contains(res, want) {
			t.Errorf("missing %q in:\n%s", want, res)
		}
	}
	// Its environment, and that of the agent below it, name the worktree.
	env := " - Additional working directories:\n  - " + own + "\n - Platform: "
	for _, prompt := range []string{"KID", "DEEP"} {
		if !slices.ContainsFunc(h.d.Fake().Requests(), func(r providers.Request) bool {
			return strings.Contains(requestText(r), "\n"+prompt) && strings.Contains(requestText(r), env)
		}) {
			t.Errorf("%s: no worktree in the environment", prompt)
		}
	}
	for _, p := range []string{root + "/shared.txt", other + "/x.txt"} {
		if isThere(p) {
			t.Errorf("%s was written", p)
		}
	}
	for _, id := range []string{"k", "d"} {
		for _, p := range []string{out + "/" + id + ".txt", own + "/own-" + id + ".txt", root + "/by-shell-" + id} {
			if !isThere(p) {
				t.Errorf("%s was not written:\n%s", p, res)
			}
		}
	}
	if l := gitAt(t, root, "worktree", "list", "--porcelain"); strings.Contains(l, "locked") {
		t.Errorf("still locked after the agent ended:\n%s", l)
	}
}

// The same for a session that entered a worktree, by its own name, and
// for its agent, which cannot switch either; no limit once it left.
func TestWorktreeSessionWriteLimit(t *testing.T) {
	h := start(t, allowTools)
	gitRepo(t, h.ws)
	root := realPath(t, h.ws)
	other := filepath.Join(root, ".sxh-worktrees", "other")
	gitAt(t, root, "worktree", "add", "-q", "-b", "other", other)
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "p", Match: "^go$", Steps: []fake.ScriptStep{
			calls(toolCall("e", "EnterWorktree", map[string]any{"name": "mine"})),
			calls(toolCall("w1", "Write", map[string]any{"file_path": root + "/no.txt", "content": "x"})),
			calls(toolCall("t1", "Agent", map[string]any{"description": "d", "prompt": "KID", "run_in_background": false})),
			calls(toolCall("x", "ExitWorktree", map[string]any{"action": "keep"})),
			calls(toolCall("w2", "Write", map[string]any{"file_path": root + "/yes.txt", "content": "x"})),
			text("done"),
		}},
		{Name: "k", Match: "^KID$", Steps: []fake.ScriptStep{
			calls(toolCall("s", "EnterWorktree", map[string]any{"path": other})),
			calls(toolCall("w3", "Write", map[string]any{"file_path": other + "/no.txt", "content": "x"})),
			text("kid ok"),
		}},
	}})
	sid := h.headlessSession("p", "controller")
	h.waitTurn(sid, h.submit(sid, "go"), "COMPLETED")
	res := allToolResults(h.d.Fake())
	own := filepath.Join(root, ".sxh-worktrees", "mine")
	else_ := "This session is isolated in the worktree " + own + ", so its writes are limited to that folder. This path is in a different worktree (" + other + "). Edit the copy of this file under " + own + " instead."
	for _, want := range []string{
		"<tool_use_error>This session is isolated in the worktree " + own + ". " + sharedCopy,
		"Entering \u201c" + other + "\u201d would not give this agent write access there, so the switch was not made. " + else_,
		"<tool_use_error>" + else_,
	} {
		if !strings.Contains(res, want) {
			t.Errorf("missing %q in:\n%s", want, res)
		}
	}
	if isThere(root+"/no.txt") || isThere(other+"/no.txt") || !isThere(root+"/yes.txt") {
		t.Errorf("no.txt %v %v, yes.txt %v", isThere(root+"/no.txt"), isThere(other+"/no.txt"), isThere(root+"/yes.txt"))
	}
}

// A `-w` session: limited from its start, its siblings (kept outside the
// repository) closed, and in a worktree session already.
func TestLaunchWorktreeWriteLimit(t *testing.T) {
	h := start(t, allowTools)
	gitRepo(t, h.ws)
	root := realPath(t, h.ws)
	mk := func(name string) (string, string) {
		sess, wt, _, err := h.d.App.SessionCreateWorktree(h.ctx, application.WorktreeOptions{Name: name, WorkspacePath: root, WorktreeName: name})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.c.SessionAttach(h.ctx, sess.ID, "controller"); err != nil {
			t.Fatal(err)
		}
		return sess.ID, wt.Path
	}
	_, sib := mk("sib")
	sid, own := mk("own")
	if l := gitAt(t, root, "worktree", "list", "--porcelain"); !strings.Contains(l, "locked sxh session own (pid ") {
		t.Errorf("not locked:\n%s", l)
	}
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{Name: "p", Match: "^go$", Steps: []fake.ScriptStep{
		calls(toolCall("w1", "Write", map[string]any{"file_path": root + "/no.txt", "content": "x"}),
			toolCall("w2", "Write", map[string]any{"file_path": sib + "/no.txt", "content": "x"}),
			toolCall("w3", "Write", map[string]any{"file_path": "own.txt", "content": "x"}),
			toolCall("e", "EnterWorktree", map[string]any{"name": "more"})),
		text("done"),
	}}}})
	h.waitTurn(sid, h.submit(sid, "go"), "COMPLETED")
	res := allToolResults(h.d.Fake())
	for _, want := range []string{
		"This session is isolated in the worktree " + own + ". " + sharedCopy,
		"This path is in a different worktree (" + sib + ").",
		"Already in a worktree session.",
	} {
		if !strings.Contains(res, want) {
			t.Errorf("missing %q in:\n%s", want, res)
		}
	}
	if isThere(root+"/no.txt") || isThere(sib+"/no.txt") || !isThere(own+"/own.txt") {
		t.Errorf("written: %v %v %v", isThere(root+"/no.txt"), isThere(sib+"/no.txt"), isThere(own+"/own.txt"))
	}
}

// Claude Code 2.1.358 (live, 2026-12-30): a session that merely runs in a
// worktree has no limit; the worktree of its isolated agent, and the one
// it makes, go to the repository's main folder, from its own HEAD. One
// that an earlier version made inside the worktree is resumed by name,
// and swept when stale, as those of the main folder.
func TestWorktreesOfASessionInAWorktree(t *testing.T) {
	h := start(t, allowTools)
	gitRepo(t, h.ws)
	root := realPath(t, h.ws)
	kept := filepath.Join(root, ".sxh-worktrees")
	gitAt(t, root, "worktree", "add", "-q", "-b", "wt", kept+"/wt")
	wt := kept + "/wt"
	gitAt(t, wt, "commit", "-q", "--allow-empty", "-m", "ahead")
	nested := wt + "/.sxh-worktrees"
	gitAt(t, wt, "worktree", "add", "-q", "-b", "worktree-old", nested+"/old")
	var stale []string
	for _, p := range []string{nested + "/agent-0123abcd", kept + "/agent-1111aaaa"} {
		gitAt(t, wt, "worktree", "add", "-q", "-b", "worktree-"+filepath.Base(p), p)
		at := time.Now().Add(-40 * 24 * time.Hour)
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
		stale = append(stale, p)
	}
	h.ws = wt
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "p", Match: "^go$", Steps: []fake.ScriptStep{
			calls(toolCall("w", "Write", map[string]any{"file_path": root + "/yes.txt", "content": "x"})),
			calls(toolCall("t1", "Agent", map[string]any{"description": "d", "prompt": "KID", "isolation": "worktree", "run_in_background": false})),
			calls(toolCall("o", "EnterWorktree", map[string]any{"name": "old"})),
			calls(toolCall("x", "ExitWorktree", map[string]any{"action": "keep"})),
			calls(toolCall("n", "EnterWorktree", map[string]any{"name": "new"})),
			text("done"),
		}},
		{Name: "k", Match: "^KID$", Steps: []fake.ScriptStep{
			calls(toolCall("k1", "Bash", map[string]any{"command": "git log --oneline -1; touch keep"})),
			calls(toolCall("k2", "Write", map[string]any{"file_path": wt + "/no.txt", "content": "x"})),
			text("kid ok"),
		}},
	}})
	sid := h.headlessSession("p", "controller")
	h.waitTurn(sid, h.submit(sid, "go"), "COMPLETED")
	res := allToolResults(h.d.Fake())
	kid, err := h.d.App.SessionGet(h.ctx, h.children(sid)[0])
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(kid.WorkspacePath) != kept {
		t.Errorf("the agent's worktree is %s", kid.WorkspacePath)
	}
	for _, want := range []string{
		" ahead\n",
		"This agent is isolated in the worktree " + kid.WorkspacePath + ", so its writes are limited to that folder. This path is in a different worktree (" + wt + ").",
		"Resumed worktree at \u201c" + nested + "/old\u201d on branch \u201cworktree-old\u201d.",
		"Created worktree at \u201c" + kept + "/new\u201d on branch \u201cworktree-new\u201d.",
	} {
		if !strings.Contains(res, want) {
			t.Errorf("missing %q in:\n%s", want, res)
		}
	}
	if !isThere(root+"/yes.txt") || isThere(wt+"/no.txt") {
		t.Errorf("yes.txt %v, no.txt %v", isThere(root+"/yes.txt"), isThere(wt+"/no.txt"))
	}
	h.eventually("the stale worktrees are removed", func() bool { return !isThere(stale[0]) && !isThere(stale[1]) })
}
