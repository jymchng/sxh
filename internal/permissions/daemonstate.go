package permissions

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
)

// DaemonState lists the daemon's own paths: the runtime directories that
// hold its socket and the state it acts on in the data directory (pid
// file, database, lock, HTTP token, shell snapshots, process records).
//
// Tools never write there, in any permission mode: the request is denied,
// not asked, and no allow rule lifts it (PERM-20). Claude Code refuses
// writes into its daemon, jobs, shell-snapshots and session-env folders
// the same way (docs/cc-parity/research/runtime-dirs.md §2.8).
type DaemonState struct {
	// Dirs are protected with everything below them; Files are single
	// paths. Both are absolute.
	Dirs, Files []string
}

// NewDaemonState cleans the paths and adds the spellings their symlinks
// resolve to, so a path that reaches the state through a link is caught.
func NewDaemonState(dirs, files []string) *DaemonState {
	norm := func(in []string) []string {
		seen := map[string]bool{}
		var out []string
		for _, p := range in {
			if p == "" || !filepath.IsAbs(p) {
				continue
			}
			for _, v := range []string{filepath.Clean(p), resolveLinks(filepath.Clean(p))} {
				if !seen[v] {
					seen[v] = true
					out = append(out, v)
				}
			}
		}
		return out
	}
	return &DaemonState{Dirs: norm(dirs), Files: norm(files)}
}

// SetDaemonState installs the daemon's own paths. Call it before the
// daemon serves requests.
func (s *Service) SetDaemonState(st *DaemonState) { s.daemon = st }

// Reason explains why a path cannot be written ("" when it is not part
// of the daemon's state). A relative path is taken from root; "~/" from
// home.
func (st *DaemonState) Reason(p, root, home string) string {
	if st == nil || p == "" {
		return ""
	}
	switch {
	case p == "~":
		p = home
	case strings.HasPrefix(p, "~/"):
		if home == "" {
			return ""
		}
		p = filepath.Join(home, p[2:])
	case !filepath.IsAbs(p):
		if root == "" {
			return ""
		}
		p = filepath.Join(root, p)
	}
	clean := filepath.Clean(p)
	for _, cand := range []string{clean, resolveLinks(clean)} {
		for _, dir := range st.Dirs {
			// The directory itself counts: removing or replacing it
			// takes the files with it.
			if cand == dir || strings.HasPrefix(cand, dir+string(filepath.Separator)) {
				return "this path is in, or leads into, the sxh daemon's folder " + dir +
					". The daemon acts on the files there (its socket, shell snapshots and process records), so tools cannot write them. " +
					"A person can check the daemon with `sxh daemon status`."
			}
		}
		for _, f := range st.Files {
			if cand == f {
				return "this path is, or leads to, the sxh daemon's state file " + f +
					". The daemon reads it without asking anyone, so tools cannot write it. " +
					"A person can check the daemon with `sxh daemon status`."
			}
		}
	}
	return ""
}

// resolveLinks follows the symlinks of the longest part of p that exists
// and keeps the rest as written.
func resolveLinks(p string) string {
	rest := ""
	for cur := p; ; {
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(real, rest)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return p
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return p
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
	}
}

// daemonStateOf returns the reason a request is refused because it
// writes the daemon's own state ("" otherwise).
func daemonStateOf(q Query) string {
	if q.Daemon == nil {
		return ""
	}
	switch {
	case isShellTool(q.Effects):
		p := parseShell(q.Resource)
		for _, t := range p.Redirects {
			if why := q.Daemon.Reason(t, q.WorkspaceRoot, q.Home); why != "" {
				return why
			}
		}
		for _, seg := range p.Segments {
			argv := stripWrappers(seg)
			if len(argv) < 2 || !(fileCommands[argv[0]] || oneOf(argv[0], "tee", "sed", "ln", "chmod", "chown", "truncate", "install", "dd")) {
				continue
			}
			for _, a := range argv[1:] {
				if strings.HasPrefix(a, "-") {
					continue
				}
				a = strings.TrimPrefix(a, "of=") // dd
				if why := q.Daemon.Reason(a, q.WorkspaceRoot, q.Home); why != "" {
					return why
				}
			}
		}
	case isFileEditTool(q.Tool):
		return q.Daemon.Reason(q.Resource, q.WorkspaceRoot, q.Home)
	}
	return ""
}
