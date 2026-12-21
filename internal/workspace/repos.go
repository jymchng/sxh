package workspace

import (
	"context"
	"os"
	"path/filepath"
	"sort"
)

// Repo is one git repository of a session (workspace.git_diff and
// workspace.git_status "repos"; feature workspace_git_repos).
type Repo struct {
	// Path is the session's folder in the repository: the start folder,
	// an added directory, or a repository directly inside a start folder
	// that is not one. Git runs there, so status and diff cover that
	// folder as they do for the start folder.
	Path string `json:"path"`
	// Root is the repository's top folder and Name that folder's name
	// (Claude Code's tab label in /diff).
	Root string `json:"root"`
	Name string `json:"name"`
}

// maxChildRepos caps the repositories read directly inside a start
// folder that is not a repository.
const maxChildRepos = 50

// Toplevel is the top folder of the work tree the root is in ("" when
// the root is not in a usable git work tree).
func (g *Git) Toplevel(ctx context.Context) string {
	out, err := g.run(ctx, "rev-parse", "--show-toplevel")
	if err != nil || out == "" || !filepath.IsAbs(out) {
		return ""
	}
	return filepath.Clean(out)
}

// SessionRepos lists the git repositories of a session as Claude Code
// 2.1.352's /diff does (live, docs/cc-parity/captures/cc-2.1.353/diff-tabs):
// the start folder's repository; when the start folder is not in one,
// each repository directly inside it, by name; then each added
// directory's repository. A repository is listed once, under the first
// folder that is in it.
func SessionRepos(ctx context.Context, primary string, extra []string) []Repo {
	var out []Repo
	seen := map[string]bool{}
	add := func(dir string) bool {
		top := NewGit(dir).Toplevel(ctx)
		if top == "" || seen[top] {
			return false
		}
		seen[top] = true
		out = append(out, Repo{Path: filepath.Clean(dir), Root: top, Name: filepath.Base(top)})
		return true
	}
	if primary != "" && !add(primary) {
		for _, dir := range childRepos(primary) {
			add(dir)
		}
	}
	for _, dir := range extra {
		add(dir)
	}
	return out
}

// childRepos are the folders directly inside dir that hold a .git entry
// (a repository or a linked work tree), by name.
func childRepos(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		sub := filepath.Join(dir, e.Name())
		if info, err := os.Stat(sub); err != nil || !info.IsDir() {
			continue
		}
		if _, err := os.Lstat(filepath.Join(sub, ".git")); err != nil {
			continue
		}
		out = append(out, sub)
		if len(out) == maxChildRepos {
			break
		}
	}
	sort.Strings(out)
	return out
}

// RepoAt returns the repository of repos that path names (its Path or
// its Root).
func RepoAt(repos []Repo, path string) (Repo, bool) {
	path = filepath.Clean(path)
	for _, r := range repos {
		if r.Path == path || r.Root == path {
			return r, true
		}
	}
	return Repo{}, false
}
