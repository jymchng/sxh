package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/autofixpr"
	"github.com/sxh-io/sxh/internal/ghproc"
	"github.com/sxh-io/sxh/internal/procs"
	"github.com/sxh-io/sxh/internal/procwrap"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

// /autofix-pr (Claude Code 2.1.339's "Monitor and autofix any issues
// with the current PR"). Claude Code starts a cloud session that GitHub's
// webhooks wake; sxh starts a background subagent of the session in the
// user's own daemon, on the session's model, and a watcher process of
// that agent (internal/autofixpr, run by a persistent monitor) that polls
// the PR with gh and wakes the agent on each CI result, review, comment
// or conflict. The agent pushes fixes to the PR branch and never merges.
// Nothing goes to Anthropic. The checks before the start, their order and
// their texts are Claude Code's (2.1.337 chunk "autofix-pr", ze).

// AutofixPR is the result of agent.autofix_pr.
type AutofixPR struct {
	// Kind is "ok" (Message says what started, or that one already
	// runs) or "error" (Message is "Couldn't start autofix: …", Code
	// Claude Code's code).
	Kind           string `json:"kind"`
	Message        string `json:"message"`
	Code           string `json:"code,omitempty"`
	PR             string `json:"pr,omitempty"` // owner/repo#N
	URL            string `json:"url,omitempty"`
	ChildSessionID string `json:"child_session_id,omitempty"`
	Name           string `json:"name,omitempty"`
	// Already: an autofix agent already watches this PR (ChildSessionID).
	Already bool `json:"already,omitempty"`
}

// AutofixWatchInterval is how often the watcher polls the PR (tests
// shorten it).
var AutofixWatchInterval = 60 * time.Second

// autofixGit and autofixGH run git and gh in a directory (tests replace
// them).
var (
	autofixGit = func(ctx context.Context, dir string, args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = dir
		out, err := cmd.Output()
		return strings.TrimSpace(string(out)), err
	}
	autofixGH = func(ctx context.Context, dir string, args ...string) (stdout, stderr string, err error) {
		// Not killed when ctx ends: gh may be renewing its token (ghproc).
		cmd := exec.Command("gh", args...)
		cmd.Dir = dir
		so, se, err := ghproc.Output(ctx, cmd)
		return string(so), string(se), err
	}
	// autofixWatcherArgv is the watcher's command line.
	autofixWatcherArgv = func(repo string, number int) ([]string, error) {
		exe, err := os.Executable()
		if err != nil {
			return nil, err
		}
		// A process of sxh's own: under the corporate launcher when one
		// is configured (internal/procwrap).
		return procwrap.Wrap([]string{exe, autofixpr.Command, "--repo", repo, "--pr", strconv.Itoa(number), "--interval", AutofixWatchInterval.String()}, procwrap.ForBackground)
	}
)

// autofixRuns maps owner/repo#N to the agent watching it.
var autofixRuns sync.Map // string -> child session id

var prURLPath = regexp.MustCompile(`/([^/]+)/([^/]+)/pull/`)

func autofixFail(msg, code string) AutofixPR {
	return AutofixPR{Kind: "error", Message: "Couldn't start autofix: " + msg, Code: code}
}

// autofixPrompt is Claude Code's prompt of the session, with what a local
// agent needs to know: where it runs and that the events come as
// notifications.
func autofixPrompt(repo string, number int, branch, cwd string) string {
	return fmt.Sprintf("You're monitoring PR #%d in %s. When CI failures or review comments arrive as notifications, investigate and push fixes directly to the PR branch. A CI-green notice means the push passed — nothing to fix. Start by checking the current PR status.", number, repo) +
		fmt.Sprintf("\n\nYou work in %s on branch %s, the user's own checkout: pull before you change anything, commit only what the fix needs, and push to %s. Never merge, close or approve the PR.", cwd, branch, branch)
}

// AutofixPRStart starts autofix on the PR of the session's branch.
// prompt, when given, replaces the default instructions (Claude Code's
// freeform prompt).
func (s *Services) AutofixPRStart(ctx context.Context, sessionID, prompt string) (AutofixPR, error) {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return AutofixPR{}, err
	}
	cwd := SessionCwd(sess)
	branch, _ := autofixGit(ctx, cwd, "branch", "--show-current")
	def := ""
	if ref, err := autofixGit(ctx, cwd, "symbolic-ref", "--quiet", "refs/remotes/origin/HEAD"); err == nil {
		def = strings.TrimPrefix(ref, "refs/remotes/origin/")
	}
	if branch != "" && branch == def {
		return autofixFail(fmt.Sprintf("can't run on the default branch (%s). This checks the branch of %s — check out a feature branch there first (or run sxh from your worktree).", def, cwd), "on_default_branch"), nil
	}
	unpushed := false
	if n, err := autofixGit(ctx, cwd, "rev-list", "--count", "@{upstream}..HEAD"); err == nil && n != "0" {
		unpushed = true
	}
	gctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	out, stderr, err := autofixGH(gctx, cwd, "pr", "view", "--json", "number,state,url,headRefName,labels")
	cancel()
	if ctx.Err() != nil {
		return AutofixPR{}, ctx.Err()
	}
	if err != nil || strings.TrimSpace(out) == "" {
		if errors.Is(err, exec.ErrNotFound) {
			return autofixFail("the gh CLI was not found. Install it, then try again.", "gh_not_found"), nil
		}
		var ee *exec.ExitError
		if err != nil && !errors.As(err, &ee) {
			return autofixFail("gh couldn't read the PR: "+err.Error(), "gh_failed"), nil
		}
		lines := []string{}
		for _, l := range strings.Split(stderr, "\n") {
			if strings.TrimSpace(l) != "" {
				lines = append(lines, l)
			}
		}
		if len(lines) > 3 {
			lines = lines[len(lines)-3:]
		}
		if len(lines) > 0 && !strings.Contains(stderr, "no pull requests found") {
			return autofixFail("gh couldn't read the PR: "+strings.Join(lines, "\n"), "gh_failed"), nil
		}
		return autofixFail(fmt.Sprintf("no open PR found for branch %q. Create a PR first, then retry.", branch), "no_open_pr"), nil
	}
	var pr struct {
		Number      int    `json:"number"`
		State       string `json:"state"`
		URL         string `json:"url"`
		HeadRefName string `json:"headRefName"`
	}
	if json.Unmarshal([]byte(out), &pr) != nil {
		return autofixFail(fmt.Sprintf("no open PR found for branch %q. Create a PR first, then retry.", branch), "no_open_pr"), nil
	}
	if pr.State == "MERGED" || pr.State == "CLOSED" {
		return autofixFail(fmt.Sprintf("PR #%d is %s. Autofix requires an open PR.", pr.Number, strings.ToLower(pr.State)), "pr_not_open"), nil
	}
	mm := prURLPath.FindStringSubmatch(pr.URL)
	if mm == nil || mm[1] == "" || mm[2] == "" {
		return autofixFail("unexpected PR URL format: "+pr.URL, "bad_pr_url"), nil
	}
	repo := mm[1] + "/" + mm[2]
	ref := fmt.Sprintf("%s#%d", repo, pr.Number)
	head := pr.HeadRefName
	if branch != "" && branch != "HEAD" {
		head = branch
	}
	if id, ok := autofixRuns.Load(ref); ok && s.autofixAlive(ctx, id.(string)) {
		name := ""
		if c, err := s.SessionGet(ctx, id.(string)); err == nil {
			name = c.Name
		}
		return AutofixPR{Kind: "ok", Already: true, PR: ref, URL: pr.URL, ChildSessionID: id.(string), Name: name,
			Message: fmt.Sprintf("An autofix agent is already running on %s. To start a new one, stop this one first (/tasks):\n  → %s", ref, name)}, nil
	}
	if strings.TrimSpace(prompt) == "" {
		prompt = autofixPrompt(repo, pr.Number, head, cwd)
	}
	name := fmt.Sprintf("autofix-pr-%d", pr.Number)
	cctx := tools.WithCall(ctx, tools.CallContext{SessionID: sess.ID, Tool: "Agent"})
	res, err := s.RunSubagent(cctx, builtin.TaskRequest{
		Description: fmt.Sprintf("Autofix PR: %s (%s)", ref, head), Prompt: prompt,
		SubagentType: agents.GeneralPurpose, Background: true, Name: name, UserStarted: true,
	})
	if err != nil {
		return AutofixPR{}, err
	}
	if res.IsError {
		return autofixFail(res.Output, "session_create_failed"), nil
	}
	child, _ := res.Data["child_session_id"].(string)
	if child == "" {
		return autofixFail("the autofix agent wasn't created.", "session_create_failed"), nil
	}
	if err := s.autofixWatch(ctx, child, cwd, repo, pr.Number); err != nil {
		_, _, _ = s.Agents().Cancel(context.WithoutCancel(ctx), child)
		return autofixFail("the PR watcher didn't start: "+err.Error(), "watcher_failed"), nil
	}
	autofixRuns.Store(ref, child)
	msg := fmt.Sprintf("Started autofix agent on %s (PR #%d)\n  → %s", head, pr.Number, pr.URL)
	if unpushed {
		msg += "\n\nYou have unpushed commits. Run git push so the PR has them."
	}
	return AutofixPR{Kind: "ok", Message: msg, PR: ref, URL: pr.URL, ChildSessionID: child, Name: name}, nil
}

// autofixWatch starts the agent's watcher: a process of the agent's
// session (so its run waits on it, AGENT-11) whose lines a persistent
// monitor delivers to the agent.
func (s *Services) autofixWatch(ctx context.Context, child, cwd, repo string, number int) error {
	mgr := ProcsOf(s)
	if mgr == nil {
		return errors.New("background processes are not available in this daemon")
	}
	argv, err := autofixWatcherArgv(repo, number)
	if err != nil {
		return err
	}
	p, err := mgr.Start(ctx, procs.StartSpec{
		SessionID: child, Name: fmt.Sprintf("watch PR %s#%d", repo, number),
		Command: fmt.Sprintf("sxh-daemon %s --repo %s --pr %d", autofixpr.Command, repo, number),
		Argv:    argv, Cwd: cwd, StartedBy: procs.StartedByAgent,
	})
	if err != nil {
		return err
	}
	if _, err := mgr.StartMonitor(ctx, procs.MonitorSpec{
		SessionID: child, ProcessID: p.ID, Persistent: true,
		Description: fmt.Sprintf("PR %s#%d: CI, reviews, comments, conflicts", repo, number),
	}); err != nil {
		_, _ = mgr.Stop(context.WithoutCancel(ctx), p.ID, "", "")
		return err
	}
	return nil
}

// autofixAlive: the agent's run still runs.
func (s *Services) autofixAlive(ctx context.Context, child string) bool {
	m := s.Agents()
	if m == nil {
		return false
	}
	run, err := m.runs.GetRunTx(ctx, s.db.SQL(), child)
	return err == nil && run.Status == sqlite.RunRunning
}
