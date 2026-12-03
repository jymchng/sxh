package client_test

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// ARCH-01: the terminal UI (the sxh binary, its TUI and CLI packages) and
// this SDK reach the daemon only over the public protocol. Neither may
// link a daemon-side package: a store, the application services, the
// server, a provider adapter or the tool runtime. A new import of one
// fails here instead of slipping through review.
func TestClientsDoNotLinkDaemonInternals(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain not on PATH")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	forbidden := []string{
		"internal/storage", "internal/application", "internal/server", "internal/history",
		"internal/agents", "internal/providers", "internal/scheduler", "internal/procs",
		"internal/permissions", "internal/usage", "internal/messaging", "internal/tools",
		"internal/actor", "internal/workers", "internal/extensions",
	}
	for _, pkg := range []string{"./cmd/sxh", "./internal/tui/...", "./internal/cli/...", "./pkg/client/..."} {
		cmd := exec.Command(goBin, "list", "-deps", pkg)
		cmd.Dir = root
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("go list -deps %s: %v", pkg, err)
		}
		for _, dep := range strings.Fields(string(out)) {
			rel, ok := strings.CutPrefix(dep, "github.com/sxh-io/sxh/")
			if !ok {
				continue
			}
			for _, f := range forbidden {
				if rel == f || strings.HasPrefix(rel, f+"/") {
					t.Errorf("%s links the daemon package %s", pkg, dep)
				}
			}
		}
	}
}
