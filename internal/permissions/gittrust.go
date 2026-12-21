package permissions

import (
	"context"
	"os"
	"path/filepath"
)

// Claude Code 2.1.349 (D349-53): Claude's `git status`, `diff` and `log`
// ask first, except in auto mode, when only a folder inside the
// repository is trusted: git reads the configuration and hooks of the
// repository's top folder, which nobody trusted. Trusting the top folder,
// or making it a working directory (--add-dir), lets them run as
// read-only commands again.

// TrustedDirFunc reports whether a trust decision covers dir.
type TrustedDirFunc func(ctx context.Context, dir string) bool

// SetTrustedDir installs the trust lookup (the trust module).
func (s *Service) SetTrustedDir(f TrustedDirFunc) { s.trustedDir = f }

// gitTopReads are the read-only git subcommands that ask when the
// repository's top folder is not trusted.
var gitTopReads = map[string]bool{"status": true, "diff": true, "log": true}

// runsGitTopRead reports whether cmd runs git status, diff or log.
func runsGitTopRead(cmd string) bool {
	for _, seg := range parseShell(cmd).Segments {
		argv := stripWrappers(seg)
		if len(argv) < 2 || argv[0] != "git" {
			continue
		}
		args := argv[1:]
		for len(args) > 0 && len(args[0]) > 0 && args[0][0] == '-' {
			if args[0] == "-C" || args[0] == "-c" {
				args = args[1:]
			}
			if len(args) > 0 {
				args = args[1:]
			}
		}
		if len(args) > 0 && gitTopReads[args[0]] {
			return true
		}
	}
	return false
}

// repoTop is the folder above or at dir that holds a .git entry ("" when
// there is none).
func repoTop(dir string) string {
	if dir == "" {
		return ""
	}
	for d := filepath.Clean(dir); ; d = filepath.Dir(d) {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return d
		}
		if d == filepath.Dir(d) {
			return ""
		}
	}
}

// untrustedGitTop returns the repository top folder of the shell's
// directory when a git status, diff or log there would read it without
// trust: it is neither inside a working directory nor trusted ("" when
// the command runs none of them or the top is fine).
func (s *Service) untrustedGitTop(ctx context.Context, q Query) string {
	if !isShellTool(q.Effects) || q.Mode == ModeAuto || !runsGitTopRead(q.Resource) {
		return ""
	}
	top := repoTop(shellCwd(q))
	if top == "" {
		return ""
	}
	dirs := q.WorkingDirs
	if len(dirs) == 0 && q.WorkspaceRoot != "" {
		dirs = []string{q.WorkspaceRoot}
	}
	for _, d := range dirs {
		if d != "" && above(filepath.Clean(d), top) {
			return ""
		}
	}
	if s.trustedDir != nil && s.trustedDir(ctx, top) {
		return ""
	}
	return top
}

// GitTopUntrustedNote is the note of the prompt of a git status, diff
// or log below an untrusted repository top (Claude Code 2.1.352, live:
// docs/cc-parity/captures/cc-2.1.353/git-home-repo; `claude` is sxh's
// command here). It ends with the top folder in double quotes.
const GitTopUntrustedNote = "The git repository this project is in isn't trusted. Its settings can make git run programs. If you trust it, run sxh --permission-mode manual in this project and accept the trust dialog, or name it with --add-dir at the start, which also loads its skills and commands. Its folder: "

// gitTopNote is the reason line of the prompt of q when it asks
// because the repository's top folder is not trusted ("" otherwise).
func gitTopNote(q Query) string {
	if q.GitTopUntrusted == "" || q.Mode == ModeAuto || !isShellTool(q.Effects) || !runsGitTopRead(q.Resource) {
		return ""
	}
	return GitTopUntrustedNote + `"` + q.GitTopUntrusted + `"`
}
