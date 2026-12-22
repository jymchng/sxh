package application

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/sxh-io/sxh/internal/credstore"
	"github.com/sxh-io/sxh/internal/envx"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/sandbox"
	"github.com/sxh-io/sxh/internal/settings"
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
// sandbox. Existing ones are mounted read-only. The list is Claude Code
// 2.1.346's mandatory write protections (2.1.337 `lqt`, `oe`, `dqt`:
// ".git/hooks, .git/config, shell rc files, .mcp.json, .vscode/.idea,
// .claude/commands, .claude/agents" and the settings files), with sxh's
// .sxh beside Claude Code's .claude; .sxh/skills stays writable, as
// .claude/skills does (OWN-066, R10).
var protectedInRoot = []string{
	".sxh/settings.json", ".sxh/settings.local.json", ".sxh/commands", ".sxh/agents",
	".claude/settings.json", ".claude/settings.local.json", ".claude/commands", ".claude/agents",
	".mcp.json", ".git/hooks", ".git/config", ".gitmodules", ".gitconfig", ".vscode", ".idea",
	".bashrc", ".bash_profile", ".zshrc", ".zprofile", ".profile", ".ripgreprc",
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

	mu       sync.Mutex
	root     string // private directory: per-session TMPDIRs, cwd reports, proxy sockets
	rootErr  error
	proxySeq int
	// proxies has one filtering proxy per set of domain lists: sessions
	// of workspaces whose settings allow other hosts get their own.
	// They are per session: a host off the lists is asked about in the
	// session whose command reached for it (sandbox_ask.go).
	proxies map[string]*sandboxProxy
	guards  map[string]int // guard mount point -> running commands using it
	// guardMu is held while a command reads the project and takes its
	// guards, and while guards are removed (adoptGuards).
	guardMu sync.Mutex
	// sessions holds the hosts allowed for a session and its violations.
	sessions map[string]*sandboxSession
	// observer hears the file writes the sandbox refused (Linux,
	// sandbox_observe.go).
	observer       *sandboxObserver
	observerFailed bool
	// askTargets is where the entries of filesystem.ask have led
	// (earlierTargets).
	askTargets map[string][]string
}

// sandboxProxy is one filtering proxy and where it listens.
type sandboxProxy struct {
	// p is the daemon's filtering proxy (nil when no domain is allowed
	// and the user's own proxy carries the traffic).
	p *sandbox.Proxy
	// relay sends traffic to the user's own proxies (nil without
	// sandbox.network.httpProxyPort and socksProxyPort).
	relay *sandbox.Relay
	// sock and port are where sandboxed commands enter: the relay when
	// there is one, else the proxy.
	sock string
	port int
	err  error
}

// open is where the command of run enters the proxy: an entrance of its
// own (sandbox.Proxy.OpenRun), closed by shut, or the common one where
// the user's own proxy stands before the daemon's or none can be made.
func (px *sandboxProxy) open(run *sandboxRun) (sock string, port int, shut func()) {
	if px.p != nil && px.relay == nil {
		if px.sock != "" {
			sock = filepath.Join(filepath.Dir(px.sock), "r"+run.tag[:12]+".sock")
		}
		if port, shut, err := px.p.OpenRun(run.tag, sock); err == nil {
			return sock, port, shut
		}
	}
	return px.sock, px.port, func() {}
}

// close stops the proxy and its relay.
func (px *sandboxProxy) close() {
	if px.p != nil {
		px.p.Close()
	}
	if px.relay != nil {
		px.relay.Close()
	}
}

// proxyKey names the proxy of a session's network configuration.
func proxyKey(sessionID string, n config.SandboxNetwork) string {
	return sessionID + "\x00" + strings.Join(n.AllowedDomains, "\n") + "\x00" + strings.Join(n.DeniedDomains, "\n") + "\x00" + strings.Join(n.AskDomains, "\n") +
		fmt.Sprintf("\x00%d\x00%d\x00%t", n.HTTPProxyPort, n.SocksProxyPort, n.Asks())
}

// conf is the daemon's sandbox configuration: the daemon configuration
// and the user settings. A session's is confFor.
func (sb *sandboxState) conf() config.Sandbox {
	sb.cfgMu.RLock()
	defer sb.cfgMu.RUnlock()
	return sb.cfg
}

func (m *shellModule) initSandbox() {
	m.sb = &sandboxState{cfg: m.s.cfg.Sandbox, guards: map[string]int{}, proxies: map[string]*sandboxProxy{}}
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
	for _, px := range sb.proxies {
		px.close()
	}
	sb.proxies = map[string]*sandboxProxy{}
	sb.sessions = nil
	if sb.observer != nil {
		sb.observer.close()
		sb.observer = nil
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
		sb.backend = sandbox.New(ctx, sandbox.Options{BwrapPath: sb.conf().BwrapPath, WeakerNested: sb.conf().EnableWeakerNestedSandbox})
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

// confFor is a session's sandbox configuration, as Claude Code 2.1.337
// reads it from the merged settings (managed, flag, local, project, user:
// a scalar of the highest scope that sets it wins, lists add up) over the
// daemon's configuration. With the strict sandbox (allowUnsandboxedCommands
// false in the managed or --settings scope) excludedCommands comes only
// from the trusted scopes (managed, flag, user), as there.
func (m *shellModule) confFor(ctx context.Context, sessionID string) config.Sandbox {
	base := m.sb.conf()
	st := m.s.settingsMod()
	if sessionID == "" || st == nil {
		return base
	}
	sess, err := m.s.SessionGet(ctx, sessionID)
	if err != nil {
		return base
	}
	out := sandboxFromSettings(base, st.sessionSnapshot(ctx, sess.ID, sess.WorkspacePath))
	if len(out.Filesystem.Ask) > 0 {
		out.Filesystem.AskSession = m.sb.session(m.askSession(ctx, sess.ID)).allowedPaths()
	}
	return out
}

// sandboxFromSettings applies the sandbox keys of merged settings to the
// daemon's sandbox configuration (confFor).
func sandboxFromSettings(base config.Sandbox, snap *settings.Snapshot) config.Sandbox {
	if snap == nil || snap.Tree == nil {
		return base
	}
	v, ok := snap.Tree[settings.KeySandbox]
	if !ok {
		// The rules count without a sandbox key too (a saved
		// SandboxNetworkAccess(domain:...) "always" rule alone).
		f := &base.Filesystem
		f.Ask = askEntries(f.Ask, snap)
		f.Deny, _ = denyEntries(f.Deny, snap)
		f.Allow, _ = allowEntries(f.Allow, snap)
		return sandboxWithRules(base, snap)
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return base
	}
	out, err := config.SandboxWith(base, raw)
	if err != nil {
		return base
	}
	return sandboxWithRules(applySandboxScopes(base, out, snap), snap)
}

// sandboxStrict reports Claude Code's strict sandbox policy: the managed
// or --settings scope sets allowUnsandboxedCommands to false. Exclusions
// then come only from trusted settings, and /sandbox exclude writes the
// user settings.
func sandboxStrict(snap *settings.Snapshot) bool {
	if snap == nil {
		return false
	}
	e := snap.Entry("sandbox.allowUnsandboxedCommands")
	if e == nil {
		return false
	}
	for _, sc := range []settings.Scope{settings.ScopeManaged, settings.ScopeFlag} {
		if v, ok := e.ByScope[sc].(bool); ok && !v {
			return true
		}
	}
	return false
}

// classify decides how a command runs under a session's sandbox
// configuration cfg (confFor). unsandboxed is the call's
// dangerously_disable_sandbox.
func (sb *sandboxState) classify(cfg config.Sandbox, command string, unsandboxed bool) (sandboxMode, string) {
	if sb == nil || !cfg.Enabled {
		return sbOff, ""
	}
	if !sb.backendFor().Available() {
		st := sb.backend.Status()
		return sbUnavailable, sandboxUnavailablePrefix + strings.Join(st.Errors, "; ")
	}
	if permissions.CommandExcluded(cfg.ExcludedCommands, command) {
		return sbExcluded, sandboxExcludedNote
	}
	if unsandboxed && cfg.AllowsUnsandboxed() {
		return sbEscape, "run outside the sandbox on request (dangerously_disable_sandbox)"
	}
	return sbSandboxed, ""
}

// sandboxCall is the permission hook (permissions.SandboxFunc): it tells
// the permission service whether a shell call will run sandboxed.
func (m *shellModule) sandboxCall(ctx context.Context, req tools.CheckRequest) permissions.SandboxCall {
	// A Monitor command runs as Bash's would (builtin MonitorHooks.Shell),
	// so it follows Bash's sandbox rules, sandbox.auto_allow included
	// (Claude Code 2.1.349). A monitor of a process or a WebSocket runs
	// no command.
	if req.Tool != "Bash" && req.Tool != "Monitor" {
		return permissions.SandboxCall{}
	}
	var in struct {
		Command string `json:"command"`
	}
	_ = json.Unmarshal(req.Input, &in)
	if req.Tool == "Monitor" && strings.TrimSpace(in.Command) == "" {
		return permissions.SandboxCall{}
	}
	cfg := m.confFor(ctx, req.SessionID)
	mode, _ := m.sb.classify(cfg, in.Command, builtin.ShellAsksUnsandboxed(req.Input))
	switch mode {
	case sbSandboxed:
		return permissions.SandboxCall{Sandboxed: true, AutoAllow: cfg.AutoAllow}
	case sbEscape:
		return permissions.SandboxCall{Escape: true}
	case sbExcluded:
		// Claude Code 2.1.349: a command that sets a variable asks
		// before it runs outside the sandbox (and is refused where
		// nobody can answer) when the shell reads a startup file like
		// .zshenv for every command.
		if permissions.SetsVariable(in.Command) {
			lookup := m.s.SessionEnvLookup(ctx, req.SessionID)
			if lookup == nil {
				lookup = os.LookupEnv
			}
			if f := m.shell.EveryCommandStartupFile(lookup); f != "" {
				return permissions.SandboxCall{Escape: true, Reason: "sets a variable and runs outside the sandbox, and the shell reads " + f + " for every command"}
			}
		}
	}
	return permissions.SandboxCall{}
}

// privateRoot creates the daemon's private sandbox directory (short, so
// that the proxy socket path fits).
func (sb *sandboxState) privateRoot() (string, error) {
	sb.mu.Lock()
	defer sb.mu.Unlock()
	if sb.root == "" && sb.rootErr == nil {
		dir, err := os.MkdirTemp(envx.SandboxTmpBase(), "sxh-sandbox-") // CLAUDE_TMPDIR (fact 16:33)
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
	for k, px := range sb.proxies {
		if strings.HasPrefix(k, sessionID+"\x00") {
			px.close()
			delete(sb.proxies, k)
		}
	}
	delete(sb.sessions, sessionID)
	sb.mu.Unlock()
	if root != "" {
		_ = os.RemoveAll(filepath.Join(root, "tmp", sessionID))
	}
}

// proxyFor starts, on first use, the filtering proxy of a session with
// a set of domain lists (confFor) and returns it with its socket path
// (or TCP port on macOS). The proxy asks about a host off the lists
// unless network.strictAllowlist is set.
func (m *shellModule) proxyFor(sessionID string, network config.SandboxNetwork, ignore map[string][]string) (*sandboxProxy, error) {
	sb := m.sb
	root, err := sb.privateRoot()
	if err != nil {
		return nil, err
	}
	key := proxyKey(sessionID, network)
	ss := sb.session(sessionID)
	// The user answers for a subagent in the main session.
	main := sb.session(m.askSession(context.Background(), sessionID))
	sb.mu.Lock()
	defer sb.mu.Unlock()
	if px := sb.proxies[key]; px != nil {
		return px, px.err
	}
	px := &sandboxProxy{}
	sb.proxySeq++
	n := sb.proxySeq
	fail := func(err error) (*sandboxProxy, error) {
		px.close()
		px.p, px.relay = nil, nil
		px.err = fmt.Errorf("sandbox network proxy: %w", err)
		sb.proxies[key] = px
		return px, px.err
	}
	if len(network.AllowedDomains) > 0 || network.Asks() {
		allowed := append([]string(nil), network.AllowedDomains...)
		denied := append([]string(nil), network.DeniedDomains...)
		px.p = sandbox.NewProxy(func() ([]string, []string) {
			// The hosts the user allowed for the session count as
			// entries of the allow list.
			hosts := ss.allowedHosts()
			if main != ss {
				hosts = append(hosts, main.allowedHosts()...)
			}
			return append(hosts, allowed...), denied
		})
		if first := network.AskDomains; len(first) > 0 {
			px.p.SetAskFirst(func() ([]string, []string) {
				hosts := ss.allowedHosts()
				if main != ss {
					hosts = append(hosts, main.allowedHosts()...)
				}
				return first, hosts
			})
		}
		// So do the ones the command named (allowed_domains, auto mode).
		px.p.SetRunHosts(func(tag string) []string { return ss.run(tag).hosts })
		if network.Asks() {
			px.p.SetAsk(m.askSandboxHost(sessionID))
		}
		px.p.OnViolation(func(line, tag string) {
			run := ss.run(tag)
			m.recordViolation(sessionID, line, run.command, run.tag, ignore)
		})
		if runtime.GOOS == "darwin" {
			px.port, err = px.p.ListenTCP()
		} else {
			px.sock = filepath.Join(root, fmt.Sprintf("proxy%d.sock", n))
			err = px.p.ListenUnix(px.sock)
		}
		if err != nil {
			return fail(err)
		}
	}
	if network.OwnProxy() {
		// The user's own proxies carry the traffic (Claude Code: "used
		// instead of the proxy Claude Code runs"); the kind without one
		// still goes through the daemon's.
		px.relay = &sandbox.Relay{HTTPPort: network.HTTPProxyPort, SocksPort: network.SocksProxyPort}
		switch {
		case px.sock != "":
			px.relay.FallbackNetwork, px.relay.FallbackAddr = "unix", px.sock
		case px.port > 0:
			px.relay.FallbackNetwork, px.relay.FallbackAddr = "tcp", fmt.Sprintf("127.0.0.1:%d", px.port)
		}
		if runtime.GOOS == "darwin" {
			px.sock = ""
			px.port, err = px.relay.ListenTCP()
		} else {
			px.sock, px.port = filepath.Join(root, fmt.Sprintf("relay%d.sock", n)), 0
			err = px.relay.ListenUnix(px.sock)
		}
		if err != nil {
			return fail(err)
		}
	}
	sb.proxies[key] = px
	return px, nil
}

func (sb *sandboxState) holdGuards(dirs []string) {
	sb.mu.Lock()
	defer sb.mu.Unlock()
	for _, d := range dirs {
		sb.guards[d]++
	}
}

// adoptGuards makes spec share the mount points of commands that run now.
// Such a point is an empty directory on the disk while they run, so the
// next command's spec takes it for one of the project's and binds it
// read-only; when the other command ended first, the bind found nothing
// and the command did not start (Claude Code 2.1.354 fixed the same,
// D354-86). The caller holds sb.guardMu from the reading of the disk to
// holdGuards.
func (sb *sandboxState) adoptGuards(spec *sandbox.Spec) {
	sb.mu.Lock()
	defer sb.mu.Unlock()
	shared := func(p string) bool {
		if sb.guards[p] == 0 {
			return false
		}
		if entries, err := os.ReadDir(p); err != nil || len(entries) > 0 {
			return false // somebody filled it: it stays
		}
		if !slices.Contains(spec.GuardDirs, p) {
			spec.GuardDirs = append(spec.GuardDirs, p)
		}
		return true
	}
	spec.ReadOnly = slices.DeleteFunc(slices.Clone(spec.ReadOnly), shared)
	spec.DenyRead = slices.DeleteFunc(slices.Clone(spec.DenyRead), shared)
}

// releaseGuards removes the guard mount points no running command uses
// any more.
// It returns what it renamed rather than deleted (sandbox.RemoveGuards).
func (sb *sandboxState) releaseGuards(dirs []string) []string {
	sb.guardMu.Lock()
	defer sb.guardMu.Unlock()
	sb.mu.Lock()
	defer sb.mu.Unlock()
	var free []string
	for _, d := range dirs {
		if sb.guards[d]--; sb.guards[d] <= 0 {
			delete(sb.guards, d)
			free = append(free, d)
		}
	}
	return sandbox.RemoveGuards(free)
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

// sandboxSpec builds the confinement of a session's command. closed are
// the paths of filesystem.ask it keeps closed.
func (m *shellModule) sandboxSpec(sbCfg config.Sandbox, roots []string, tmp string) (_ sandbox.Spec, closed []closedPath) {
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
	workspace := ""
	if len(roots) > 0 {
		workspace = roots[0]
	}
	settingsDirs := len(spec.WriteDirs)
	var writeFiles []string
	for _, p := range append(slices.Clone(sbCfg.Filesystem.AllowWrite), sbCfg.Filesystem.Allow...) {
		q := sandboxPath(p, workspace)
		if st, err := os.Stat(q); err != nil || !st.Mode().IsRegular() {
			addDir(q)
		} else if r, ok := realPath(q); ok {
			writeFiles = append(writeFiles, r)
		}
	}
	fs, net := sbCfg.Filesystem, sbCfg.Network
	spec.NoFilesystem = fs.Disabled
	spec.AllowAllUnixSockets, spec.AllowLocalBinding = net.AllowAllUnixSockets, net.AllowLocalBinding
	spec.AllowLocalPorts = openLocalPorts(net.AllowLocalPorts, net.DeniedDomains)
	for _, p := range net.AllowUnixSockets {
		spec.AllowUnixSockets = append(spec.AllowUnixSockets, sandboxPath(p, workspace))
	}
	spec.AllowMachLookup = net.AllowMachLookup
	spec.WeakerNetwork, spec.AppleEvents = sbCfg.EnableWeakerNetworkIsolation, sbCfg.AllowAppleEvents
	spec.WeakerNested, spec.NestedUserns = sbCfg.EnableWeakerNestedSandbox, sbCfg.AllowNestedUserNamespaces
	spec.UnsetEnv = sbCfg.Credentials.Names()
	// denyWrite: an existing path is read-only; one that does not exist
	// yet, inside a writable directory, cannot be created.
	for _, p := range fs.DenyWrite {
		found := sandboxPaths(p, workspace)
		spec.ReadOnly = append(spec.ReadOnly, found...)
		if q := sandboxPath(p, workspace); len(found) == 0 && !strings.ContainsAny(q, "*?[") && exists(filepath.Dir(q)) && withinAny(q, spec.WriteDirs) {
			spec.GuardDirs = append(spec.GuardDirs, q)
		}
	}
	// denyRead and the credential files (a masked one is hidden as a
	// denied one is: sxh has no masking).
	credentials := []string{}
	for _, p := range sbCfg.Credentials.Paths() {
		credentials = append(credentials, sandboxPaths(p, workspace)...)
	}
	for _, p := range fs.DenyRead {
		spec.DenyRead = append(spec.DenyRead, sandboxPaths(p, workspace)...)
	}
	spec.DenyRead = append(spec.DenyRead, credentials...)
	ask := askContext{workspace: workspace, roots: sessionRoots, denied: slices.Clone(spec.DenyRead)}
	ask.tmp, _ = realPath(tmp)
	var allowRead []string
	// sandbox.credentials.preset "standard" (the default, Claude Code
	// 2.1.341): the known credential stores are denied as denyRead
	// denies them, and allowRead can open one again.
	if sbCfg.Credentials.HidesStores() {
		home, _ := os.UserHomeDir()
		stores, readable := config.CredentialStores(home)
		for _, p := range stores {
			if r, ok := realPath(p); ok {
				ask.stores = append(ask.stores, r)
			}
		}
		spec.DenyRead = append(spec.DenyRead, ask.stores...)
		for _, p := range readable {
			if r, ok := realPath(p); ok && !containsString(credentials, r) {
				allowRead = append(allowRead, r)
			}
		}
	}
	for _, p := range fs.AllowRead {
		for _, q := range sandboxReadPaths(p, workspace) {
			// A credential file stays hidden.
			if !containsString(credentials, q) && !withinAny(q, credentials) {
				allowRead = append(allowRead, q)
				ask.allowRead = append(ask.allowRead, q)
			}
		}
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
	// sxh's own programs stay read-only where they lie in a writable
	// directory (Claude Code 2.1.346: "Changed the sandbox on macOS and
	// Linux to keep Claude Code's own program read-only"): a sandboxed
	// command must not replace what runs outside the sandbox next.
	spec.ReadOnly = withOwnExecutables(spec.ReadOnly, spec.WriteDirs)
	// What may not be written stays so whatever the settings allow in it.
	allowed := slices.Clone(spec.WriteDirs[settingsDirs:])
	spec.WriteDirs = append(spec.WriteDirs[:settingsDirs:settingsDirs], slices.DeleteFunc(allowed, func(d string) bool { return within(d, spec.ReadOnly) })...)
	for _, f := range writeFiles {
		if !within(f, spec.ReadOnly) {
			spec.WriteFiles = append(spec.WriteFiles, f)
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
	// allowRead opens the settings' denied paths again, never the
	// daemon's own state.
	for _, p := range allowRead {
		if !containsString(spec.HideDirs, p) && !withinAny(p, spec.HideDirs) && !containsString(spec.HideFiles, p) {
			spec.AllowRead = append(spec.AllowRead, p)
		}
	}
	closed = m.closePaths(&spec, fs, ask)
	return spec, closed
}

// withOwnExecutables adds sxh's own programs that lie in a writable
// directory to the read-only paths (Claude Code 2.1.346: the sandbox
// keeps Claude Code's own program read-only).
func withOwnExecutables(readOnly, writeDirs []string) []string {
	for _, exe := range ownExecutables() {
		if withinAny(exe, writeDirs) && !containsString(readOnly, exe) {
			readOnly = append(readOnly, exe)
		}
	}
	return readOnly
}

// ownExecutables lists sxh's own programs on this machine, with links
// resolved: the running daemon, the sxh and sxh-daemon beside it, and
// the ones PATH finds. A variable for tests.
var ownExecutables = func() []string {
	var out []string
	add := func(p string) {
		if p == "" {
			return
		}
		r, ok := realPath(p)
		if !ok || containsString(out, r) {
			return
		}
		if st, err := os.Stat(r); err == nil && st.Mode().IsRegular() {
			out = append(out, r)
		}
	}
	if self, err := os.Executable(); err == nil {
		add(self)
		for _, name := range []string{"sxh", "sxh-daemon"} {
			add(filepath.Join(filepath.Dir(self), name))
		}
	}
	for _, name := range []string{"sxh", "sxh-daemon"} {
		if p, err := exec.LookPath(name); err == nil {
			if abs, err := filepath.Abs(p); err == nil {
				add(abs)
			}
		}
	}
	return out
}

// sandboxPath is a path of the sandbox settings as written: ~ is the
// home directory, and a relative path is taken from the workspace. A
// path that ends in a space names exactly that name: only leading
// blanks are dropped (Claude Code 2.1.349: "allowRead and allowWrite
// open only that exact name, so remove stray spaces from them").
func sandboxPath(p, workspace string) string {
	p = expandHome(strings.TrimLeft(p, " \t\r\n"))
	if p == "~" {
		if h, err := os.UserHomeDir(); err == nil {
			p = h
		}
	}
	if !filepath.IsAbs(p) && workspace != "" {
		p = filepath.Join(workspace, p)
	}
	return filepath.Clean(p)
}

// sandboxPaths lists the existing paths a sandbox setting names, with
// symbolic links resolved: the path itself, or the matches of a glob.
func sandboxPaths(p, workspace string) []string {
	p = sandboxPath(p, workspace)
	if p == "" || !filepath.IsAbs(p) {
		return nil
	}
	found := []string{p}
	if strings.ContainsAny(p, "*?[") {
		found, _ = filepath.Glob(p)
	}
	var out []string
	for _, q := range found {
		if r, ok := realPath(q); ok && r != "/" {
			out = append(out, r)
		}
	}
	return out
}

// sandboxReadPaths lists what an allowRead entry opens again: the
// paths of sandboxPaths and, for an entry that is itself a symbolic
// link, the link's own place as well. A key that is a link inside a
// hidden ~/.ssh (dotfiles managers make such links) is read through
// that place: with only its target opened, the name inside ~/.ssh is
// gone and ssh finds no key (Claude Code 2.1.346: "Fixed Git over SSH
// failing in the sandbox despite allowRead on your key, when ~/.ssh or
// its files are symlinks or allowRead also lists ~"). The sandbox binds
// the target's content at the link's place.
func sandboxReadPaths(p, workspace string) []string {
	p = sandboxPath(p, workspace)
	if p == "" || !filepath.IsAbs(p) {
		return nil
	}
	found := []string{p}
	if strings.ContainsAny(p, "*?[") {
		found, _ = filepath.Glob(p)
	}
	var out []string
	add := func(q string) {
		if q != "/" && !containsString(out, q) {
			out = append(out, q)
		}
	}
	for _, q := range found {
		r, ok := realPath(q)
		if !ok {
			continue
		}
		add(r)
		if fi, err := os.Lstat(q); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			if dir, ok := realPath(filepath.Dir(q)); ok {
				add(filepath.Join(dir, filepath.Base(q)))
			}
		}
	}
	return out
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
func sandboxNetwork(cfg config.Sandbox) string {
	n := cfg.Network
	hosts := "network access only to these hosts, through a proxy set in HTTP_PROXY and HTTPS_PROXY: " +
		strings.Join(n.AllowedDomains, ", ")
	if n.Asks() {
		// A host off the list is put to the user by the proxy.
		hosts = "network access through a proxy set in HTTP_PROXY and HTTPS_PROXY; a connection to a host that is not on this list waits for the user's approval: " +
			strings.Join(n.AllowedDomains, ", ")
		if len(n.AllowedDomains) == 0 {
			hosts = "network access through a proxy set in HTTP_PROXY and HTTPS_PROXY; a connection to any host waits for the user's approval"
		}
	}
	switch {
	case !n.HasNetwork():
		return "no network access"
	case !n.OwnProxy():
		return hosts
	case n.HTTPProxyPort > 0 && n.SocksProxyPort > 0, len(n.AllowedDomains) == 0 && !n.Asks():
		return "network access through the user's own proxy, set in HTTP_PROXY and HTTPS_PROXY"
	}
	if n.Asks() {
		return "network access through the user's own proxy, set in HTTP_PROXY and HTTPS_PROXY; other traffic " + strings.TrimPrefix(hosts, "network access ")
	}
	return "network access through the user's own proxy, set in HTTP_PROXY and HTTPS_PROXY; other traffic only to these hosts: " +
		strings.Join(n.AllowedDomains, ", ")
}

// describeSandbox fills the model-facing description of a session's
// sandbox (builtin.ShellConfig.Sandbox).
func (m *shellModule) describeSandbox(ctx context.Context, sessionID string) builtin.ShellSandbox {
	sb := m.sb
	if sb == nil {
		return builtin.ShellSandbox{}
	}
	cfg := m.confFor(ctx, sessionID)
	if !cfg.Enabled || !sb.backendFor().Available() {
		return builtin.ShellSandbox{}
	}
	return builtin.ShellSandbox{Enabled: true, AllowEscape: cfg.AllowsUnsandboxed(), Network: sandboxNetwork(cfg)}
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
		// Mode is "none" (no network), "proxy" (allowed domains only) or
		// "own_proxy" (the user's own proxy carries the traffic).
		Mode           string            `json:"mode"`
		AllowedDomains []string          `json:"allowed_domains"`
		DeniedDomains  []string          `json:"denied_domains"`
		Proxy          string            `json:"proxy,omitempty"`
		Blocked        []sandbox.Blocked `json:"blocked"`
		// Asks: a host off the allow list is put to the user (false
		// with network.strictAllowlist: it is refused). SessionHosts
		// are the hosts the user allowed for the named session.
		Asks         bool     `json:"asks"`
		SessionHosts []string `json:"session_hosts,omitempty"`
		// The user's own proxies, and what else the network settings
		// open.
		HTTPProxyPort       int      `json:"http_proxy_port,omitempty"`
		SocksProxyPort      int      `json:"socks_proxy_port,omitempty"`
		AllowAllUnixSockets bool     `json:"allow_all_unix_sockets,omitempty"`
		AllowUnixSockets    []string `json:"allow_unix_sockets,omitempty"`
		AllowLocalBinding   bool     `json:"allow_local_binding,omitempty"`
		AllowMachLookup     []string `json:"allow_mach_lookup,omitempty"`
	} `json:"network"`
	Filesystem struct {
		AllowWrite []string `json:"allow_write"`
		// DenyWrite, DenyRead and AllowRead are the settings' lists;
		// Disabled: no file-system isolation.
		DenyWrite []string `json:"deny_write,omitempty"`
		DenyRead  []string `json:"deny_read,omitempty"`
		AllowRead []string `json:"allow_read,omitempty"`
		Disabled  bool     `json:"disabled,omitempty"`
		// Ask are the entries of filesystem.ask, SessionPaths the ones
		// the user allowed for the named session.
		Ask          config.SandboxAskList `json:"ask,omitempty"`
		SessionPaths []string              `json:"session_paths,omitempty"`
		// CredentialStores are the credential stores hidden from
		// sandboxed commands (sandbox.credentials.preset "standard")
		// and CredentialReadable the files inside them that stay
		// readable (~/.ssh/known_hosts, allowed_signers, *.pub).
		CredentialStores   []string `json:"credential_stores,omitempty"`
		CredentialReadable []string `json:"credential_readable,omitempty"`
		// Protected are the paths inside a session root that stay
		// read-only; Hidden the daemon's own paths a command cannot see.
		Protected []string `json:"protected"`
		Hidden    []string `json:"hidden"`
	} `json:"filesystem"`
	// CredentialFiles are hidden from sandboxed commands and
	// CredentialEnv unset for them (sandbox.credentials).
	CredentialFiles []string `json:"credential_files,omitempty"`
	CredentialEnv   []string `json:"credential_env,omitempty"`
	// Weaker lists the settings that loosen the sandbox
	// ("enableWeakerNestedSandbox", "allowNestedUserNamespaces", ...).
	Weaker []string `json:"weaker,omitempty"`
	// Violations are the operations the sandbox refused in the named
	// session (the last 100, oldest first) and ViolationsTotal their
	// count since the session's first sandboxed command.
	Violations      []SandboxViolation `json:"violations"`
	ViolationsTotal int                `json:"violations_total"`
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
	cfg := m.confFor(ctx, sessionID)
	b := sb.backendFor()
	out := SandboxStatus{Status: b.Status(), Enabled: cfg.Enabled}
	out.Active = out.Enabled && out.Available
	out.Missing = b.Status().Missing()
	out.AutoAllow, out.AllowUnsandboxedCommands = cfg.AutoAllow, cfg.AllowsUnsandboxed()
	out.FailIfUnavailable = cfg.FailIfUnavailable
	out.ExcludedCommands = orEmpty(cfg.ExcludedCommands)
	if st := s.settingsMod(); st != nil {
		out.Managed = st.sandboxManaged()
	}
	out.Network.Mode = "none"
	if len(cfg.Network.AllowedDomains) > 0 || cfg.Network.Asks() {
		out.Network.Mode = "proxy"
	}
	out.Network.Asks = cfg.Network.Asks()
	if cfg.Network.OwnProxy() {
		out.Network.Mode = "own_proxy"
	}
	n, f := cfg.Network, cfg.Filesystem
	out.Network.HTTPProxyPort, out.Network.SocksProxyPort = n.HTTPProxyPort, n.SocksProxyPort
	out.Network.AllowAllUnixSockets, out.Network.AllowUnixSockets = n.AllowAllUnixSockets, n.AllowUnixSockets
	out.Network.AllowLocalBinding, out.Network.AllowMachLookup = n.AllowLocalBinding, n.AllowMachLookup
	out.Filesystem.DenyWrite, out.Filesystem.DenyRead, out.Filesystem.AllowRead = f.DenyWrite, f.DenyRead, f.AllowRead
	out.Filesystem.Disabled = f.Disabled
	out.Filesystem.Ask, out.Filesystem.SessionPaths = f.Ask, f.AskSession
	// filesystem.allow and deny, with the lists they work as.
	for _, d := range f.Deny {
		out.Filesystem.DenyWrite = config.UnionStrings(out.Filesystem.DenyWrite, []string{d.Path})
		if !d.WriteOnly {
			out.Filesystem.DenyRead = config.UnionStrings(out.Filesystem.DenyRead, []string{d.Path})
		}
	}
	if cfg.Credentials.HidesStores() && !f.Disabled {
		home, _ := os.UserHomeDir()
		out.Filesystem.CredentialStores, out.Filesystem.CredentialReadable = config.CredentialStores(home)
	}
	out.CredentialFiles, out.CredentialEnv = cfg.Credentials.Paths(), cfg.Credentials.Names()
	for name, on := range map[string]bool{
		"enableWeakerNestedSandbox": cfg.EnableWeakerNestedSandbox, "allowNestedUserNamespaces": cfg.AllowNestedUserNamespaces,
		"enableWeakerNetworkIsolation": cfg.EnableWeakerNetworkIsolation, "allowAppleEvents": cfg.AllowAppleEvents,
		"network.allowAllUnixSockets": n.AllowAllUnixSockets, "filesystem.disabled": f.Disabled,
	} {
		if on {
			out.Weaker = append(out.Weaker, name)
		}
	}
	sort.Strings(out.Weaker)
	out.Network.AllowedDomains = orEmpty(cfg.Network.AllowedDomains)
	out.Network.DeniedDomains = orEmpty(cfg.Network.DeniedDomains)
	out.Network.Blocked = []sandbox.Blocked{}
	key := proxyKey(sessionID, cfg.Network)
	sb.mu.Lock()
	for k, px := range sb.proxies {
		if px.p != nil && (sessionID == "" || strings.HasPrefix(k, sessionID+"\x00")) {
			out.Network.Blocked = append(out.Network.Blocked, px.p.Blocked()...)
		}
		if k != key || px.err != nil {
			continue
		}
		if px.sock != "" {
			out.Network.Proxy = "unix:" + px.sock
		} else {
			out.Network.Proxy = fmt.Sprintf("127.0.0.1:%d", px.port)
		}
	}
	sb.mu.Unlock()
	out.Violations = []SandboxViolation{}
	if sessionID != "" {
		ss := sb.session(sessionID)
		out.Network.SessionHosts = ss.allowedHosts()
		out.Violations, out.ViolationsTotal = ss.list(0)
	}
	out.Filesystem.AllowWrite = orEmpty(config.UnionStrings(cfg.Filesystem.AllowWrite, cfg.Filesystem.Allow))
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
		for _, p := range out.Filesystem.AllowWrite {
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
// data directory: the daemon's database, tokens and the conversations,
// memory and files of every session. A data directory of its own is
// hidden whole. The default one, ~/.sxh, also holds the user's
// configuration (userConfigNames), which stays visible, and the stored
// credentials (credentialNames), which stay readable as Claude Code's
// sandbox leaves its ~/.claude/.credentials.json readable (it hides a
// credentials file only when sandbox.credentials.files names it;
// OWN-066): every other entry is hidden, one by one, and so is the
// global state file beside the directory.
func daemonStatePaths(cfg *config.Config) (dirs, files []string) {
	return daemonStateEntries(cfg)
}

// credentialNames are the stored credentials of ~/.sxh: the sign-in
// tokens and the API keys `sxh auth set` keeps in a file, with the salt
// of their ids.
var credentialNames = map[string]bool{
	sxhhome.CredentialsFile: true, credstore.FileName: true, credstore.MetaName: true,
}

func daemonStateEntries(cfg *config.Config) (dirs, files []string) {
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
		if userConfigNames[e.Name()] || credentialNames[e.Name()] {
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
