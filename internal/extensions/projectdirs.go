package extensions

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/workspace/facts"
)

// Where a session's project skills, commands and agents come from, as
// Claude Code 2.1.337 finds them (docs/cc-parity/knowledge/
// 07-skills-and-plugins.md "project folders"):
//
//   - getProjectDirsUpToHome (`pse`): the start folder, then each folder
//     above it, up to the root of its git repository (the nearest folder
//     holding a .git folder or file: a linked worktree's own root), and
//     never the home folder or a folder above it; outside a repository up
//     to the home folder (excluded) or the file system root; an automount
//     root (CLAUDE_CODE_AUTOMOUNT_ROOTS, a Linux autofs map root such as
//     /net) is skipped (`H2`);
//   - in a linked git worktree whose own <worktree>/.claude/<kind> does
//     not exist, the main checkout's <main>/.claude/<kind> after them
//     (`O9r`, for skills, commands, agents and the other markdown
//     folders), unless a project configuration root is in use.
//
// sxh reads .sxh/<kind> next to each .claude/<kind>: each one has its
// own fallback.

// ProjectDirsUp lists the folders whose project skills, commands and
// agents a session started in workspace reads: the workspace, then each
// folder above it up to the root of its git repository, stopping before
// the home folder; outside a repository up to the home folder
// (excluded) or the file system root. The nearest folder comes first
// and wins a name clash.
func ProjectDirsUp(workspace string) []string {
	if workspace == "" {
		return nil
	}
	workspace = filepath.Clean(workspace)
	home := ""
	if h, err := os.UserHomeDir(); err == nil && h != "" {
		home = filepath.Clean(h)
	}
	root := GitRoot(workspace)
	mounts := automountRoots()
	var out []string
	for dir := workspace; ; {
		if dir == home {
			break
		}
		if !slices.Contains(mounts, dir) && !autofsMapRoot(dir) {
			out = append(out, dir)
		}
		if root != "" && dir == root {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return out
}

// automountRoots are the folders of CLAUDE_CODE_AUTOMOUNT_ROOTS
// (SXH_AUTOMOUNT_ROOTS), separated as PATH, absolute ones only.
func automountRoots() []string {
	var out []string
	for _, d := range filepath.SplitList(envx.Get("CLAUDE_CODE_AUTOMOUNT_ROOTS")) {
		if filepath.IsAbs(d) {
			out = append(out, filepath.Clean(d))
		}
	}
	return out
}

// GitRoot is the nearest folder from dir up that holds a .git folder or
// file (a linked worktree's root, a submodule's), "" outside a
// repository (Claude Code's findGitRoot).
func GitRoot(dir string) string {
	if dir == "" {
		return ""
	}
	for d := filepath.Clean(dir); ; {
		if gitEntry(filepath.Join(d, ".git")) {
			return d
		}
		parent := filepath.Dir(d)
		if parent == d {
			return ""
		}
		d = parent
	}
}

// gitEntry reports a .git folder or file (or a link to one).
func gitEntry(p string) bool {
	st, err := facts.Cached.Stat(p) // PERF-DMN-15
	return err == nil && (st.IsDir() || st.Mode().IsRegular())
}

// MainCheckout is the main checkout of the linked git worktree whose
// root is root ("" when root is no linked worktree), as Claude Code's
// canonical git root: root/.git is a file "gitdir: <dir>", <dir> lies in
// <common>/worktrees, its commondir names <common>, and its gitdir file
// points back at root/.git. The main checkout is <common>'s folder (a
// bare repository's <common> itself).
func MainCheckout(root string) string {
	if root == "" {
		return ""
	}
	root = filepath.Clean(root)
	b, err := readSmall(filepath.Join(root, ".git"))
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(string(b))
	if !strings.HasPrefix(line, "gitdir:") {
		return ""
	}
	gitDir := absFrom(root, strings.TrimSpace(strings.TrimPrefix(line, "gitdir:")))
	c, err := readSmall(filepath.Join(gitDir, "commondir"))
	if err != nil {
		return ""
	}
	common := absFrom(gitDir, strings.TrimSpace(string(c)))
	if filepath.Dir(gitDir) != filepath.Join(common, "worktrees") {
		return ""
	}
	g, err := readSmall(filepath.Join(gitDir, "gitdir"))
	if err != nil {
		return ""
	}
	back := absFrom(gitDir, strings.TrimSpace(string(g)))
	if realPath(back) != filepath.Join(realPath(root), ".git") {
		return ""
	}
	if filepath.Base(common) != ".git" {
		if gitEntry(filepath.Join(common, ".git")) {
			return ""
		}
		return common
	}
	return filepath.Dir(common)
}

// ProjectDir is one project folder of a kind (".sxh/<kind>" or
// ".claude/<kind>") with the source its files get.
type ProjectDir struct {
	Dir    string
	Source string
}

// ProjectKindDirs lists the project folders of a kind ("skills",
// "commands", "agents") of a workspace in precedence order: for each
// folder of ProjectDirsUp its .sxh/<kind> then .claude/<kind>; then, in
// a linked git worktree (worktreeFallback), the main checkout's
// .sxh/<kind> and .claude/<kind> where the worktree root's own folder
// does not exist.
func ProjectKindDirs(workspace, kind string, worktreeFallback bool) []ProjectDir {
	var out []ProjectDir
	for _, dir := range ProjectDirsUp(workspace) {
		out = append(out,
			ProjectDir{Dir: filepath.Join(dir, ".sxh", kind), Source: SourceSxh},
			ProjectDir{Dir: filepath.Join(dir, ".claude", kind), Source: SourceClaude})
	}
	if worktreeFallback {
		out = append(out, WorktreeFallbackDirs(workspace, kind)...)
	}
	return out
}

// WorktreeFallbackDirs are the main checkout's folders of a kind that a
// session in a linked git worktree reads because the worktree root has
// no such folder of its own (Claude Code reads and watches
// <main>/.claude/skills when <worktree>/.claude/skills does not exist).
func WorktreeFallbackDirs(workspace, kind string) []ProjectDir {
	root := GitRoot(workspace)
	main := MainCheckout(root)
	if root == "" || main == "" || main == root {
		return nil
	}
	var out []ProjectDir
	for _, d := range []ProjectDir{{Dir: ".sxh", Source: SourceSxh}, {Dir: ".claude", Source: SourceClaude}} {
		own := filepath.Join(root, d.Dir, kind)
		if _, err := os.Stat(own); err == nil {
			continue
		}
		out = append(out, ProjectDir{Dir: filepath.Join(main, d.Dir, kind), Source: d.Source})
	}
	return out
}

func readSmall(p string) ([]byte, error) {
	// PERF-DMN-15: a small regular file is answered from the workspace
	// fact cache (the first 64 KiB, as the read below).
	if fi, err := facts.Cached.Stat(p); err == nil && fi.Mode().IsRegular() && fi.Size() <= 1<<16 {
		if b, err := facts.Cached.ReadFile(p); err == nil && len(b) <= 1<<16 {
			if len(b) == 0 {
				return nil, io.EOF
			}
			return b, nil
		}
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, 1<<16)
	n, err := f.Read(buf)
	if err != nil && n == 0 {
		return nil, err
	}
	return buf[:n], nil
}

func absFrom(base, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(base, p)
}

func realPath(p string) string {
	if r, err := facts.Cached.EvalSymlinks(p); err == nil { // PERF-DMN-15
		return r
	}
	return filepath.Clean(p)
}
