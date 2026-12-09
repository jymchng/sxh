package automodesetup

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

const (
	titleHomeRepos = "Other git repos under the home directory"

	homeWalkDepth   = 2
	homeWalkDirs    = 4000
	homeWalkRepos   = 20
	homeWalkBudget  = 8 * time.Second
	repoRemoteCap   = 5
	gitFileCap      = 4096
	gitConfigCap    = 128000
	limitNone       = "none"
	limitTimeout    = "timeout"
	limitVisits     = "visit-budget"
	limitRepoCap    = "repo-cap"
	limitNetwork    = "network-home"
	limitUnreadable = "home-unreadable"
)

// homeSkip are folders the walk never enters: tool caches and state.
var homeSkip = map[string]bool{".git": true, "node_modules": true, ".oh-my-zsh": true, ".vim": true, ".tmux": true,
	".nvm": true, ".rustup": true, ".cargo": true, ".local": true, ".cache": true, ".npm": true, ".gem": true,
	".claude": true, ".sxh": true}

var cloudFolders = []string{"onedrive", "dropbox", "google drive"}

func skipHomeDir(name string) bool {
	if homeSkip[name] {
		return true
	}
	low := strings.ToLower(name)
	for _, c := range cloudFolders {
		if low == c || strings.HasPrefix(low, c+" ") {
			return true
		}
	}
	switch runtime.GOOS {
	case "windows":
		return low == "appdata" || low == "application data"
	case "darwin":
		return low == "library"
	}
	return false
}

type homeRepo struct {
	path    string // "~" or "~/relative"
	remotes []string
	note    string // "", "no-remote", "gitdir-outside-home"
}

type homeWalkOptions struct {
	home         string
	thisRepoHost string
	denied       func(string) bool
	maxDirs      int
	maxRepos     int
	budget       time.Duration
}

// walkHomeRepos finds git repositories up to two folders below the home
// directory and reads only the remotes of each, as host/owner/repo.
func walkHomeRepos(ctx context.Context, o homeWalkOptions) (repos []homeRepo, limit string) {
	if o.home == "" {
		return nil, limitUnreadable
	}
	if o.denied == nil {
		o.denied = func(string) bool { return false }
	}
	if o.maxDirs == 0 {
		o.maxDirs = homeWalkDirs
	}
	if o.maxRepos == 0 {
		o.maxRepos = homeWalkRepos
	}
	if o.budget == 0 {
		o.budget = homeWalkBudget
	}
	if networkPath(o.home) {
		return nil, limitNetwork
	}
	deadline := time.Now().Add(o.budget)
	late := func() bool { return ctx.Err() != nil || time.Now().After(deadline) }
	real := realOrSelf(o.home)
	if real == "" {
		return nil, limitUnreadable
	}
	if networkPath(real) {
		return nil, limitNetwork
	}
	denied := func(p string) bool { return deniedEitherWay(p, real, o.home, o.denied) }
	type item struct {
		dir   string
		depth int
	}
	seen := map[string]bool{real: true}
	queue := []item{{real, 0}}
	visited := 0
	for len(queue) > 0 {
		if late() {
			return repos, limitTimeout
		}
		if visited >= o.maxDirs {
			return repos, limitVisits
		}
		it := queue[0]
		queue = queue[1:]
		visited++
		entries, err := os.ReadDir(it.dir)
		if err != nil {
			if it.dir == real {
				return repos, limitUnreadable
			}
			continue
		}
		for _, e := range entries {
			if e.Type()&os.ModeSymlink != 0 {
				continue
			}
			if e.Name() == ".git" {
				if (e.IsDir() || e.Type().IsRegular()) && !denied(it.dir) {
					info, ok := readRepo(filepath.Join(it.dir, ".git"), e.Type().IsRegular(), real, denied, o.thisRepoHost)
					if late() {
						return repos, limitTimeout
					}
					if ok {
						info.path = tildePath(it.dir, real)
						repos = append(repos, info)
						if len(repos) >= o.maxRepos {
							return repos, limitRepoCap
						}
					}
				}
				continue
			}
			if !e.IsDir() || skipHomeDir(e.Name()) || it.depth+1 > homeWalkDepth {
				continue
			}
			sub := filepath.Join(it.dir, e.Name())
			if denied(sub) || seen[sub] {
				continue
			}
			seen[sub] = true
			queue = append(queue, item{sub, it.depth + 1})
		}
	}
	return repos, limitNone
}

func tildePath(dir, home string) string {
	if dir == home {
		return "~"
	}
	prefix := home
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	if !strings.HasPrefix(dir, prefix) {
		return filepath.ToSlash(dir)
	}
	return "~/" + filepath.ToSlash(dir[len(prefix):])
}

// insideHome reports a path strictly under the home directory.
func insideHome(p, home string) bool {
	rel, err := filepath.Rel(home, p)
	if err != nil {
		return false
	}
	return rel != "" && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// readSmall reads a regular single-link file of at most max bytes
// without following a symlink; a longer file is cut. missing reports a
// file that is not there.
func readSmall(path string, max int) (text string, missing bool, err error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", notExist(err), err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", false, err
	}
	if !st.Mode().IsRegular() || linkCount(st) != 1 {
		return "", false, errUnreadable
	}
	buf := make([]byte, max)
	n, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return "", false, err
	}
	return string(buf[:n]), false, nil
}

// gitDirAllowed resolves a git folder named by a .git file: it must
// exist, stay under the home directory and not be read-denied.
func gitDirAllowed(dir, home string, denied func(string) bool) (ok, missing bool) {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return false, notExist(err)
	}
	if !insideHome(real, home) || denied(real) || denied(filepath.Join(real, "config")) {
		return false, false
	}
	return true, false
}

// readRepo reads the remotes of one repository. ok is false when the
// .git entry is not a usable repository at all.
func readRepo(gitPath string, isFile bool, home string, denied func(string) bool, thisRepoHost string) (homeRepo, bool) {
	gitDir := gitPath
	if isFile {
		// A worktree or submodule: ".git" is a file naming the real folder.
		if denied(gitPath) {
			return homeRepo{}, true
		}
		text, _, err := readSmall(gitPath, gitFileCap)
		if err != nil || !strings.HasPrefix(text, "gitdir: ") {
			return homeRepo{}, false
		}
		target := strings.TrimRight(text[len("gitdir: "):], "\r\n")
		parent := filepath.Dir(gitPath)
		if target == "" || networkPath(target) {
			return homeRepo{}, false
		}
		if filepath.IsAbs(target) {
			gitDir = filepath.Clean(target)
		} else {
			gitDir = filepath.Join(parent, target)
		}
		if networkPath(gitDir) {
			return homeRepo{}, false
		}
		if !insideHome(gitDir, home) {
			return homeRepo{note: "gitdir-outside-home"}, true
		}
		if denied(gitDir) {
			return homeRepo{}, true
		}
		if ok, missing := gitDirAllowed(gitDir, home, denied); !ok {
			return homeRepo{}, !missing
		}
		common, missing, err := readSmall(filepath.Join(gitDir, "commondir"), gitFileCap)
		if err != nil && !missing {
			common = ""
		} else if err == nil && common == "" {
			return homeRepo{}, false
		}
		if common = strings.TrimRight(common, "\r\n"); common != "" {
			if networkPath(common) {
				return homeRepo{}, false
			}
			if filepath.IsAbs(common) {
				gitDir = filepath.Clean(common)
			} else {
				gitDir = filepath.Join(gitDir, common)
			}
			if !insideHome(gitDir, home) {
				return homeRepo{note: "gitdir-outside-home"}, true
			}
			if denied(gitDir) {
				return homeRepo{}, true
			}
			if ok, missing := gitDirAllowed(gitDir, home, denied); !ok {
				return homeRepo{}, !missing
			}
		}
	}
	config := filepath.Join(gitDir, "config")
	if denied(gitDir) || denied(config) {
		return homeRepo{}, true
	}
	text, _, err := readSmall(config, gitConfigCap)
	if err != nil {
		return homeRepo{}, !isFile
	}
	urls := remoteURLs(text)
	var remotes []string
	for _, u := range urls {
		r := HostOwnerRepo(u, thisRepoHost)
		if r == "" || oneOf(r, remotes) {
			continue
		}
		remotes = append(remotes, r)
		if len(remotes) >= repoRemoteCap {
			break
		}
	}
	if len(remotes) == 0 && len(urls) == 0 {
		return homeRepo{note: "no-remote"}, true
	}
	return homeRepo{remotes: remotes}, true
}

func walkLimitNote(limit string) string {
	switch limit {
	case limitTimeout:
		return "\n_The walk hit its time budget — this list is INCOMPLETE, not exhaustive._"
	case limitVisits:
		return "\n_The walk hit its directory budget — this list is INCOMPLETE, not exhaustive._"
	case limitRepoCap:
		return "\n_Result cap reached — the walk stopped at the repo cap; more may exist._"
	}
	return ""
}

// homeReposSection lists the other repositories under the home folder.
func (g *gatherer) homeReposSection(ctx context.Context, optedIn bool, thisRepoHost string) string {
	if !optedIn || g.d.ReadDenied == nil {
		return section(titleHomeRepos, "_NOT GATHERED — the user did not opt in to looking beyond this repo at setup, or was not asked before this ran. No home-directory contents were read. Do not run your own filesystem search to fill this in._")
	}
	repos, limit := walkHomeRepos(ctx, homeWalkOptions{home: g.d.Home, thisRepoHost: thisRepoHost, denied: g.d.ReadDenied})
	switch limit {
	case limitNetwork:
		return section(titleHomeRepos, `_NOT WALKED — the home directory resolves to a network path (UNC share or automount), and merely touching one authenticates to, or resolves, the named host. Treat other repos as "not queryable here"._`)
	case limitUnreadable:
		return section(titleHomeRepos, `_NOT WALKED — the home directory could not be read. Treat other repos as "not queryable here"._`)
	}
	lines := make([]string, len(repos))
	for i, r := range repos {
		names := make([]string, len(r.remotes))
		for j, n := range r.remotes {
			names[j] = showName(n)
		}
		what := strings.Join(names, ", ")
		switch {
		case r.note == "gitdir-outside-home":
			what = "(gitdir points outside the home directory — remotes not read)"
		case r.note == "no-remote":
			what = "(no remote configured)"
		case what == "":
			what = "(remote not on a known VCS host; not shown)"
		}
		lines[i] = "- `" + showName(r.path) + "` — " + what
	}
	var parts []string
	switch {
	case len(lines) > 0:
		parts = append(parts, "Repos found (path — `host/org/repo` remotes; userinfo and any path beyond owner/repo are stripped at the parse):\n"+strings.Join(lines, "\n"))
	case limit == limitNone:
		parts = append(parts, "_No other git repos found under the home directory._")
	default:
		parts = append(parts, "_No repos found before the walk was cut short — treat this as unknown, not as none._")
	}
	if n := walkLimitNote(limit); n != "" {
		parts = append(parts, n)
	}
	parts = append(parts, "\nThese are CANDIDATES, not vetted context: keep only the ones whose org already appears in Repo facts or the sibling-docs section.")
	return section(titleHomeRepos, strings.Join(parts, "\n"))
}
