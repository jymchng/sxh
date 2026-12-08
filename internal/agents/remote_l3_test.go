package agents_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
)

// git runs git in dir with a hermetic configuration.
func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

// remoteSetup is a bare repository both machines reach, a checkout of
// it for the remote daemon, and a remote daemon with an HTTP transport
// and a token.
type remoteSetup struct {
	bare, checkout string
	remote         *daemontest.Daemon
}

const remoteToken = "remote-secret-token-0123456789"

func newRemoteSetup(t *testing.T) *remoteSetup {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	base := t.TempDir()
	bare := filepath.Join(base, "origin.git")
	gitIn(t, base, "init", "-q", "--bare", "-b", "main", bare)
	seed := filepath.Join(base, "seed")
	_ = os.MkdirAll(seed, 0o755)
	gitIn(t, seed, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(seed, "README"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, seed, "add", "README")
	gitIn(t, seed, "commit", "-q", "-m", "init")
	gitIn(t, seed, "remote", "add", "origin", bare)
	gitIn(t, seed, "push", "-q", "origin", "main")
	checkout := filepath.Join(base, "remote-checkout")
	gitIn(t, base, "clone", "-q", bare, checkout)
	remote := daemontest.Start(t, daemontest.Options{HTTP: true, Configure: func(c *config.Config) {
		c.Agents.UserDir = t.TempDir()
		c.Auth.Tokens = map[string]string{remoteToken: "admin"}
		allowTools(c)
	}})
	return &remoteSetup{bare: bare, checkout: checkout, remote: remote}
}

// configure points the local daemon at the remote one.
func (r *remoteSetup) configure(c *config.Config) {
	c.Remotes = config.Remotes{Registry: map[string]config.Remote{"box": {
		URL: "ws://" + r.remote.HTTPAddr() + "/ws", TokenEnv: "SXH_TEST_REMOTE_TOKEN", Workspace: r.checkout,
	}}}
}

// REMOTE-01..12: an Agent call with isolation "remote" pushes the
// parent's state (uncommitted work included) to a new branch of the
// shared git remote, the remote daemon runs the agent in a worktree of
// its checkout on that branch, commits and pushes what the agent left,
// and the parent gets Claude Code's remote task notice naming the
// branch, which the local daemon fetched. The parent's checkout is not
// touched.
func TestRemoteAgentRunsOnRemoteDaemon(t *testing.T) {
	r := newRemoteSetup(t)
	t.Setenv("SXH_TEST_REMOTE_TOKEN", remoteToken)
	h := start(t, allowTools, r.configure)
	gitIn(t, filepath.Dir(h.ws), "clone", "-q", r.bare, h.ws)
	if err := os.WriteFile(filepath.Join(h.ws, "local.txt"), []byte("uncommitted\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	localHead := gitIn(t, h.ws, "rev-parse", "HEAD")

	r.remote.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "remote", Match: "^REMOTE JOB$", Steps: []fake.ScriptStep{
			calls(toolCall("w1", "Write", map[string]any{"file_path": "remote.txt", "content": "made remotely\n"})),
			text("remote report"),
		}},
	}})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^go$", Steps: []fake.ScriptStep{
			calls(toolCall("a1", "Agent", map[string]any{"description": "remote job", "prompt": "REMOTE JOB", "isolation": "remote", "model": "opus"})),
			text("launched"),
		}},
		{Name: "notice", Match: "task-notification", Steps: []fake.ScriptStep{text("noted")}},
	}})
	sid := h.session("p", "controller")
	h.waitTurn(sid, h.submit(sid, "go"), "COMPLETED")
	res := allToolResults(h.d.Fake())
	if !strings.Contains(res, "Remote agent launched.") || !strings.Contains(res, "The agent is running on the remote sxh daemon \"box\".") {
		t.Fatalf("launch result:\n%s", res)
	}
	branch := regexp.MustCompile(`branch: (worktree-agent-[0-9a-f]+)`).FindStringSubmatch(res)
	if branch == nil {
		t.Fatalf("no branch in:\n%s", res)
	}
	var done map[string]any
	h.eventually("remote run completed", func() bool {
		for _, env := range h.events(sid, event.SubagentCompleted) {
			done = payload(env)
			return true
		}
		return false
	})
	if done["status"] != "completed" || done["isolation"] != "remote" || done["worktree_branch"] != branch[1] {
		t.Fatalf("subagent.completed: %v", done)
	}
	var notice string
	h.eventually("notice delivered", func() bool {
		for _, rq := range h.d.Fake().Requests() {
			if txt := requestText(rq); strings.Contains(txt, "<task-type>remote_agent</task-type>") {
				notice = txt
				return true
			}
		}
		return false
	})
	for _, want := range []string{
		`<summary>Remote task "remote job" completed successfully</summary>`,
		"<result>remote report</result>",
		"<worktreeBranch>" + branch[1] + "</worktreeBranch>",
		"<output-file>",
	} {
		if !strings.Contains(notice, want) {
			t.Fatalf("notice lacks %q:\n%s", want, notice)
		}
	}
	// The branch on the shared remote holds the parent's uncommitted
	// file and the agent's work; the local daemon fetched it.
	if got := gitIn(t, r.bare, "show", branch[1]+":remote.txt"); got != "made remotely" {
		t.Fatalf("remote.txt on the branch: %q", got)
	}
	if got := gitIn(t, r.bare, "show", branch[1]+":local.txt"); got != "uncommitted" {
		t.Fatalf("local.txt on the branch: %q", got)
	}
	if got := gitIn(t, h.ws, "rev-parse", "origin/"+branch[1]); got != gitIn(t, r.bare, "rev-parse", branch[1]) {
		t.Fatalf("fetched %s, remote has %s", got, gitIn(t, r.bare, "rev-parse", branch[1]))
	}
	// The parent's checkout is as it was.
	if gitIn(t, h.ws, "rev-parse", "HEAD") != localHead || !strings.Contains(gitIn(t, h.ws, "status", "--porcelain"), "?? local.txt") {
		t.Fatalf("parent checkout changed: %s", gitIn(t, h.ws, "status", "--porcelain"))
	}
	if strings.Contains(gitIn(t, h.ws, "branch", "--list"), "worktree-agent") {
		t.Fatalf("local branch made: %s", gitIn(t, h.ws, "branch", "--list"))
	}
	// The remote's worktree was removed after the push; the model was
	// mapped by the remote daemon (fake: no opus alias, its default).
	if _, err := os.Stat(filepath.Join(r.checkout, ".sxh-worktrees", strings.TrimPrefix(branch[1], "worktree-"))); !os.IsNotExist(err) {
		t.Fatalf("remote worktree kept: %v", err)
	}
	kids := h.children(sid)
	if len(kids) != 1 {
		t.Fatalf("children: %v", kids)
	}
	out, err := os.ReadFile(filepath.Join(h.d.Dir, "remote-agents", kids[0]+".output"))
	if err != nil || !strings.Contains(string(out), `"type":"result"`) || !strings.Contains(string(out), "turn.completed") {
		t.Fatalf("output file: %v\n%s", err, out)
	}
	// The local child cannot run a turn.
	child, err := h.d.App.SessionGet(h.ctx, kids[0])
	if err != nil || child.Metadata[application.MetaRemoteName] != "box" {
		t.Fatalf("child: %v %v", child, err)
	}
}

// REMOTE-14: without a configured remote daemon, isolation "remote" is
// refused with a clear text.
func TestRemoteAgentRefusedWithoutRemote(t *testing.T) {
	h := start(t, allowTools)
	gitRepo(t, h.ws)
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^go$", Steps: []fake.ScriptStep{
			calls(toolCall("a1", "Agent", map[string]any{"description": "r", "prompt": "R", "isolation": "remote"})),
			text("done"),
		}},
	}})
	sid := h.session("p", "controller")
	h.waitTurn(sid, h.submit(sid, "go"), "COMPLETED")
	res := allToolResults(h.d.Fake())
	if !strings.Contains(res, "Cannot launch remote agent:\n"+application.RemoteNotConfiguredText) {
		t.Fatalf("not refused:\n%s", res)
	}
	if kids := h.children(sid); len(kids) != 0 {
		t.Fatalf("children: %v", kids)
	}
}
