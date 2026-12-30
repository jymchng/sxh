package application

import (
	"context"
	"errors"
	"fmt"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/procs"
	"github.com/sxh-io/sxh/internal/sandbox"
	"github.com/sxh-io/sxh/internal/shellenv"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

// The shell area: the user's shell and its snapshot, the working
// directory a session's commands share, the launch environment a client
// passes for a session, and the injection point for settings-provided
// environment. Protocol: docs/protocol/shell.md.

// Session configuration keys owned by the shell area. No validator is
// registered for them, so session.configure rejects both: they change
// only through the methods of this file.
const (
	// ConfigShellCwd is the directory the session's next shell command
	// starts in. Absent means the primary workspace root.
	ConfigShellCwd = "shell.cwd"
	// ConfigShellEnv is the session's launch environment: a JSON object
	// of allow-listed variables, set by an approver.
	ConfigShellEnv = "shell.env"
)

const shellModuleName = "shell"

func init() {
	RegisterModule(shellModuleName, func() Module { return &shellModule{} })
}

// shellOutputRetention is how long the saved output of a command is kept.
const shellOutputRetention = 7 * 24 * time.Hour

type shellModule struct {
	s     *Services
	shell shellenv.Shell
	snap  *shellenv.Snapshotter
	dir   string // <data_dir>/shell
	sb    *sandboxState
	// home is the ~/.sxh layout of the data directory; outMu guards
	// outDirs, the saved-output directory of each session seen.
	home    sxhhome.Layout
	outMu   sync.Mutex
	outDirs map[string]string
	// rmGuard is the rm guard's folder, first on every command's PATH
	// ("" = not installed; shellenv/rmguard.go, D347-04).
	rmGuard string
}

func (m *shellModule) Name() string { return shellModuleName }

func (m *shellModule) Init(s *Services) error {
	m.s = s
	t := s.cfg.Tools
	m.dir = filepath.Join(s.cfg.DataDir, "shell")
	m.home = sxhhome.For(s.cfg.DataDir)
	m.outDirs = map[string]string{}
	m.shell = shellenv.Detect(t.Shell, os.Getenv("SHELL"))
	// The snapshot runs the rc files of whoever runs the daemon. Under
	// "go test" that would make every test daemon depend on the
	// developer's shell setup, so there it is on only when asked for.
	disabled := testing.Testing()
	if t.ShellSnapshot != nil {
		disabled = !*t.ShellSnapshot
	}
	m.snap = shellenv.NewSnapshotter(shellenv.SnapshotOptions{
		Shell: m.shell, Dir: m.snapshotDir(), Timeout: t.SnapshotTimeout(), TTL: t.SnapshotTTL(), Disabled: disabled,
		Logf: func(format string, args ...any) { s.log.Info("shell: " + fmt.Sprintf(format, args...)) },
	})
	// Snapshots of versions that kept them in <data_dir>/shell.
	if old, _ := filepath.Glob(filepath.Join(m.dir, "snapshot-*")); len(old) > 0 && m.snapshotDir() != m.dir {
		for _, f := range old {
			_ = os.Remove(f)
		}
	}
	// Working-directory reports of commands a previous run did not see end.
	_ = os.RemoveAll(m.tmpDir())
	m.pruneOutput()
	if dir, err := shellenv.InstallRmGuard(filepath.Join(s.cfg.DataDir, shellenv.RmGuardDir)); err != nil {
		s.log.Warn("shell: rm guard not installed", "error", err)
	} else {
		m.rmGuard = dir
	}
	m.snap.Start()
	m.initSandbox()
	// Claude Code 2.1.351's "## Bash command sandbox" section, ahead of
	// the environment in the first system message.
	s.AddHooks(&agent.Hooks{Notices: []agent.Notice{{Kind: NoticeSandbox, Order: agent.NoticeOrderEnvironment - 1, Build: m.sandboxNotice}}})
	s.OnEvent(event.SessionArchived, func(_ context.Context, env events.Envelope) {
		_ = os.RemoveAll(m.outputDir(env.SessionID))
		_ = os.RemoveAll(m.plainOutputDir(env.SessionID))
		m.outMu.Lock()
		delete(m.outDirs, env.SessionID)
		m.outMu.Unlock()
		m.sb.removeSessionTmp(env.SessionID)
	})
	return nil
}

func (m *shellModule) Recover(context.Context) error { return nil }

func (m *shellModule) Close(context.Context) error {
	// A capture still running (a slow rc file) must not outlive the
	// daemon: its shell runs in its own session and would keep writing
	// below the data directory.
	m.snap.Close(2 * time.Second)
	m.closeSandbox()
	return nil
}

func (m *shellModule) tmpDir() string { return filepath.Join(m.dir, "tmp") }

// snapshotDir is where the shell snapshot is kept: shell-snapshots/, as
// in Claude Code.
func (m *shellModule) snapshotDir() string {
	if m.home.Valid() {
		return m.home.ShellSnapshots()
	}
	return m.dir
}

// outputDir is where the output of a session's commands that is too
// long for the conversation is saved for the model:
// projects/<slug>/<session>/tool-results/, as in Claude Code (the slug
// is the session's workspace). A session that cannot be read uses the
// place of earlier versions, <data_dir>/shell/output/<session>.
func (m *shellModule) outputDir(sessionID string) string {
	m.outMu.Lock()
	defer m.outMu.Unlock()
	if dir, ok := m.outDirs[sessionID]; ok {
		return dir
	}
	dir := m.plainOutputDir(sessionID)
	if m.home.Valid() && sessionID != "" {
		sess, err := m.s.repos.Sessions.GetTx(context.Background(), m.s.db.SQL(), sessionID)
		if err != nil {
			return dir // not cached: the session may not be committed yet
		}
		if sess.WorkspacePath != "" {
			dir = m.home.ToolResults(sess.WorkspacePath, sessionID)
		}
	}
	m.outDirs[sessionID] = dir
	return dir
}

func (m *shellModule) plainOutputDir(sessionID string) string {
	return filepath.Join(m.dir, "output", sessionID)
}

// sessionFile reports whether an absolute path outside the workspace is
// a file the daemon keeps for the session that the model may read: the
// log of one of its background processes (the output file a
// <task-notification> or a backgrounded command names), a saved command
// output (the session's output directory), or a file of its project
// folder, tasks or teams (projectFile).
func (s *Services) sessionFile(ctx context.Context, sessionID, path string) bool {
	if sessionID == "" {
		return false
	}
	if m := s.shellMod(); m != nil {
		dir := m.outputDir(sessionID)
		if rel, err := filepath.Rel(dir, filepath.Clean(path)); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			return true
		}
	}
	if mgr := ProcsOf(s); mgr != nil && mgr.SessionLog(ctx, sessionID, path) {
		return true
	}
	return s.projectFile(ctx, sessionID, path)
}

// projectFile reports a file of the session's own project folder in
// sxh's directory (projects/<slug>: its transcripts, memory and saved
// output) or of the tasks and teams folders, which Claude Code 2.1.346
// lets the model read in every mode ("Project directory files", "Task
// files", "Team files"; `lHe`, OWN-066 R5).
func (s *Services) projectFile(ctx context.Context, sessionID, path string) bool {
	home := sxhhome.For(s.cfg.DataDir)
	if !home.Valid() {
		return false
	}
	in := func(dir string) bool {
		rel, err := filepath.Rel(dir, filepath.Clean(path))
		return err == nil && rel != "." && !strings.HasPrefix(rel, "..")
	}
	if in(home.Join(sxhhome.TasksDir)) || in(home.Join(sxhhome.TeamsDir)) {
		return true
	}
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil || sess.WorkspacePath == "" {
		return false
	}
	return in(home.Project(sess.WorkspacePath))
}

// pruneOutput drops saved command output older than the retention.
func (m *shellModule) pruneOutput() {
	dirs, _ := filepath.Glob(filepath.Join(m.dir, "output", "*"))
	if m.home.Valid() {
		more, _ := filepath.Glob(filepath.Join(m.home.Projects(), "*", "*", sxhhome.ToolResultsDir))
		dirs = append(dirs, more...)
	}
	for _, dir := range dirs {
		files, _ := os.ReadDir(dir)
		kept := 0
		for _, f := range files {
			if fi, err := f.Info(); err == nil && time.Since(fi.ModTime()) > shellOutputRetention {
				_ = os.Remove(filepath.Join(dir, f.Name()))
				continue
			}
			kept++
		}
		if kept == 0 {
			_ = os.Remove(dir)
		}
	}
}

// ToolResultsDir is where a session's tool output that is too long for
// the conversation is saved for the model
// (projects/<slug>/<session>/tool-results/); "" without the shell module.
func (s *Services) ToolResultsDir(sessionID string) string {
	if m := s.shellMod(); m != nil {
		return m.outputDir(sessionID)
	}
	return ""
}

func (s *Services) shellMod() *shellModule {
	m, _ := s.Module(shellModuleName).(*shellModule)
	return m
}

// configureShell completes the Bash configuration of a session
// registry (builtin.ConfigureShell): the limits, and the user's shell,
// snapshot, working directory and launch environment. Without the shell
// module commands run in the workspace root and nothing carries over.
func (s *Services) configureShell(c *builtin.ShellConfig, sessionID string) {
	t := s.cfg.Tools
	c.MaxTimeout, c.OutputLimit, c.Shell = t.MaxTimeout(), t.OutputLimit(), t.Shell
	// BASH_DEFAULT_TIMEOUT_MS and BASH_MAX_TIMEOUT_MS of the session's
	// environment, as Claude Code reads them.
	def, max := bashTimeouts(s.SessionEnvLookup(context.Background(), sessionID))
	if def > 0 {
		c.Timeout = def
	}
	if max > 0 {
		c.MaxTimeout = max
	}
	if c.Timeout > 0 && c.MaxTimeout < c.Timeout {
		c.MaxTimeout = c.Timeout
	}
	if m := s.shellMod(); m != nil {
		c.Env = m
		c.Sandbox = m.describeSandbox(context.Background(), sessionID)
	}
	// The background time limit of a session nobody watches (procs.go).
	c.BackgroundLimit, c.BackgroundMax = s.backgroundLimits(sessionID)
	c.NoBackground = s.backgroundTasksDisabled(sessionID)
	c.Unattended = s.Unattended(context.Background(), sessionID)
	if m := s.Agents(); m != nil {
		c.EndsWithCaller = func(ctx context.Context) bool { return m.monitorEndsWithCaller(ctx, sessionID) }
	}
}

// ---- environment ----

// ShellEnvProvider contributes KEY=VALUE entries to the environment of a
// session's shell commands. Entries of later providers win; all of them
// win over the session's launch environment and over what the shell
// snapshot exports. Precedence, lowest first: daemon environment, shell
// snapshot, launch environment, providers, builtin.ShellConfig.ExtraEnv
// (the settings "env" map of Bash).
type ShellEnvProvider func(ctx context.Context, sessionID string) []string

// RegisterShellEnvProvider adds an environment provider. It applies to
// Bash (foreground and background), monitors, process.start and
// the user "!" shell from the next command on.
func (s *Services) RegisterShellEnvProvider(p ShellEnvProvider) {
	if p == nil {
		return
	}
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.shellEnv = append(s.ext.shellEnv, p)
}

// LaunchEnv returns the launch environment that applies to a session:
// its own, or the one of the nearest ancestor that has one (subagents
// and forks run in their parent's environment).
func (s *Services) LaunchEnv(ctx context.Context, sess *session.Session) map[string]string {
	extra := s.cfg.Tools.ShellEnvAllow
	for depth := 0; sess != nil && depth < 16; depth++ {
		if raw := sess.Config[ConfigShellEnv]; raw != "" {
			out := map[string]string{}
			for k, v := range shellenv.DecodeEnv(raw) {
				// Vetted again at use: the allow-list may have changed.
				if shellenv.Allowed(k, extra) {
					out[k] = v
				}
			}
			return out
		}
		if sess.ParentSessionID == "" {
			break
		}
		parent, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), sess.ParentSessionID)
		if err != nil {
			break
		}
		sess = parent
	}
	return nil
}

// sessionShellEnv assembles the entries exported for a session's
// commands, lowest precedence first.
func (s *Services) sessionShellEnv(ctx context.Context, sess *session.Session) []string {
	env := shellenv.Entries(s.LaunchEnv(ctx, sess))
	s.ext.mu.RLock()
	providers := append([]ShellEnvProvider(nil), s.ext.shellEnv...)
	s.ext.mu.RUnlock()
	for _, p := range providers {
		for _, kv := range p(ctx, sess.ID) {
			if k, _, ok := strings.Cut(kv, "="); ok && shellenv.ValidName(k) {
				env = append(env, kv)
			}
		}
	}
	return env
}

// LaunchEnvConfig vets a client environment given at session creation
// and returns the session configuration that stores it (nil for an empty
// environment). The caller must hold the approver role on its
// connection: a PATH from a weaker client would change what the commands
// an approver allows actually run.
func (s *Services) LaunchEnvConfig(ctx context.Context, env map[string]string) (map[string]string, error) {
	if len(env) == 0 {
		return nil, nil
	}
	if c, ok := CallerFrom(ctx); ok && c.TransportRole.Level() < attachment.Approver.Level() {
		return nil, NewCodedError(codeDenied, "denied", "approver role required to set a session environment")
	}
	vetted, err := shellenv.FilterClientEnv(env, s.cfg.Tools.ShellEnvAllow)
	if err != nil {
		return nil, invalidParams("%s", err.Error())
	}
	if len(vetted.Env) == 0 {
		return nil, nil
	}
	return map[string]string{ConfigShellEnv: shellenv.EncodeEnv(vetted.Env)}, nil
}

// SessionEnvResult is the outcome of SessionSetEnv.
type SessionEnvResult struct {
	Env     map[string]string
	Ignored []string
}

// SessionSetEnv replaces the launch environment of a session (an empty
// env clears it). Names off the allow-list are dropped and reported;
// refused names fail the call. The route requires the approver role.
func (s *Services) SessionSetEnv(ctx context.Context, sessionID string, env map[string]string, by string) (SessionEnvResult, error) {
	vetted, err := shellenv.FilterClientEnv(env, s.cfg.Tools.ShellEnvAllow)
	if err != nil {
		return SessionEnvResult{}, invalidParams("%s", err.Error())
	}
	if by == "" {
		by = "system"
	}
	_, err = s.RunInSession(ctx, sessionID, func(ctx context.Context) (any, error) {
		sess, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), sessionID)
		if err != nil {
			return nil, ErrNotFound
		}
		if sess.Status.Terminal() {
			return nil, fmt.Errorf("%w: session %s is %s", ErrConflict, sess.ID, sess.Status)
		}
		next := shellenv.EncodeEnv(vetted.Env)
		if sess.Config[ConfigShellEnv] == next {
			return nil, nil
		}
		if next == "" {
			delete(sess.Config, ConfigShellEnv)
		} else {
			sess.Config[ConfigShellEnv] = next
		}
		sess.Touch()
		keys := make([]string, 0, len(vetted.Env))
		for k := range vetted.Env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		// The event names the variables, not their values.
		_, err = s.events.Commit(ctx, sess.ID, func(tx *sqlTx) error {
			return s.repos.Sessions.UpdateTx(ctx, tx, sess)
		}, evm(event.ShellEnvChanged, map[string]any{"session_id": sess.ID, "keys": keys, "by": by}))
		return nil, err
	})
	if err != nil {
		return SessionEnvResult{}, err
	}
	if vetted.Ignored == nil {
		vetted.Ignored = []string{}
	}
	return SessionEnvResult{Env: vetted.Env, Ignored: vetted.Ignored}, nil
}

// EnvEffort names the variable that carries a session's effective effort
// level into its shell commands (AGENT-19); Claude Code's name,
// CLAUDE_EFFORT, is set too (envx). childShellEnv (childenv.go) sets it
// with the session's other variables.
const EnvEffort = "SXH_EFFORT"

// ---- working directory ----

// SessionCwd returns the directory the session's next shell command
// starts in and whether it is the primary root.
func SessionCwd(sess *session.Session) string {
	if sess == nil {
		return ""
	}
	if cwd := sess.Config[ConfigShellCwd]; cwd != "" {
		return cwd
	}
	return sess.WorkspacePath
}

// CwdResult describes a session's working directory.
type CwdResult struct {
	Cwd     string
	Primary string
	Changed bool
}

// SessionSetCwd moves the session's working directory (the "/cd"
// command). path may be relative to the current directory; it must be an
// existing directory inside the session's roots.
func (s *Services) SessionSetCwd(ctx context.Context, sessionID, path, by string) (CwdResult, error) {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return CwdResult{}, err
	}
	if strings.TrimSpace(path) == "" {
		return CwdResult{}, invalidParams("path is required")
	}
	if strings.HasPrefix(path, "~") {
		return CwdResult{}, invalidParams("path must be absolute or relative to the working directory")
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(SessionCwd(sess), path)
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return CwdResult{}, invalidParams("%s is not an existing directory", path)
	}
	if !shellenv.InRoots(real, sess.WorkspacePath, ExtraRoots(sess)) {
		return CwdResult{}, invalidParams("%s is not a directory inside the session's workspace roots (add it with session.add_dir first)", path)
	}
	if by == "" {
		by = "system"
	}
	changed, err := s.setShellCwd(ctx, sessionID, real, map[string]any{"by": by})
	if err != nil {
		return CwdResult{}, err
	}
	if changed && !s.cfg.Instructions.Disabled {
		// Claude Code 2.1.346: the CLAUDE.md and AGENTS.md of the folder
		// the session moved into (and of the folders between the
		// workspace root and it) are loaded, as when a file inside it is
		// touched. cwdProbe is a name no path rule is written for.
		s.activateInstructions(ctx, sess, filepath.Join(real, cwdProbe), map[string]any{"by": by, "cwd": real})
	}
	return CwdResult{Cwd: real, Primary: sess.WorkspacePath, Changed: changed}, nil
}

// cwdProbe stands for "a file of this directory" when the instruction
// files of a directory are activated by /cd.
const cwdProbe = ".sxh-cwd"

// setShellCwd persists the session's working directory with its durable
// event, on the session actor. It reports whether anything changed.
func (s *Services) setShellCwd(ctx context.Context, sessionID, dir string, extra map[string]any) (bool, error) {
	out, err := s.RunInSession(ctx, sessionID, func(ctx context.Context) (any, error) {
		sess, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), sessionID)
		if err != nil {
			return false, ErrNotFound
		}
		prev := SessionCwd(sess)
		if prev == dir {
			return false, nil
		}
		if sess.Status.Terminal() {
			return false, fmt.Errorf("%w: session %s is %s", ErrConflict, sess.ID, sess.Status)
		}
		if dir == sess.WorkspacePath {
			delete(sess.Config, ConfigShellCwd)
		} else {
			sess.Config[ConfigShellCwd] = dir
		}
		sess.Touch()
		payload := map[string]any{"session_id": sess.ID, "cwd": dir, "previous": prev}
		for k, v := range extra {
			payload[k] = v
		}
		_, err = s.events.Commit(ctx, sess.ID, func(tx *sqlTx) error {
			return s.repos.Sessions.UpdateTx(ctx, tx, sess)
		}, evm(event.ShellCwdChanged, payload))
		return err == nil, err
	})
	changed, _ := out.(bool)
	return changed, err
}

// ---- running commands ----

// shellCommand is a prepared command of a session.
type shellCommand struct {
	*shellenv.Prepared
	Env     []string
	Root    string
	Session *session.Session
}

// prepare resolves one command of a session. extraEnv entries come last
// (highest precedence); roots, when not nil, are the additional roots to
// confine the working directory to instead of the session's own list.
// cwdDir holds the working-directory report ("" = the shell area's own
// temporary directory).
func (m *shellModule) prepare(ctx context.Context, sessionID, command string, track bool, extraEnv, roots []string, cwdDir string) (*shellCommand, error) {
	s := m.s
	sess, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), sessionID)
	if err != nil {
		return nil, ErrNotFound
	}
	env := append(s.sessionShellEnv(ctx, sess), extraEnv...)
	// Proxy variables of other tools (npm, Yarn, JVM, gcloud...) derived
	// from HTTP(S)_PROXY, as Claude Code sets them for its commands.
	env = append(env, netx.ToolProxyEnv(env, os.LookupEnv)...)
	if cwdDir == "" {
		cwdDir = m.tmpDir()
	}
	if roots == nil {
		roots = ExtraRoots(sess)
	}
	p, err := shellenv.Prepare(shellenv.PrepareOptions{
		Shell: m.shell, Snapshot: m.snap.Path(ctx), Export: env, Command: command,
		Cwd: sess.Config[ConfigShellCwd], Primary: sess.WorkspacePath, Roots: roots,
		Track: track, TmpDir: cwdDir, PathFirst: m.rmGuard,
	})
	if err != nil {
		return nil, err
	}
	return &shellCommand{Prepared: p, Env: env, Root: sess.WorkspacePath, Session: sess}, nil
}

// finish reads the directory the command ended in and persists it. The
// write is bounded: a busy session actor costs the carry-over of this
// one command, never the tool result.
func (m *shellModule) finish(ctx context.Context, c *shellCommand, extra map[string]any) (dir string, reset bool) {
	cwd, reset, ok := c.Finish()
	if ok && cwd != c.Root && EnvTruthy(m.s.SessionEnvLookup(ctx, c.Session.ID), envBashMaintainCwd) {
		// CLAUDE_BASH_MAINTAIN_PROJECT_WORKING_DIR: the working directory
		// goes back to the project after every command.
		cwd, reset = c.Root, true
	}
	if !ok {
		if !c.StartReset {
			return "", false
		}
		// The carried-over directory was unusable and the command left
		// no report: the session is back at its root.
		cwd, reset = c.Root, false
	}
	payload := map[string]any{}
	for k, v := range extra {
		if v != "" {
			payload[k] = v
		}
	}
	if reset || c.StartReset {
		payload["reset"] = true
	}
	pctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if _, err := m.s.setShellCwd(pctx, c.Session.ID, cwd, payload); err != nil {
		m.s.log.Warn("shell: persist working directory", "session", c.Session.ID, "error", err.Error())
	}
	return cwd, reset
}

// PrepareShell implements builtin.ShellEnv for Bash. When the
// sandbox is enabled the command is wrapped in it (sandbox.go), unless
// it is excluded, asked to leave it, or the sandbox cannot start.
func (m *shellModule) PrepareShell(ctx context.Context, req builtin.ShellPrepare) (*builtin.ShellRun, error) {
	if sess, err := m.s.SessionGet(ctx, req.SessionID); err == nil {
		if why := m.s.refuseGit(ctx, sess, req.Command, SessionCwd(sess)); why != "" {
			return nil, &builtin.ShellRefused{Text: why}
		}
	}
	run, err := m.prepareShell(ctx, req)
	if err != nil {
		return nil, err
	}
	if _, serr := os.Stat(run.Dir); errors.Is(serr, os.ErrNotExist) {
		// The directory the command would start in was deleted while
		// the session ran (the carried-over directory already fell back
		// to the session's root in shellenv.Prepare, so this is the root
		// itself). The session goes on; the command is refused with
		// Claude Code's text.
		if run.Abandon != nil {
			run.Abandon()
		}
		if run.Cleanup != nil {
			run.Cleanup()
		}
		return nil, &builtin.ShellRefused{Text: WorkingDirectoryGoneText(run.Dir)}
	}
	return run, nil
}

// WorkingDirectoryGoneText is Claude Code's result of a shell command
// whose working directory no longer exists (2.1.337 and 2.1.346 bundle
// strings).
func WorkingDirectoryGoneText(dir string) string {
	return `Working directory "` + dir + `" no longer exists, so shell commands cannot run until it is restored. File tools with absolute paths still work; recreate the directory (writing a file inside it recreates it), or start a new session from an existing directory.`
}

func (m *shellModule) prepareShell(ctx context.Context, req builtin.ShellPrepare) (*builtin.ShellRun, error) {
	cfg := m.confFor(ctx, req.SessionID)
	mode, note := m.sb.classify(cfg, req.Command, req.Unsandboxed)
	if mode == sbUnavailable && cfg.FailIfUnavailable {
		if !permissions.CommandExcluded(cfg.ExcludedCommands, req.Command) {
			// Claude Code 2.1.337's refusal of a command when the
			// required sandbox is not available; excluded commands
			// still run, as there.
			return nil, &builtin.ShellRefused{Text: "Sandbox is required (sandbox.fail_if_unavailable) and stopped being available in this session: " +
				strings.TrimPrefix(note, sandboxUnavailablePrefix) + ". The command was refused, and so is a request to run it outside the sandbox " +
				"(dangerously_disable_sandbox): do not retry it that way. Only commands the user runs themselves with the `!` prefix, " +
				"and commands their settings exclude from the sandbox, still run."}
		}
		mode, note = sbExcluded, sandboxExcludedNote
	}
	if mode != sbSandboxed {
		c, err := m.prepare(ctx, req.SessionID, req.Command, req.Track, req.Env, req.Roots, "")
		if err != nil {
			return nil, err
		}
		run := m.shellRun(req, c)
		run.SandboxNote = note
		return run, nil
	}
	return m.prepareSandboxed(ctx, req, cfg)
}

func (m *shellModule) shellRun(req builtin.ShellPrepare, c *shellCommand) *builtin.ShellRun {
	run := &builtin.ShellRun{
		Argv: c.Argv, Dir: c.Dir, Env: c.Env, Root: c.Root, StartReset: c.StartReset,
		OutputDir: m.outputDir(req.SessionID),
	}
	if req.Track {
		run.Finish = func(ctx context.Context) builtin.ShellCwd {
			dir, reset := m.finish(ctx, c, map[string]any{"turn_id": req.TurnID, "call_id": req.CallID, "by": "agent"})
			return builtin.ShellCwd{Dir: dir, Reset: reset}
		}
		run.Abandon = c.Abandon
	}
	return run
}

// prepareSandboxed prepares a command that runs inside the sandbox: a
// private TMPDIR, the proxy variables when domains are allowed, and the
// wrapped argument vector.
// commandHosts are the hosts a Bash call named in allowed_domains, where
// they count: Claude Code 2.1.351, "Auto mode only: the list is reviewed
// together with the command and, if approved, applies to this one
// command; in any other mode it is ignored." The classifier saw the list
// in the call's input. Not with network.strictAllowlist or
// allowManagedDomainsOnly, where nothing extends the lists, and never a
// bare "*".
func (m *shellModule) commandHosts(ctx context.Context, req builtin.ShellPrepare, cfg config.Sandbox) []string {
	if len(req.AllowedDomains) == 0 {
		return nil
	}
	mode, _, err := m.s.PermissionMode(ctx, req.SessionID)
	if err != nil {
		return nil
	}
	return commandHostsFor(mode, req.AllowedDomains, cfg)
}

// commandHostsFor is commandHosts for a session in mode.
func commandHostsFor(mode permissions.Mode, hosts []string, cfg config.Sandbox) []string {
	if mode != permissions.ModeAuto || !cfg.Network.Asks() || cfg.Network.AllowManagedDomainsOnly {
		return nil
	}
	var out []string
	for _, h := range hosts {
		if h = strings.TrimSpace(h); h != "" && h != "*" && len(h) <= 260 && len(out) < 100 {
			out = append(out, h)
		}
	}
	return out
}

func (m *shellModule) prepareSandboxed(ctx context.Context, req builtin.ShellPrepare, cfg config.Sandbox) (*builtin.ShellRun, error) {
	sb := m.sb
	tmp, err := sb.sessionTmp(req.SessionID)
	if err != nil {
		return nil, fmt.Errorf("sandbox: private temporary directory: %w", err)
	}
	root, _ := sb.privateRoot()
	var px *sandboxProxy
	if cfg.Network.HasNetwork() {
		if px, err = m.proxyFor(req.SessionID, cfg.Network, cfg.IgnoreViolations); err != nil {
			return nil, err
		}
	}
	// tag names this run among the session's violations.
	tag := newSandboxTag()
	ss := sb.session(req.SessionID)
	sr := &sandboxRun{tag: tag, turnID: req.TurnID, callID: req.CallID, command: req.Command, hosts: m.commandHosts(ctx, req, cfg)}
	sess, err := m.s.repos.Sessions.GetTx(ctx, m.s.db.SQL(), req.SessionID)
	if err != nil {
		return nil, ErrNotFound
	}
	roots := req.Roots
	if roots == nil {
		roots = ExtraRoots(sess)
	}
	// No guard directory comes or goes until this command holds its own.
	sb.guardMu.Lock()
	held := false
	hold := func(dirs []string) {
		if !held {
			held = true
			sb.holdGuards(dirs)
			sb.guardMu.Unlock()
		}
	}
	defer hold(nil)
	spec, closed := m.sandboxSpec(cfg, append([]string{sess.WorkspacePath}, roots...), tmp)
	sb.adoptGuards(&spec)
	shut := func() {}
	if px != nil {
		spec.ProxySocket, spec.ProxyPort, shut = px.open(sr)
	}
	ss.begin(sr)
	// ended releases what the run holds here.
	ended := func() { shut(); ss.end(tag) }
	env := append(withoutEnv(req.Env, spec.UnsetEnv), "TMPDIR="+tmp, "TMP="+tmp, "TEMP="+tmp, "SXH_SANDBOX=1",
		// Claude Code names the sandbox's temporary folder in CLAUDE_TMPDIR
		// (2.1.337: set when a sandboxed command runs; fact 16:33).
		"CLAUDE_TMPDIR="+tmp)
	env = append(env, sb.backend.Env(spec)...)
	c, err := m.prepare(ctx, req.SessionID, req.Command, req.Track, env, roots, filepath.Join(root, "cwd"))
	if err != nil {
		ended()
		return nil, err
	}
	if f := c.CwdFile(); f != "" {
		spec.WriteFiles = append(spec.WriteFiles, f)
	}
	if snap := m.snap.Path(ctx); snap != "" {
		spec.ReadFiles = append(spec.ReadFiles, snap)
	}
	spec.Argv = c.Argv
	// The monitor of refused file writes (Linux).
	observe := m.observerFor()
	if observe != nil {
		spec.ObserveSocket, spec.ObserveLog, spec.ObserveTag = observe.path, observe.logSuffix, tag
		observe.expect(tag, req.SessionID, req.Command, cfg.IgnoreViolations)
	}
	w, err := sb.backend.Wrap(spec)
	if err != nil {
		c.Abandon()
		ended()
		if observe != nil {
			observe.forget(tag)
		}
		return nil, err
	}
	c.Argv = w.Argv
	hold(w.Guards)
	run := m.shellRun(req, c)
	run.Sandboxed = true
	var once sync.Once
	var quarantined []string
	run.Cleanup = func() {
		once.Do(func() {
			ended()
			quarantined = sb.releaseGuards(w.Guards)
			for _, q := range quarantined {
				m.s.log.Warn("sandbox: a guard entry was renamed, not deleted", "path", q)
			}
			if observe != nil {
				// A background command's observer may still report:
				// the run is forgotten once its connection is gone.
				go func() {
					observe.wait(tag)
					observe.forget(tag)
				}()
			}
		})
	}
	if px != nil && px.p != nil {
		run.Blocked = sr.refusals
	}
	// The violations of this run: the hosts its proxy refused and the
	// file writes the sandbox refused (sandbox.ignoreViolations already
	// left some out).
	// The guards are released as soon as the command has ended, so the
	// model is told of an entry renamed instead of deleted (D348-36).
	credHint := credentialWriteHint(spec.DenyRead)
	cleanup := run.Cleanup
	run.OutputNote = func(out string, failed bool) string {
		cleanup()
		var notes []string
		if credHint != nil {
			if n := credHint(out, failed); n != "" {
				notes = append(notes, n)
			}
		}
		if n := sandbox.QuarantineNote(quarantined); n != "" {
			notes = append(notes, n)
		}
		if n := nodeProxyHint(req.Command, out, failed); n != "" {
			notes = append(notes, n) // D352-53 (sandbox_nodehint.go)
		}
		if n := m.closedPathNote(req.SessionID, sr, closed, out, c.Dir); n != "" {
			if failed && len(notes) == 0 {
				n = "\n" + n // as Claude Code: a blank row below an error
			}
			notes = append(notes, n)
		}
		return strings.Join(notes, "\n")
	}
	run.Violations = func() []string {
		if observe != nil {
			observe.wait(tag)
		}
		lines := ss.forTag(tag)
		if runtime.GOOS != "linux" {
			return lines
		}
		// Claude Code 2.1.351's Linux sandbox reports refused
		// connections only (live: a write the read-only mounts refuse
		// ends in the command's own "Read-only file system" and no
		// <sandbox_violations> block; its file lines come from the macOS
		// log). sxh's observer still records the refused writes for
		// sandbox.status; the model's text is Claude Code's.
		var out []string
		for _, l := range lines {
			if strings.HasPrefix(l, "deny network-outbound ") {
				out = append(out, l)
			}
		}
		return out
	}
	// A command that ran in the background: the notice of its end says
	// how many sites were blocked (Claude Code 2.1.354).
	run.Exited = func(p procs.Process) procs.ExitNote {
		if observe != nil {
			observe.wait(tag)
		}
		cleanup()
		note := procs.ExitNote{BlockedSites: sr.blockedSites()}
		if len(closed) > 0 {
			note.Note = m.closedPathNote(req.SessionID, sr, closed, logTail(p.LogPath), c.Dir)
		}
		return note
	}
	return run, nil
}

// withoutEnv is env ("NAME=value" entries) without the named variables.
func withoutEnv(env, names []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if !containsString(names, name) {
			out = append(out, kv)
		}
	}
	return out
}

// shellArgvFor is the process manager's shell hook (procs.Config.Shell):
// monitors and process.start run in the user's shell with the snapshot
// and the session's environment. They do not move the working directory.
func (s *Services) shellArgvFor(sessionID, command string) (argv, env []string) {
	m := s.shellMod()
	if m == nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	sess, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), sessionID)
	if err != nil {
		return m.shell.Argv(shellenv.WrapOptions{Command: command, Snapshot: m.snap.Path(ctx), PathFirst: m.rmGuard}), nil
	}
	env = s.sessionShellEnv(ctx, sess)
	return m.shell.Argv(shellenv.WrapOptions{Command: command, Snapshot: m.snap.Path(ctx), Export: env, PathFirst: m.rmGuard}), env
}

// userShellCommand prepares a user "!" command: same shell, snapshot,
// environment and working directory as the model's commands. finish
// carries the final directory over; it must be called once.
func (s *Services) userShellCommand(ctx context.Context, sess *session.Session, command, by string) userShellCmd {
	m := s.shellMod()
	if m != nil {
		if c, err := m.prepare(ctx, sess.ID, command, true, nil, nil, ""); err == nil {
			return userShellCmd{argv: c.Argv, dir: c.Dir, env: c.Env,
				finish: func() { m.finish(ctx, c, map[string]any{"by": by}) }, abandon: c.Abandon}
		}
	}
	return userShellCmd{argv: []string{"/bin/sh", "-c", command}, dir: sess.WorkspacePath, finish: func() {}, abandon: func() {}}
}

// userShellCmd is a prepared user command: finish carries its final
// working directory over to the session, abandon drops that report (the
// command was moved to the background and has not ended).
type userShellCmd struct {
	argv    []string
	dir     string
	env     []string
	finish  func()
	abandon func()
}

// ---- status ----

// ShellStatus describes shell execution for shell.status.
type ShellStatus struct {
	Shell            shellenv.Shell          `json:"shell"`
	Snapshot         shellenv.SnapshotStatus `json:"snapshot"`
	DefaultTimeoutMS int64                   `json:"default_timeout_ms"`
	MaxTimeoutMS     int64                   `json:"max_timeout_ms"`
	OutputLimit      int                     `json:"output_limit"`
	EnvAllow         []string                `json:"env_allow"`
	// KeyEnv names the provider key variables a client sends with
	// session.keys.set (feature session_keys, OWN-100): never values.
	KeyEnv []string `json:"key_env"`
	// Session fields, present when a session is named.
	SessionID string            `json:"session_id,omitempty"`
	Cwd       string            `json:"cwd,omitempty"`
	Primary   string            `json:"primary,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
}

func (s *Services) shellStatus(m *shellModule) ShellStatus {
	t := s.cfg.Tools
	return ShellStatus{
		Shell: m.shell, Snapshot: m.snap.Status(),
		DefaultTimeoutMS: t.ShellTimeout.D().Milliseconds(), MaxTimeoutMS: t.MaxTimeout().Milliseconds(),
		OutputLimit: t.OutputLimit(), EnvAllow: shellenv.AllowedNames(t.ShellEnvAllow),
		KeyEnv: s.SessionKeyVars(),
	}
}

// ShellStatus reports the shell, its snapshot and the limits; with a
// session id also that session's working directory and launch
// environment.
func (s *Services) ShellStatus(ctx context.Context, sessionID string) (ShellStatus, error) {
	m := s.shellMod()
	if m == nil {
		return ShellStatus{}, NewCodedError(codeUnavailable, "unavailable", "the shell area is not loaded in this daemon")
	}
	st := s.shellStatus(m)
	if sessionID != "" {
		sess, err := s.SessionGet(ctx, sessionID)
		if err != nil {
			return ShellStatus{}, err
		}
		st.SessionID, st.Cwd, st.Primary = sess.ID, SessionCwd(sess), sess.WorkspacePath
		st.Env = s.LaunchEnv(ctx, sess)
	}
	return st, nil
}

// ShellSnapshotRefresh captures the shell snapshot again and waits for
// the outcome (bounded by the snapshot timeout).
func (s *Services) ShellSnapshotRefresh(ctx context.Context) (ShellStatus, error) {
	m := s.shellMod()
	if m == nil {
		return ShellStatus{}, NewCodedError(codeUnavailable, "unavailable", "the shell area is not loaded in this daemon")
	}
	m.snap.Refresh(ctx)
	return s.shellStatus(m), nil
}
