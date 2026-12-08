package agents_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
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

func newRemoteSetup(t *testing.T, configure ...func(*config.Config)) *remoteSetup {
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
		for _, f := range configure {
			f(c)
		}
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

// launchRemote starts a parent turn that launches one remote agent with
// prompt and returns the parent session and the local child.
func launchRemote(t *testing.T, h *harness, prompt string) (sid, child string) {
	t.Helper()
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^go$", Steps: []fake.ScriptStep{
			calls(toolCall("a1", "Agent", map[string]any{"description": "remote job", "prompt": prompt, "isolation": "remote"})),
			text("launched"),
		}},
		{Name: "notice", Match: "task-notification", Steps: []fake.ScriptStep{text("noted")}},
	}})
	sid = h.session("p", "controller")
	h.waitTurn(sid, h.submit(sid, "go"), "COMPLETED")
	kids := h.children(sid)
	if len(kids) != 1 {
		t.Fatalf("children: %v\n%s", kids, allToolResults(h.d.Fake()))
	}
	return sid, kids[0]
}

// remoteCompleted waits for the remote run's subagent.completed.
func remoteCompleted(h *harness, sid string) map[string]any {
	h.t.Helper()
	var done map[string]any
	h.eventually("remote run ended", func() bool {
		for _, env := range h.events(sid, event.SubagentCompleted) {
			done = payload(env)
			return true
		}
		return false
	})
	return done
}

// remoteNotice waits for the remote task notice the parent's model got.
func remoteNotice(h *harness) string {
	h.t.Helper()
	var notice string
	h.eventually("remote notice", func() bool {
		for _, rq := range h.d.Fake().Requests() {
			if txt := requestText(rq); strings.Contains(txt, "<task-type>remote_agent</task-type>") {
				notice = txt
				return true
			}
		}
		return false
	})
	return notice
}

// REMOTE-12: agent.cancel (and TaskStop) on a remote agent stops its turn
// on the remote daemon; the parent is told the task was stopped.
func TestRemoteAgentCancel(t *testing.T) {
	r := newRemoteSetup(t)
	t.Setenv("SXH_TEST_REMOTE_TOKEN", remoteToken)
	h := start(t, allowTools, r.configure)
	gitIn(t, filepath.Dir(h.ws), "clone", "-q", r.bare, h.ws)
	r.remote.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "remote", Match: "^SLOW$", Steps: []fake.ScriptStep{{Text: []string{"never"}, Hold: "g"}}},
	}})
	sid, child := launchRemote(t, h, "SLOW")
	if err := r.remote.Fake().WaitHeld(h.ctx, "g"); err != nil {
		t.Fatal(err)
	}
	res, err := h.c.AgentCancel(h.ctx, child)
	if err != nil || !res.Cancelled {
		t.Fatalf("cancel: %+v %v", res, err)
	}
	r.remote.Fake().ReleaseAll()
	if done := remoteCompleted(h, sid); done["status"] != "cancelled" {
		t.Fatalf("subagent.completed: %v", done)
	}
	if n := remoteNotice(h); !strings.Contains(n, `Remote task "remote job" was stopped`) || !strings.Contains(n, "<status>killed</status>") {
		t.Fatalf("notice:\n%s", n)
	}
	// The local child refuses turns: a remote agent is not continued here.
	tr, err := h.d.App.TurnSubmit(h.ctx, child, "more", "")
	if err == nil {
		h.waitTurn(child, tr.ID, "CANCELLED")
		got, _ := h.d.App.TurnGet(h.ctx, child, tr.ID)
		if !strings.Contains(got.Error, "cannot be continued here") {
			t.Fatalf("turn on the remote child: %+v", got)
		}
	}
}

// REMOTE-10: a remote agent waiting on an approval nobody answers is
// reported blocked, as Claude Code reports a cloud session waiting on
// input.
func TestRemoteAgentBlocked(t *testing.T) {
	r := newRemoteSetup(t, func(c *config.Config) { c.Permissions.Rules, c.Permissions.DefaultEffect = nil, "ask" })
	t.Setenv("SXH_TEST_REMOTE_TOKEN", remoteToken)
	h := start(t, allowTools, r.configure, func(c *config.Config) { c.Remotes.BlockedAfter = config.Duration(300 * time.Millisecond) })
	gitIn(t, filepath.Dir(h.ws), "clone", "-q", r.bare, h.ws)
	r.remote.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "remote", Match: "^ASK$", Steps: []fake.ScriptStep{
			calls(toolCall("w1", "Write", map[string]any{"file_path": "x.txt", "content": "x\n"})),
			text("after"),
		}},
	}})
	sid, _ := launchRemote(t, h, "ASK")
	if done := remoteCompleted(h, sid); done["status"] != "failed" || !strings.Contains(done["error"].(string), "blocked") {
		envs, _ := r.remote.App.EventsReplay(h.ctx, done["remote_session_id"].(string), 0, 1000, nil)
		for _, e := range envs {
			t.Logf("%s %s", e.Type, e.Payload)
		}
		t.Fatalf("subagent.completed: %v", done)
	}
	if n := remoteNotice(h); !strings.Contains(n, `Remote task "remote job" is blocked: the remote session is waiting on input`) || !strings.Contains(n, "<status>blocked</status>") {
		t.Fatalf("notice:\n%s", n)
	}
}

// REMOTE-11: a local daemon restart while a remote agent runs follows
// it again; the run completes and the parent is notified.
func TestRemoteAgentSurvivesLocalRestart(t *testing.T) {
	r := newRemoteSetup(t)
	t.Setenv("SXH_TEST_REMOTE_TOKEN", remoteToken)
	h := start(t, allowTools, r.configure)
	gitIn(t, filepath.Dir(h.ws), "clone", "-q", r.bare, h.ws)
	r.remote.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "remote", Match: "^SLOW$", Steps: []fake.ScriptStep{{Text: []string{"slow report"}, Hold: "g"}}},
	}})
	sid, _ := launchRemote(t, h, "SLOW")
	if err := r.remote.Fake().WaitHeld(h.ctx, "g"); err != nil {
		t.Fatal(err)
	}
	h.d.Restart(t)
	h.c = h.d.Client(t, client.Options{ClientID: "owner"})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "notice", Match: "task-notification", Steps: []fake.ScriptStep{text("noted")}},
	}})
	r.remote.Fake().ReleaseAll()
	if done := remoteCompleted(h, sid); done["status"] != "completed" {
		t.Fatalf("subagent.completed: %v", done)
	}
	if n := remoteNotice(h); !strings.Contains(n, "<result>slow report</result>") {
		t.Fatalf("notice:\n%s", n)
	}
}
