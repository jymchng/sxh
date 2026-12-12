package cli

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// CFG-23: `sxh config` is in the command tree, marked "(sxh only)", and
// hands its arguments (options and --help included) to the sxh-daemon
// binary, which holds the command (internal/settings/configcli): the
// client links no daemon package (ARCH-01).
func TestConfigCommandForwardsToTheDaemonBinary(t *testing.T) {
	cmd := configCommand()
	if !cmd.Raw || !strings.Contains(cmd.Summary, "(sxh only)") {
		t.Fatalf("config: raw=%v summary=%q", cmd.Raw, cmd.Summary)
	}
	found := false
	for _, c := range Tree() {
		if c.Name == "config" {
			found = true
		}
	}
	if !found {
		t.Fatal("config is not in the command tree")
	}
	old := configRun
	t.Cleanup(func() { configRun = old })
	var gotBin string
	var gotArgs []string
	configRun = func(bin string, args []string) error {
		gotBin, gotArgs = bin, args
		return nil
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "sxh-daemon"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	if code := configCmd([]string{"set", "model", "x", "--project", "--help"}); code != 0 {
		t.Fatalf("status %d", code)
	}
	if !strings.HasSuffix(gotBin, "sxh-daemon") || strings.Join(gotArgs, " ") != "set model x --project --help" {
		t.Fatalf("ran %s %v", gotBin, gotArgs)
	}
	// The command's exit status is the client's.
	configRun = func(string, []string) error { return exec.Command("/bin/sh", "-c", "exit 1").Run() }
	if code := configCmd([]string{"get", "model"}); code != 1 {
		t.Fatalf("status %d, want the command's 1", code)
	}
	configRun = func(string, []string) error { return errors.New("cannot start") }
	if code := configCmd(nil); code != 1 {
		t.Fatalf("status %d", code)
	}
	// Without the daemon binary the command says so.
	t.Setenv("PATH", t.TempDir())
	if code := configCmd([]string{"list"}); code != 1 {
		t.Fatalf("status %d without sxh-daemon", code)
	}
}
