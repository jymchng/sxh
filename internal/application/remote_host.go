package application

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workspace"
)

// The host side of remote agents (REMOTE-07..09; docs/protocol/agents.md
// "Remote agents"): another sxh daemon asks this one, over the client
// protocol, to run an agent in a new worktree of a checkout of the
// repository (agent.remote_start), then to commit what the agent left and
// push its branch (agent.remote_finish). The session is an ordinary
// primary session of this daemon: its owner can attach to it, answer
// its approvals and watch it.

// Session metadata of a remote agent's session on the host.
const (
	// MetaRemoteHost is "agent" on the host session of a remote agent.
	MetaRemoteHost = "remote_agent_host"
	// MetaRemoteGitRemote is the git remote its branch goes back to.
	MetaRemoteGitRemote = "remote_git_remote"
)

// remoteBranchRE bounds the branch a remote agent works on: sxh's own
// worktree branches only, so a client cannot make the host check out or
// push one of its other branches.
var remoteBranchRE = regexp.MustCompile(`^` + builtin.WorktreeBranchPrefix + `agent-[0-9a-f]{8,32}$`)

var gitRemoteNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$`)

// RemoteAgentStartOptions configures RemoteAgentStart.
type RemoteAgentStartOptions struct {
	// WorkspacePath is a checkout of the repository on this machine.
	WorkspacePath string
	// GitRemote is the git remote the branch is fetched from and pushed
	// back to.
	GitRemote string
	// Branch is the branch the caller pushed (worktree-agent-<hex>) and
	// Commit the commit it pushed there.
	Branch, Commit string
	Name           string // the session's name (the task's description)
	Prompt         string
	// Model is the caller's choice: an Agent tool alias (mapped onto this
	// daemon's provider), a model id, or "" (this daemon's default).
	Model          string
	Effort         string
	PermissionMode string
	IdempotencyKey string
}

// RemoteAgentStarted is the answer of RemoteAgentStart.
type RemoteAgentStarted struct {
	SessionID    string `json:"session_id"`
	TurnID       string `json:"turn_id"`
	WorktreePath string `json:"worktree_path"`
	Branch       string `json:"branch"`
	Base         string `json:"base"`
	Model        string `json:"model,omitempty"`
}

// RemoteAgentStart makes the worktree of a remote agent from the pushed
// branch and starts its session's first turn.
func (s *Services) RemoteAgentStart(ctx context.Context, o RemoteAgentStartOptions) (*RemoteAgentStarted, error) {
	if o.IdempotencyKey != "" {
		if raw, ok, err := s.repos.Idempotency.GetResultTx(ctx, s.db.SQL(), "agent.remote_start", o.IdempotencyKey); err == nil && ok {
			if sess, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), raw); err == nil {
				return s.remoteStarted(ctx, sess), nil
			}
		}
	}
	switch {
	case strings.TrimSpace(o.Prompt) == "":
		return nil, invalidParams("prompt is required")
	case !remoteBranchRE.MatchString(o.Branch):
		return nil, invalidParams("branch %q is not a remote agent branch (%sagent-<hex>)", o.Branch, builtin.WorktreeBranchPrefix)
	case !gitRemoteNameRE.MatchString(o.GitRemote):
		return nil, invalidParams("git_remote %q is not a git remote name", o.GitRemote)
	case !regexp.MustCompile(`^[0-9a-f]{40,64}$`).MatchString(o.Commit):
		return nil, invalidParams("commit must be a full commit id")
	case !filepath.IsAbs(o.WorkspacePath):
		return nil, invalidParams("workspace_path must be absolute")
	}
	if fi, err := os.Stat(o.WorkspacePath); err != nil || !fi.IsDir() {
		return nil, invalidParams("workspace_path %q is not an existing directory on the remote machine", o.WorkspacePath)
	}
	// Workspace trust is checked before git touches the checkout.
	if err := s.runSessionCreateChecks(ctx, CreateOptions{Name: o.Name, WorkspacePath: o.WorkspacePath}); err != nil {
		return nil, err
	}
	g := workspace.RemoteGit{Dir: o.WorkspacePath}
	top, err := g.TopLevel(ctx)
	if err != nil {
		return nil, invalidParams("workspace_path %q is not in a git repository", o.WorkspacePath)
	}
	g.Dir = top
	if !g.HasRemote(ctx, o.GitRemote) {
		return nil, invalidParams("the checkout %s has no git remote %q", top, o.GitRemote)
	}
	if _, err := g.FetchBranch(ctx, o.GitRemote, o.Branch); err != nil {
		return nil, fmt.Errorf("fetch %s from %s: %w", o.Branch, o.GitRemote, err)
	}
	if !g.HasCommit(ctx, o.Commit) {
		return nil, invalidParams("commit %s is not on branch %s of %s", o.Commit, o.Branch, o.GitRemote)
	}
	name := strings.TrimPrefix(o.Branch, builtin.WorktreeBranchPrefix)
	var snap *settings.Snapshot
	if sm := s.settingsMod(); sm != nil {
		snap = sm.snapshot(ctx, top)
	}
	spec := s.worktreeSpecFor(ctx, snap, workspace.WorktreeSpec{
		Repo: top, Name: name, Branch: o.Branch,
		Path: filepath.Join(top, builtin.WorktreeDir, name),
	})
	spec.Base = o.Commit // the pushed commit, whatever worktree.base_ref says
	wt, err := workspace.CreateSessionWorktree(ctx, spec)
	if err != nil {
		return nil, invalidParams("Cannot create a worktree for the agent: %s", strings.TrimPrefix(err.Error(), "workspace: "))
	}
	excludeWorktreeDir(ctx, top)
	cfg := map[string]string{}
	model := ""
	if c := strings.TrimSpace(o.Model); c != "" && !inheritsModel(c) {
		if isAgentModelAlias(c) {
			prov, _ := s.ModelSelection(&session.Session{Config: cfg})
			model = s.aliasModel(ctx, prov, strings.ToLower(c))
		} else {
			model = c
		}
	}
	if model != "" {
		cfg[ConfigModel] = model
	}
	if o.Effort != "" && s.knownEffort(o.Effort) {
		cfg[ConfigEffort] = o.Effort
	}
	if o.PermissionMode != "" {
		cfg[ConfigPermissionMode] = o.PermissionMode
	}
	sessName := strings.TrimSpace(o.Name)
	if sessName == "" {
		sessName = "remote agent"
	}
	sess, err := s.SessionCreateWith(ctx, CreateOptions{
		Name: sessName, WorkspacePath: wt.Path, IdempotencyKey: o.IdempotencyKey, Config: cfg,
		Metadata: map[string]string{
			MetaRemoteHost: "agent", MetaRemoteGitRemote: o.GitRemote,
			MetaWorktreePath: wt.Path, MetaWorktreeBranch: wt.Branch, MetaWorktreeRepo: wt.RepoRoot,
			MetaWorktreeName: wt.Name, MetaWorktreeBase: o.Commit,
		},
	})
	if err != nil {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		_, _ = workspace.RemoveWorktree(cctx, top, wt.Path, wt.Branch)
		cancel()
		return nil, err
	}
	if o.IdempotencyKey != "" {
		_ = s.db.WithTx(ctx, func(tx *sqlTx) error {
			return s.repos.Idempotency.PutTx(ctx, tx, "agent.remote_start", o.IdempotencyKey, sess.ID, 24*time.Hour)
		})
	}
	if _, err := s.TurnSubmitWith(ctx, SubmitOptions{SessionID: sess.ID, Input: o.Prompt, Source: SourceUser,
		Meta: map[string]string{MetaTrigger: "remote_agent"}}); err != nil {
		return nil, err
	}
	sess, _ = s.repos.Sessions.GetTx(ctx, s.db.SQL(), sess.ID)
	return s.remoteStarted(ctx, sess), nil
}

func (s *Services) remoteStarted(ctx context.Context, sess *session.Session) *RemoteAgentStarted {
	out := &RemoteAgentStarted{
		SessionID: sess.ID, WorktreePath: sess.Metadata[MetaWorktreePath], Branch: sess.Metadata[MetaWorktreeBranch],
		Base: sess.Metadata[MetaWorktreeBase],
	}
	_, out.Model = s.ModelSelection(sess)
	turns, err := s.repos.Turns.ListBySessionTx(ctx, s.db.SQL(), sess.ID, 1)
	if err == nil && len(turns) > 0 {
		out.TurnID = turns[0].ID
	}
	return out
}

// RemoteAgentFinished is the answer of RemoteAgentFinish.
type RemoteAgentFinished struct {
	Branch string `json:"branch"`
	Head   string `json:"head"`
	// Committed: the agent left uncommitted work, committed by the host.
	Committed bool `json:"committed"`
	// Commits counts the branch's commits after its base.
	Commits int  `json:"commits"`
	Pushed  bool `json:"pushed"`
	// Removed: the worktree was removed after the push.
	Removed bool `json:"removed"`
}

// RemoteAgentCommitMessage is the message of the commit that keeps what
// a remote agent left uncommitted.
const RemoteAgentCommitMessage = "Remote agent: work left uncommitted"

// RemoteAgentFinish commits what a remote agent's session left in its
// worktree, pushes its branch to the git remote, and removes the
// worktree when remove is set and the push succeeded. The session must
// not be running a turn.
func (s *Services) RemoteAgentFinish(ctx context.Context, sessionID string, remove bool) (*RemoteAgentFinished, error) {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if sess.Metadata[MetaRemoteHost] != "agent" {
		return nil, invalidParams("session %s is not a remote agent's session", sessionID)
	}
	if sess.CurrentTurnID != "" {
		if tr, err := s.repos.Turns.GetTx(ctx, s.db.SQL(), sess.CurrentTurnID); err == nil && (tr.Status.Active() || tr.Status == turn.Queued) {
			return nil, fmt.Errorf("%w: the agent is still running", ErrConflict)
		}
	}
	out := &RemoteAgentFinished{Branch: sess.Metadata[MetaWorktreeBranch]}
	path := sess.Metadata[MetaWorktreePath]
	remote := sess.Metadata[MetaRemoteGitRemote]
	if !dirExists(path) {
		return out, nil // finished (and removed) before
	}
	g := workspace.RemoteGit{Dir: path}
	if out.Committed, err = g.CommitAll(ctx, RemoteAgentCommitMessage); err != nil {
		return nil, fmt.Errorf("commit the agent's work: %w", err)
	}
	out.Head = g.Head(ctx)
	out.Commits = g.CommitsSince(ctx, sess.Metadata[MetaWorktreeBase])
	if err := g.PushBranch(ctx, remote, out.Branch); err != nil {
		return nil, fmt.Errorf("push %s to %s: %w", out.Branch, remote, err)
	}
	out.Pushed = true
	if remove {
		if _, err := workspace.RemoveWorktree(ctx, sess.Metadata[MetaWorktreeRepo], path, ""); err == nil {
			out.Removed = true
		}
	}
	return out, nil
}

// newRemoteAgentBranch is a fresh remote agent branch name.
func newRemoteAgentBranch() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return builtin.WorktreeBranchPrefix + "agent-" + hex.EncodeToString(b[:])
}
