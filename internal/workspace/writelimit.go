package workspace

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// WriteLimit says where a session that works in a worktree of its own may
// write with the file tools (Claude Code 2.1.358, live, 2026-12-30:
// docs/cc-parity/knowledge/03-tools.md, "The write limit of a worktree"):
// anywhere but in the shared checkout and in the other worktrees kept in
// it, whatever the permission mode and rules say. Reads, shell commands
// and files outside the repository are not limited.
type WriteLimit struct {
	// Own is the worktree the writes belong in.
	Own string
	// Agent: an agent isolated in Own (or one below it) writes, else a
	// session that was started in Own or entered it.
	Agent bool
	// Closed are the folders closed to it: the repository's main folder,
	// the folder the worktree was entered or the agent was started from,
	// the folder of sxh's launch worktrees. Own may lie in one.
	Closed []string
}

// Refusal is why the file at p, an absolute cleaned path, may not be
// written ("" when it may). Links are followed first, so that none leads
// around the limit.
func (l WriteLimit) Refusal(p string) string {
	own := RealPath(l.Own)
	who := "session"
	if l.Agent {
		who = "agent"
	}
	if networkShaped(p) && !networkShaped(own) {
		return "This write was blocked because the path is network-shaped (a UNC share or /net automount spelling) while this session's checkout is local. Isolating cannot unblock it. If the file is genuinely inside the worktree " + own + ", address it by its local, plainly-spelled path instead."
	}
	if rel, err := filepath.Rel(l.Own, p); err == nil && within(l.Own, p) {
		p = filepath.Join(own, rel) // the links on the way to Own do not count
	}
	real, ok := settledPath(p)
	if !ok {
		return "This write was blocked because the path is spelled in a form that cannot be safely resolved (for example through a symlink storing a raw dot segment, a network-share or device-namespace shape, or an unreadable ancestor directory). If the file is inside the worktree " + own + ", address it by its direct symlink-free path instead."
	}
	if within(own, real) {
		return ""
	}
	if !l.closed(p, real) {
		return ""
	}
	lead := "This " + who + " is isolated in the worktree " + own
	if other := linkedWorktreeAbove(real); other != "" {
		return lead + ", so its writes are limited to that folder. This path is in a different worktree (" + other + "). Edit the copy of this file under " + own + " instead."
	}
	note := ""
	if foldWithin(own, real) {
		note = " (this path differs from the registered spelling only by letter case — respell it to match " + own + " exactly)"
	}
	return lead + ". Edit the worktree copy of this file instead of the shared-checkout path." + note
}

// closed reports whether p, which leads to real, lies in a closed folder.
func (l WriteLimit) closed(p, real string) bool {
	for _, d := range l.Closed {
		if d == "" {
			continue
		}
		// Letter case does not open a folder: the check cannot know
		// whether the file system tells the two spellings apart.
		if r := RealPath(d); foldWithin(r, real) || foldWithin(r, p) || foldWithin(d, p) {
			return true
		}
	}
	return false
}

// GitRefusal is why a git command that works on dirs (absolute) may not
// run ("" when it may): the shared checkout and other worktrees have
// their own git state. movesBranch: it is an update-ref on a branch,
// refused to agents only.
func (l WriteLimit) GitRefusal(dirs []string, movesBranch bool) string {
	own, who := RealPath(l.Own), "session"
	if l.Agent {
		who = "agent"
	}
	lead := "This " + who + " is isolated in the worktree " + own + ", but this command runs git "
	for _, d := range dirs {
		if real := RealPath(d); !within(own, real) && l.closed(filepath.Clean(d), real) {
			return lead + "outside it, in the shared checkout or another worktree (" + d + "). Refusing to run it \u2014 a worktree-isolated " + who + "'s git commands must stay in its own worktree. Run the equivalent there, without that path."
		}
	}
	if movesBranch && l.Agent {
		return lead + "update-ref on a branch, which can move the one that the user's own checkout is on. Refusing to run it. To change this worktree's own branch use git commit, git reset or git rebase. To keep a commit, use git branch <new-branch> <commit>. Leave the user's branches as they are, even to undo a mistake. If the task needs one moved, say so when you report back."
	}
	return ""
}

// networkShaped reports a path below an automounter's folder: looking at
// it may reach another machine.
func networkShaped(p string) bool {
	p = strings.ToLower(p)
	return strings.HasPrefix(p, "/net/") || strings.HasPrefix(p, "/network/servers/")
}

func foldWithin(dir, p string) bool {
	return within(strings.ToLower(dir), strings.ToLower(p))
}

// settledPath follows the links of an absolute cleaned path. ok is false
// where the result is not to be trusted: a link whose text has a ".."
// (where it leads depends on what the folder before it is), a loop, a
// link to an automounter's folder, a folder that cannot be examined, a
// file in a folder's place.
func settledPath(p string) (real string, ok bool) {
	sep := string(filepath.Separator)
	cur, links := sep, 0
	todo := strings.Split(p, sep)
	for len(todo) > 0 {
		name := todo[0]
		todo = todo[1:]
		if name == "" || name == "." {
			continue
		}
		next := filepath.Join(cur, name)
		st, err := os.Lstat(next)
		if errors.Is(err, fs.ErrNotExist) {
			// What is not there yet has no links. Later names are not
			// looked at: they cannot be there either.
			return filepath.Join(append([]string{next}, todo...)...), true
		}
		if err != nil {
			return p, false
		}
		if st.Mode()&fs.ModeSymlink == 0 {
			cur = next
			continue
		}
		target, err := os.Readlink(next)
		if links++; err != nil || links > maxLinks || networkShaped(target) {
			return p, false
		}
		names := strings.Split(target, sep)
		for _, n := range names {
			if n == ".." {
				return p, false
			}
		}
		if filepath.IsAbs(target) {
			cur = sep
		}
		todo = append(names, todo...)
	}
	return cur, true
}

// linkedWorktreeAbove is the linked worktree that the path p is or lies
// in ("" for none): git knows it (its administrative folder is there), a
// folder with a .git file alone is none, nor is a submodule.
func linkedWorktreeAbove(p string) string {
	for d := p; ; d = filepath.Dir(d) {
		if st, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			if st.IsDir() {
				return ""
			}
			if commonDirOf(d) != "" {
				return d
			}
		}
		if d == filepath.Dir(d) {
			return ""
		}
	}
}

// commonDirOf is the git folder shared by the worktrees of the
// repository of the linked worktree at dir, without starting git ("" when
// dir is not the top of a linked worktree git knows).
func commonDirOf(dir string) string {
	data, err := os.ReadFile(filepath.Join(dir, ".git"))
	if err != nil {
		return ""
	}
	gitDir, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir:")
	if !ok {
		return ""
	}
	if gitDir = strings.TrimSpace(gitDir); !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(dir, gitDir)
	}
	data, err = os.ReadFile(filepath.Join(gitDir, "commondir"))
	if err != nil {
		return ""
	}
	common := strings.TrimSpace(string(data))
	if !filepath.IsAbs(common) {
		common = filepath.Join(gitDir, common)
	}
	return RealPath(common)
}

// MainFolder is the folder where the worktrees of dir's repository are
// kept together: the main worktree's top level, or the repository itself
// when it is bare. dir may be anywhere in the repository; git is not
// started. "" outside a repository.
func MainFolder(dir string) string {
	for d := RealPath(dir); ; d = filepath.Dir(d) {
		if st, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			if st.IsDir() {
				return d
			}
			switch common := commonDirOf(d); {
			case common == "":
				return d // a submodule, or a git folder kept elsewhere
			case filepath.Base(common) == ".git":
				return filepath.Dir(common)
			default:
				return common
			}
		}
		if d == filepath.Dir(d) {
			return ""
		}
	}
}

// SameRepositoryWorktree reports whether path is the top of a linked
// worktree of the repository whose main folder is main.
func SameRepositoryWorktree(main, path string) bool {
	return main != "" && commonDirOf(path) != "" && MainFolder(path) == main
}

// WorkTreeOf is the top of the working tree dir is in, main or linked;
// outside a repository dir itself. git is not started.
func WorkTreeOf(dir string) string {
	real := RealPath(dir)
	for d := real; ; d = filepath.Dir(d) {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return d
		}
		if d == filepath.Dir(d) {
			return real
		}
	}
}
