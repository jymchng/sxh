package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/domain"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/execution"
	extpkg "github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/instructions"
	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/memory"
	"github.com/sxh-io/sxh/internal/outputstyles"
	"github.com/sxh-io/sxh/internal/procs"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workspace"
)

// The workspace area: file listing, git status/diff, additional roots,
// session worktrees, the user "!" shell, instruction files, the todo
// list, output styles and (memory.go) the memory files. Protocol:
// docs/protocol/workspace.md and docs/protocol/memory.md.

// Session configuration keys owned by the workspace area.
const (
	// ConfigOutputStyle is settable through session.configure.
	ConfigOutputStyle = "output_style"
	// ConfigWorkspaceRoots holds the additional roots as a JSON array of
	// canonical paths. It is written by session.add_dir/remove_dir only
	// (no validator is registered, so session.configure rejects it).
	ConfigWorkspaceRoots = "workspace_roots"
	// ConfigExtensionDirs holds, as a JSON array of absolute paths, the
	// folders inside the working directory whose skills, commands and
	// agents /add-dir loaded for the session (Claude Code 2.1.341's
	// additionalDirectoriesForClaudeMd entries that are not working
	// directories). Written by session.add_dir only.
	ConfigExtensionDirs = "extension_dirs"
)

// Limits.
const (
	MaxExtraRoots   = 16
	maxShellCommand = 64 << 10
	MaxShellTimeout = 10 * time.Minute
)

const (
	codeInvalidParams = -32602
	codeUnavailable   = -32005
)

// invalidParams builds an "invalid params" protocol error.
func invalidParams(format string, args ...any) error {
	return NewCodedError(codeInvalidParams, "invalid params", fmt.Sprintf(format, args...))
}

const workspaceModuleName = "workspace"

func init() {
	RegisterModule(workspaceModuleName, func() Module { return &workspaceModule{} })
}

// workspaceModule wires the area into the daemon.
type workspaceModule struct {
	s   *Services
	mem *memory.Manager

	mu       sync.Mutex
	repoKeys map[string]string        // workspace path -> repository key
	inflight map[string]chan struct{} // idempotent shell calls in progress
	running  map[string]*shellRun     // shell id -> running user command (shell_reply.go)
	// early: cancels that arrived before their command was tracked
	// (session id + idempotency key -> when), applied by trackShell.
	early map[string]time.Time
	jobs  map[string]*shellJob // session id -> its running shell job (shell_jobs.go)
	terms map[string]*jobTerm  // session id -> the terminal of its latest shell job (shell_term.go)
	// sent: the instruction files as sent (instructions_sent.go).
	sent sentInstructions
	// recalls: session id -> its memory recall state (memory_recall.go).
	recalls map[string]*recallState
}

func (m *workspaceModule) Name() string { return workspaceModuleName }

func (m *workspaceModule) Init(s *Services) error {
	m.s = s
	m.mem = memory.NewManager(s.cfg.DataDir)
	m.repoKeys = map[string]string{}
	m.inflight = map[string]chan struct{}{}

	s.AddHooks(&agent.Hooks{
		// Claude Code's layout: the memory section among the system
		// prompt's session sections; the instruction files, the git
		// status (no attribution: an owner decision) at the start of the first user
		// message; the output style and the language in notices.
		Sections:            []agent.Section{{Kind: "memory", Build: m.memorySection}},
		ContextBuilders:     []agent.ContextBuilder{s.doneMeansMergedSection},
		UserContext:         []agent.ContextBuilder{m.instructionsContext, m.autoMemoryContext, m.gitStatusContext},
		Notices:             m.notices(),
		AfterToolCall:       []func(context.Context, *agent.ToolCallInfo, *tools.Result){m.activateOnTouch, m.memoryFileHook, m.s.slow.afterCall},
		AtToolRoundBoundary: []agent.RoundBoundaryHook{m.recallBoundary},
		BeforeToolCall:      []func(context.Context, *agent.ToolCallInfo) (*tools.Result, error){m.bgIsolationGuard, s.editDiffBefore},
		ItemMappers: map[conversation.ItemType]agent.ItemMapper{
			conversation.UserShell: mapUserShell,
			ItemLocalCommand:       mapLocalCommand,
		},
	})
	s.perms.SetMemoryDirs(m.memoryDirs)
	s.perms.SetWorktreeLoss(m.worktreeLoss)
	s.RegisterToolProvider(m.worktreeProvider) // EnterWorktree, ExitWorktree (worktree_session.go)
	s.RegisterConfigValidator(ConfigOutputStyle, m.validateOutputStyle)

	// Deferred user-shell items land when the active turn is over: at the
	// next turn start (on the session actor, before the turn's user
	// message) and, sooner, when a turn-end event is delivered.
	s.RegisterTurnStartHook(func(ctx context.Context, t TurnStart) (TurnStartDecision, error) {
		if err := m.flushPendingShell(ctx, t.SessionID); err != nil {
			s.log.Warn("workspace: flush deferred shell items", "session", t.SessionID, "error", err.Error())
		}
		m.rereadInstructions(ctx, t) // after a resume (instructions_sent.go)
		return TurnStartDecision{}, nil
	})
	// A session that is archived or terminated stops its user commands
	// (a shell job runs with no client waiting for it).
	for _, typ := range []string{event.SessionArchived, event.SessionTerminated} {
		s.OnEvent(typ, func(ctx context.Context, env events.Envelope) { m.cancelShells(env.SessionID) })
	}
	for _, typ := range []string{event.TurnCompleted, event.TurnFailed, event.TurnCancelled, event.TurnInterrupted} {
		s.OnEvent(typ, func(ctx context.Context, env events.Envelope) {
			m.flushIfIdle(ctx, env.SessionID)
		})
	}
	return nil
}

// Recover appends the shell items left pending by a previous run: core
// recovery has interrupted every turn, so no session is mid-turn.
func (m *workspaceModule) Recover(ctx context.Context) error {
	if err := m.recoverJobs(ctx); err != nil {
		return fmt.Errorf("recover shell jobs: %w", err)
	}
	rows, err := m.s.db.SQL().QueryContext(ctx, `SELECT DISTINCT session_id FROM pending_shell_items`)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		if err := m.flushPendingShell(ctx, id); err != nil {
			return fmt.Errorf("flush deferred shell items of %s: %w", id, err)
		}
	}
	return nil
}

func (m *workspaceModule) Close(context.Context) error { return nil }

// wsModule returns the area's module (nil when the daemon runs without
// registered modules).
func (s *Services) wsModule() (*workspaceModule, error) {
	if m, ok := s.Module(workspaceModuleName).(*workspaceModule); ok && m != nil {
		return m, nil
	}
	return nil, NewCodedError(codeUnavailable, "unavailable", "the workspace area is not loaded in this daemon")
}

// ---- roots ----

// ExtraRoots returns the additional workspace roots of a session.
func ExtraRoots(sess *session.Session) []string {
	if sess == nil || sess.Config[ConfigWorkspaceRoots] == "" {
		return nil
	}
	var roots []string
	if json.Unmarshal([]byte(sess.Config[ConfigWorkspaceRoots]), &roots) != nil {
		return nil
	}
	return roots
}

// ExtensionDirs returns the folders inside the working directory whose
// skills, commands and agents /add-dir loaded for a session.
func ExtensionDirs(sess *session.Session) []string {
	if sess == nil || sess.Config[ConfigExtensionDirs] == "" {
		return nil
	}
	var dirs []string
	if json.Unmarshal([]byte(sess.Config[ConfigExtensionDirs]), &dirs) != nil {
		return nil
	}
	return dirs
}

// SessionExtensionDirs lists the folders whose skills, commands and
// agents join a session's own: its additional working directories, then
// the folders inside its working directory that /add-dir loaded.
func SessionExtensionDirs(sess *session.Session) []string {
	return append(ExtraRoots(sess), ExtensionDirs(sess)...)
}

// sessionWorkspace opens the session's workspace with its extra roots.
func (s *Services) sessionWorkspace(ctx context.Context, sessionID string) (*session.Session, *workspace.Workspace, error) {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return nil, nil, err
	}
	ws, err := workspace.Wrap(sess.WorkspacePath)
	if err != nil {
		return nil, nil, err
	}
	ws.SetExtraRoots(ExtraRoots(sess))
	return sess, ws, nil
}

// RootsResult describes a session's roots.
type RootsResult struct {
	Primary string
	Roots   []string // additional roots
	Added   string
	Removed string
	// Inside is the folder inside the working directory /add-dir was
	// given (its absolute path, not resolved through links); Loads
	// names what loads from it ("skills", "agents"; none when the
	// session disables both), and Included reports that it was already
	// loaded.
	Inside   string
	Loads    []string
	Included bool
	check    bool // a SessionAddDirCheck result: nothing changes
}

// WorkspaceRoots lists the roots of a session.
func (s *Services) WorkspaceRoots(ctx context.Context, sessionID string) (RootsResult, error) {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return RootsResult{}, err
	}
	roots := ExtraRoots(sess)
	if roots == nil {
		roots = []string{}
	}
	return RootsResult{Primary: sess.WorkspacePath, Roots: roots}, nil
}

// SessionAddDir adds an additional workspace root.
func (s *Services) SessionAddDir(ctx context.Context, sessionID, path, by string) (RootsResult, error) {
	return s.sessionAddDir(ctx, sessionID, path, by, false)
}

// SessionAddDirCheck runs the checks of SessionAddDir without changing
// the session: Added names the directory that would be added, empty when
// it is already covered. Claude Code's /add-dir <path> asks before
// adding, and refuses a bad path before asking (TOOL-75).
func (s *Services) SessionAddDirCheck(ctx context.Context, sessionID, path string) (RootsResult, error) {
	return s.sessionAddDir(ctx, sessionID, path, "", true)
}

func (s *Services) sessionAddDir(ctx context.Context, sessionID, path, by string, check bool) (RootsResult, error) {
	if !filepath.IsAbs(path) {
		return RootsResult{}, invalidParams("path must be an absolute directory path")
	}
	real, err := workspace.CanonicalRoot(path)
	if err != nil {
		// Claude Code's /add-dir wording (docs/cc-parity/local-command-records.md).
		if errors.Is(err, fs.ErrNotExist) {
			return RootsResult{}, invalidParams("Path %s was not found.", path)
		}
		if info, serr := os.Stat(path); serr == nil && !info.IsDir() {
			return RootsResult{}, invalidParams("%s is not a directory. Did you mean to add the parent directory %s?", path, filepath.Dir(path))
		}
		return RootsResult{}, invalidParams("%s", strings.TrimPrefix(err.Error(), "workspace: "))
	}
	return s.changeRoots(ctx, sessionID, by, func(sess *session.Session, roots []string) ([]string, RootsResult, error) {
		primary := sess.WorkspacePath
		if p, err := filepath.EvalSymlinks(primary); err == nil {
			primary = p
		}
		if workspace.Within(primary, real) {
			if real == primary || check {
				return nil, RootsResult{}, nil // already covered
			}
			// A folder inside the working directory: Claude Code 2.1.341
			// loads its skills, commands and agents for the session.
			res := RootsResult{Inside: filepath.Clean(path), Loads: s.extensionKinds(ctx, sess)}
			if len(res.Loads) == 0 {
				return nil, res, nil
			}
			dirs := ExtensionDirs(sess)
			if slices.Contains(dirs, res.Inside) {
				res.Included = true
				return nil, res, nil
			}
			raw, _ := json.Marshal(append(dirs, res.Inside))
			sess.Config[ConfigExtensionDirs] = string(raw)
			return nil, res, nil
		}
		for _, r := range roots {
			if workspace.Within(r, real) {
				return nil, RootsResult{}, nil
			}
		}
		// A new root that contains existing ones replaces them.
		kept := make([]string, 0, len(roots)+1)
		for _, r := range roots {
			if !workspace.Within(real, r) {
				kept = append(kept, r)
			}
		}
		if len(kept) >= MaxExtraRoots {
			return nil, RootsResult{}, invalidParams("a session has at most %d additional roots", MaxExtraRoots)
		}
		if check {
			return nil, RootsResult{Added: real, check: true}, nil
		}
		return append(kept, real), RootsResult{Added: real}, nil
	})
}

// extensionKinds lists what /add-dir of a folder inside the working
// directory loads in a session, as Claude Code 2.1.341 decides it: the
// project setting source must be on; skills (with their commands) stay
// off in safe mode, agents in safe and bare mode, and either when the
// managed strictPluginOnlyCustomization names it.
func (s *Services) extensionKinds(ctx context.Context, sess *session.Session) []string {
	if !SourceEnabled(s.inheritedConfig(ctx, sess, ConfigSettingSources), "project") {
		return nil
	}
	reduced := s.inheritedConfig(ctx, sess, ConfigReducedMode)
	snap, _ := s.Settings(ctx, sess.WorkspacePath)
	strict := func(kind string) bool { return snap != nil && snap.StrictPluginOnly(kind) }
	var out []string
	if reduced != ReducedSafe && !strict(settings.StrictSkills) {
		out = append(out, "skills")
	}
	if reduced == "" && !strict(settings.StrictAgents) {
		out = append(out, "agents")
	}
	return out
}

// SessionRemoveDir removes an additional workspace root.
func (s *Services) SessionRemoveDir(ctx context.Context, sessionID, path, by string) (RootsResult, error) {
	clean := filepath.Clean(path)
	real := clean
	if p, err := filepath.EvalSymlinks(clean); err == nil {
		real = p
	}
	return s.changeRoots(ctx, sessionID, by, func(_ *session.Session, roots []string) ([]string, RootsResult, error) {
		kept := make([]string, 0, len(roots))
		removed := ""
		for _, r := range roots {
			if r == real || r == clean {
				removed = r
				continue
			}
			kept = append(kept, r)
		}
		if removed == "" {
			return nil, RootsResult{}, fmt.Errorf("%w: %s is not an additional root of the session", ErrNotFound, path)
		}
		return kept, RootsResult{Removed: removed}, nil
	})
}

// changeRoots applies fn to the session's roots on the session actor. fn
// returns the new list, or nil for "no change".
func (s *Services) changeRoots(ctx context.Context, sessionID, by string,
	fn func(sess *session.Session, roots []string) ([]string, RootsResult, error)) (RootsResult, error) {
	if by == "" {
		by = "system"
	}
	out, err := s.RunInSession(ctx, sessionID, func(ctx context.Context) (any, error) {
		sess, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), sessionID)
		if err != nil {
			return nil, ErrNotFound
		}
		if sess.Status.Terminal() {
			return nil, fmt.Errorf("%w: session %s is %s", ErrConflict, sess.ID, sess.Status)
		}
		cur := ExtraRoots(sess)
		next, res, err := fn(sess, cur)
		if err != nil {
			return nil, err
		}
		res.Primary = sess.WorkspacePath
		if res.Inside != "" && len(res.Loads) > 0 && !res.Included {
			// The session's extension folders changed; its roots did not.
			sess.Touch()
			payload := map[string]any{"session_id": sess.ID, "roots": nonNil(cur), "loaded": res.Inside, "by": by}
			if _, err := s.events.Commit(ctx, sess.ID, func(tx *sqlTx) error {
				return s.repos.Sessions.UpdateTx(ctx, tx, sess)
			}, evm(event.WorkspaceRootsChanged, payload)); err != nil {
				return nil, err
			}
			res.Roots = nonNil(cur)
			return res, nil
		}
		if res.check || (next == nil && res.Added == "" && res.Removed == "") {
			res.check = false
			res.Roots = append([]string{}, cur...)
			return res, nil
		}
		if len(next) == 0 {
			delete(sess.Config, ConfigWorkspaceRoots)
			next = []string{}
		} else {
			raw, _ := json.Marshal(next)
			sess.Config[ConfigWorkspaceRoots] = string(raw)
		}
		sess.Touch()
		payload := map[string]any{"session_id": sess.ID, "roots": next, "by": by}
		if res.Added != "" {
			payload["added"] = res.Added
		}
		if res.Removed != "" {
			payload["removed"] = res.Removed
		}
		if _, err := s.events.Commit(ctx, sess.ID, func(tx *sqlTx) error {
			return s.repos.Sessions.UpdateTx(ctx, tx, sess)
		}, evm(event.WorkspaceRootsChanged, payload)); err != nil {
			return nil, err
		}
		res.Roots = next
		return res, nil
	})
	if err != nil {
		return RootsResult{}, err
	}
	return out.(RootsResult), nil
}

// ---- files and git ----

// WorkspaceFiles lists the files under the session's roots.
func (s *Services) WorkspaceFiles(ctx context.Context, sessionID string, opts workspace.ListOptions) (workspace.ListResult, []string, error) {
	_, ws, err := s.sessionWorkspace(ctx, sessionID)
	if err != nil {
		return workspace.ListResult{}, nil, err
	}
	if opts.Mode == workspace.ModeMention && opts.ConfigRoots == nil {
		// Claude Code's "@" index also holds the markdown files of the
		// user's and the managed configuration folders.
		opts.ConfigRoots = []string{s.cfg.DataDir, mcp.ManagedDir()}
	}
	res, err := ws.ListFiles(ctx, opts)
	if err != nil {
		if ctx.Err() != nil {
			return workspace.ListResult{}, nil, ctx.Err()
		}
		return workspace.ListResult{}, nil, invalidParams("%s", strings.TrimPrefix(err.Error(), "workspace: "))
	}
	return res, ws.Roots(), nil
}

// WorkspaceGitStatus returns the structured git status of the primary root.
func (s *Services) WorkspaceGitStatus(ctx context.Context, sessionID string) (workspace.StatusResult, error) {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return workspace.StatusResult{}, err
	}
	core := func(ctx context.Context) (workspace.StatusResult, error) {
		return workspace.NewGit(sess.WorkspacePath).StatusEntries(ctx)
	}
	if f := ModsGitStatus; f != nil { // mods: vcs.status
		return f(ctx, sessionID, sess.WorkspacePath, core)
	}
	return core(ctx)
}

// ModsGitStatus and ModsGitDiff raise the mods' vcs.status, and
// vcs.detect then vcs.diff, where sxh's own git views read the working
// copy (workspace.git_status, workspace.git_diff), as Claude Code's
// built-in Diff goes through $.vcs (set by internal/mods/engine).
var (
	ModsGitStatus func(ctx context.Context, sessionID, dir string, core func(context.Context) (workspace.StatusResult, error)) (workspace.StatusResult, error)
	ModsGitDiff   func(ctx context.Context, sessionID, dir string, opts workspace.DiffOptions, core func(context.Context) (workspace.DiffResult, error)) (workspace.DiffResult, error)
)

// WorkspaceGitDiff returns the uncommitted changes of the primary root.
func (s *Services) WorkspaceGitDiff(ctx context.Context, sessionID string, opts workspace.DiffOptions) (workspace.DiffResult, error) {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return workspace.DiffResult{}, err
	}
	if opts.MaxBytes < 0 {
		return workspace.DiffResult{}, invalidParams("max_bytes must not be negative")
	}
	core := func(ctx context.Context) (workspace.DiffResult, error) {
		return workspace.NewGit(sess.WorkspacePath).DiffFull(ctx, opts)
	}
	var res workspace.DiffResult
	if f := ModsGitDiff; f != nil { // mods: vcs.detect, vcs.diff
		res, err = f(ctx, sessionID, sess.WorkspacePath, opts, core)
	} else {
		res, err = core(ctx)
	}
	if err != nil && strings.Contains(err.Error(), "escapes workspace root") {
		return workspace.DiffResult{}, invalidParams("path %q is outside the workspace", opts.Path)
	}
	return res, err
}

// ---- worktree sessions ----

// WorktreeOptions configures SessionCreateWorktree.
type WorktreeOptions struct {
	Name           string // session name
	WorkspacePath  string // a directory inside the source repository
	IdempotencyKey string
	WorktreeName   string
	Branch         string
	Path           string
	// AllowUntrusted: see CreateOptions.AllowUntrusted.
	AllowUntrusted bool
}

// Session metadata keys describing a worktree session.
const (
	MetaWorktreePath   = "worktree_path"
	MetaWorktreeBranch = "worktree_branch"
	MetaWorktreeRepo   = "worktree_repo"
	MetaWorktreeName   = "worktree_name"
)

// SessionCreateWorktree creates a linked git worktree and a session in it.
// created is false when an idempotent retry returned the existing session.
func (s *Services) SessionCreateWorktree(ctx context.Context, opts WorktreeOptions) (sess *session.Session, wt workspace.WorktreeResult, created bool, err error) {
	if strings.TrimSpace(opts.Name) == "" || strings.TrimSpace(opts.WorkspacePath) == "" {
		return nil, wt, false, invalidParams("name and workspace_path are required")
	}
	if opts.IdempotencyKey != "" {
		if raw, ok, err := s.repos.Idempotency.GetResultTx(ctx, s.db.SQL(), "session.create", opts.IdempotencyKey); err == nil && ok {
			if existing, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), raw); err == nil {
				return existing, worktreeOf(existing), false, nil
			}
		}
	}
	info, statErr := os.Stat(opts.WorkspacePath)
	if statErr != nil || !info.IsDir() {
		return nil, wt, false, invalidParams("workspace_path %q is not an existing directory", opts.WorkspacePath)
	}
	// The session-create checks (workspace trust) run on the source
	// folder before git touches it: a refused folder gets no worktree.
	if err := s.runSessionCreateChecks(ctx, CreateOptions{
		Name: opts.Name, WorkspacePath: opts.WorkspacePath, AllowUntrusted: opts.AllowUntrusted,
	}); err != nil {
		return nil, wt, false, err
	}
	var snap *settings.Snapshot
	if sm := s.settingsMod(); sm != nil {
		snap = sm.snapshot(ctx, filepath.Clean(opts.WorkspacePath))
	}
	spec := s.worktreeSpecFor(ctx, snap, workspace.WorktreeSpec{
		Repo: opts.WorkspacePath, Name: opts.WorktreeName, Branch: opts.Branch, Path: opts.Path,
		BaseDir: filepath.Join(s.cfg.DataDir, "worktrees"),
		// A worktree asked for by name is used again when it exists
		// (Claude Code 2.1.358, live: a second `-w feat`).
		Reuse: strings.TrimSpace(opts.WorktreeName) != "" && opts.Branch == "" && opts.Path == "",
	})
	if n, ok := workspace.PullRequestNumber(opts.WorktreeName); ok {
		spec.Reuse = false
		// `--worktree "#123"` or a pull request URL: the worktree pr-123
		// starts from the pull request's head (Claude Code).
		sha, ferr := workspace.FetchPullRequest(ctx, opts.WorkspacePath, n)
		if ferr != nil {
			return nil, wt, false, invalidParams("%s", strings.TrimPrefix(ferr.Error(), "workspace: "))
		}
		spec.Name, spec.Base = workspace.PullRequestWorktreeName(n), sha
	}
	wt, err = workspace.CreateSessionWorktree(s.worktreeCtx(ctx, "", opts.WorkspacePath), spec)
	if err != nil {
		if ctx.Err() != nil {
			return nil, wt, false, ctx.Err()
		}
		return nil, wt, false, invalidParams("%s", strings.TrimPrefix(err.Error(), "workspace: "))
	}
	// Keep the position inside the repository: a session asked for
	// <repo>/sub starts in <worktree>/sub.
	wsPath := wt.Path
	if src, err := filepath.EvalSymlinks(opts.WorkspacePath); err == nil {
		if rel, err := filepath.Rel(wt.RepoRoot, src); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			if st, err := os.Stat(filepath.Join(wt.Path, rel)); err == nil && st.IsDir() {
				wsPath = filepath.Join(wt.Path, rel)
			}
		}
	}
	base := wt.Base // a reused worktree: the earlier sessions' commits are work too
	if base == "" {
		base = workspace.HeadCommit(ctx, wt.Path)
	}
	sess, err = s.SessionCreateWith(ctx, CreateOptions{
		Name: opts.Name, WorkspacePath: wsPath, IdempotencyKey: opts.IdempotencyKey,
		AllowUntrusted: opts.AllowUntrusted,
		Metadata: map[string]string{
			MetaWorktreePath: wt.Path, MetaWorktreeBranch: wt.Branch,
			MetaWorktreeRepo: wt.RepoRoot, MetaWorktreeName: wt.Name,
			// What the worktree started from: ExitWorktree counts the
			// commits after it as work.
			MetaWorktreeBase: base,
		},
	})
	if err != nil && wt.Reused {
		// It was there before this call: it is left alone.
		return nil, wt, false, err
	}
	if err != nil {
		// Do not leave an orphan worktree behind a rejected session.
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		_ = workspace.NewGit(wt.RepoRoot).WorktreeRemove(cctx, wt.Path)
		return nil, wt, false, err
	}
	// Locked as one that EnterWorktree made (Claude Code 2.1.358 -w,
	// live, 2026-12-30: "claude session <name> (pid <n> start <n>)").
	_ = workspace.NewGit(wt.RepoRoot).WorktreeLock(ctx, wt.Path, workspace.SessionLockReason(wt.Name, os.Getpid(), processStart))
	return sess, wt, true, nil
}

func worktreeOf(sess *session.Session) workspace.WorktreeResult {
	return workspace.WorktreeResult{
		Path: sess.Metadata[MetaWorktreePath], Branch: sess.Metadata[MetaWorktreeBranch],
		RepoRoot: sess.Metadata[MetaWorktreeRepo], Name: sess.Metadata[MetaWorktreeName],
	}
}

// ---- user shell ----

// ShellOptions configures SessionShell.
type ShellOptions struct {
	SessionID      string
	Command        string
	Timeout        time.Duration // 0 = the daemon's shell timeout
	IdempotencyKey string
	By             string
	// Respond starts a model turn that answers the command's output once
	// it is recorded (Claude Code's respondToBashCommands).
	Respond bool
	// Async returns as soon as the command has started (ShellResult.Async,
	// feature shell_async): it runs as the session's shell job, with no
	// timeout unless Timeout is set, is never moved to the background,
	// and its outcome is recorded when it ends. session.overview reports
	// it meanwhile; session.shell_cancel stops it.
	Async bool
	// Job (with Async, feature shell_terminal) marks the session as a
	// shell job session (metadata shell_job): it was created for this
	// command, as Claude Code's `!` job of the agents view.
	Job bool
}

// ShellResult is the outcome of a user shell command.
type ShellResult struct {
	ShellID    string `json:"shell_id"`
	ItemID     string `json:"item_id"`
	ExitCode   int    `json:"exit_code"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	Truncated  bool   `json:"truncated"`
	TimedOut   bool   `json:"timed_out"`
	DurationMS int64  `json:"duration_ms"`
	// Deferred reports that a turn was active when the command ended:
	// the conversation item is appended when that turn is over.
	Deferred bool `json:"deferred"`
	// Interrupted reports a command stopped by session.shell_cancel:
	// nothing was recorded and no turn follows.
	Interrupted bool `json:"interrupted,omitempty"`
	// ReplyTurnID is the model turn answering the command (Respond).
	ReplyTurnID string `json:"reply_turn_id,omitempty"`
	// Background is set when the command was moved to the background
	// ("user": session.shell_background, Ctrl+B; "timeout": still running
	// at its timeout): it keeps running as managed process ProcessID,
	// Stdout holds what the model is told, and no turn answers it.
	Background string `json:"background,omitempty"`
	ProcessID  string `json:"process_id,omitempty"`
	// OutputFile is set when the output of a successful command was too
	// large to send inline: it is saved there, OutputSize (UTF-16
	// units) long, and Stdout holds the preview.
	OutputFile string `json:"output_file,omitempty"`
	OutputSize int64  `json:"output_size,omitempty"`
	// Async: the command was started and still runs (ShellOptions.Async);
	// only ShellID is set.
	Async bool `json:"async,omitempty"`
}

// asyncShellTimeout bounds an async command that names no timeout: in
// effect none (Claude Code's shell jobs run until they end or are
// stopped).
const asyncShellTimeout = 30 * 24 * time.Hour

// shellContent is the content of a user_shell item.
type shellContent struct {
	ShellID    string `json:"shell_id"`
	Command    string `json:"command"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	ExitCode   int    `json:"exit_code"`
	Truncated  bool   `json:"truncated"`
	TimedOut   bool   `json:"timed_out"`
	DurationMS int64  `json:"duration_ms"`
	// NoReply: no model turn answers the command (respond off, or moved
	// to the background); the model gets Claude Code's caveat before it.
	NoReply bool `json:"no_reply,omitempty"`
	// Background, ProcessID, LogPath: the command was moved to the
	// background (shellBgUser, shellBgTimeout); Stdout is the report.
	Background string `json:"background,omitempty"`
	ProcessID  string `json:"process_id,omitempty"`
	LogPath    string `json:"log_path,omitempty"`
	// OutputFile, OutputSize, OutputCut, PreviewMore: the output was
	// saved to a file (shell_output.go); Stdout is its preview.
	OutputFile  string `json:"output_file,omitempty"`
	OutputSize  int64  `json:"output_size,omitempty"`
	OutputCut   int64  `json:"output_cut,omitempty"`
	PreviewMore bool   `json:"preview_more,omitempty"`
	// MaxChars is the session's bashOutputMaxChars when a settings
	// source sets it (0: Claude Code's default, 30000).
	MaxChars int `json:"max_chars,omitempty"`
}

// SessionShell runs a user-initiated shell command in the session's
// workspace. It needs no approval (the permission rules cover the model's
// tool calls). The command runs on the daemon's execution context: it is
// not killed when the requesting client disconnects, and its outcome is
// recorded either way.
func (s *Services) SessionShell(ctx context.Context, opts ShellOptions) (*ShellResult, error) {
	if !opts.Async {
		if opts.Job {
			return nil, invalidParams("job needs async")
		}
		return s.sessionShell(ctx, opts, nil)
	}
	if opts.Job {
		if _, err := s.askActor(ctx, opts.SessionID, msgUpdateSession{Merge: map[string]string{session.MetaShellJob: "1"}}); err != nil {
			return nil, err
		}
	}
	if m, err := s.wsModule(); err == nil && m != nil && opts.IdempotencyKey != "" {
		// A retried call of a command that still runs: the same answer.
		if id := m.runningShell(opts.SessionID, opts.IdempotencyKey); id != "" {
			return &ShellResult{ShellID: id, Async: true}, nil
		}
	}
	type outcome struct {
		res *ShellResult
		err error
	}
	started, done := make(chan string, 1), make(chan outcome, 1)
	bg := context.WithoutCancel(ctx)
	go func() {
		res, err := s.sessionShell(bg, opts, started)
		if err != nil {
			s.log.Warn("workspace: async shell command", "session", opts.SessionID, "error", err.Error())
		}
		done <- outcome{res, err}
	}()
	ack := func(id string) (*ShellResult, error) { return &ShellResult{ShellID: id, Async: true}, nil }
	select {
	case id := <-started:
		return ack(id)
	case o := <-done:
		// Refused before it started (or an idempotent replay); a command
		// that started and ended at once is still reported as started.
		select {
		case id := <-started:
			return ack(id)
		default:
		}
		return o.res, o.err
	}
}

// sessionShell runs a user shell command to its end. started, when set,
// receives the shell id once the command is tracked and about to run.
func (s *Services) sessionShell(ctx context.Context, opts ShellOptions, started chan<- string) (*ShellResult, error) {
	m, err := s.wsModule()
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(opts.Command) == "" {
		return nil, invalidParams("command is required")
	}
	if len(opts.Command) > maxShellCommand {
		return nil, invalidParams("command exceeds %d bytes", maxShellCommand)
	}
	if strings.ContainsRune(opts.Command, 0) {
		return nil, invalidParams("command contains a NUL byte")
	}
	if opts.Timeout < 0 || opts.Timeout > MaxShellTimeout {
		return nil, invalidParams("timeout_ms must be between 0 and %d", MaxShellTimeout.Milliseconds())
	}
	timeout := opts.Timeout
	if timeout == 0 {
		timeout = s.shellTimeout
		if opts.Async {
			timeout = asyncShellTimeout
		}
	}
	sess, err := s.SessionGet(ctx, opts.SessionID)
	if err != nil {
		return nil, err
	}
	if sess.Status.Terminal() || sess.Status == session.Paused {
		return nil, fmt.Errorf("%w: session %s is %s", ErrConflict, sess.ID, sess.Status)
	}

	idemScope := "session.shell:" + sess.ID
	if opts.IdempotencyKey != "" {
		release, prior, err := m.claimShell(ctx, idemScope, opts.IdempotencyKey)
		if err != nil {
			return nil, err
		}
		if prior != nil {
			return prior, nil
		}
		defer release()
	}

	shellID := domain.NewID("shl")
	baseCtx := context.WithoutCancel(ctx)
	if s.execCtx != nil {
		baseCtx = s.execCtx
	}
	runCtx, stop := context.WithCancel(baseCtx)
	defer stop()
	m.trackShell(shellID, &shellRun{sessionID: sess.ID, idemKey: opts.IdempotencyKey, cancel: stop})
	m.jobStart(ctx, sess.ID, shellID, opts.Command, time.Now().UTC())
	s.events.Ephemeral(ctx, sess.ID, event.ProcessOutput, map[string]any{
		"shell_id": shellID, "command": opts.Command, "started": true,
	})
	// A shell job runs on a pseudo terminal (shell_term.go): its output
	// is one raw stream that session.shell_output serves, and
	// session.shell_input writes to it. The terminal is there before the
	// call answers: a client may read it at once.
	var jt *jobTerm
	if opts.Async {
		jt = m.termStart(sess.ID, shellID)
	}
	if started != nil {
		started <- shellID
	}
	var outMu sync.Mutex
	written := map[string]int64{}
	limit := int64(s.maxOutputBytes)
	if limit <= 0 {
		limit = 1 << 20
	}
	// The output of a successful command too large to send inline is
	// saved here (Claude Code: tool-results/<id>.txt of the session).
	var spill *outputSpill
	maxChars := s.bashOutputLimit(sess.ID)
	if sm := s.shellMod(); sm != nil {
		spill = newOutputSpill(filepath.Join(sm.outputDir(sess.ID), shellID+".txt"), maxChars)
	}
	onOutput := func(stream string, p []byte) {
		outMu.Lock()
		written[stream] += int64(len(p))
		outMu.Unlock()
		spill.write(p)
		m.jobOutput(sess.ID, shellID, p)
		s.events.Ephemeral(runCtx, sess.ID, event.ProcessOutput, map[string]any{
			"shell_id": shellID, "stream": stream, "chunk": strings.ToValidUTF8(string(p), "\uFFFD"),
		})
	}
	// The user's shell, snapshot, environment and working directory are
	// the ones the model's commands use (shell.go).
	uc := s.userShellCommand(runCtx, sess, mergedShellCommand(opts.Command), opts.By)
	var (
		res    execution.Result
		runErr error
		bg     *procs.Process
		bgAuto bool
		signal string
	)
	autoBg := timeout
	if opts.Async {
		autoBg = 0 // a shell job is not moved to the background: it is one
	}
	ranOnPTY := false
	if opts.Async {
		pres, err := execution.RunPTY(runCtx, uc.argv[0], uc.argv[1:], execution.PTYOptions{
			Dir: uc.dir, Env: uc.env, Timeout: timeout, MaxOutputBytes: limit,
			OnOutput: func(p []byte) {
				jt.write(p)
				onOutput("stdout", p)
			},
			OnStart: jt.setTerm,
		})
		if errors.Is(err, execution.ErrNoPTY) {
			s.log.Warn("workspace: no pseudo terminal for the shell job, running it on pipes", "session", sess.ID, "error", err.Error())
		} else {
			ranOnPTY = true
			// A terminal ends lines with CR LF; the recorded output has
			// plain newlines.
			pres.Stdout = bytes.ReplaceAll(pres.Stdout, []byte("\r\n"), []byte("\n"))
			res, runErr, signal = pres.Result, err, pres.Signal
		}
	}
	if ranOnPTY {
		// ran above
	} else if mgr := ProcsOf(s); mgr != nil {
		// Through the process manager, as the model's commands run: the
		// command can be moved to the background (session.shell_background,
		// Ctrl+B), and one still running at its timeout is moved there
		// instead of being killed (Claude Code 2.1.336).
		fr, err := mgr.RunForeground(runCtx, procs.ForegroundSpec{
			SessionID: sess.ID, CallID: shellID, Command: opts.Command, Name: opts.Command,
			Argv: uc.argv, Cwd: uc.dir, Env: uc.env, Timeout: timeout, MaxOutputBytes: limit,
			OnOutput: onOutput, AutoBackgroundAfter: autoBg, StartedBy: procs.StartedByUser,
		})
		res = execution.Result{ExitCode: fr.ExitCode, Stdout: fr.Stdout, Stderr: fr.Stderr, Duration: fr.Duration, TimedOut: fr.TimedOut}
		runErr, bg, bgAuto, signal = err, fr.Backgrounded, fr.Auto, fr.Signal
	} else {
		res, runErr = execution.Run(runCtx, uc.argv[0], uc.argv[1:], execution.Options{
			Dir: uc.dir, Env: uc.env, Timeout: timeout, MaxOutputBytes: limit, OnOutput: onOutput,
		})
	}
	if bg != nil {
		// Its working directory is not carried over: it has not ended.
		uc.abandon()
	} else {
		uc.finish()
	}
	// A shell job that SIGINT or SIGQUIT ended was interrupted from its
	// terminal (Ctrl+C in the output view): stopped, as Claude Code
	// lists it.
	interrupted := ranOnPTY && (signal == "INT" || signal == "QUIT")
	if (m.untrackShell(shellID) || interrupted) && bg == nil {
		// Interrupted by the user (Esc): like Claude Code, nothing of
		// the command enters the conversation and no turn follows.
		spill.discard()
		m.termEnd(sess.ID, jt, ShellJobStopped, res.ExitCode, signal)
		m.jobEnd(baseCtx, sess.ID, shellID, ShellJobStopped, res.ExitCode, "", "")
		s.events.Ephemeral(baseCtx, sess.ID, event.ProcessOutput, map[string]any{
			"shell_id": shellID, "ended": true, "interrupted": true,
		})
		return &ShellResult{ShellID: shellID, ExitCode: res.ExitCode, Stdout: strings.ToValidUTF8(string(res.Stdout), "\uFFFD"),
			DurationMS: res.Duration.Milliseconds(), Interrupted: true}, nil
	}
	if runErr != nil && baseCtx.Err() != nil {
		spill.discard()
		m.termEnd(sess.ID, jt, ShellJobStopped, res.ExitCode, signal)
		m.jobEnd(context.Background(), sess.ID, shellID, ShellJobStopped, res.ExitCode, "", "")
		return nil, NewCodedError(codeUnavailable, "unavailable", "the daemon is shutting down; the command was stopped")
	}
	content := shellContent{
		ShellID: shellID, Command: opts.Command,
		Stdout: tools.SpaceNULs(strings.ToValidUTF8(string(res.Stdout), "\uFFFD")), Stderr: tools.SpaceNULs(strings.ToValidUTF8(string(res.Stderr), "\uFFFD")),
		ExitCode: res.ExitCode, TimedOut: res.TimedOut, DurationMS: res.Duration.Milliseconds(),
		Truncated: written["stdout"] > limit || written["stderr"] > limit,
		NoReply:   !opts.Respond,
		MaxChars:  maxChars,
	}
	switch {
	case runErr != nil:
		// The command could not be started (or waited for): report it as
		// its outcome instead of losing the attempt.
		spill.discard()
		content.ExitCode = -1
		content.Stderr += runErr.Error()
	case bg != nil:
		// Moved to the background: Claude Code reports it and does not
		// query the model; the exit notice of the process does later.
		spill.discard()
		reason := shellBgUser
		if bgAuto {
			reason = shellBgTimeout
		}
		soFar := ""
		if reason == shellBgTimeout {
			soFar = content.Stdout + content.Stderr
		}
		content.Stdout = backgroundText(reason, bg.ID, bg.LogPath, timeout, soFar)
		content.Stderr, content.ExitCode, content.Truncated = "", 0, false
		content.Background, content.ProcessID, content.LogPath, content.NoReply = reason, bg.ID, bg.LogPath, true
	case res.TimedOut:
		spill.discard()
		content.ExitCode = -1
	case res.ExitCode == 0:
		s.persistShellOutput(&content, spill)
	default:
		spill.discard()
	}
	// The session's shell job (session.overview): done, or failed with
	// its exit code or signal.
	switch {
	case runErr != nil:
		m.termEnd(sess.ID, jt, ShellJobFailed, -1, "")
		m.jobEnd(baseCtx, sess.ID, shellID, ShellJobFailed, -1, "", cleanLine([]byte(runErr.Error())))
	case bg != nil:
		m.jobEnd(baseCtx, sess.ID, shellID, ShellJobDone, 0, "", "moved to the background")
	case res.TimedOut:
		m.termEnd(sess.ID, jt, ShellJobFailed, -1, "")
		m.jobEnd(baseCtx, sess.ID, shellID, ShellJobFailed, -1, "", "timed out")
	case res.ExitCode == 0:
		m.termEnd(sess.ID, jt, ShellJobDone, 0, "")
		m.jobEnd(baseCtx, sess.ID, shellID, ShellJobDone, 0, "", "")
	default:
		m.termEnd(sess.ID, jt, ShellJobFailed, res.ExitCode, signal)
		m.jobEnd(baseCtx, sess.ID, shellID, ShellJobFailed, res.ExitCode, signal, "")
	}
	raw, _ := json.Marshal(content)
	item, err := conversation.New(sess.ID, "", conversation.UserShell, raw)
	if err != nil {
		return nil, err
	}
	out := &ShellResult{
		ShellID: shellID, ItemID: item.ID, ExitCode: content.ExitCode, Stdout: content.Stdout, Stderr: content.Stderr,
		Truncated: content.Truncated, TimedOut: content.TimedOut, DurationMS: content.DurationMS,
	}

	// Record on the session actor, so "is a turn active" and the append
	// are one decision. The request context may be gone by now.
	recCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	_, err = s.RunInSession(recCtx, sess.ID, func(ctx context.Context) (any, error) {
		cur, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), sess.ID)
		if err != nil {
			return nil, ErrNotFound
		}
		activeTurn := ""
		if cur.CurrentTurnID != "" {
			if tr, err := s.repos.Turns.GetTx(ctx, s.db.SQL(), cur.CurrentTurnID); err == nil && tr.Status.Active() {
				activeTurn = tr.ID
			}
		}
		out.Deferred = activeTurn != ""
		idem := func(tx *sqlTx) error {
			if opts.IdempotencyKey == "" {
				return nil
			}
			stored, _ := json.Marshal(out)
			return s.repos.Idempotency.PutTx(ctx, tx, idemScope, opts.IdempotencyKey, string(stored), 24*time.Hour)
		}
		if out.Deferred {
			_, err := s.events.Commit(ctx, sess.ID, func(tx *sqlTx) error {
				if _, err := tx.ExecContext(ctx, `INSERT INTO pending_shell_items(item_id, session_id, content, created_at) VALUES(?,?,?,?)`,
					item.ID, sess.ID, string(raw), item.CreatedAt.UnixNano()); err != nil {
					return err
				}
				return idem(tx)
			}, evm(event.UserShellDeferred, map[string]any{
				"shell_id": shellID, "item_id": item.ID, "turn_id": activeTurn,
				"command": opts.Command, "exit_code": content.ExitCode,
			}))
			return nil, err
		}
		// Earlier deferred items first, so the history keeps run order.
		if err := m.flushPendingShell(ctx, sess.ID); err != nil {
			return nil, err
		}
		_, err = s.events.Commit(ctx, sess.ID, func(tx *sqlTx) error {
			if err := s.repos.Items.AppendTx(ctx, tx, item); err != nil {
				return err
			}
			return idem(tx)
		}, evm(event.MessageCreated, map[string]any{"item_id": item.ID, "turn_id": "", "type": string(item.Type)}))
		return nil, err
	})
	if err != nil {
		return nil, err
	}
	out.Background, out.ProcessID, out.OutputFile, out.OutputSize = content.Background, content.ProcessID, content.OutputFile, content.OutputSize
	if opts.Respond && content.Background == "" {
		if id, err := s.startShellReply(recCtx, sess.ID, shellID, item.ID, opts.Command); err != nil {
			s.log.Warn("workspace: shell reply turn", "session", sess.ID, "error", err.Error())
		} else {
			out.ReplyTurnID = id
		}
	}
	return out, nil
}

// claimShell serializes shell calls that share an idempotency key. It
// returns the stored result of an earlier call, or a release function
// the caller runs when its own call is over.
func (m *workspaceModule) claimShell(ctx context.Context, scope, key string) (release func(), prior *ShellResult, err error) {
	s := m.s
	id := scope + "\x00" + key
	for {
		if raw, ok, err := s.repos.Idempotency.GetResultTx(ctx, s.db.SQL(), scope, key); err == nil && ok {
			var res ShellResult
			if json.Unmarshal([]byte(raw), &res) == nil && res.ShellID != "" {
				return nil, &res, nil
			}
		}
		m.mu.Lock()
		wait, busy := m.inflight[id]
		if !busy {
			done := make(chan struct{})
			m.inflight[id] = done
			m.mu.Unlock()
			return func() {
				m.mu.Lock()
				delete(m.inflight, id)
				m.mu.Unlock()
				close(done)
			}, nil, nil
		}
		m.mu.Unlock()
		select {
		case <-wait:
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
	}
}

// flushPendingShell appends the session's deferred items, user_shell
// outcomes and local_command records (in the order they were recorded) and removes them from the pending table,
// in one transaction with their message.created events. It must run
// serialized with the session's turn lifecycle: on the session actor or
// before the actors start.
func (m *workspaceModule) flushPendingShell(ctx context.Context, sessionID string) error {
	s := m.s
	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT item_id, item_type, content, created_at FROM pending_shell_items WHERE session_id = ? ORDER BY created_at, item_id`, sessionID)
	if err != nil {
		return err
	}
	var items []*conversation.Item
	for rows.Next() {
		var id, typ, content string
		var created int64
		if err := rows.Scan(&id, &typ, &content, &created); err != nil {
			rows.Close()
			return err
		}
		items = append(items, &conversation.Item{
			ID: id, SessionID: sessionID, Type: conversation.ItemType(typ),
			Content: json.RawMessage(content), CreatedAt: time.Unix(0, created).UTC(),
		})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(items) == 0 {
		return nil
	}
	evs := make([]Event, 0, len(items))
	for _, it := range items {
		evs = append(evs, evm(event.MessageCreated, map[string]any{"item_id": it.ID, "turn_id": "", "type": string(it.Type)}))
	}
	_, err = s.events.Commit(ctx, sessionID, func(tx *sqlTx) error {
		for _, it := range items {
			res, err := tx.ExecContext(ctx, `DELETE FROM pending_shell_items WHERE item_id = ?`, it.ID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n != 1 {
				return fmt.Errorf("deferred shell item %s was flushed concurrently", it.ID)
			}
			if err := s.repos.Items.AppendTx(ctx, tx, it); err != nil {
				return err
			}
		}
		return nil
	}, evs...)
	return err
}

// flushIfIdle flushes deferred items when no turn is active (turn-end
// listener).
func (m *workspaceModule) flushIfIdle(ctx context.Context, sessionID string) {
	s := m.s
	if sessionID == "" || s.shutdown.Load() {
		return
	}
	var n int
	if err := s.db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM pending_shell_items WHERE session_id = ?`, sessionID).Scan(&n); err != nil || n == 0 {
		return
	}
	_, err := s.RunInSession(ctx, sessionID, func(ctx context.Context) (any, error) {
		cur, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), sessionID)
		if err != nil {
			return nil, err
		}
		if cur.CurrentTurnID != "" {
			if tr, err := s.repos.Turns.GetTx(ctx, s.db.SQL(), cur.CurrentTurnID); err == nil && tr.Status.Active() {
				return nil, nil // the next turn already runs; its end flushes
			}
		}
		return nil, m.flushPendingShell(ctx, sessionID)
	})
	if err != nil && !errors.Is(err, context.Canceled) {
		s.log.Warn("workspace: flush deferred shell items", "session", sessionID, "error", err.Error())
	}
}

// mapUserShell renders a user_shell item for the model as a user message
// in Claude Code's bash-mode convention.
func mapUserShell(it conversation.Item) ([]providers.Message, bool) {
	var c shellContent
	if err := it.Decode(&c); err != nil || c.Command == "" {
		return nil, false
	}
	var blocks []providers.ContentBlock
	if c.NoReply {
		blocks = append(blocks, providers.TextBlock{Text: localCommandCaveat})
	}
	blocks = append(blocks,
		providers.TextBlock{Text: "<bash-input>" + c.Command + "</bash-input>"},
		providers.TextBlock{Text: UserShellText(c)})
	return []providers.Message{{Role: providers.RoleUser, Blocks: blocks}}, true
}

// UserShellText is the model-facing output of a user shell command, after
// its <bash-input> message: Claude Code's
// <bash-stdout>…</bash-stdout><bash-stderr>…</bash-stderr>, the streams
// as userShellStreams maps them (Claude Code sends no exit code and no
// note on a timeout or a cut), a saved output as its <persisted-output>
// preview, a command moved to the background as its report.
func UserShellText(c shellContent) string {
	var stdout, stderr string
	switch {
	case c.Background != "":
		stdout = c.Stdout
	case c.OutputFile != "":
		stdout = persistedOutputText(c)
	default:
		stdout, stderr = userShellStreams(c.Stdout, c.Stderr, c.ExitCode, c.MaxChars)
	}
	return "<bash-stdout>" + stdout + "</bash-stdout><bash-stderr>" + stderr + "</bash-stderr>"
}

// ---- todos ----

// TodoSnapshot is a session's latest todo list.
type TodoSnapshot struct {
	Todos     []builtin.TodoItem
	ItemID    string
	TurnID    string
	UpdatedAt time.Time
}

// todoWriteTools is TodoWrite for a session (tasklist.go decides when
// Claude Code offers it: CLAUDE_CODE_ENABLE_TASKS=false). Each list is a
// todo_list item and a todo.updated event.
func (s *Services) todoWriteTools(info builtin.SessionInfo) ([]tools.Tool, error) {
	return []tools.Tool{builtin.NewTodoWrite(func(ctx context.Context, todos []builtin.TodoItem) error {
		raw, err := json.Marshal(map[string]any{"todos": todos})
		if err != nil {
			return err
		}
		item, err := conversation.New(info.SessionID, info.TurnID, conversation.TodoList, raw)
		if err != nil {
			return err
		}
		_, err = s.events.Commit(ctx, info.SessionID, func(tx *sqlTx) error {
			return s.repos.Items.AppendTx(ctx, tx, item)
		},
			evm(event.MessageCreated, map[string]any{"item_id": item.ID, "turn_id": info.TurnID, "type": string(item.Type)}),
			evm(event.TodoUpdated, map[string]any{"turn_id": info.TurnID, "item_id": item.ID, "todos": builtin.CurrentTodos(todos)}),
		)
		return err
	})}, nil
}

// SessionTodos returns the latest todo list of a session (the newest
// todo_list item). A session without one returns an empty snapshot.
func (s *Services) SessionTodos(ctx context.Context, sessionID string) (TodoSnapshot, error) {
	if _, err := s.SessionGet(ctx, sessionID); err != nil {
		return TodoSnapshot{}, err
	}
	snap := TodoSnapshot{Todos: []builtin.TodoItem{}}
	var content string
	var created int64
	err := s.db.SQL().QueryRowContext(ctx,
		`SELECT id, turn_id, content, created_at FROM conversation_items
		 WHERE session_id = ? AND type = ? ORDER BY seq DESC LIMIT 1`,
		sessionID, string(conversation.TodoList)).Scan(&snap.ItemID, &snap.TurnID, &content, &created)
	if err != nil {
		if isNoRows(err) {
			return snap, nil
		}
		return TodoSnapshot{}, err
	}
	var c struct {
		Todos []builtin.TodoItem `json:"todos"`
	}
	if err := json.Unmarshal([]byte(content), &c); err != nil {
		return TodoSnapshot{}, fmt.Errorf("todo list item %s: %w", snap.ItemID, err)
	}
	if c.Todos != nil {
		snap.Todos = builtin.CurrentTodos(c.Todos)
	}
	snap.UpdatedAt = time.Unix(0, created).UTC()
	return snap, nil
}

// ---- instructions ----

// userConfigDir is the user's sxh configuration directory.
func (s *Services) userConfigDir() string {
	if d := s.cfg.Instructions.UserDir; d != "" {
		return d
	}
	return sxhhome.Dir()
}

// contextWindower is implemented by the history module (looked up by
// name so the areas stay independent).
type contextWindower interface {
	ContextWindow(ctx context.Context, provider, model string) int64
}

// instructionWindow resolves the context window the instruction budget
// is a share of: the window of the given provider and model, or of the
// session's configured ones when they are empty. 0 = unknown.
func (s *Services) instructionWindow(ctx context.Context, sess *session.Session, provider, model string) int64 {
	cw, ok := s.Module("history").(contextWindower)
	if !ok {
		return 0
	}
	if provider == "" {
		ms, err := s.modelSettings(sess)
		if err != nil {
			return 0
		}
		provider, model = ms.ProviderName, ms.Model
	}
	return cw.ContextWindow(ctx, provider, model)
}

// instructionOptions builds the discovery options of a session. provider
// and model name the model of the running call ("" = the session's
// configured model); they only matter when no byte budget is configured.
func (s *Services) instructionOptions(ctx context.Context, sess *session.Session, provider, model string) instructions.Options {
	cfg := s.cfg.Instructions
	opts := instructions.Options{
		WorkspaceRoot: sess.WorkspacePath, UserDir: s.userConfigDir(),
		MaxFileBytes: cfg.MaxFileBytes, MaxTotalBytes: cfg.MaxTotalBytes,
		ManagedFile: cfg.ManagedFile, Exclude: cfg.Exclude,
	}
	if opts.ManagedFile == "" {
		opts.ManagedFile = instructions.DefaultManagedFile
	}
	if root := s.inheritedConfig(ctx, sess, ConfigProjectConfigRoot); root != "" {
		opts.WorkspaceRoot = root
	}
	if v := s.inheritedConfig(ctx, sess, ConfigInstructionDirs); v != "" {
		opts.InstructionDirs, _ = ParseInstructionDirs(v)
	}
	if snap := s.sessionSettings(ctx, sess.ID, sess.WorkspacePath); snap != nil {
		instructionSettings(snap, &opts)
	}
	opts.AllowExternal = s.externalImportsAllowed(sess.WorkspacePath)
	window := s.instructionWindow(ctx, sess, provider, model)
	if model == "" {
		_, model = s.ModelSelection(sess)
	}
	opts.OnDemandMaxChars = instructions.OnDemandCap(window, providers.CanonicalClaude(model))
	s.instructionControls(ctx, sess, &opts)
	if home, err := os.UserHomeDir(); err == nil {
		opts.HomeDir = home
	}
	if cfg.ReadClaudeUser {
		opts.ClaudeUserDir = cfg.ClaudeUserDir
		if opts.ClaudeUserDir == "" && opts.HomeDir != "" {
			opts.ClaudeUserDir = filepath.Join(opts.HomeDir, ".claude")
		}
	}
	// Kept in the session's state (PERF-DMN-10): read once, then
	// updated by every activation written.
	opts.Activated = s.activatedPaths(ctx, sess.ID)
	return opts
}

// instructionSettings applies the settings that choose instruction files.
func instructionSettings(snap *settings.Snapshot, opts *instructions.Options) {
	// claudeMd is managed-only (the merge drops it elsewhere).
	opts.ManagedText, _ = snap.String("claudeMd")
	opts.ExcludeFiles = snap.Strings("claudeMdExcludes")
	// cc-plugin-agents-md: enabled unless enabledPlugins turns it
	// off; its options in pluginConfigs.
	enabled := true
	if v, ok := snap.Lookup("enabledPlugins", instructions.AgentsPluginID); ok {
		if b, isBool := v.(bool); isBool {
			enabled = b
		}
	}
	files, _ := snap.Lookup("pluginConfigs", instructions.AgentsPluginID, "options", "instructionFiles")
	legacy, _ := snap.Lookup("pluginConfigs", instructions.AgentsPluginID, "options", "projectInstructions")
	opts.AgentsMode = instructions.AgentsMode(enabled, files, legacy)
}

// externalImportsAllowed reports whether the user lets this project's
// instruction files import files outside it (the trust module keeps the
// answer).
func (s *Services) externalImportsAllowed(workspace string) bool {
	t, ok := s.Module("trust").(interface {
		ExternalImportsAllowed(path string) bool
	})
	return ok && t.ExternalImportsAllowed(workspace)
}

// ExternalImports lists the files outside workspace that its instruction
// files import, for the question about them (before a session exists).
func (s *Services) ExternalImports(ctx context.Context, workspace string) []string {
	cfg := s.cfg.Instructions
	opts := instructions.Options{WorkspaceRoot: workspace, MaxFileBytes: cfg.MaxFileBytes, Exclude: cfg.Exclude}
	if snap, err := s.Settings(ctx, workspace); err == nil && snap != nil {
		instructionSettings(snap, &opts)
	}
	if home, err := os.UserHomeDir(); err == nil {
		opts.HomeDir = home
	}
	return instructions.ExternalImports(opts)
}

func fileRefs(files []instructions.File) []map[string]any {
	out := make([]map[string]any, 0, len(files))
	for _, f := range files {
		ref := map[string]any{"path": f.Path, "scope": string(f.Scope), "bytes": f.Bytes}
		if f.ImportedBy != "" {
			ref["imported_by"] = f.ImportedBy // an @import of that file
		}
		if len(f.Globs) > 0 {
			ref["globs"] = f.Globs // a rule's paths:
		}
		out = append(out, ref)
	}
	return out
}

// onDemand reports whether f loads when a file it covers is touched (a
// path rule, a subdirectory's file): Claude Code announces those as
// they activate, in the conversation (nested_memory), not in the
// instructions block.
func onDemand(f instructions.File) bool {
	return f.OnDemand || len(f.Globs) > 0
}

// nestedNotice announces the instruction files activated since the last
// announcement: Claude Code's nested_memory, "Contents of <path>:".
func (m *workspaceModule) nestedNotice(ctx context.Context, info agent.TurnInfo, announced string) (string, string, error) {
	s := m.s
	if s.cfg.Instructions.Disabled {
		return "", announced, nil
	}
	sess, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), info.SessionID)
	if err != nil {
		return "", announced, nil
	}
	had := map[string]bool{}
	for _, p := range strings.Split(announced, "\n") {
		had[p] = true
	}
	bundle := instructions.Discover(s.instructionOptions(ctx, sess, info.ProviderName, info.Model))
	var paths, texts []string
	for _, f := range bundle.Files {
		if !onDemand(f) {
			continue
		}
		paths = append(paths, f.Path)
		if !had[f.Path] {
			texts = append(texts, "Contents of "+f.Path+":\n\n"+f.Raw)
		}
	}
	if len(texts) == 0 {
		return "", announced, nil
	}
	return strings.Join(texts, "\n\n"), strings.Join(paths, "\n"), nil
}

// contextFiles are the files of a bundle that go in the instructions
// block of sess.
func contextFiles(sess *session.Session, bundle instructions.Bundle) []ccprompt.InstructionFile {
	files := []ccprompt.InstructionFile{}
	// omitClaudeMd (agent definition): a subagent without the user,
	// project and local files; managed ones are kept.
	omit := sess.Kind == session.KindSubagent && sess.Config[ConfigAgentOmitClaudeMd] == "true"
	for _, f := range bundle.Files {
		if onDemand(f) {
			continue // announced when activated (nestedNotice)
		}
		if omit && f.Scope != instructions.ScopeManaged {
			continue
		}
		files = append(files, ccprompt.InstructionFile{Path: f.Path, Kind: instructions.ClaudeKind(f.Scope), Content: f.Content})
	}
	return files
}

// instructionFiles reads the session's instruction files from disk.
func (m *workspaceModule) instructionFiles(ctx context.Context, sess *session.Session, provider, model string) []ccprompt.InstructionFile {
	return contextFiles(sess, instructions.Discover(m.s.instructionOptions(ctx, sess, provider, model)))
}

// instructionsContext is Claude Code's claudeMd user context: the
// instruction files as the conversation first sent them (read from disk
// for its first model call, instructions_sent.go); they are sent with
// every request and are not part of the messages the history maps.
func (m *workspaceModule) instructionsContext(ctx context.Context, info agent.TurnInfo) (string, error) {
	s := m.s
	sess, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), info.SessionID)
	if err != nil {
		return "", nil // no session (tests driving the loop directly)
	}
	var files []ccprompt.InstructionFile
	if !s.cfg.Instructions.Disabled {
		bundle := instructions.Discover(s.instructionOptions(ctx, sess, info.ProviderName, info.Model))
		if info.Iteration == 1 && len(bundle.Files) > 0 {
			if err := s.events.Durable(ctx, info.SessionID, event.InstructionsLoaded, map[string]any{
				"turn_id": info.TurnID, "trigger": "turn_start", "files": fileRefs(bundle.Files),
			}); err != nil && ctx.Err() == nil {
				s.log.Warn("workspace: instructions.loaded", "session", info.SessionID, "error", err.Error())
			}
		}
		// Claude Code 2.1.347 and later: the block stays as first sent;
		// a resume adds what changed (instructions_sent.go).
		files = m.instructionsForCall(ctx, info, contextFiles(sess, bundle))
	}
	claudeMd := ccprompt.Instructions(files)
	// The auto mode classifier reads the instructions and the memory
	// index (automode_claudemd.go).
	remembered := claudeMd
	if mem := m.autoMemoryText(ctx, info); mem != "" {
		remembered = strings.TrimPrefix(remembered+"\n\n"+mem, "\n\n")
	}
	rememberClaudeMd(info.SessionID, remembered)
	text := s.modsPromptContext(ctx, info.SessionID, claudeMd) // mods: prompt.context
	if text != "" {
		return ccprompt.Reminder(text), nil
	}
	return "", nil
}

// autoMemoryText is the auto-memory block (ccprompt.AutoMemory) of the
// session's MEMORY.md indexes, "" without one. With memory recall on,
// Claude Code leaves the index out: the selector brings the memories
// that matter.
func (m *workspaceModule) autoMemoryText(ctx context.Context, info agent.TurnInfo) string {
	s := m.s
	if s.cfg.Memory.Disabled || info.WorkspacePath == "" {
		return ""
	}
	if sess, err := s.SessionGet(ctx, info.SessionID); err == nil && s.memoryRecallOn(ctx, sess) {
		return ""
	}
	if !s.autoMemoryEnabled(ctx, info.SessionID, info.WorkspacePath) {
		return ""
	}
	var files []ccprompt.InstructionFile
	for _, idx := range m.storeForSession(ctx, info.SessionID, info.WorkspacePath).Indexes() {
		files = append(files, ccprompt.InstructionFile{Path: idx.Path, Kind: ccprompt.InstructionsAutoMem, Content: idx.Content})
		noteIndexLoaded(info.SessionID, idx)
	}
	return ccprompt.AutoMemory(files)
}

// autoMemoryContext is Claude Code's auto-memory user context (2.1.348
// and later): the MEMORY.md indexes in their own block after the
// instructions, not under the instructions preamble (D348-59, W-07).
func (m *workspaceModule) autoMemoryContext(ctx context.Context, info agent.TurnInfo) (string, error) {
	if _, err := m.s.repos.Sessions.GetTx(ctx, m.s.db.SQL(), info.SessionID); err != nil {
		return "", nil
	}
	if mem := m.autoMemoryText(ctx, info); mem != "" {
		return ccprompt.Reminder(mem), nil
	}
	return "", nil
}

// touchTools are the tools whose "path" input activates on-demand
// instruction files.
var touchTools = map[string]bool{"Read": true, "Write": true, "Edit": true}

// activateOnTouch records on-demand instruction files matched by the path
// a file tool just touched. The activation is durable; the files join
// the prompt from the next model call.
func (m *workspaceModule) activateOnTouch(ctx context.Context, call *agent.ToolCallInfo, res *tools.Result) {
	s := m.s
	if s.cfg.Instructions.Disabled || call == nil || res == nil || res.IsError || !touchTools[call.Name] {
		return
	}
	path := tools.ResourceOf(call.Definition, call.Input)
	if path == "" {
		return
	}
	sess, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), call.SessionID)
	if err != nil {
		return
	}
	s.activateInstructions(ctx, sess, path, map[string]any{"turn_id": call.TurnID, "call_id": call.CallID})
}

// activateInstructions loads the on-demand instruction files that cover
// path (the nested CLAUDE.md and AGENTS.md files of its directories, the
// matching path rules) and records instructions.loaded with trigger
// "path". The files are announced to the model before its next request
// (nestedNotice).
func (s *Services) activateInstructions(ctx context.Context, sess *session.Session, path string, extra map[string]any) {
	opts := s.instructionOptions(ctx, sess, "", "")
	fresh := instructions.OnDemandFor(opts, path)
	if len(fresh) == 0 {
		return
	}
	opts.Activated = append(opts.Activated, fresh...)
	bundle := instructions.Discover(opts)
	isFresh := map[string]bool{}
	for _, p := range fresh {
		isFresh[p] = true
	}
	var loaded []instructions.File
	for _, f := range bundle.Files {
		if isFresh[f.Path] || isFresh[f.ImportedBy] {
			loaded = append(loaded, f)
		}
	}
	for _, f := range loaded {
		noteInstructionFile(sess.ID, f.Path)
	}
	payload := map[string]any{"trigger": "path", "touched": path, "files": fileRefs(loaded)}
	for k, v := range extra {
		payload[k] = v
	}
	now := time.Now().UnixNano()
	_, err := s.events.Commit(ctx, sess.ID, func(tx *sqlTx) error {
		for i, p := range fresh {
			if _, err := tx.ExecContext(ctx,
				`INSERT OR IGNORE INTO instruction_activations(session_id, path, activated_at) VALUES(?,?,?)`,
				sess.ID, p, now+int64(i)); err != nil {
				return err
			}
		}
		return nil
	}, evm(event.InstructionsLoaded, payload))
	if err != nil && ctx.Err() == nil {
		s.log.Warn("workspace: activate instructions", "session", sess.ID, "error", err.Error())
	}
	if err == nil {
		acts := make([]activation, len(fresh))
		for i, p := range fresh {
			acts[i] = activation{path: p, at: now + int64(i)}
		}
		s.recordActivations(sess.ID, acts)
	}
}

// InstructionsList resolves the instruction bundle of a session.
func (s *Services) InstructionsList(ctx context.Context, sessionID string) (instructions.Bundle, error) {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return instructions.Bundle{}, err
	}
	if s.cfg.Instructions.Disabled {
		return instructions.Bundle{Files: []instructions.File{}, Available: []instructions.File{}, Diagnostics: []instructions.Diagnostic{}}, nil
	}
	return instructions.Discover(s.instructionOptions(ctx, sess, "", "")), nil
}

// InstructionsInitPrompt returns the "/init" prompt for a session.
func (s *Services) InstructionsInitPrompt(ctx context.Context, sessionID string) (prompt, target string, exists bool, err error) {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return "", "", false, err
	}
	root := sess.WorkspacePath
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	var existing []string
	for _, f := range instructions.Discover(s.instructionOptions(ctx, sess, "", "")).Files {
		if f.ImportedBy == "" && f.Scope != instructions.ScopeUser && f.Scope != instructions.ScopeUserRule && f.Scope != instructions.ScopeManaged {
			existing = append(existing, f.Path)
		}
	}
	prompt, target = instructions.InitPrompt(root, existing)
	if info, err := os.Stat(filepath.Join(root, target)); err == nil && info.Mode().IsRegular() {
		exists = true
	}
	return prompt, target, exists, nil
}

// ---- output styles ----

// styleDirs are the output-styles folders of a session, as Claude Code
// 2.1.346 reads them (Jde "output-styles"): the project folders from
// the session's project configuration root up to its git root, plus
// the main checkout's of a linked worktree (not with a configuration
// root), and the managed folder; each folder as the extensions module
// holds it.
func (s *Services) styleDirs(ctx context.Context, sess *session.Session) outputstyles.Dirs {
	root := s.ConfigRoot(ctx, sess.ID, sess.WorkspacePath)
	d := outputstyles.Dirs{
		WorkspaceRoot: root, UserDir: s.userConfigDir(),
		Plugins: s.pluginOutputStyles(ctx, sess),
		Load:    s.styleLoader(root),
	}
	if m := settings.ResolvePaths().Managed; m != "" {
		d.ManagedDir = filepath.Join(filepath.Dir(m), ".claude", "output-styles")
	}
	d.ProjectDirs = []string{}
	if root != "" {
		d.ProjectDirs = projectStyleDirs(extpkg.ProjectKindDirs(root, "output-styles", root == sess.WorkspacePath))
	}
	return d
}

// projectStyleDirs orders the project output-styles folders lowest
// precedence first, as Claude Code sorts them by depth (P9r): the
// farthest folder first, so a nearer one wins, and .sxh over .claude
// at the same level.
func projectStyleDirs(pds []extpkg.ProjectDir) []string {
	pds = append([]extpkg.ProjectDir(nil), pds...)
	depth := func(p string) int { return strings.Count(filepath.Dir(filepath.Dir(p)), string(filepath.Separator)) }
	sort.SliceStable(pds, func(i, j int) bool {
		di, dj := depth(pds[i].Dir), depth(pds[j].Dir)
		if di != dj {
			return di < dj
		}
		return pds[i].Source == extpkg.SourceClaude && pds[j].Source != extpkg.SourceClaude
	})
	out := make([]string, len(pds))
	for i, pd := range pds {
		out[i] = pd.Dir
	}
	return out
}

func (m *workspaceModule) validateOutputStyle(ctx context.Context, c ConfigCheck) error {
	if c.Value == "" {
		return nil
	}
	if len(c.Value) > 160 {
		return fmt.Errorf("unknown output style")
	}
	if _, ok := outputstyles.Get(m.s.styleDirs(ctx, c.Session), c.Value); ok {
		return nil
	}
	styles, _ := outputstyles.List(m.s.styleDirs(ctx, c.Session))
	names := make([]string, 0, len(styles))
	for _, st := range styles {
		names = append(names, st.Name)
	}
	return fmt.Errorf("unknown output style %q (available: %s)", c.Value, strings.Join(names, ", "))
}

// activeOutputStyle resolves the output style of a session (ok=false:
// none configured, or its file is gone; see output_style.list).
func (s *Services) activeOutputStyle(ctx context.Context, sessionID string) (outputstyles.Style, bool) {
	sess, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), sessionID)
	if err != nil {
		return outputstyles.Style{}, false
	}
	name := sess.Config[ConfigOutputStyle]
	if name == "" {
		// settings files: "outputStyle"
		if name = s.settingsDefault(sess, ConfigOutputStyle); name != "" {
			return outputstyles.Configured(s.styleDirs(ctx, sess), name)
		}
	}
	if name == "" {
		return outputstyles.Style{}, false
	}
	return outputstyles.Get(s.styleDirs(ctx, sess), name)
}

// OutputStyleList describes the styles available to a session.
type OutputStyleList struct {
	Styles  []outputstyles.Style
	Current string
	Missing bool // the configured style no longer exists
	// Asked is the current style's name as the session or the settings
	// wrote it; "" when neither names one.
	Asked    string
	Problems []outputstyles.Problem
}

// OutputStyles lists the output styles of a session.
func (s *Services) OutputStyles(ctx context.Context, sessionID string) (OutputStyleList, error) {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return OutputStyleList{}, err
	}
	styles, problems := outputstyles.List(s.styleDirs(ctx, sess))
	out := OutputStyleList{Styles: styles, Problems: problems, Current: outputstyles.Default}
	cur, find := sess.Config[ConfigOutputStyle], outputstyles.Get
	if cur == "" {
		// The style of the settings files is the session's until it
		// chooses one (activeOutputStyle).
		cur, find = s.settingsDefault(sess, ConfigOutputStyle), outputstyles.Configured
	}
	if cur != "" {
		out.Current, out.Asked = cur, cur
		out.Missing = true
		if st, ok := find(s.styleDirs(ctx, sess), cur); ok {
			out.Current, out.Missing = st.Name, false
		}
	}
	return out, nil
}
