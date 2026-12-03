package server_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
)

// ARCH-13: runtime.capabilities says where the socket lives.
func TestCapabilitiesReportRuntimeDir(t *testing.T) {
	e := startE1(t, func(c *config.Config) {
		c.Runtime = config.RuntimeInfo{
			Dir: filepath.Dir(c.Socket.Path), Source: "tmp",
			Refused: []config.RuntimeRefusal{{Dir: "/run/user/0/sxh/ab", Source: "XDG_RUNTIME_DIR", Reason: "'/run/user/0' belongs to another user"}},
		}
	})
	var caps struct {
		Features []string `json:"features"`
		Runtime  *struct {
			Dir     string `json:"dir"`
			Source  string `json:"source"`
			Socket  string `json:"socket"`
			Refused []struct {
				Dir    string `json:"dir"`
				Source string `json:"source"`
				Reason string `json:"reason"`
			} `json:"refused"`
		} `json:"runtime"`
	}
	if err := e.c.Do(context.Background(), "runtime.capabilities", map[string]any{}, &caps); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(" "+strings.Join(caps.Features, " ")+" ", " runtime_dir ") {
		t.Fatalf("feature runtime_dir missing: %v", caps.Features)
	}
	rt := caps.Runtime
	if rt == nil || rt.Socket != e.d.Socket || rt.Dir != filepath.Dir(e.d.Socket) || rt.Source != "tmp" {
		t.Fatalf("runtime: %+v", rt)
	}
	if len(rt.Refused) != 1 || rt.Refused[0].Source != "XDG_RUNTIME_DIR" || rt.Refused[0].Dir != "/run/user/0/sxh/ab" || rt.Refused[0].Reason == "" {
		t.Fatalf("refused: %+v", rt.Refused)
	}
}

// PERM-20 through a running daemon: a tool call that would write the
// daemon's own state is denied with the reason, and nothing is written.
func TestToolsCannotWriteDaemonState(t *testing.T) {
	e := startE1(t, nil)
	pid := filepath.Join(e.d.Dir, "sxh.pid")
	out := e.run("echo 1 > " + pid)
	if !strings.Contains(out, "denied") || !strings.Contains(out, "daemon's state file "+pid) {
		t.Fatalf("writing the pid file: %q", out)
	}
	if _, err := os.Lstat(pid); err == nil {
		t.Fatal("the pid file was written")
	}
	run := filepath.Join(e.d.Dir, "run")
	if out := e.run("mkdir -p " + run + " && touch " + filepath.Join(run, "sxh.sock")); !strings.Contains(out, "denied") || !strings.Contains(out, "daemon's folder "+run) {
		t.Fatalf("writing the runtime directory: %q", out)
	}
	if _, err := os.Lstat(run); err == nil {
		t.Fatal("the runtime directory was created by a tool")
	}
	// The socket the daemon listens on.
	if out := e.run("rm -f " + e.d.Socket); !strings.Contains(out, "denied") {
		t.Fatalf("removing the socket: %q", out)
	}
	if _, err := os.Lstat(e.d.Socket); err != nil {
		t.Fatalf("the socket is gone: %v", err)
	}
	// Ordinary commands still run.
	if out := e.run("echo fine"); !strings.Contains(out, "fine") {
		t.Fatalf("ordinary command: %q", out)
	}
}
