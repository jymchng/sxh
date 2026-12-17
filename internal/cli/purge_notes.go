package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/sxhhome"
)

// What `sxh purge <path>` says it leaves (Claude Code 2.1.347 and
// 2.1.348, measured on 2.1.351: docs/cc-parity/captures/cc-2.1.351/purge/).

// within reports whether path is dir or below it.
func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// realOrSelf is path with its links resolved when it exists.
func realOrSelf(path string) string {
	if r, err := filepath.EvalSymlinks(path); err == nil {
		return r
	}
	return path
}

// transcriptCwd returns the cwd the first records of a folder's
// transcripts name ("" when none says).
func transcriptCwd(dir string) string {
	files, _ := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	sort.Strings(files)
	for _, f := range files {
		fh, err := os.Open(f)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(fh)
		sc.Buffer(make([]byte, 0, 64<<10), 8<<20)
		for n := 0; n < 20 && sc.Scan(); n++ {
			var r struct {
				Cwd string `json:"cwd"`
			}
			if json.Unmarshal(sc.Bytes(), &r) == nil && r.Cwd != "" {
				fh.Close()
				return filepath.Clean(r.Cwd)
			}
		}
		fh.Close()
	}
	return ""
}

// subfolderProjects lists the project folders of the project's
// subfolders (its worktrees inside it included): Claude Code purges
// them with the project. A folder counts when its name extends the
// project's and its transcripts were written in the project.
func subfolderProjects(layout sxhhome.Layout, project string) (dirs, cwds []string) {
	prefix := sxhhome.ProjectSlug(project) + "-"
	entries, err := os.ReadDir(layout.Projects())
	if err != nil {
		return nil, nil
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), prefix) || !(e.IsDir() || e.Type()&os.ModeSymlink != 0) {
			continue
		}
		dir := filepath.Join(layout.Projects(), e.Name())
		cwd := transcriptCwd(dir)
		if cwd == "" || cwd == project || !within(project, cwd) {
			continue
		}
		dirs = append(dirs, dir)
		cwds = append(cwds, cwd)
	}
	return dirs, cwds
}

// gitWorktrees lists the worktrees of the repository at dir, main one
// first (git worktree list, removed ones included); ok is false when
// git cannot tell.
func gitWorktrees(ctx context.Context, dir string) (trees []string, ok bool) {
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "worktree", "list", "--porcelain")
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	out, err := cmd.Output()
	if err != nil {
		return nil, false
	}
	for _, line := range strings.Split(string(out), "\n") {
		if p, found := strings.CutPrefix(line, "worktree "); found {
			trees = append(trees, filepath.Clean(p))
		}
	}
	return trees, len(trees) > 0
}

// Claude Code's lines about the transcripts of git worktrees.
const (
	worktreesMayStay = "Transcripts may stay for any git worktrees outside the project folder, even removed ones. Run `sxh purge <path>` for each."
	worktreesStay    = "Transcripts stay for sessions in "
	worktreeListOff  = "Git's worktree list can be wrong or miss some worktrees, such as removed ones."
	worktreesCheck   = "Check that each path belongs to this project, then run `sxh purge <path>`."
)

// worktreeLines says which transcripts of the project's git worktrees
// outside its folder purge leaves. Run on a main checkout, it names
// each such worktree that has transcripts; otherwise (not a repository,
// a linked worktree, no such worktree) it says that some may stay.
func worktreeLines(ctx context.Context, layout sxhhome.Layout, project string) []string {
	trees, ok := gitWorktrees(ctx, project)
	if !ok || realOrSelf(trees[0]) != realOrSelf(project) {
		return []string{worktreesMayStay}
	}
	var left []string
	for _, t := range trees[1:] {
		if within(project, t) || within(realOrSelf(project), realOrSelf(t)) {
			continue
		}
		if exists(layout.Project(t)) {
			left = append(left, t)
		}
	}
	if len(left) == 0 {
		return []string{worktreesMayStay}
	}
	sort.Strings(left)
	var out []string
	for _, t := range left {
		out = append(out, worktreesStay+t)
	}
	return append(out, worktreeListOff, worktreesCheck)
}

// memoryNotes says where the project's memory may be kept outside its
// project folder, which purge does not delete: the autoMemoryDirectory a
// settings file of the project names, and the memory of the repository's
// main checkout that its subfolders and worktrees share. elsewhere is
// true when there is such memory.
func memoryNotes(ctx context.Context, layout sxhhome.Layout, project string) (lines []string, elsewhere bool) {
	for _, name := range []string{"settings.json", "settings.local.json"} {
		f := filepath.Join(project, ".sxh", name)
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var doc struct {
			AutoMemoryDirectory any `json:"autoMemoryDirectory"`
		}
		if json.Unmarshal(data, &doc) == nil && doc.AutoMemoryDirectory != nil {
			lines = append(lines, "Memory may stay in the autoMemoryDirectory set in "+f,
				"  A project can name any folder there. Check what's there before you delete it.")
		}
	}
	if root := repoRoot(ctx, project); root != "" && realOrSelf(root) != realOrSelf(project) {
		mem := filepath.Join(layout.Project(root), sxhhome.MemoryDir)
		if exists(mem) {
			lines = append(lines, "Memory stays in "+mem,
				"  It belongs to "+root+", whose subfolders and worktrees share it.")
		}
	}
	return lines, len(lines) > 0
}

// repoRoot is the main checkout of the repository dir is in, whose
// memory folder its subfolders and worktrees share ("" outside one).
func repoRoot(ctx context.Context, dir string) string {
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
	if err != nil {
		return ""
	}
	common := realOrSelf(strings.TrimSpace(string(out)))
	if filepath.Base(common) != ".git" {
		return ""
	}
	return filepath.Dir(common)
}
