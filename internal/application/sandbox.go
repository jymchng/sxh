package application

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/sandbox"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

// The command sandbox (PERM-17, docs/protocol/sandbox.md). It belongs to
// the shell area: the shell module decides, for every Bash
// command, whether it runs inside the sandbox, and wraps it. The
// permission service asks the same question through one hook
// (permissions.Service.SetSandbox, installed in initSandbox), so a
// command is auto-allowed only when it really runs sandboxed.

// sandboxMode is how one command relates to the sandbox.
type sandboxMode int

const (
	sbOff         sandboxMode = iota // sandbox.enabled is false
	sbSandboxed                      // runs inside the sandbox
	sbExcluded                       // matches sandbox.excluded_commands
	sbEscape                         // dangerously_disable_sandbox, allowed by the configuration
	sbUnavailable                    // enabled, but the sandbox cannot start here
)

// protectedInRoot are paths inside a writable root that sandboxed
// commands may not change: what sxh or git later runs outside the
// sandbox (settings and hooks, agents, MCP servers, git hooks and
// configuration, editor tasks). Existing ones are mounted read-only.
var protectedInRoot = []string{
	".sxh", ".claude", ".mcp.json", ".git/hooks", ".git/config", ".gitmodules",
	".vscode", ".idea", ".husky", ".envrc",
}

// guardedInRoot are directories that sxh reads configuration from: when
// one does not exist, an empty read-only directory is mounted where it
// would be, so a sandboxed command cannot create it.
var guardedInRoot = []string{".sxh", ".claude"}

type sandboxState struct {
	// cfg is the configuration in force; sandbox.update changes it while
	// the daemon runs (cfgMu), so it is read through conf().
	cfgMu sync.RWMutex
	cfg   config.Sandbox

	probeOnce sync.Once
	probed    atomic.Bool
	backend   *sandbox.Backend

	mu        sync.Mutex
	root      string // private directory: per-session TMPDIRs, cwd reports, proxy socket
	rootErr   error
	proxy     *sandbox.Proxy
	proxySock string
	proxyPort int
	proxyErr  error
	guards    map[string]int // guard mount point -> running commands using it
}

// conf is the sandbox configuration in force.
func (sb *sandboxState) conf() config.Sandbox {
	sb.cfgMu.RLock()
	defer sb.cfgMu.RUnlock()
	return sb.cfg
}

func (m *shellModule) initSandbox() {
	m.sb = &sandboxState{cfg: m.s.cfg.Sandbox, guards: map[string]int{}}
	if m.s.perms != nil {
		m.s.perms.SetSandbox(m.sandboxCall)
	}
}

func (m *shellModule) closeSandbox() {
	sb := m.sb
	if sb == nil {
		return
	}
	sb.mu.Lock()
	defer sb.mu.Unlock()
	if sb.proxy != nil {
		sb.proxy.Close()
		sb.proxy = nil
	}
	guards := make([]string, 0, len(sb.guards))
	for g := range sb.guards {
		guards = append(guards, g)
	}
	sandbox.RemoveGuards(guards)
	sb.guards = map[string]int{}
	if sb.root != "" {
		_ = os.RemoveAll(sb.root)
		sb.root = ""
	}
}

// backendFor probes the machine once (it starts bwrap with a trivial
// command, a few milliseconds).
func (sb *sandboxState) backendFor() *sandbox.Backend {
	sb.probeOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		sb.backend = sandbox.New(ctx, sandbox.Options{BwrapPath: sb.conf().BwrapPath})
		sb.probed.Store(true)
	})
	return sb.backend
}

// The sandbox notes of a command that runs outside the sandbox (for
// clients: the result data's sandbox_note).
const (
	sandboxUnavailablePrefix = "the sandbox is not available on this machine: "
	sandboxExcludedNote      = "the command matches sandbox.excluded_commands"
)

// classify decides how a command runs. unsandboxed is the call's
// dangerously_disable_sandbox.
func (sb *sandboxState) classify(command string, unsandboxed bool) (sandboxMode, string) {
	if sb == nil || !sb.conf().Enabled {
		return sbOff, ""
	}
	if !sb.backendFor().Available() {
		st := sb.backend.Status()
		return sbUnavailable, sandboxUnavailablePrefix + strings.Join(st.Errors, "; ")
	}
	if permissions.CommandExcluded(sb.conf().ExcludedCommands, command) {
		return sbExcluded, sandboxExcludedNote
	}
	if unsandboxed && sb.conf().AllowsUnsandboxed() {
		return sbEscape, "run outside the sandbox on request (dangerously_disable_sandbox)"
	}
	return sbSandboxed, ""
}

// sandboxCall is the permission hook (permissions.SandboxFunc): it tells
// the permission service whether a shell call will run sandboxed.
func (m *shellModule) sandboxCall(_ context.Context, req tools.CheckRequest) permissions.SandboxCall {
	if req.Tool != "Bash" {
		return permissions.SandboxCall{}
	}
	var in struct {
		Command string `json:"command"`
	}
	_ = json.Unmarshal(req.Input, &in)
	mode, _ := m.sb.classify(in.Command, builtin.ShellAsksUnsandboxed(req.Input))
	switch mode {
	case sbSandboxed:
		return permissions.SandboxCall{Sandboxed: true, AutoAllow: m.sb.conf().AutoAllow}
	case sbEscape:
		return permissions.SandboxCall{Escape: true}
	}
	return permissions.SandboxCall{}
}

// privateRoot creates the daemon's private sandbox directory (short, so
// that the proxy socket path fits).
func (sb *sandboxState) privateRoot() (string, error) {
	sb.mu.Lock()
	defer sb.mu.Unlock()
	if sb.root == "" && sb.rootErr == nil {
		dir, err := os.MkdirTemp("", "sxh-sandbox-")
		if err == nil {
			err = os.Chmod(dir, 0o700)
		}
		if err == nil {
			for _, sub := range []string{"tmp", "cwd"} {
				if err = os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
					break
				}
			}
		}
		sb.root, sb.rootErr = dir, err
	}
	return sb.root, sb.rootErr
}

// sessionTmp is a session's private TMPDIR.
func (sb *sandboxState) sessionTmp(sessionID string) (string, error) {
	root, err := sb.privateRoot()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, "tmp", sessionID)
	return dir, os.MkdirAll(dir, 0o700)
}

// removeSessionTmp drops an archived session's TMPDIR.
func (sb *sandboxState) removeSessionTmp(sessionID string) {
	if sb == nil || sessionID == "" {
		return
	}
	sb.mu.Lock()
	root := sb.root
	sb.mu.Unlock()
	if root != "" {
		_ = os.RemoveAll(filepath.Join(root, "tmp", sessionID))
	}
}

// proxyFor starts the filtering proxy on first use. It reads the domain
// lists from the configuration on every request.
func (sb *sandboxState) proxyFor() (*sandbox.Proxy, error) {
	root, err := sb.privateRoot()
	if err != nil {
		return nil, err
	}
	sb.mu.Lock()
	defer sb.mu.Unlock()
	if sb.proxy != nil || sb.proxyErr != nil {
		return sb.proxy, sb.proxyErr
	}
	p := sandbox.NewProxy(func() ([]string, []string) {
		return sb.conf().Network.AllowedDomains, sb.conf().Network.DeniedDomains
	})
	if runtime.GOOS == "darwin" {
		sb.proxyPort, err = p.ListenTCP()
	} else {
		sb.proxySock = filepath.Join(root, "proxy.sock")
		err = p.ListenUnix(sb.proxySock)
	}
	if err != nil {
		sb.proxyErr = fmt.Errorf("sandbox network proxy: %w", err)
		return nil, sb.proxyErr
	}
	sb.proxy = p
	return p, nil
}

func (sb *sandboxState) holdGuards(dirs []string) {
	sb.mu.Lock()
	defer sb.mu.Unlock()
	for _, d := range dirs {
		sb.guards[d]++
	}
}

// releaseGuards removes the guard mount points no running command uses
// any more.
func (sb *sandboxState) releaseGuards(dirs []string) {
	sb.mu.Lock()
	defer sb.mu.Unlock()
	var free []string
	for _, d := range dirs {
		if sb.guards[d]--; sb.guards[d] <= 0 {
			delete(sb.guards, d)
			free = append(free, d)
		}
	}
	sandbox.RemoveGuards(free)
}

func realPath(p string) (string, bool) {
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", false
	}
	return r, true
}

func expandHome(p string) string {
	if strings.HasPrefix(p, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, p[2:])
		}
	}
	return p
}

// sandboxSpec builds the confinement of a session's command.
func (m *shellModule) sandboxSpec(roots []string, tmp string) sandbox.Spec {
	cfg := m.s.cfg
	var spec sandbox.Spec
	seen := map[string]bool{}
	addDir := func(p string) {
		if r, ok := realPath(p); ok && !seen[r] {
			if st, err := os.Stat(r); err == nil && st.IsDir() {
				seen[r] = true
				spec.WriteDirs = append(spec.WriteDirs, r)
			}
		}
	}
	for _, r := range roots {
		addDir(r)
	}
	sessionRoots := append([]string(nil), spec.WriteDirs...)
	addDir(tmp)
	for _, p := range m.sb.conf().Filesystem.AllowWrite {
		addDir(expandHome(p))
	}
	for _, r := range sessionRoots {
		for _, rel := range protectedInRoot {
			if p, ok := realPath(filepath.Join(r, rel)); ok {
				spec.ReadOnly = append(spec.ReadOnly, p)
			}
		}
		for _, rel := range guardedInRoot {
			p := filepath.Join(r, rel)
			if _, err := os.Lstat(p); os.IsNotExist(err) {
				spec.GuardDirs = append(spec.GuardDirs, p)
			}
		}
		if st, err := os.Stat(filepath.Join(r, ".git")); err == nil && st.IsDir() {
			if p := filepath.Join(r, ".git", "hooks"); !exists(p) {
				spec.GuardDirs = append(spec.GuardDirs, p)
			}
		}
	}
	// The daemon's own state: its database, tokens and control socket
	// (a sandboxed command must not reach the daemon to approve itself),
	// and the other sessions' temporary directories.
	m.sb.mu.Lock()
	private := m.sb.root
	m.sb.mu.Unlock()
	stateDirs, stateFiles := daemonStatePaths(cfg)
	for _, d := range append(stateDirs, cfg.Artifacts.Dir, private) {
		if r, ok := realPath(d); ok && d != "" {
			spec.HideDirs = append(spec.HideDirs, r)
		}
	}
	for _, f := range append(stateFiles, cfg.Socket.Path, cfg.Database.Path) {
		if r, ok := realPath(f); ok && f != "" && !withinAny(r, spec.HideDirs) {
			if st, err := os.Stat(r); err == nil && !st.IsDir() {
				spec.HideFiles = append(spec.HideFiles, r)
			}
		}
	}
	sort.Strings(spec.HideDirs)
	return spec
}

// withinAny reports whether p lies below one of dirs (a file inside a
// hidden directory is hidden with it).
func withinAny(p string, dirs []string) bool {
	for _, d := range dirs {
		if strings.HasPrefix(p, strings.TrimSuffix(d, "/")+"/") {
			return true
		}
	}
	return false
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// sandboxNetwork describes the network of sandboxed commands to the
// model.
func (sb *sandboxState) sandboxNetwork() string {
	if len(sb.conf().Network.AllowedDomains) == 0 {
		return "no network access"
	}
	return "network access only to these hosts, through a proxy set in HTTP_PROXY and HTTPS_PROXY: " +
		strings.Join(sb.conf().Network.AllowedDomains, ", ")
}

// describeSandbox fills the model-facing description of the sandbox
// (builtin.ShellConfig.Sandbox).
func (m *shellModule) describeSandbox() builtin.ShellSandbox {
	sb := m.sb
	if sb == nil || !sb.conf().Enabled || !sb.backendFor().Available() {
		return builtin.ShellSandbox{}
	}
	return builtin.ShellSandbox{Enabled: true, AllowEscape: sb.conf().AllowsUnsandboxed(), Network: sb.sandboxNetwork()}
}

// ---- status ----

// SandboxStatus is the result of sandbox.status.
type SandboxStatus struct {
	sandbox.Status
	Enabled bool `json:"enabled"`
	// Active: enabled and available, so commands run sandboxed.
	Active                   bool     `json:"active"`
	Missing                  []string `json:"missing"`
	AutoAllow                bool     `json:"auto_allow"`
	AllowUnsandboxedCommands bool     `json:"allow_unsandboxed_commands"`
	FailIfUnavailable        bool     `json:"fail_if_unavailable"`
	ExcludedCommands         []string `json:"excluded_commands"`
	// Managed: the managed settings set the sandbox, so sandbox.update
	// refuses to change it.
	Managed bool `json:"managed"`
	Network struct {
		// Mode is "none" (no network) or "proxy" (allowed domains only).
		Mode           string            `json:"mode"`
		AllowedDomains []string          `json:"allowed_domains"`
		DeniedDomains  []string          `json:"denied_domains"`
		Proxy          string            `json:"proxy,omitempty"`
		Blocked        []sandbox.Blocked `json:"blocked"`
	} `json:"network"`
	Filesystem struct {
		AllowWrite []string `json:"allow_write"`
		// Protected are the paths inside a session root that stay
		// read-only; Hidden the daemon's own paths a command cannot see.
		Protected []string `json:"protected"`
		Hidden    []string `json:"hidden"`
	} `json:"filesystem"`
	// Session fields, present when a session is named: where its
	// sandboxed commands may write.
	SessionID    string   `json:"session_id,omitempty"`
	WritableDirs []string `json:"writable_dirs,omitempty"`
	Tmpdir       string   `json:"tmpdir,omitempty"`
}

func orEmpty(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

// SandboxStatus reports the sandbox: configuration, availability,
// dependencies, recently blocked hosts and, with a session id, the
// session's writable directories.
func (s *Services) SandboxStatus(ctx context.Context, sessionID string) (SandboxStatus, error) {
	m := s.shellMod()
	if m == nil || m.sb == nil {
		return SandboxStatus{}, NewCodedError(codeUnavailable, "unavailable", "the shell area is not loaded in this daemon")
	}
	sb := m.sb
	b := sb.backendFor()
	out := SandboxStatus{Status: b.Status(), Enabled: sb.conf().Enabled}
	out.Active = out.Enabled && out.Available
	out.Missing = b.Status().Missing()
	out.AutoAllow, out.AllowUnsandboxedCommands = sb.conf().AutoAllow, sb.conf().AllowsUnsandboxed()
	out.FailIfUnavailable = sb.conf().FailIfUnavailable
	out.ExcludedCommands = orEmpty(sb.conf().ExcludedCommands)
	if st := s.settingsMod(); st != nil {
		out.Managed = st.sandboxManaged()
	}
	out.Network.Mode = "none"
	if len(sb.conf().Network.AllowedDomains) > 0 {
		out.Network.Mode = "proxy"
	}
	out.Network.AllowedDomains = orEmpty(sb.conf().Network.AllowedDomains)
	out.Network.DeniedDomains = orEmpty(sb.conf().Network.DeniedDomains)
	out.Network.Blocked = []sandbox.Blocked{}
	sb.mu.Lock()
	if sb.proxy != nil {
		out.Network.Blocked = sb.proxy.Blocked()
		if sb.proxySock != "" {
			out.Network.Proxy = "unix:" + sb.proxySock
		} else {
			out.Network.Proxy = fmt.Sprintf("127.0.0.1:%d", sb.proxyPort)
		}
	}
	sb.mu.Unlock()
	out.Filesystem.AllowWrite = orEmpty(sb.conf().Filesystem.AllowWrite)
	out.Filesystem.Protected = append([]string(nil), protectedInRoot...)
	hiddenDirs, hiddenFiles := daemonStatePaths(s.cfg)
	out.Filesystem.Hidden = append(append(hiddenDirs, hiddenFiles...), s.cfg.Socket.Path, s.cfg.Database.Path, s.cfg.Artifacts.Dir)
	if sessionID != "" {
		sess, err := s.SessionGet(ctx, sessionID)
		if err != nil {
			return SandboxStatus{}, err
		}
		out.SessionID = sess.ID
		dirs := append([]string{sess.WorkspacePath}, ExtraRoots(sess)...)
		if out.Active {
			if tmp, err := sb.sessionTmp(sess.ID); err == nil {
				out.Tmpdir = tmp
				dirs = append(dirs, tmp)
			}
		}
		for _, p := range sb.conf().Filesystem.AllowWrite {
			dirs = append(dirs, expandHome(p))
		}
		out.WritableDirs = dirs
	}
	return out, nil
}

// SandboxCapability is the sandbox entry of runtime.capabilities. When
// the sandbox is enabled (or sandbox.status ran) it reflects the probe,
// which starts bwrap once; otherwise only the dependencies are looked up
// and "probed" is false: "available" then says whether the required
// programs are installed, not that a sandbox starts.
func (s *Services) SandboxCapability() map[string]any {
	m := s.shellMod()
	if m == nil || m.sb == nil {
		return map[string]any{"enabled": false, "available": false, "probed": false, "platform": runtime.GOOS, "missing": []string{}, "errors": []string{}}
	}
	sb := m.sb
	var st sandbox.Status
	probed := sb.conf().Enabled || sb.probed.Load()
	if probed {
		st = sb.backendFor().Status()
	} else {
		st = sandbox.Inspect(sandbox.Options{BwrapPath: sb.conf().BwrapPath})
		st.Available = len(st.Missing()) == 0 && len(st.Errors) == 0
	}
	return map[string]any{
		"enabled": sb.conf().Enabled, "available": st.Available, "probed": probed, "platform": st.Platform,
		"backend": st.Backend, "tested": st.Tested, "missing": st.Missing(), "errors": st.Errors,
	}
}

// userConfigNames are the entries of ~/.sxh a user writes and installs:
// configuration, and the agents, commands, skills, plugins, output
// styles, rules, themes and profiles sessions use. A sandboxed command
// may read them, as it could when they were in ~/.config/sxh (a skill's
// scripts run in the sandbox).
var userConfigNames = map[string]bool{
	sxhhome.ConfigFile: true, sxhhome.SettingsFile: true, sxhhome.TUIFile: true, sxhhome.KeybindingsFile: true,
	sxhhome.AgentsDir: true, sxhhome.CommandsDir: true, sxhhome.SkillsDir: true, sxhhome.PluginsDir: true,
	sxhhome.OutputStylesDir: true, sxhhome.RulesDir: true, sxhhome.ThemesDir: true, sxhhome.ProfilesDir: true,
	"AGENTS.md": true, "instructions.md": true,
}

// daemonStatePaths lists what a sandboxed command must not see of the
// data directory: the daemon's database, tokens, credentials and the
// conversations, memory and files of every session. A data directory of
// its own is hidden whole. The default one, ~/.sxh, also holds the
// user's configuration (userConfigNames), which stays visible: every
// other entry is hidden, one by one, and so is the global state file
// beside the directory.
func daemonStatePaths(cfg *config.Config) (dirs, files []string) {
	data := cfg.DataDir
	if data == "" {
		return nil, nil
	}
	home := sxhhome.For(data)
	if filepath.Clean(data) != filepath.Clean(sxhhome.Dir()) {
		return []string{data}, nil
	}
	if home.Valid() && filepath.Dir(home.GlobalFile()) != filepath.Clean(data) {
		files = append(files, home.GlobalFile())
	}
	entries, err := os.ReadDir(data)
	if err != nil {
		return []string{data}, nil
	}
	for _, e := range entries {
		if userConfigNames[e.Name()] {
			continue
		}
		p := filepath.Join(data, e.Name())
		if st, err := os.Stat(p); err == nil && st.IsDir() {
			dirs = append(dirs, p)
		} else {
			files = append(files, p)
		}
	}
	return dirs, files
}
