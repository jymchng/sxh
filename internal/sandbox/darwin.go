//go:build darwin

package sandbox

import (
	"context"
	"os"
	"os/exec"
	"strconv"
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

func (b *seatbelt) wrap(s Spec) (Wrapped, error) {
	return Wrapped{Argv: endWith(os.Getpid(), append(b.prefix(s), s.Argv...))}, nil
}

// prefix is what runs the command confined: env (to unset variables)
// and sandbox-exec with the profile.
func (b *seatbelt) prefix(s Spec) []string {
	var argv []string
	if len(s.UnsetEnv) > 0 {
		argv = append(argv, "/usr/bin/env")
		for _, name := range s.UnsetEnv {
			argv = append(argv, "-u", name)
		}
	}
	return append(argv, b.path, "-p", profile(s))
}

func (b *seatbelt) proxyAddr(s Spec) string {
	if s.ProxyPort <= 0 {
		return ""
	}
	return "127.0.0.1:" + strconv.Itoa(s.ProxyPort)
}
