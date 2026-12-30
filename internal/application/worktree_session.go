package application

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/procs"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workspace"
)

// Worktree sessions moved by tools (TOOL-50..TOOL-53): EnterWorktree
// moves the session into a git worktree (its primary workspace root, its
// shell working directory and its file-read state) and ExitWorktree
// moves it back, keeping or removing the worktree. Claude Code 2.1.336's
// EnterWorktree and ExitWorktree; texts are Claude Code's with sxh's
// tool names. See docs/cc-parity/tool-audit.md §2.13.

// ConfigWorktreeSession holds the session's active worktree session (a
// JSON worktreeSession) while it is in a worktree that EnterWorktree
// took it to. No validator is registered for it, so session.configure
// rejects it: it changes only through the tools.
const ConfigWorktreeSession = "worktree.session"

// worktreeSession is what ExitWorktree needs to go back.
type worktreeSession struct {
	// OriginalPath is the workspace root before the first EnterWorktree;
	// OriginalCwd the shell working directory then ("" = that root).
	OriginalPath string `json:"original_path"`
	OriginalCwd  string `json:"original_cwd,omitempty"`
	WorktreePath string `json:"worktree_path"`
	Branch       string `json:"branch,omitempty"`
	// BaseCommit is the worktree's HEAD when the session entered it:
	// commits after it are work that removing the worktree discards.
	BaseCommit string `json:"base_commit,omitempty"`
	// RepoRoot is the top level of the repository the worktree was made
	// from (git runs there to remove it).
	RepoRoot string `json:"repo_root"`
	// EnteredExisting: the session entered a worktree it did not make
	// (EnterWorktree with path); ExitWorktree will not remove it.
	EnteredExisting bool `json:"entered_existing,omitempty"`
	// launched: the session was started in the worktree (launchWorktreeOf).
	launched bool
}

// worktreeSessionOf returns the session's active worktree session.
func worktreeSessionOf(sess *session.Session) *worktreeSession {
	if sess == nil || sess.Config[ConfigWorktreeSession] == "" {
		return nil
	}
	var st worktreeSession
	if json.Unmarshal([]byte(sess.Config[ConfigWorktreeSession]), &st) != nil || st.WorktreePath == "" {
		return nil
	}
	return &st
}

// MetaTmuxSession is the tmux session a worktree session was opened in
// (`sxh -w --tmux`): ExitWorktree ends it on remove and names it on
// keep, as Claude Code's tmuxSessionName.
const MetaTmuxSession = "tmux_session"

// launchWorktreeOf is the worktree session of a session started in a
// worktree (`sxh -w`, session.create_worktree) that is still there: as
// in Claude Code, ExitWorktree leaves it too. A subagent isolated in a
// worktree is not one (its worktree is settled when its run ends), nor is a remote agent's session.
func launchWorktreeOf(sess *session.Session) *worktreeSession {
	if sess == nil || isolated(sess) || sess.Kind == session.KindSubagent || sess.Metadata[MetaRemoteHost] != "" {
		return nil
	}
	path, repo := sess.Metadata[MetaWorktreePath], sess.Metadata[MetaWorktreeRepo]
	if path == "" || repo == "" || (sess.WorkspacePath != path && !strings.HasPrefix(sess.WorkspacePath, path+string(os.PathSeparator))) {
		return nil
	}
	return &worktreeSession{
		OriginalPath: repo, WorktreePath: path, Branch: sess.Metadata[MetaWorktreeBranch],
		BaseCommit: sess.Metadata[MetaWorktreeBase], RepoRoot: repo, launched: true,
	}
}

// killTmuxSession ends a tmux session (Claude Code's nDe).
var killTmuxSession = func(ctx context.Context, name string) bool {
	cmd := exec.CommandContext(ctx, "tmux", "kill-session", "-t", name)
	cmd.Dir = "/"
	return cmd.Run() == nil
}

// Texts of Claude Code's EnterWorktree and ExitWorktree.
const (
	wtAlreadyIn = "Already in a worktree session. Pass `path` to switch into another existing worktree, or use ExitWorktree to leave this one before creating a new worktree."
	// A subagent (Claude Code's refusals for an agent with a cwd
	// override: 2.1.358 gives them to every subagent, isolated or not,
	// in a git repository or not, whatever hooks there are; live,
	// 2026-12-30).
	// The last sentence depends on where the agent runs (wtEnterIsolatedText).
	// Claude Code's Agent schema shown to the model has no `cwd` (bundle
	// 2.1.337: `ln=vr().omit({cwd:!0})`; only a plugin's agent.spawn hook
	// sets it), and its refusal names the parameter all the same.
	wtEnterIsolated        = "EnterWorktree cannot create a worktree from a subagent with a cwd override (isolation: \"worktree\" or explicit cwd) — it would mutate the parent session's process-wide working directory. "
	wtEnterIsolatedManaged = "To switch this agent into an existing worktree managed by sxh (under " + builtin.WorktreeDir + "/ of this repository), call EnterWorktree with `path`. To work in any other directory, spawn an Agent with `cwd` set to it."
	wtEnterIsolatedOther   = "To work in a different directory (including a worktree), spawn an Agent with `cwd` set to it."
	wtExitIsolated         = "ExitWorktree cannot be called from a subagent with a cwd override (isolation: \"worktree\" or explicit cwd) — it would mutate the parent session's process-wide working directory. This agent is already isolated; use Bash with `cd` for directory changes within it."
	wtLeaveHint            = "Use ExitWorktree to leave mid-session."
	wtAgentHint            = "This agent's working directory and write access now point at the worktree; the previous directory was left untouched."
	// A path outside the managed folder, for a subagent.
	wtEnterAgentManaged = "Cannot enter worktree: an agent can only switch to an existing one under " + builtin.WorktreeDir + "/ of this repository. Work there by full path instead."
	wtNoop              = "No-op: there is no active EnterWorktree session to exit. This tool only operates on worktrees created by EnterWorktree in the current session — it will not touch worktrees created manually or in a previous session. No filesystem changes were made."
	wtConfirm           = `Confirm with the user, then re-invoke with discard_changes: true — or use action: "keep" to preserve the worktree.`
	// wtTaskWait follows Claude Code's refusal for a task still running
	// in the worktree (TOOL-72).
	wtTaskWait = `Wait for the task to finish, or ask the user before stopping it, then call this tool again — or use action: "keep" to preserve the worktree.`
	wtRefuse   = `Refusing to remove without explicit confirmation. Confirm with the user, then re-invoke with discard_changes: true to proceed — or use action: "keep" to preserve the worktree.`
	wtResumed  = " A worktree with this name already existed and was resumed as-is — it may carry an earlier session’s commits. Pass a different name if you wanted a fresh worktree."
)

// worktreeProvider contributes EnterWorktree and ExitWorktree.
func (m *workspaceModule) worktreeProvider(ws *workspace.Workspace, _ builtin.SessionInfo) ([]tools.Tool, error) {
	return builtin.NewWorktreeTools(ws, m), nil
}

func wtError(format string, args ...any) (tools.Result, error) {
	return tools.Result{Output: fmt.Sprintf(format, args...), IsError: true}, nil
}

// wtRefused is wtError for what ExitWorktree checks before it runs: Claude
// Code sends such a text in <tool_use_error> tags (2.1.354, live, zwt).
func wtRefused(format string, args ...any) (tools.Result, error) {
	return tools.Result{Output: tools.ToolUseError(fmt.Sprintf(format, args...)), IsError: true}, nil
}

// wtEnterIsolatedText is Claude Code's refusal of EnterWorktree without
// `path` in an agent whose working directory was pinned: an agent that
// runs below its repository's main folder (a worktree kept inside it) is
// told about `path`.
func wtEnterIsolatedText(ctx context.Context, cwd string) string {
	if real, err := filepath.EvalSymlinks(cwd); err == nil {
		cwd = real
	}
	cwd = filepath.Clean(cwd)
	root := workspace.RepoKey(ctx, cwd)
	if root != cwd && strings.HasPrefix(cwd, root+string(filepath.Separator)) {
		return wtEnterIsolated + wtEnterIsolatedManaged
	}
	return wtEnterIsolated + wtEnterIsolatedOther
}

// nestedRepository is the repository (its main worktree's folder) that
// path belongs to, when that repository is inside dir and is not dir's
// own; the caller checks that path is one of its worktrees.
func nestedRepository(ctx context.Context, dir, path string) string {
	canon := func(p string) string {
		if real, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Clean(real)
		}
		return filepath.Clean(p)
	}
	cpath, cdir := canon(path), canon(dir)
	repo := workspace.RepoKey(ctx, cpath)
	if repo == cdir || !strings.HasPrefix(repo, cdir+string(filepath.Separator)) || workspace.RepoKey(ctx, cdir) == repo {
		return ""
	}
	return repo
}

// worktreeTruster is the trust module, as EnterWorktree uses it.
type worktreeTruster interface {
	Trusted(ctx context.Context, path string) (bool, error)
	TrustFolder(ctx context.Context, path, by string) error
}

// askWorktreeTrust asks the user before EnterWorktree uses a worktree of
// a repository that is not trusted (Claude Code 2.1.341). Yes records
// the repository as trusted; No refuses the call (the user's refusal
// stops the turn). asked is false when nothing needs asking.
func (m *workspaceModule) askWorktreeTrust(ctx context.Context, cc tools.CallContext, path, repo string) (res tools.Result, asked bool) {
	t, ok := m.s.Module("trust").(worktreeTruster)
	if !ok {
		return tools.Result{}, false
	}
	if yes, err := t.Trusted(ctx, repo); err == nil && yes {
		return tools.Result{}, false
	}
	if mode, _, err := m.s.PermissionMode(ctx, cc.SessionID); err == nil && mode == permissions.ModeBypass {
		// Claude Code 2.1.358 enters it unasked in bypassPermissions
		// (live, 2026-12-30; OWN-132). The repository stays untrusted.
		return tools.Result{}, false
	}
	if m.s.perms == nil {
		r, _ := wtError("Cannot enter worktree: the repository at %s is not trusted.", repo)
		return r, true
	}
	input, _ := json.Marshal(map[string]any{"path": path, "repository": repo})
	approved, reason, err := m.s.perms.Check(ctx, tools.CheckRequest{
		SessionID: cc.SessionID, TurnID: cc.TurnID, CallID: cc.CallID,
		Tool: permissions.WorktreeTrustTool, Operation: "trust", Resource: repo,
		RequestedBy: builtin.ToolEnterWorktree, Input: input, Summary: path,
		Effects: []tools.Effect{tools.EffectAgent},
	})
	switch {
	case err != nil:
		r, _ := wtError("Cannot enter worktree: %v", err)
		return r, true
	case !approved:
		reason, _ = tools.CutBare(reason)
		return tools.Result{Output: reason, IsError: true}, true
	}
	if err := t.TrustFolder(ctx, repo, "EnterWorktree"); err != nil {
		r, _ := wtError("Cannot enter worktree: the repository at %s could not be trusted: %v", repo, err)
		return r, true
	}
	return tools.Result{}, false
}

// Claude Code 2.1.354's refusals outside a git repository without a hook
// that makes worktrees (live, zwt, zun).
const (
	wtEnterNoGit  = "Cannot enter worktree: the current directory is not in a git repository."
	wtCreateNoGit = "Cannot create a worktree: not in a git repository and no WorktreeCreate hooks are configured. Configure WorktreeCreate/WorktreeRemove hooks in settings.json to use worktree isolation with other VCS systems. A mod that hooks vcs.isolate can also work, if mods can run here and it loads."
)

// RefuseEnterWorktree says why an EnterWorktree call cannot work, before
// anybody is asked about it ("" when nothing speaks against it).
func (m *workspaceModule) RefuseEnterWorktree(ctx context.Context, req builtin.WorktreeEnter) string {
	cc, ok := tools.CallFrom(ctx)
	if !ok || cc.SessionID == "" {
		return ""
	}
	sess, err := m.s.SessionGet(ctx, cc.SessionID)
	if err != nil {
		return ""
	}
	agent := pinnedAgent(sess)
	if req.Path == "" {
		if agent {
			return wtEnterIsolatedText(ctx, SessionCwd(sess))
		}
		if worktreeSessionOf(sess) != nil || launchWorktreeOf(sess) != nil {
			return wtAlreadyIn
		}
		if (!gitRepositoryAt(sess.WorkspacePath) || m.toldNoRepository(ctx, sess)) && !workspace.HookMakesWorktrees(m.s.worktreeCtx(ctx, sess.ID, sess.WorkspacePath)) {
			return tools.Bare(wtCreateNoGit) // live, yfiles/web: without the tags
		}
		return ""
	}
	if _, err := workspace.TopLevel(ctx, sess.WorkspacePath); err != nil && !gitRepositoryAt(sess.WorkspacePath) {
		return wtEnterNoGit
	}
	if agent && outsideManaged(ctx, sess, req.Path) {
		return wtEnterAgentManaged
	}
	return ""
}

// pinnedAgent reports a session whose working directory is not its own
// to move to a new worktree or back: a subagent, a teammate, a fork
// (Claude Code 2.1.358, live, 2026-12-30: named agents and forks too).
func pinnedAgent(sess *session.Session) bool {
	return isolated(sess) || sess != nil && sess.Kind == session.KindSubagent
}

// outsideManaged reports a path that is there and not in the managed
// folder of the agent's repository. One that is not there is left to the
// permission check and the tool.
func outsideManaged(ctx context.Context, sess *session.Session, path string) bool {
	if !filepath.IsAbs(path) {
		path = filepath.Join(SessionCwd(sess), path)
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	managed := filepath.Join(workspace.RepoKey(ctx, sess.WorkspacePath), builtin.WorktreeDir)
	if m, err := filepath.EvalSymlinks(managed); err == nil {
		managed = m
	}
	return !strings.HasPrefix(filepath.Clean(real), managed+string(filepath.Separator))
}

// agentMayEnter is why a subagent cannot switch to the worktree at path
// ("" when it can): one that runs in the repository's main folder is in
// no worktree to switch from, and one whose writes are limited to a
// worktree (writeLimitOf: its own, or the one its session works in)
// would not be able to write there (Claude Code 2.1.358, live,
// 2026-12-30).
func (m *workspaceModule) agentMayEnter(ctx context.Context, sess *session.Session, repo, path string) string {
	if l, ok := m.s.writeLimitOf(ctx, sess); ok {
		if why := l.Refusal(path); why != "" {
			return fmt.Sprintf("Entering %s would not give this agent write access there, so the switch was not made. %s", curlyQuote(path), why)
		}
	}
	if filepath.Clean(sess.WorkspacePath) == repo {
		return fmt.Sprintf("Cannot enter worktree: the current working directory %s is the repository root, not an isolated worktree — switching is only available to sessions whose working directory is inside a worktree of this repository.", repo)
	}
	return ""
}

// RefuseExitWorktree says before anybody is asked that there is no
// worktree to leave (Claude Code 2.1.354, live, yfiles/web).
func (m *workspaceModule) RefuseExitWorktree(ctx context.Context) string {
	cc, ok := tools.CallFrom(ctx)
	if !ok || cc.SessionID == "" {
		return ""
	}
	sess, err := m.s.SessionGet(ctx, cc.SessionID)
	if err != nil {
		return ""
	}
	if pinnedAgent(sess) {
		return wtExitIsolated
	}
	if worktreeSessionOf(sess) != nil || launchWorktreeOf(sess) != nil {
		return ""
	}
	return wtNoop
}

// gitRepositoryAt reports a .git in dir or above it: git's own error says
// more than that there is no repository.
// toldNoRepository reports whether the session's environment says its
// directory is no git repository: what the session was told stands while
// it is there, also after a `git init` (Claude Code 2.1.358 looks once:
// live, auto-worktree's first run, where EnterWorktree after `git init`
// answers "not in a git repository"; announcedRepo keeps the
// environment the same way).
func (m *workspaceModule) toldNoRepository(ctx context.Context, sess *session.Session) bool {
	var state sql.NullString
	err := m.s.db.SQL().QueryRowContext(ctx, `SELECT json_extract(content,'$.state') FROM conversation_items
		WHERE session_id=? AND type=? AND json_extract(content,'$.kind')=? ORDER BY seq DESC LIMIT 1`,
		sess.ID, string(conversation.APISystem), NoticeEnvironment).Scan(&state)
	if err != nil || !state.Valid || state.String == "" {
		return false
	}
	return !announcedRepo(state.String, SessionCwd(sess), true)
}

func gitRepositoryAt(dir string) bool {
	for d := filepath.Clean(dir); ; d = filepath.Dir(d) {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return true
		}
		if d == filepath.Dir(d) {
			return false
		}
	}
}

// unmanagedWorktree refuses what no answer allows (Claude Code 2.1.354,
// live: docs/cc-parity/captures/cc-2.1.354/enter-worktree, wt8, wtd, wte):
// a link in the managed folder that leads out of it, and a worktree
// elsewhere for a session that is in a worktree already (switching). path
// is as given, real where it leads.
func (m *workspaceModule) unmanagedWorktree(ctx context.Context, top, path, real string, switching bool) string {
	repo := top
	if common, err := workspace.GitCommonDir(ctx, top); err == nil && filepath.Base(common) == ".git" {
		repo = filepath.Dir(common)
	}
	managed := filepath.Join(repo, builtin.WorktreeDir)
	in := func(p, dir string) bool { return strings.HasPrefix(p, dir+string(filepath.Separator)) }
	inside := in(real, managed)
	if m, err := filepath.EvalSymlinks(managed); err == nil {
		inside = in(real, m)
	}
	if m.s.cfg != nil && m.s.cfg.DataDir != "" && in(real, workspace.RealPath(workspace.LaunchWorktreesDir(filepath.Join(m.s.cfg.DataDir, "worktrees"), repo))) {
		inside = true // made by `sxh -w`, kept outside the repository
	}
	if inside || !switching && !in(path, managed) {
		return ""
	}
	return fmt.Sprintf("Cannot enter worktree: %s is not under %s. Switching from this session is limited to worktrees managed by sxh (created under %s/ of this repository).", path, managed, builtin.WorktreeDir)
}

// EnterWorktree implements builtin.WorktreeMover.
func (m *workspaceModule) EnterWorktree(ctx context.Context, ws *workspace.Workspace, req builtin.WorktreeEnter) (tools.Result, error) {
	s := m.s
	cc, ok := tools.CallFrom(ctx)
	if !ok || cc.SessionID == "" {
		return wtError("EnterWorktree: no calling session")
	}
	sess, err := s.SessionGet(ctx, cc.SessionID)
	if err != nil {
		return wtError("EnterWorktree: calling session not found")
	}
	agent := pinnedAgent(sess)
	if agent && req.Path == "" {
		return wtRefused("%s", wtEnterIsolatedText(ctx, SessionCwd(sess)))
	}
	prev := worktreeSessionOf(sess)
	// A session started in a worktree (`-w`) is in a worktree session too
	// (Claude Code 2.1.358, live, 2026-12-30).
	switching := prev != nil || launchWorktreeOf(sess) != nil
	if switching && req.Path == "" {
		return wtError("%s", wtAlreadyIn)
	}
	cur := sess.WorkspacePath
	top, err := workspace.TopLevel(ctx, cur)
	if err != nil && req.Path == "" && workspace.HookMakesWorktrees(s.worktreeCtx(ctx, sess.ID, cur)) {
		top, err = cur, nil // the hook needs no git repository
	}
	if err != nil {
		if !gitRepositoryAt(cur) {
			if req.Path != "" {
				return wtError("%s", wtEnterNoGit)
			}
			return wtError("%s", wtCreateNoGit)
		}
		if req.Path != "" {
			return wtError("Cannot enter worktree: %s is not in a git repository (%s).", cur, strings.TrimPrefix(err.Error(), "workspace: "))
		}
		return wtError("Cannot create a worktree: %s is not in a git repository (%s).", cur, strings.TrimPrefix(err.Error(), "workspace: "))
	}
	st := worktreeSession{RepoRoot: top}
	verb, note := "Created", ""
	lockName := ""
	if req.Path != "" {
		p := req.Path
		if !filepath.IsAbs(p) {
			p = filepath.Join(SessionCwd(sess), p)
		}
		p = filepath.Clean(p)
		if _, err := os.Stat(p); errors.Is(err, os.ErrNotExist) {
			// Reached in bypassPermissions or once it was allowed
			// (Claude Code 2.1.358, live, 2026-12-30).
			return wtError("Cannot enter worktree: %s: ENOENT: no such file or directory, realpath '%s'", p, p)
		}
		info, found, err := workspace.FindWorktree(ctx, top, p)
		if err != nil {
			return wtError("Cannot enter worktree: %s", err.Error())
		}
		if !found && !switching && !agent {
			// On first entry from the launch directory, a worktree of a
			// repository nested inside it (multi-repo workspace).
			if nested := nestedRepository(ctx, cur, p); nested != "" {
				if ni, ok, _ := workspace.FindWorktree(ctx, nested, p); ok {
					if res, asked := m.askWorktreeTrust(ctx, cc, ni.Path, nested); asked {
						return res, nil
					}
					info, found, st.RepoRoot = ni, true, nested
				}
			}
		}
		repo := workspace.RepoKey(ctx, top)
		if found && info.Path == repo {
			return wtError("Cannot enter worktree: %s is the main working tree, not a linked worktree.", p)
		}
		if why := m.unmanagedWorktree(ctx, top, p, workspace.RealPath(p), switching); !found && why != "" {
			return wtError("%s", why)
		}
		if !found && (repo != top || strings.HasPrefix(p, filepath.Join(repo, builtin.WorktreeDir)+string(filepath.Separator))) {
			// From inside a worktree, and a folder kept with the
			// worktrees (2.1.358, live, 2026-12-30).
			return wtError("Cannot enter worktree: %s is not a linked worktree of %s.", req.Path, repo)
		}
		if !found {
			return wtError("Cannot enter worktree: %s is not a registered worktree of %s. Run 'git -C %s worktree list' to see registered worktrees.", req.Path, top, top)
		}
		if info.Path == cur {
			return wtError("Cannot enter worktree: %s is the current working directory.", info.Path)
		}
		if agent {
			if why := m.agentMayEnter(ctx, sess, repo, info.Path); why != "" {
				return wtError("%s", why)
			}
		}
		if why := m.unmanagedWorktree(ctx, top, p, info.Path, switching || agent); why != "" {
			return wtError("%s", why)
		}
		st.WorktreePath, st.Branch, st.EnteredExisting = info.Path, info.Branch, true
		verb = "Entered"
	} else {
		name := req.Name
		if name == "" {
			name = workspace.WorktreeSlug()
		}
		lockName = name
		// A "/" of the name is a "+" in the folder and in the branch
		// (Claude Code 2.1.358, live, tests/parity/told/auto-worktree:
		// "feat/one" is worktrees/feat+one on worktree-feat+one).
		flat := strings.ReplaceAll(name, "/", "+")
		path := filepath.Join(worktreesHome(top), builtin.WorktreeDir, flat)
		branch := builtin.WorktreeBranchPrefix + flat
		info, found, _ := workspace.FindWorktree(ctx, top, path)
		if nested := filepath.Join(top, builtin.WorktreeDir, flat); !found && nested != path {
			// Made by an earlier version, inside the worktree top.
			info, found, _ = workspace.FindWorktree(ctx, top, nested)
		}
		if found {
			st.WorktreePath, st.Branch = info.Path, info.Branch
			verb, note = "Resumed", wtResumed
		} else {
			wt, err := workspace.CreateSessionWorktree(s.worktreeCtx(ctx, sess.ID, sess.WorkspacePath), s.worktreeSpecFor(ctx, s.sessionSettings(ctx, sess.ID, sess.WorkspacePath), workspace.WorktreeSpec{
				Repo: top, Name: worktreeLabel(name), Branch: branch, Path: path,
			}))
			if errors.Is(err, workspace.ErrNoCommits) {
				// Claude Code 2.1.353 (D353-61, captures
				// cc-2.1.353/bg-no-commits): a background session
				// edits in place until the first commit; another
				// session gets the plain reason.
				if root := s.bgRoot(ctx, sess); root.Config[ConfigBackground] == "true" {
					if _, err := s.askActor(context.WithoutCancel(ctx), root.ID, msgUpdateSession{Merge: map[string]string{MetaBgInPlace: "true"}}); err != nil {
						return wtError("No worktree was made: %v", err)
					}
					return wtError("%s", workspace.NoCommitsInPlaceText)
				}
				return wtError("%s", err.Error())
			}
			if err != nil && (strings.HasPrefix(err.Error(), "WorktreeCreate hook failed") || strings.HasPrefix(err.Error(), workspace.RedirectedWorktreePrefix)) {
				return wtError("%s", err.Error()) // live, zwt
			}
			if err != nil {
				return wtError("No worktree was made: %s", strings.TrimPrefix(err.Error(), "workspace: "))
			}
			excludeWorktreeDir(ctx, top)
			st.WorktreePath, st.Branch = wt.Path, wt.Branch
		}
	}
	if !st.EnteredExisting {
		// The worktree is locked while the session is in it (Claude
		// Code 2.1.358, live: `git worktree list` says "locked" after
		// EnterWorktree made or resumed one, and no longer after
		// ExitWorktree).
		_ = workspace.NewGit(top).WorktreeLock(ctx, st.WorktreePath, workspace.SessionLockReason(lockName, os.Getpid(), processStart))
	}
	st.BaseCommit = workspace.HeadCommit(ctx, st.WorktreePath)
	if prev != nil {
		// Switching with path: the first original directory stays the
		// one to go back to; the previous worktree is left as it is.
		st.OriginalPath, st.OriginalCwd = prev.OriginalPath, prev.OriginalCwd
	} else {
		st.OriginalPath = cur
		if c := sess.Config[ConfigShellCwd]; c != "" {
			st.OriginalCwd = c
		}
	}
	if err := m.moveSession(ctx, sess.ID, "enter", st.WorktreePath, "", &st, map[string]any{
		"worktree_path": st.WorktreePath, "worktree_branch": st.Branch,
	}); err != nil {
		return wtError("The session was not moved: %v", err)
	}
	_ = ws.Rebase(st.WorktreePath)
	builtin.ForgetFileReads(sess.ID)
	now := "The session is now working in the worktree. " + wtLeaveHint
	if agent {
		now = wtAgentHint
	}
	// Claude Code 2.1.351 to 2.1.353 (captures cc-2.1.353/worktree-quotes):
	// the path and the branch in curly quotes.
	out := fmt.Sprintf("%s worktree at %s%s.%s %s", verb, curlyQuote(st.WorktreePath), onBranchText(st.Branch), note, now)
	// Claude Code 2.1.358 (live, parity run oddwt).
	use := map[string]any{"worktreePath": st.WorktreePath, "message": out}
	if st.Branch != "" {
		use["worktreeBranch"] = st.Branch
	}
	return tools.Result{
		Output: out,
		Data: map[string]any{
			"worktree_path": st.WorktreePath, "worktree_branch": st.Branch, "original_cwd": st.OriginalPath,
			"entered_existing": st.EnteredExisting, tools.DataToolUseResult: use,
		},
	}, nil
}

// worktreeLoss says what work ExitWorktree throws away when it removes
// the session's worktree, for the question before it ("" for none, or
// when the tool refuses anyway).
func (m *workspaceModule) worktreeLoss(ctx context.Context, sessionID string) string {
	sess, err := m.s.SessionGet(ctx, sessionID)
	if err != nil || pinnedAgent(sess) {
		return ""
	}
	st := worktreeSessionOf(sess)
	if st == nil {
		st = launchWorktreeOf(sess)
	}
	if st == nil || st.EnteredExisting {
		return ""
	}
	files, commits, err := workspace.WorktreeChanges(ctx, st.WorktreePath, st.BaseCommit)
	if err != nil || st.launched && st.BaseCommit == "" {
		return fmt.Sprintf("Could not verify worktree state at %s. Removing may discard work permanently.", st.WorktreePath)
	}
	if files == 0 && commits == 0 {
		return ""
	}
	return fmt.Sprintf("Worktree has %s. Removing will discard this work permanently.", workSummary(files, commits, st.Branch, false))
}

// ExitWorktree implements builtin.WorktreeMover.
func (m *workspaceModule) ExitWorktree(ctx context.Context, ws *workspace.Workspace, req builtin.WorktreeExit) (tools.Result, error) {
	s := m.s
	cc, ok := tools.CallFrom(ctx)
	if !ok || cc.SessionID == "" {
		return wtError("ExitWorktree: no calling session")
	}
	sess, err := s.SessionGet(ctx, cc.SessionID)
	if err != nil {
		return wtError("ExitWorktree: calling session not found")
	}
	if pinnedAgent(sess) {
		return wtRefused("%s", wtExitIsolated)
	}
	st := worktreeSessionOf(sess)
	if st == nil {
		st = launchWorktreeOf(sess)
	}
	if st == nil {
		return wtRefused("%s", wtNoop)
	}
	tmuxName := sess.Metadata[MetaTmuxSession]
	remove := req.Action == "remove"
	if remove {
		// Claude Code refuses while another live session is in the
		// worktree, even with discard_changes (2.1.337 ExitWorktree,
		// error 8).
		if other := m.otherSessionIn(ctx, sess, st.WorktreePath); other != "" {
			lead := "If the user ends that session, call this tool again. Otherwise use"
			if st.EnteredExisting {
				lead = "Use"
			}
			return wtRefused(`Another sxh session (session %s) is running in this worktree, though it may be idle, so this tool will not remove %s, even with discard_changes. %s action: "keep" to return to %s. Tell the user which session is using the worktree. Do not end that session yourself, and do not remove the worktree with a shell command while it is running.`, other, st.WorktreePath, lead, st.OriginalPath)
		}
	}
	if remove && st.EnteredExisting {
		return wtRefused(`This session is not the owner of the worktree at %s — it entered a pre-existing worktree via EnterWorktree({path}) — so this tool will not remove it. Use action: "keep" to return to %s. If no other session is using it, remove it yourself with `+"`git worktree remove`"+`.`, st.WorktreePath, st.OriginalPath)
	}
	if remove && !req.DiscardChanges {
		if id := m.runningTaskIn(ctx, sess.ID, st.WorktreePath); id != "" {
			return wtRefused("Nothing was removed: task %s is still running and may be working in this worktree, and removing the worktree now could lose that work or land it in the main checkout. %s", id, wtTaskWait)
		}
	}
	files, commits, changesErr := 0, 0, error(nil)
	if remove {
		files, commits, changesErr = workspace.WorktreeChanges(ctx, st.WorktreePath, st.BaseCommit)
		if changesErr == nil && st.launched && st.BaseCommit == "" {
			// A worktree session of an older daemon: its base is not
			// recorded, so its commits cannot be counted.
			changesErr = errors.New("the worktree's base commit is unknown")
		}
		if !req.DiscardChanges {
			if changesErr != nil {
				return wtRefused("Could not verify worktree state at %s. %s", curlyQuote(st.WorktreePath), wtRefuse)
			}
			if files > 0 || commits > 0 {
				return wtRefused("Worktree has %s. Removing will discard this work permanently. %s", workSummary(files, commits, st.Branch, false), wtConfirm)
			}
		}
	}
	back, backNote := st.OriginalPath, ""
	if fi, err := os.Stat(back); err != nil || !fi.IsDir() {
		// The original directory is gone: fall back to the repository's
		// top level, else stay.
		alt := st.RepoRoot
		if fi, err := os.Stat(alt); err != nil || !fi.IsDir() {
			return wtError("The session stays in the worktree: the original directory %s no longer exists, nor does %s. Go on working here.", st.OriginalPath, st.RepoRoot)
		}
		back = alt
		backNote = fmt.Sprintf("The original directory %s no longer exists, so the session is now in %s.", curlyQuote(st.OriginalPath), curlyQuote(back))
	}
	cwd := st.OriginalCwd
	if cwd != "" {
		if fi, err := os.Stat(cwd); err != nil || !fi.IsDir() || back != st.OriginalPath {
			cwd = ""
		}
	}
	extra := map[string]any{"worktree_path": st.WorktreePath, "worktree_branch": st.Branch}
	if err := m.moveSession(ctx, sess.ID, "exit", back, cwd, nil, extra); err != nil {
		return wtError("The session was not moved: %v", err)
	}
	// The lock goes with the last session of this daemon that works in
	// the worktree: one that leaves while another is still there (it
	// entered the same name) leaves the lock to that one. A lock nobody
	// releases is sxh's own and no obstacle to a later removal (wtlock).
	if !st.EnteredExisting && m.otherSessionIn(ctx, sess, st.WorktreePath) == "" {
		_ = workspace.NewGit(st.RepoRoot).WorktreeUnlock(context.WithoutCancel(ctx), st.WorktreePath)
	}
	_ = ws.Rebase(back)
	builtin.ForgetFileReads(sess.ID)
	if backNote == "" {
		backNote = "Session is now back in " + curlyQuote(back) + "."
	}
	data := map[string]any{
		"action": req.Action, "original_cwd": st.OriginalPath, "restored_cwd": back,
		"worktree_path": st.WorktreePath, "worktree_branch": st.Branch,
	}
	// The same facts as Claude Code 2.1.358's tool_use_result (live,
	// parity run oddwt, probe ewrm); the results that leave the worktree
	// say them.
	use := map[string]any{"action": req.Action, "originalCwd": st.OriginalPath, "worktreePath": st.WorktreePath,
		"restoredCwd": back, "originalCwdMissing": back != st.OriginalPath}
	if st.Branch != "" {
		use["worktreeBranch"] = st.Branch
	}
	left := func(out string) (tools.Result, error) {
		use["message"] = out
		data[tools.DataToolUseResult] = use
		return tools.Result{Output: out, Data: data}, nil
	}
	if tmuxName != "" {
		data["tmux_session_name"] = tmuxName
		// The tmux session is this worktree's: once left, the name goes.
		_, _ = s.askActor(context.WithoutCancel(ctx), sess.ID, msgUpdateSession{Merge: map[string]string{MetaTmuxSession: ""}})
	}
	if !remove {
		// Claude Code: the tmux session is left running and named.
		tmuxNote := ""
		if tmuxName != "" {
			tmuxNote = " Tmux session " + tmuxName + " is still running; reattach with `tmux attach -t` and that name."
		}
		return left(fmt.Sprintf("Exited worktree. Your work is preserved at %s%s. %s%s", curlyQuote(st.WorktreePath), onBranchText(st.Branch), backNote, tmuxNote))
	}
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	branch := st.Branch
	if strings.HasPrefix(branch, "-") {
		branch = ""
	}
	branchErr, err := workspace.RemoveWorktree(m.s.worktreeCtx(workspace.Leaving(rctx), sess.ID, st.OriginalPath), st.RepoRoot, st.WorktreePath, branch)
	if errors.Is(err, workspace.ErrWorktreeMount) {
		// Claude Code 2.1.353 (captures cc-2.1.353/worktree-mount): no
		// reason, the paths in curly quotes.
		return tools.Result{Output: fmt.Sprintf("Exited worktree but could not remove it. It is kept at %s. Session is now back in %s.",
			curlyQuote(st.WorktreePath), curlyQuote(back)), Data: data}, nil
	}
	if err != nil && !gitRepositoryAt(st.RepoRoot) {
		// A worktree a hook made, and no WorktreeRemove hook (2.1.354,
		// live, zwt).
		return tools.Result{Output: fmt.Sprintf("Exited worktree but could not remove it. It is kept at %s. Couldn't confirm that deleting the folder is safe. %s",
			curlyQuote(st.WorktreePath), backNote), Data: data}, nil
	}
	if err != nil {
		return tools.Result{Output: fmt.Sprintf("Exited worktree but could not remove it. It is kept at %s: %s. %s",
			curlyQuote(st.WorktreePath), strings.TrimSpace(err.Error()), backNote), Data: data}, nil
	}
	discarded := ""
	if changesErr == nil && (files > 0 || commits > 0) {
		discarded = " Discarded " + workSummary(files, commits, "", true) + "."
	}
	data["discarded_files"], data["discarded_commits"] = files, commits
	if tmuxName != "" {
		// Claude Code: the tmux session attached to the worktree is
		// killed on remove.
		killTmuxSession(rctx, tmuxName)
	}
	kept := ""
	if branchErr != nil && branch != "" {
		// Claude Code 2.1.351: the result says when the branch could
		// not be deleted (the ExitWorktree text promises it).
		kept = " " + BranchNotDeletedText(branch)
		data["branch_kept"] = true
	}
	use["removed"], use["discardedFiles"], use["discardedCommits"] = true, files, commits
	return left(fmt.Sprintf("Exited and removed worktree at %s.%s %s%s", curlyQuote(st.WorktreePath), discarded, backNote, kept))
}

// BranchNotDeletedText is what ExitWorktree says when git kept the
// worktree's branch (Claude Code 2.1.351's sentence; sxh refuses no
// branch delete as unsafe, so only git's failure is named).
func BranchNotDeletedText(branch string) string {
	return "Branch " + branch + " was not deleted: git failed. Its commits remain. Tell the user rather than deleting it yourself."
}

// workSummary is Claude Code's list of the work at stake: "N uncommitted
// files and M commits on <branch>" (refusal) or "M commits and N
// uncommitted files" (after removal).
func workSummary(files, commits int, branch string, discarded bool) string {
	plural := func(n int, one, many string) string {
		if n == 1 {
			return "1 " + one
		}
		return fmt.Sprintf("%d %s", n, many)
	}
	var parts []string
	commitText := ""
	if commits > 0 {
		commitText = plural(commits, "commit", "commits")
		if !discarded {
			// The branch in curly quotes (Claude Code 2.1.358, live).
			b := curlyQuote(branch)
			if branch == "" {
				b = "the worktree branch"
			}
			commitText += " on " + b
		}
	}
	fileText := ""
	if files > 0 {
		fileText = plural(files, "uncommitted file", "uncommitted files")
	}
	if discarded {
		parts = append(parts, commitText, fileText)
	} else {
		parts = append(parts, fileText, commitText)
	}
	out := parts[:0]
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " and ")
}

// moveSession sets the session's primary workspace root to root and its
// shell working directory to cwd ("" = root), records st as its worktree
// session (nil clears it), and commits workspace.moved and
// shell.cwd_changed, on the session actor.
func (m *workspaceModule) moveSession(ctx context.Context, sessionID, action, root, cwd string, st *worktreeSession, extra map[string]any) error {
	s := m.s
	by := "model"
	_, err := s.RunInSession(ctx, sessionID, func(ctx context.Context) (any, error) {
		sess, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), sessionID)
		if err != nil {
			return nil, ErrNotFound
		}
		if sess.Status.Terminal() {
			return nil, fmt.Errorf("%w: session %s is %s", ErrConflict, sess.ID, sess.Status)
		}
		prev, prevCwd := sess.WorkspacePath, SessionCwd(sess)
		if sess.Config == nil {
			sess.Config = map[string]string{}
		}
		sess.WorkspacePath = root
		if cwd == "" || cwd == root {
			delete(sess.Config, ConfigShellCwd)
			cwd = root
		} else {
			sess.Config[ConfigShellCwd] = cwd
		}
		if st != nil {
			raw, _ := json.Marshal(st)
			sess.Config[ConfigWorktreeSession] = string(raw)
		} else {
			delete(sess.Config, ConfigWorktreeSession)
		}
		sess.Touch()
		payload := map[string]any{
			"session_id": sess.ID, "action": action, "workspace_path": root, "previous": prev, "cwd": cwd, "by": by,
		}
		for k, v := range extra {
			payload[k] = v
		}
		_, err = s.events.Commit(ctx, sess.ID, func(tx *sqlTx) error {
			return s.repos.Sessions.UpdateTx(ctx, tx, sess)
		}, evm(event.WorkspaceMoved, payload),
			evm(event.ShellCwdChanged, map[string]any{"session_id": sess.ID, "cwd": cwd, "previous": prevCwd, "by": by}))
		return nil, err
	})
	return err
}

// worktreeLabel is a name CreateSessionWorktree accepts for a worktree
// name that may hold "/" segments.
func worktreeLabel(name string) string {
	l := strings.NewReplacer("/", "-", "..", "-").Replace(name)
	l = strings.TrimLeft(l, "._-")
	if l == "" {
		l = "wt"
	}
	if len(l) > 64 {
		l = l[:64]
	}
	return strings.TrimSuffix(l, ".lock")
}

// excludeWorktreeDir adds the worktree directory to the repository's
// local exclude file (.git/info/exclude), so that the worktrees made
// inside the checkout do not show as untracked files there. Best effort.
func excludeWorktreeDir(ctx context.Context, top string) {
	common, err := workspace.GitCommonDir(ctx, top)
	if err != nil || common == "" {
		return
	}
	line := "/" + builtin.WorktreeDir + "/"
	path := filepath.Join(common, "info", "exclude")
	data, _ := os.ReadFile(path)
	for _, l := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(l) == line {
			return
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	if len(data) > 0 && !strings.HasSuffix(string(data), "\n") {
		_, _ = f.WriteString("\n")
	}
	_, _ = f.WriteString(line + "\n")
}

// otherSessionIn returns the id of another live session working in the
// worktree at dir ("" when none): a session that is not closed or
// archived, whose workspace lies in the worktree, and that a client is
// attached to or that has a turn running or queued. Claude Code counts
// its live processes; sxh sessions outlive their clients, so a session
// nobody is attached to and that runs nothing does not hold the
// worktree. The caller's own subagents are tasks (runningTaskIn).
func (m *workspaceModule) otherSessionIn(ctx context.Context, sess *session.Session, dir string) string {
	s := m.s
	live := []string{string(session.Created), string(session.Active), string(session.Idle), string(session.Paused), string(session.Interrupted)}
	list, err := s.repos.Sessions.ListFilteredTx(ctx, s.db.SQL(), sqlite.SessionFilter{Statuses: live})
	if err != nil {
		return ""
	}
	attached, _ := sqlite.AgentRepo{}.AttachedClientsTx(ctx, s.db.SQL())
	for _, o := range list {
		if o.ID == sess.ID || !workspace.Within(dir, o.WorkspacePath) || m.descendsFrom(ctx, o, sess.ID) {
			continue
		}
		if len(attached[o.ID]) > 0 || s.sessionBusy(ctx, o.ID) {
			return o.ID
		}
	}
	return ""
}

// descendsFrom reports whether a session is a subagent below ancestor.
func (m *workspaceModule) descendsFrom(ctx context.Context, sess *session.Session, ancestor string) bool {
	for cur, i := sess, 0; i < 32 && cur.ParentSessionID != ""; i++ {
		if cur.ParentSessionID == ancestor {
			return true
		}
		p, err := m.s.SessionGet(ctx, cur.ParentSessionID)
		if err != nil {
			return false
		}
		cur = p
	}
	return false
}

// runningTaskIn returns the id of a task of the session that is still
// running in the worktree at dir: a background process whose directory
// lies in it (monitors stop with the session and do not count) or a
// subagent whose workspace lies in it. As in Claude Code, ExitWorktree
// remove refuses while one runs, unless discard_changes (TOOL-72).
func (m *workspaceModule) runningTaskIn(ctx context.Context, sessionID, dir string) string {
	s := m.s
	if mgr := ProcsOf(s); mgr != nil {
		if list, err := mgr.List(ctx, sessionID); err == nil {
			for _, p := range list {
				if p.Status == procs.StatusRunning && p.StartedBy != procs.StartedByMonitor && workspace.Within(dir, p.Cwd) {
					return p.ID
				}
			}
		}
	}
	if am := s.Agents(); am != nil {
		if runs, err := am.runs.RunsByParentTx(ctx, s.db.SQL(), sessionID); err == nil {
			for _, r := range runs {
				if r.Status != sqlite.RunRunning {
					continue
				}
				if child, err := s.SessionGet(ctx, r.ChildSessionID); err == nil && workspace.Within(dir, child.WorkspacePath) {
					return r.ChildSessionID
				}
			}
		}
	}
	return ""
}

// curlyQuote puts s in the curly quotes Claude Code's worktree results
// put paths and branches in (“…”).
func curlyQuote(s string) string { return "\u201c" + s + "\u201d" }

// onBranchText is the ` on branch “<branch>”` of a worktree result, empty
// with no branch (a hook-made worktree).
func onBranchText(branch string) string {
	if branch == "" {
		return ""
	}
	return " on branch " + curlyQuote(branch)
}

// processStart is when this process started, for the lock a session
// puts on its worktree.
var processStart = time.Now()
