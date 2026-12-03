package sandbox

import (
	"context"
	"errors"
	"os"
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
	// BwrapPath overrides the search for bwrap on PATH (Linux).
	BwrapPath string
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

// ProxyEnv is the environment that sends a command's HTTP and HTTPS
// traffic to the proxy at addr ("127.0.0.1:port").
func ProxyEnv(addr string) []string {
	u := "http://" + addr
	return []string{
		"HTTP_PROXY=" + u, "HTTPS_PROXY=" + u, "http_proxy=" + u, "https_proxy=" + u,
		"NO_PROXY=", "no_proxy=",
	}
}

// depth orders mount operations and profile rules: shallow paths first.
func depth(p string) int { return strings.Count(strings.TrimRight(p, "/"), "/") }

// RemoveGuards removes the empty directories a sandboxed command left
// behind as mount points of its guard directories. A directory that is
// not empty (someone created content there outside the sandbox) stays.
func RemoveGuards(dirs []string) {
	for _, d := range dirs {
		_ = os.Remove(d) // rmdir: fails on a non-empty directory
	}
}
