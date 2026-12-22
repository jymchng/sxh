//go:build linux

package sandbox

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

// bridgePort is where the bridge listens inside the sandbox's private
// network namespace (nothing else can hold the port there).
const bridgePort = 3128

type bubblewrap struct {
	path string
	self string // this executable, re-executed as the network bridge
	// noUserns: bwrap supports --disable-userns, so a sandboxed command
	// cannot create a user namespace and undo the mounts from there.
	noUserns bool
	// seccomp: commands run behind the filter of seccomp_linux.go (no
	// AF_UNIX sockets).
	seccomp bool
	// procBind: a fresh /proc cannot be mounted here; every command gets
	// the host's (the probe ran with Options.WeakerNested).
	procBind bool
}

// procArgs mounts /proc: a fresh one, or the host's for a nested
// sandbox that cannot mount one.
func procArgs(bind bool) []string {
	if bind {
		return []string{"--bind", "/proc", "/proc"}
	}
	return []string{"--proc", "/proc"}
}

func executable(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir() && st.Mode()&0o111 != 0
}

// SystemBinDirs are where the system's own programs live. The sandbox
// starts the bwrap found there whatever PATH says (Claude Code 2.1.346:
// "Changed (breaking) the sandbox to start your system's bwrap and socat
// even if others come first on PATH; managed sandbox.bwrapPath and
// sandbox.socatPath pick others"): PATH is the user's, and a project
// can prepend to it (direnv, a venv, node_modules/.bin), so a program
// named bwrap that comes first there must not become the sandbox.
var SystemBinDirs = []string{"/usr/bin", "/bin", "/usr/sbin", "/sbin", "/usr/local/bin"}

// lookPath is exec.LookPath (replaced in tests).
var lookPath = exec.LookPath

// findBwrap returns the system's bwrap. Where no system directory has
// one, the first bwrap on PATH serves (system false), with a warning: a
// machine whose bwrap is installed elsewhere keeps its sandbox, and the
// managed sandbox.bwrapPath names it for good.
func findBwrap() (path string, system bool) {
	for _, dir := range SystemBinDirs {
		if p := dir + "/bwrap"; executable(p) {
			return p, true
		}
	}
	if p, err := lookPath("bwrap"); err == nil {
		return p, false
	}
	return "", false
}

// lookup finds the dependencies without starting anything.
func lookup(o Options) Status {
	st := Status{Backend: BackendBubblewrap, Tested: true}
	bw := Dependency{
		Name: "bwrap", Required: true,
		Purpose: "bubblewrap: file-system and network isolation of sandboxed commands",
		Install: "apt install bubblewrap (or dnf install bubblewrap, pacman -S bubblewrap)",
	}
	switch {
	case o.BwrapPath != "":
		if executable(o.BwrapPath) {
			bw.Path, bw.Found = o.BwrapPath, true
		} else {
			st.Errors = append(st.Errors, "bubblewrap (bwrap) not executable at "+o.BwrapPath)
		}
	default:
		if p, system := findBwrap(); p == "" {
			st.Errors = append(st.Errors, "bubblewrap (bwrap) not installed")
		} else {
			bw.Path, bw.Found = p, true
			if !system {
				st.Warnings = append(st.Warnings, "bubblewrap was found only on PATH ("+p+"), not in a system directory ("+strings.Join(SystemBinDirs, ", ")+"): set sandbox.bwrapPath in the managed settings to name it")
			}
		}
	}
	// socat is what Claude Code bridges its proxy with. sxh bridges with
	// its own binary, so socat is reported for information only.
	so := Dependency{
		Name:    "socat",
		Purpose: "not needed by sxh: the daemon bridges the network proxy into the sandbox itself",
	}
	if p, err := exec.LookPath("socat"); err == nil {
		so.Path, so.Found = p, true
	}
	st.Dependencies = []Dependency{bw, so}
	return st
}

func probe(ctx context.Context, o Options) (Status, platform) {
	st := lookup(o)
	bw := st.Dependencies[0]
	if !bw.Found {
		return st, nil
	}
	pctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(pctx, bw.Path, "--version").Output(); err == nil {
		st.Dependencies[0].Version = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(out)), "bubblewrap"))
	}

	// Start it once: an installed bwrap still fails where unprivileged
	// user namespaces are switched off (a container, a hardened kernel,
	// an AppArmor policy without a bwrap profile).
	var stderr bytes.Buffer
	start := func(proc []string) error {
		stderr.Reset()
		args := append([]string{"--ro-bind", "/", "/", "--dev", "/dev"}, proc...)
		cmd := exec.CommandContext(pctx, bw.Path, append(args, "--unshare-net", "--unshare-pid", "--die-with-parent", "--", "/bin/sh", "-c", "exit 0")...)
		cmd.Stderr = &stderr
		return cmd.Run()
	}
	err := start(procArgs(false))
	procBind := false
	if err != nil && o.WeakerNested && start(procArgs(true)) == nil {
		// sandbox.enableWeakerNestedSandbox: this host (an unprivileged
		// container) cannot mount a fresh /proc.
		err, procBind = nil, true
		st.Warnings = append(st.Warnings, "a fresh /proc cannot be mounted here: sandboxed commands see the host's /proc (sandbox.enableWeakerNestedSandbox)")
	}
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 300 {
			msg = msg[:300]
		}
		if msg == "" {
			msg = err.Error()
		}
		st.Errors = append(st.Errors, "bubblewrap cannot start a sandbox here (are unprivileged user namespaces allowed?): "+msg)
		return st, nil
	}
	impl := &bubblewrap{path: bw.Path, procBind: procBind}
	// --disable-userns needs bubblewrap 0.8.0 or later, not setuid.
	strictArgs := append([]string{"--unshare-user", "--disable-userns", "--ro-bind", "/", "/", "--dev", "/dev"}, procArgs(procBind)...)
	strict := exec.CommandContext(pctx, bw.Path, append(strictArgs, "--unshare-net", "--unshare-pid", "--die-with-parent", "--", "/bin/sh", "-c", "exit 0")...)
	if strict.Run() == nil {
		impl.noUserns = true
	} else {
		st.Warnings = append(st.Warnings, "bubblewrap cannot disable user namespaces inside the sandbox (needs 0.8.0 or later, not setuid): a sandboxed command that creates one could undo the write restrictions")
	}
	self, err := os.Executable()
	if err != nil {
		self = ""
		st.Warnings = append(st.Warnings, "the daemon cannot find its own executable: sandboxed commands get no network even when domains are allowed, and can create Unix sockets")
	} else if !SeccompSupported() {
		st.Warnings = append(st.Warnings, "no seccomp filter for "+runtime.GOARCH+": sandboxed commands can connect to Unix sockets they can see")
	} else if err := exec.CommandContext(pctx, self, seccompArg, "--", "/bin/sh", "-c", "exit 0").Run(); err != nil {
		st.Warnings = append(st.Warnings, "the seccomp filter cannot be installed here ("+err.Error()+"): sandboxed commands can connect to Unix sockets they can see")
	} else {
		impl.seccomp = true
	}
	impl.self = self
	return st, impl
}

// mount is one bwrap mount operation on path.
type mount struct {
	path string
	args []string
}

// buried reports whether p cannot be read because it lies in a DenyRead
// directory and nothing between the two opens it again.
func (s Spec) buried(p string) bool {
	deepest := func(dirs []string) int {
		n := -1
		for _, d := range dirs {
			if within(p, []string{d}) && depth(d) > n {
				n = depth(d)
			}
		}
		return n
	}
	denied := deepest(s.DenyRead)
	return denied >= 0 && denied > max(deepest(s.AllowRead), deepest(s.WriteDirs))
}

func (b *bubblewrap) proxyAddr(s Spec) string {
	if s.ProxySocket == "" {
		return ""
	}
	return "127.0.0.1:" + strconv.Itoa(bridgePort)
}

func (b *bubblewrap) wrap(s Spec) (Wrapped, error) {
	args := []string{
		b.path,
		"--die-with-parent", "--unshare-pid", "--unshare-net", "--unshare-ipc",
	}
	// As Claude Code: a nested sandbox (the host's /proc) and a command
	// allowed its own user namespaces run without --disable-userns.
	weaker := s.WeakerNested || b.procBind
	if b.noUserns && !weaker && !s.NestedUserns {
		args = append(args, "--unshare-user", "--disable-userns")
	}
	for _, name := range s.UnsetEnv {
		args = append(args, "--unsetenv", name)
	}
	root := "--ro-bind"
	if s.NoFilesystem {
		root = "--bind"
	}
	args = append(args, root, "/", "/", "--dev", "/dev")
	args = append(args, procArgs(weaker)...)
	var ms []mount
	var late []string
	for _, d := range s.HideDirs {
		ms = append(ms, mount{d, []string{"--tmpfs", d}})
	}
	for _, f := range s.HideFiles {
		ms = append(ms, mount{f, []string{"--ro-bind", "/dev/null", f}})
	}
	if !s.NoFilesystem {
		for _, d := range s.WriteDirs {
			ms = append(ms, mount{d, []string{"--bind", d, d}})
		}
		for _, d := range s.PinDirs {
			// A mount point cannot be renamed or removed.
			ms = append(ms, mount{d, []string{"--bind", d, d}})
		}
		for _, f := range s.WriteFiles {
			ms = append(ms, mount{f, []string{"--bind", f, f}})
		}
		for _, p := range s.ReadOnly {
			// Below a path that cannot be read, the bind would open it.
			if !s.buried(p) {
				ms = append(ms, mount{p, []string{"--ro-bind", p, p}})
			}
		}
		for _, p := range s.DenyRead {
			if st, err := os.Stat(p); err != nil {
				continue
			} else if st.IsDir() {
				// Read-only once the paths opened again inside it are
				// mounted.
				ms = append(ms, mount{p, []string{"--tmpfs", p}})
				late = append(late, "--remount-ro", p)
			} else {
				ms = append(ms, mount{p, []string{"--ro-bind", "/dev/null", p}})
			}
		}
		for _, p := range s.AllowRead {
			// Open again inside a denied path, as it was: writable in a
			// write directory, unless a read-only path covers it.
			bind := "--ro-bind"
			if within(p, s.WriteDirs) && !within(p, s.ReadOnly) {
				bind = "--bind"
			}
			ms = append(ms, mount{p, []string{bind, p, p}})
		}
	} else {
		for _, f := range s.WriteFiles {
			ms = append(ms, mount{f, []string{"--bind", f, f}})
		}
	}
	for _, f := range s.ReadFiles {
		ms = append(ms, mount{f, []string{"--ro-bind", f, f}})
	}
	if !s.NoFilesystem {
		for _, d := range s.GuardDirs {
			ms = append(ms, mount{d, []string{"--tmpfs", d, "--remount-ro", d}})
		}
	}
	inner := s.Argv
	// sandbox.network.allowAllUnixSockets: no filter, as Claude Code.
	seccomp := b.seccomp && !s.AllowAllUnixSockets
	if seccomp {
		inner = append([]string{b.self, seccompArg, "--"}, inner...)
	}
	// The monitor of refused file writes stands above the filter: its
	// own system calls are not the command's.
	observe := b.self != "" && s.ObserveSocket != "" && !s.NoFilesystem && ObserveSupported()
	if observe {
		ms = append(ms, mount{s.ObserveSocket, []string{"--bind", s.ObserveSocket, s.ObserveSocket}})
		inner = append([]string{b.self, observeArg, s.ObserveSocket, s.ObserveTag, "--"}, inner...)
	}
	if b.self != "" && (seccomp || observe || s.ProxySocket != "") {
		// The helper must be reachable even inside a hidden directory.
		ms = append(ms, mount{b.self, []string{"--ro-bind", b.self, b.self}})
	}
	if s.ProxySocket != "" {
		if b.self == "" {
			return Wrapped{}, fmt.Errorf("sandbox: no executable to bridge the network proxy with")
		}
		// The socket and the bridge must be reachable even when their
		// directories are hidden.
		ms = append(ms, mount{s.ProxySocket, []string{"--bind", s.ProxySocket, s.ProxySocket}})
		inner = append([]string{b.self, bridgeArg, s.ProxySocket, strconv.Itoa(bridgePort), "--"}, inner...)
	}
	// A mount covers what was mounted below its path before it, so the
	// operations run from the shallowest path to the deepest: a hidden
	// directory inside a writable root stays hidden, a writable root
	// inside a hidden directory is visible. On equal depth the order
	// above holds (hide, write, read-only, deny read, allow read, guard).
	sort.SliceStable(ms, func(i, j int) bool { return depth(ms[i].path) < depth(ms[j].path) })
	for _, m := range ms {
		args = append(args, m.args...)
	}
	args = append(args, late...)
	guards := []string(nil)
	if !s.NoFilesystem {
		guards = append(guards, s.GuardDirs...)
	}
	return Wrapped{Argv: append(append(args, "--"), inner...), Guards: guards}, nil
}
