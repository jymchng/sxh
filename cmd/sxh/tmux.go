package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"

	"github.com/sxh-io/sxh/internal/runtimedir"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// tmuxLaunch runs `sxh -w [name] --tmux`: the worktree session opens in
// a tmux session of its own (a new window when sxh already runs inside
// tmux), named after the session, in the worktree's folder. The tmux
// client runs `sxh --resume <id>`, so quitting it leaves the session in
// sxh-daemon as any other.
func tmuxLaunch(ctx context.Context, link daemonlink.Link, sid string, stderr io.Writer) int {
	var sess struct {
		WorkspacePath string `json:"workspace_path"`
	}
	if err := link.Call(ctx, "session.get", map[string]any{"session_id": sid}, &sess); err != nil {
		fmt.Fprintln(stderr, "sxh: --tmux:", err)
		return exitError
	}
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		fmt.Fprintln(stderr, "Error: --tmux requires tmux to be installed")
		return exitError
	}
	self, err := os.Executable()
	if err != nil {
		fmt.Fprintln(stderr, "sxh: --tmux:", err)
		return exitError
	}
	args := tmuxArgs(os.Getenv("TMUX") != "", "sxh-"+runtimedir.SessionShort(sid), sess.WorkspacePath, self, sid)
	cmd := exec.Command(tmux, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, stderr
	if err := cmd.Run(); err != nil {
		fmt.Fprintln(stderr, "sxh: tmux:", err)
		return exitError
	}
	return exitOK
}

// tmuxArgs are tmux's arguments for the worktree session.
func tmuxArgs(insideTmux bool, name, dir, self, sid string) []string {
	if insideTmux {
		return []string{"new-window", "-n", name, "-c", dir, self, "--resume", sid}
	}
	return []string{"new-session", "-A", "-s", name, "-c", dir, self, "--resume", sid}
}
