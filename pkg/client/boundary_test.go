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
		"internal/actor", "internal/workers", "internal/extensions", "internal/mods",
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

// HEAD-07: the terminal UI reaches sxh-daemon only through this SDK
// (internal/tui/daemonlink wraps Client.Do and Client.Subscribe): no TUI
// package opens a connection of its own, so every method and event the
// TUI uses is one a pkg/client program can use too.
func TestTUIUsesOnlyTheSDK(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain not on PATH")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(goBin, "list", "-f", "{{.ImportPath}} {{join .Imports \" \"}}", "./internal/tui/...")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	sdk := false
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		for _, imp := range f[1:] {
			switch imp {
			case "net", "net/http", "net/rpc", "net/rpc/jsonrpc":
				t.Errorf("%s opens connections itself (imports %s)", f[0], imp)
			case "github.com/sxh-io/sxh/pkg/client":
				if f[0] == "github.com/sxh-io/sxh/internal/tui/daemonlink" {
					sdk = true
				}
			}
		}
	}
	if !sdk {
		t.Error("internal/tui/daemonlink does not use pkg/client")
	}
}
