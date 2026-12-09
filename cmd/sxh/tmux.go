package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// `sxh -w [name] --tmux`, as Claude Code 2.1.337's `claude -w --tmux`
// (bundle gca, Oi): the worktree session opens in a tmux session named
// `<repo>_<worktree branch>`, in the worktree's folder. The tmux client
// runs `sxh --resume <id>`, so quitting it leaves the session in
// sxh-daemon as any other. The session's metadata records the tmux
// session, so that ExitWorktree ends it on `remove` and names it on
// `keep`. sxh has no iTerm2 native panes (--tmux=classic is the only
// mode).

// MetaTmuxSession mirrors application.MetaTmuxSession.
const metaTmuxSession = "tmux_session"

// tmuxUntrustedError is Claude Code's refusal of `-w --tmux` in a
// workspace whose trust was not accepted (with sxh's name).
const tmuxUntrustedError = "Workspace trust not yet accepted. Run `sxh` once in this directory and accept the trust dialog, then retry with --worktree."

// tmuxMissingError is Claude Code's error when `tmux -V` fails ("" when
// tmux runs): `Error: tmux is not installed.` and how to install it.
func tmuxMissingError() string {
	if runtime.GOOS == "windows" {
		return "Error: --tmux is not supported on Windows"
	}
	if exec.Command("tmux", "-V").Run() == nil {
		return ""
	}
	hint := "Install tmux using your system package manager."
	switch runtime.GOOS {
	case "darwin":
		hint = "Install tmux with: brew install tmux"
	case "linux":
		hint = "Install tmux with: sudo apt install tmux (Debian/Ubuntu) or sudo dnf install tmux (Fedora/RHEL)"
	}
	return "Error: tmux is not installed.\n" + hint
}

// tmuxWorktreeName is the worktree name Claude Code makes up for
// `-w --tmux` without a name: `<swift|bright|calm|keen|bold>-<fox|owl|
// elm|oak|ray>-<4 base36>`.
func tmuxWorktreeName() string {
	adj := []string{"swift", "bright", "calm", "keen", "bold"}
	noun := []string{"fox", "owl", "elm", "oak", "ray"}
	pick := func(n int) int {
		v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
		if err != nil {
			return 0
		}
		return int(v.Int64())
	}
	const digits = "0123456789abcdefghijklmnopqrstuvwxyz"
	tail := make([]byte, 4)
	for i := range tail {
		tail[i] = digits[pick(len(digits))]
	}
	return adj[pick(len(adj))] + "-" + noun[pick(len(noun))] + "-" + string(tail)
}

// tmuxSessionName is Claude Code's XWr: `<repo folder>_<branch>` with
// `/`, `.` and `#` replaced by `_` (the branch is `worktree-<name>`).
func tmuxSessionName(repoRoot, branch string) string {
	return strings.NewReplacer("/", "_", ".", "_", "#", "_").Replace(filepath.Base(repoRoot) + "_" + branch)
}

// tmuxLaunch opens the worktree session sid in its tmux session.
func tmuxLaunch(ctx context.Context, link daemonlink.Link, sid string, stderr io.Writer) int {
	var sess struct {
		WorkspacePath string            `json:"workspace_path"`
		Metadata      map[string]string `json:"metadata"`
	}
	if err := link.Call(ctx, "session.get", map[string]any{"session_id": sid}, &sess); err != nil {
		fmt.Fprintln(stderr, "sxh: --tmux:", err)
		return exitError
	}
	if msg := tmuxMissingError(); msg != "" {
		fmt.Fprintln(stderr, msg)
		return exitError
	}
	self, err := os.Executable()
	if err != nil {
		fmt.Fprintln(stderr, "sxh: --tmux:", err)
		return exitError
	}
	repo, branch := sess.Metadata["worktree_repo"], sess.Metadata["worktree_branch"]
	if repo == "" {
		repo = sess.WorkspacePath
	}
	if branch == "" {
		branch = "worktree-" + filepath.Base(sess.WorkspacePath)
	}
	name := tmuxSessionName(repo, branch)
	// ExitWorktree reads the name from the session (best effort: an
	// older daemon has no merge_metadata and the tools know no tmux).
	_ = link.Call(ctx, "session.update", map[string]any{"session_id": sid, "merge_metadata": map[string]string{metaTmuxSession: name}}, nil)
	tmux := func(interactive bool, args ...string) error {
		cmd := exec.Command("tmux", args...)
		cmd.Stderr = stderr
		if interactive {
			cmd.Stdin, cmd.Stdout = os.Stdin, os.Stdout
		}
		return cmd.Run()
	}
	exists := exec.Command("tmux", "has-session", "-t", name).Run() == nil
	prefix := "C-b"
	if out, err := exec.Command("tmux", "show-options", "-g", "prefix").Output(); err == nil {
		if f := strings.Fields(string(out)); len(f) >= 2 && f[0] == "prefix" {
			prefix = f[1]
		}
	}
	for _, step := range tmuxSteps(os.Getenv("TMUX") != "", exists, name, sess.WorkspacePath, self, sid, prefix) {
		if err := tmux(true, step...); err != nil {
			fmt.Fprintln(stderr, "sxh: tmux:", err)
			return exitError
		}
	}
	return exitOK
}

// tmuxSteps are the tmux commands for the worktree session, as Claude
// Code runs them: outside tmux `new-session -A -s <name>` (attach when
// it exists); inside tmux a detached `new-session -d` unless it exists,
// then `switch-client`.
//
// The client inside is told its tmux session and prefix key (Claude
// Code's CLAUDE_CODE_TMUX_SESSION, _PREFIX and _PREFIX_CONFLICTS), which
// it shows at start (tmuxSessionNotice).
func tmuxSteps(insideTmux, exists bool, name, dir, self, sid, prefix string) [][]string {
	conflicts := ""
	if tmuxPrefixConflicts[prefix] {
		conflicts = "1"
	}
	run := []string{"-c", dir, "--", "env", "SXH_TMUX_SESSION=" + name, "SXH_TMUX_PREFIX=" + prefix,
		"SXH_TMUX_PREFIX_CONFLICTS=" + conflicts, self, "--resume", sid}
	if !insideTmux {
		return [][]string{append([]string{"new-session", "-A", "-s", name}, run...)}
	}
	var steps [][]string
	if !exists {
		steps = append(steps, append([]string{"new-session", "-d", "-s", name}, run...))
	}
	return append(steps, []string{"switch-client", "-t", name})
}

// tmuxPrefixConflicts are the tmux prefix keys the prompt uses itself
// (Claude Code's list).
var tmuxPrefixConflicts = map[string]bool{
	"C-b": true, "C-c": true, "C-d": true, "C-t": true, "C-o": true,
	"C-r": true, "C-s": true, "C-g": true, "C-e": true,
}

// tmuxSessionNotice is Claude Code's start notice of a client running
// in the tmux session of its worktree ("" outside one):
// `tmux session: <name> · detach with C-a d`, or, when the prefix is a
// key the prompt uses, `… C-b C-b d (press prefix twice - sxh uses C-b)`.
func tmuxSessionNotice(getenv func(string) string) string {
	name, prefix := getenv("SXH_TMUX_SESSION"), getenv("SXH_TMUX_PREFIX")
	if name == "" {
		return ""
	}
	if getenv("SXH_TMUX_PREFIX_CONFLICTS") != "" {
		return fmt.Sprintf("tmux session: %s · detach with %s %s d (press prefix twice - sxh uses %s)", name, prefix, prefix, prefix)
	}
	return fmt.Sprintf("tmux session: %s · detach with %s d", name, prefix)
}
