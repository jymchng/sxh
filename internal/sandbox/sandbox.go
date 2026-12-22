package sandbox

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Backend names.
const (
	BackendBubblewrap  = "bubblewrap"
	BackendSandboxExec = "sandbox-exec"
)

// Dependency is one external program the sandbox uses.
type Dependency struct {
	Name     string `json:"name"`
	Path     string `json:"path,omitempty"`
	Found    bool   `json:"found"`
	Required bool   `json:"required"`
	Version  string `json:"version,omitempty"`
	Purpose  string `json:"purpose"`
	// Install is a hint for installing it.
	Install string `json:"install,omitempty"`
}

// Status describes whether commands can be sandboxed on this machine.
type Status struct {
	Platform string `json:"platform"`
	// Backend is the mechanism in use ("" when the platform has none).
	Backend   string `json:"backend"`
	Available bool   `json:"available"`
	// Tested is false for a backend that has never been exercised by the
	// project's tests (macOS sandbox-exec).
	Tested       bool         `json:"tested"`
	Dependencies []Dependency `json:"dependencies"`
	// Errors say why the sandbox cannot start; Warnings name weaker
	// guarantees.
	Errors   []string `json:"errors"`
	Warnings []string `json:"warnings"`
}

// Missing lists the required dependencies that were not found.
func (s Status) Missing() []string {
	out := []string{}
	for _, d := range s.Dependencies {
		if d.Required && !d.Found {
			out = append(out, d.Name)
		}
	}
	return out
}

// Options configures [New].
type Options struct {
	// BwrapPath names the bwrap to start instead of the system's
	// (Linux; the managed settings' sandbox.bwrapPath).
	BwrapPath string
	// WeakerNested probes without a fresh /proc mount (Linux,
	// sandbox.enableWeakerNestedSandbox).
	WeakerNested bool
}

// Spec describes one sandboxed command.
type Spec struct {
	// Argv is the command to confine.
	Argv []string
	// WriteDirs are the directories the command may write below (the
	// session roots, its private temporary directory). WriteFiles are
	// single existing files it may write.
	WriteDirs  []string
	WriteFiles []string
	// ReadOnly are existing paths inside the write directories that stay
	// read-only (hook and configuration directories).
	ReadOnly []string
	// GuardDirs are directories inside the write directories that do not
	// exist and must not be created by the command; an empty read-only
	// directory is mounted over each. The backend leaves an empty
	// directory behind on the host as the mount point: pass
	// Wrapped.Guards to [RemoveGuards] when the command has ended.
	GuardDirs []string
	// HideDirs are directories the command must not see at all (the
	// daemon's data directory); HideFiles single files (its socket).
	HideDirs  []string
	HideFiles []string
	// ReadFiles are single files the command reads although they lie in
	// a hidden directory (the shell snapshot).
	ReadFiles []string
	// ProxySocket, when set, is the Unix socket of the filtering proxy:
	// the command gets HTTP_PROXY and HTTPS_PROXY pointing at a bridge to
	// it. Empty means no network at all.
	ProxySocket string
	// ProxyPort is the proxy's loopback TCP port (macOS, where there is
	// no network namespace to bridge into).
	ProxyPort int

	// DenyRead are existing paths the command cannot read: a directory
	// reads as empty, a file as empty. AllowRead are existing paths
	// inside them that stay readable (and writable where they lie in a
	// write directory).
	DenyRead  []string
	AllowRead []string
	// PinDirs are existing directories inside the write directories that
	// the command may write in but not rename or remove: a closed path
	// lies below each, and moved away with its folder it would be open
	// to the next command.
	PinDirs []string
	// NoFilesystem leaves the file system as the daemon's user has it:
	// only the Hide and Read entries apply (sandbox.filesystem.disabled).
	NoFilesystem bool
	// AllowAllUnixSockets lets the command use Unix sockets (on Linux no
	// seccomp filter is installed). AllowUnixSockets names single socket
	// paths (macOS only: the Linux filter cannot see paths).
	AllowAllUnixSockets bool
	AllowUnixSockets    []string
	// AllowLocalBinding lets the command bind and reach localhost ports
	// (macOS; a Linux sandbox has its own loopback).
	AllowLocalBinding bool
	// AllowLocalPorts are the localhost TCP ports the command may
	// connect to (macOS, sandbox.network.allowLocalPorts): no binding
	// and no accepting.
	AllowLocalPorts []int
	// AllowMachLookup are more Mach service names the command may look
	// up (macOS; a trailing * matches a prefix). WeakerNetwork adds
	// com.apple.trustd.agent, AppleEvents the Apple Events services.
	AllowMachLookup []string
	WeakerNetwork   bool
	AppleEvents     bool
	// WeakerNested binds the host's /proc instead of mounting a fresh
	// one (Linux). NestedUserns lets the command create user namespaces
	// (Linux).
	WeakerNested bool
	NestedUserns bool
	// UnsetEnv are environment variables removed for the command.
	UnsetEnv []string
	// ObserveSocket, when set, is the Unix socket the monitor of refused
	// file writes reports to (Linux), and ObserveTag names this command
	// there. Each connection sends {"tag"} and then one
	// {"syscall","pid","path"} line per refused write.
	ObserveSocket string
	ObserveTag    string
	// ObserveLog, on macOS, is the suffix the system log is followed
	// for: the profile's refusals are logged with ObserveTag and it.
	ObserveLog string
}

// Wrapped is a confined command: run Argv instead of Spec.Argv.
type Wrapped struct {
	Argv   []string
	Guards []string
}

// ErrUnavailable is returned by [Backend.Wrap] when the sandbox cannot
// start on this machine.
var ErrUnavailable = errors.New("sandbox: not available on this machine")

// Backend wraps commands.
type Backend struct {
	status Status
	impl   platform
}

// platform is the per-OS implementation.
type platform interface {
	wrap(Spec) (Wrapped, error)
	// proxyAddr is where the command reaches the proxy ("" = no network).
	proxyAddr(Spec) string
}

// New probes the machine and returns its backend. The probe starts the
// sandbox once with a trivial command; ctx bounds it.
func New(ctx context.Context, o Options) *Backend {
	st, impl := probe(ctx, o)
	st.Platform = runtime.GOOS
	if st.Dependencies == nil {
		st.Dependencies = []Dependency{}
	}
	if st.Errors == nil {
		st.Errors = []string{}
	}
	if st.Warnings == nil {
		st.Warnings = []string{}
	}
	st.Available = impl != nil && len(st.Errors) == 0
	return &Backend{status: st, impl: impl}
}

// Inspect looks for the dependencies without starting a sandbox (cheap
// enough for every runtime.capabilities call). Available is left false:
// only [New] knows whether the sandbox actually starts.
func Inspect(o Options) Status {
	st := lookup(o)
	st.Platform = runtime.GOOS
	if st.Dependencies == nil {
		st.Dependencies = []Dependency{}
	}
	if st.Errors == nil {
		st.Errors = []string{}
	}
	if st.Warnings == nil {
		st.Warnings = []string{}
	}
	return st
}

// Status reports what the probe found.
func (b *Backend) Status() Status { return b.status }

// Available reports whether Wrap can confine commands.
func (b *Backend) Available() bool { return b.status.Available }

// Wrap confines one command.
func (b *Backend) Wrap(s Spec) (Wrapped, error) {
	if !b.status.Available || b.impl == nil {
		return Wrapped{}, ErrUnavailable
	}
	if len(s.Argv) == 0 {
		return Wrapped{}, errors.New("sandbox: empty command")
	}
	return b.impl.wrap(s)
}

// Env is the environment the command of s needs inside the sandbox: the
// proxy variables when it has a network. It is known before Wrap, so the
// caller can export it in the command it wraps.
func (b *Backend) Env(s Spec) []string {
	if b.impl == nil {
		return nil
	}
	if addr := b.impl.proxyAddr(s); addr != "" {
		return ProxyEnv(addr)
	}
	return nil
}

// sandboxNoProxy are the destinations sandboxed commands reach without
// the proxy: the sandbox's own loopback and the private ranges (Claude
// Code's sandbox runtime sets the same list).
const sandboxNoProxy = "localhost,127.0.0.1,::1,169.254.0.0/16,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16"

// ProxyEnv is the environment that sends a command's traffic to the
// proxy at addr ("127.0.0.1:port"), as Claude Code's sandbox runtime
// does: the HTTP proxy variables (upper and lower case, ALL_PROXY and
// GRPC_PROXY too), SOCKS for FTP and rsync, Docker's and the Google
// Cloud SDK's own variables, NO_PROXY for loopback and private ranges,
// and GIT_SSH_COMMAND tunnelling git's ssh through CONNECT.
func ProxyEnv(addr string) []string {
	u := "http://" + addr
	socks := "socks5h://" + addr
	host, port, _ := net.SplitHostPort(addr)
	env := []string{
		"SANDBOX_RUNTIME=1",
		"NO_PROXY=" + sandboxNoProxy, "no_proxy=" + sandboxNoProxy,
		"HTTP_PROXY=" + u, "HTTPS_PROXY=" + u, "http_proxy=" + u, "https_proxy=" + u,
		"ALL_PROXY=" + u, "all_proxy=" + u, "GRPC_PROXY=" + u, "grpc_proxy=" + u,
		"FTP_PROXY=" + socks, "ftp_proxy=" + socks, "RSYNC_PROXY=" + addr,
		"DOCKER_HTTP_PROXY=" + u, "DOCKER_HTTPS_PROXY=" + u,
		"CLOUDSDK_PROXY_TYPE=http", "CLOUDSDK_PROXY_ADDRESS=" + host, "CLOUDSDK_PROXY_PORT=" + port,
	}
	if self, err := os.Executable(); err == nil && !strings.ContainsAny(self, " '\"$`\\") {
		env = append(env, "GIT_SSH_COMMAND=ssh -o ControlMaster=no -o ControlPath=none -o ProxyCommand='"+self+" "+connectArg+" "+addr+" %h %p'")
	}
	return env
}

// within reports whether p is one of dirs or lies below one.
func within(p string, dirs []string) bool {
	for _, d := range dirs {
		if p == d || strings.HasPrefix(p, strings.TrimSuffix(d, "/")+"/") {
			return true
		}
	}
	return false
}

// depth orders mount operations and profile rules: shallow paths first.
func depth(p string) int { return strings.Count(strings.TrimRight(p, "/"), "/") }

// RemoveGuards removes the empty directories a sandboxed command left
// behind as mount points of its guard directories. A directory that is
// not empty (someone created content there outside the sandbox) stays.
// Anything else found there, a symbolic link (a linked .git/hooks or
// settings file) or a file, is not deleted but renamed to
// .<name>.sxh-sandbox-quarantine-<12 hex digits> beside it, so that
// nothing outside the sandbox follows it (Claude Code 2.1.348: "Fixed a
// symlinked .git/hooks or settings file sometimes being deleted after a
// sandboxed command on macOS and Linux; it is now renamed, and Claude
// tells you"). It returns the new names.
func RemoveGuards(dirs []string) (renamed []string) {
	for _, d := range dirs {
		fi, err := os.Lstat(d)
		if err != nil {
			continue
		}
		if fi.IsDir() {
			_ = os.Remove(d) // rmdir: fails on a non-empty directory
			continue
		}
		to := QuarantineName(d)
		if err := os.Rename(d, to); err == nil {
			renamed = append(renamed, to)
		}
	}
	return renamed
}

// QuarantineSuffix marks a guard entry RemoveGuards set aside (Claude
// Code's ".claude-sandbox-quarantine-").
const QuarantineSuffix = ".sxh-sandbox-quarantine-"

// QuarantineName is the name RemoveGuards gives the entry at path.
func QuarantineName(path string) string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+QuarantineSuffix+hex.EncodeToString(b[:]))
}

// QuarantineNote is what the model is told after RemoveGuards renamed
// entries (Claude Code's text, with sxh's name).
func QuarantineNote(renamed []string) string {
	if len(renamed) == 0 {
		return ""
	}
	return "sxh renamed one or more entries in a .git folder, or links to settings or other protected files, so that nothing outside the sandbox follows them. Each now has a name like .<name>" + QuarantineSuffix + "<id>: " + strings.Join(renamed, ", ")
}
