//go:build darwin

package sandbox

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// UNTESTED: this backend compiles (GOOS=darwin go build ./...) but has
// never been run; the project has no macOS machine. It follows the
// Seatbelt profile language as documented for sandbox-exec.

const sandboxExecPath = "/usr/bin/sandbox-exec"

type seatbelt struct{ path string }

func lookup(o Options) Status {
	st, _ := probe(context.Background(), o)
	return st
}

func probe(_ context.Context, _ Options) (Status, platform) {
	st := Status{Backend: BackendSandboxExec, Tested: false}
	dep := Dependency{
		Name: "sandbox-exec", Required: true,
		Purpose: "macOS Seatbelt: file-system and network isolation of sandboxed commands",
	}
	path := sandboxExecPath
	if _, err := os.Stat(path); err != nil {
		if p, lerr := exec.LookPath("sandbox-exec"); lerr == nil {
			path = p
		} else {
			st.Errors = append(st.Errors, "sandbox-exec not found")
			st.Dependencies = []Dependency{dep}
			return st, nil
		}
	}
	dep.Path, dep.Found = path, true
	st.Dependencies = []Dependency{dep}
	st.Warnings = append(st.Warnings, "the macOS sandbox backend is untested")
	return st, &seatbelt{path: path}
}

func sbString(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

func real(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

func (b *seatbelt) wrap(s Spec) (Wrapped, error) {
	var sb strings.Builder
	sb.WriteString("(version 1)\n(allow default)\n(deny file-write*)\n")
	sb.WriteString("(allow file-write* (literal \"/dev/null\") (literal \"/dev/tty\") (literal \"/dev/dtracehelper\"))\n")
	// The later of two matching rules wins, so the rules are emitted from
	// the shallowest path to the deepest, as the Linux backend orders its
	// mounts: a hidden directory inside a writable root stays hidden, a
	// writable directory inside a hidden one is usable.
	type rule struct {
		path, text string
	}
	var rs []rule
	add := func(paths []string, format string) {
		for _, p := range paths {
			r := real(p)
			rs = append(rs, rule{r, fmt.Sprintf(format, sbString(r))})
		}
	}
	add(s.HideDirs, "(deny file-read* file-write* (subpath %s))\n")
	add(s.HideFiles, "(deny file-read* file-write* network-outbound (literal %s))\n")
	add(s.WriteDirs, "(allow file-read* file-write* (subpath %s))\n")
	add(s.WriteFiles, "(allow file-read* file-write* (literal %s))\n")
	add(s.ReadOnly, "(deny file-write* (subpath %s))\n")
	add(s.ReadFiles, "(allow file-read* (literal %s))\n")
	add(s.GuardDirs, "(deny file-write* (subpath %s))\n")
	sort.SliceStable(rs, func(i, j int) bool { return depth(rs[i].path) < depth(rs[j].path) })
	for _, r := range rs {
		sb.WriteString(r.text)
	}
	sb.WriteString("(deny network*)\n")
	if s.ProxyPort > 0 {
		fmt.Fprintf(&sb, "(allow network-outbound (remote ip \"localhost:%d\"))\n", s.ProxyPort)
	}
	return Wrapped{Argv: append([]string{b.path, "-p", sb.String()}, s.Argv...)}, nil
}

func (b *seatbelt) proxyAddr(s Spec) string {
	if s.ProxyPort <= 0 {
		return ""
	}
	return "127.0.0.1:" + strconv.Itoa(s.ProxyPort)
}
