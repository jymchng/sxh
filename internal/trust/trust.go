// Package trust implements workspace trust: a durable, daemon-owned
// decision per directory saying whether a human trusts the folder, shared
// by every client. Project-scope configuration that can run code or grant
// permissions (hooks, MCP servers, project commands, skills, project
// permission rules) is only loaded for trusted workspaces; this package
// records the decision and lists, read-only, what trusting would load.
package trust

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/workspace/facts"
)

// Status is the trust state of one path.
type Status struct {
	// Path is the canonical path the question was asked about.
	Path string
	// Trusted is the effective answer: the nearest decision among the
	// path and its ancestors, false when nobody decided.
	Trusted bool
	// Decided reports whether any decision covers the path; DecidedPath
	// is the directory that decision was recorded for (the path itself or
	// an ancestor), DecidedBy the client that made it.
	Decided     bool
	DecidedPath string
	DecidedBy   string
	DecidedAt   time.Time
	// Home reports that the path is the user's home folder or contains
	// it: a Yes there is never recorded (see Service.Set).
	Home bool
	// Repo is the git repository the path belongs to (Repository; ""
	// outside one). RepoTrusted reports a trust decision covering the
	// repository's root, RepoHoldsHome that the repository holds the
	// home folder (Claude Code 2.1.341 then still records its Yes, for
	// the folders of that repository only).
	Repo          string
	RepoTrusted   bool
	RepoHoldsHome bool
}

// Inherited reports whether the decision comes from an ancestor.
func (s Status) Inherited() bool { return s.Decided && s.DecidedPath != s.Path }

// Service reads and records trust decisions.
type Service struct {
	db   *sqlite.DB
	repo sqlite.TrustRepo
	// home is the canonical home folder of the daemon's user ("" when
	// unknown).
	home string
	// global is the global state file (~/.sxh.json) whose
	// projects[<dir>].hasTrustDialogAccepted also trusts a folder, as
	// Claude Code's ~/.claude.json does ("" for none).
	global string
	// The last parse of the global file (readGlobal): its path, the
	// stat it was read under and the result (read-only).
	gmu   sync.Mutex
	gpath string
	gkey  string
	gval  *sxhhome.Global
}

// DecidedByGlobalFile is Status.DecidedBy of a trust read from the
// global state file (projects[<dir>].hasTrustDialogAccepted).
const DecidedByGlobalFile = "global-file"

// SetGlobalFile sets the global state file whose
// projects[<dir>].hasTrustDialogAccepted trusts a folder ("" for none).
func (s *Service) SetGlobalFile(path string) {
	s.global = ""
	if path != "" {
		if c, err := Canonical(path); err == nil {
			s.global = c
		}
	}
}

// globalAccepted returns the directories the global state file trusts
// for canon (projects[<dir>].hasTrustDialogAccepted true), as Claude
// Code reads ~/.claude.json: only a true counts (its trust dialog never
// records a No). Two security rules hold: an entry for the home folder
// or a folder containing it is ignored (the home folder's Yes lasts one
// session, so a true there would trust every project of the user), and
// the file is not read at all when it lies inside the folder asked
// about, so a project can never trust itself with a file it ships.
func (s *Service) globalAccepted(canon string) map[string]bool {
	if s.global == "" || within(canon, s.global) {
		return nil
	}
	g := s.readGlobal()
	if g == nil {
		return nil
	}
	out := map[string]bool{}
	for dir, p := range g.Projects {
		if p == nil || !p.HasTrustDialogAccepted || !filepath.IsAbs(dir) {
			continue
		}
		key := filepath.Clean(dir)
		if c, err := Canonical(key); err == nil {
			key = c
		}
		if s.CoversHome(key) {
			continue
		}
		out[key] = true
	}
	return out
}

// readGlobal reads the global state file, parsing it again only when it
// changed (PERF-DMN-05: trust.Get read and parsed it at every policy
// evaluation). The file is replaced by a rename when written, so its
// inode, size and modification time tell a change; it is still looked
// at on every call, so an edit counts at once, as before. nil when it
// cannot be read.
func (s *Service) readGlobal() *sxhhome.Global {
	key := "-"
	if st, err := facts.Cached.Stat(s.global); err == nil { // PERF-DMN-15
		var ino uint64
		if sys, ok := st.Sys().(*syscall.Stat_t); ok {
			ino = sys.Ino
		}
		key = fmt.Sprintf("%d/%d/%d/%d", ino, st.Size(), st.ModTime().UnixNano(), st.Mode())
	}
	s.gmu.Lock()
	if s.gpath == s.global && s.gkey == key && s.gval != nil {
		g := s.gval
		s.gmu.Unlock()
		return g
	}
	s.gmu.Unlock()
	g, err := (sxhhome.Layout{Root: filepath.Dir(s.global), Global: s.global}).ReadGlobal()
	if err != nil || g == nil {
		return nil
	}
	s.gmu.Lock()
	s.gpath, s.gkey, s.gval = s.global, key, g
	s.gmu.Unlock()
	return g
}

// within reports whether path is dir or lies below it.
func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// New builds a trust service over db.
func New(db *sqlite.DB) *Service {
	s := &Service{db: db}
	if h, err := os.UserHomeDir(); err == nil {
		s.SetHome(h)
	}
	return s
}

// SetHome sets the home folder the service protects ("" for none).
func (s *Service) SetHome(path string) {
	s.home = ""
	if c, err := Canonical(path); err == nil {
		s.home = c
	}
}

// CoversHome reports whether a decision for the canonical path would
// cover the user's home folder: the path is that folder or contains it.
func (s *Service) CoversHome(canon string) bool {
	if s.home == "" {
		return false
	}
	return within(canon, s.home)
}

// ErrBadPath is returned for paths that cannot name a workspace.
var ErrBadPath = errors.New("trust: invalid path")

// ErrHomeFolder is returned by Set for a Yes on the home folder (or a
// folder containing it): trust covers everything below a folder, so that
// record would trust every project of the user. Claude Code keeps its
// Yes for the home folder for one session only; clients here create
// their session with untrusted "allow" instead.
var ErrHomeFolder = errors.New("trust: the home folder cannot be trusted permanently")

// Canonical returns the canonical form of a workspace path: absolute,
// cleaned, with symbolic links resolved when the path exists.
func Canonical(path string) (string, error) {
	if path == "" || strings.ContainsRune(path, 0) {
		return "", fmt.Errorf("%w: empty", ErrBadPath)
	}
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("%w: %q is not absolute", ErrBadPath, path)
	}
	clean := filepath.Clean(path)
	if resolved, err := facts.Cached.EvalSymlinks(clean); err == nil { // PERF-DMN-15
		return resolved, nil
	}
	return clean, nil
}

// Get returns the trust status of path: the nearest decision among the
// path and its ancestors wins, so trusting a directory covers its
// subdirectories and an explicit decision on a subdirectory overrides it.
// At each directory the daemon's own record comes first, then the
// global state file's projects[<dir>].hasTrustDialogAccepted (Claude
// Code's place for the decision; see globalAccepted for what it may not
// trust). A repository's trust (Claude Code 2.1.341) is the decision
// recorded for its root: it covers the repository's folders, its linked
// worktrees outside that folder too, and, when the repository holds the
// home folder, only the folders of that repository.
func (s *Service) Get(ctx context.Context, path string) (Status, error) {
	canon, err := Canonical(path)
	if err != nil {
		return Status{}, err
	}
	st := Status{Path: canon, Home: s.CoversHome(canon), Repo: Repository(canon)}
	st.RepoHoldsHome = st.Repo != "" && s.CoversHome(st.Repo)
	global := s.globalAccepted(canon)
	d, err := s.nearest(ctx, canon, st.Repo, global)
	if err != nil {
		return Status{}, err
	}
	if d == nil && st.Repo != "" && !within(st.Repo, canon) {
		// A linked worktree outside its repository's folder.
		if d, err = s.exact(ctx, st.Repo, global); err != nil {
			return Status{}, err
		}
	}
	if d != nil {
		st.Trusted, st.Decided = d.Trusted, true
		st.DecidedPath, st.DecidedBy, st.DecidedAt = d.Path, d.DecidedBy, d.DecidedAt
	}
	if st.Repo != "" {
		r, err := s.nearest(ctx, st.Repo, st.Repo, s.globalAccepted(st.Repo))
		if err != nil {
			return Status{}, err
		}
		st.RepoTrusted = r != nil && r.Trusted
	}
	return st, nil
}

// nearest is the decision recorded for canon or its nearest ancestor
// (nil for none). A record for the home folder, or a folder holding it,
// only counts for the repository whose root it is (repo).
func (s *Service) nearest(ctx context.Context, canon, repo string, global map[string]bool) (*sqlite.TrustRecord, error) {
	for dir := canon; ; dir = filepath.Dir(dir) {
		if s.CoversHome(dir) && dir != repo {
			if dir == filepath.Dir(dir) {
				return nil, nil
			}
			continue
		}
		d, err := s.exact(ctx, dir, global)
		if d != nil || err != nil {
			return d, err
		}
		if dir == filepath.Dir(dir) {
			return nil, nil
		}
	}
}

// exact is the decision recorded for exactly dir: the daemon's record,
// else the global state file's (nil for none).
func (s *Service) exact(ctx context.Context, dir string, global map[string]bool) (*sqlite.TrustRecord, error) {
	rec, err := s.repo.GetTx(ctx, s.db.SQL(), dir)
	if err == nil {
		return rec, nil
	}
	if !errors.Is(err, sqlite.ErrNotFound) {
		return nil, err
	}
	if global[dir] {
		return &sqlite.TrustRecord{Path: dir, Trusted: true, DecidedBy: DecidedByGlobalFile}, nil
	}
	return nil, nil
}

// Trusted reports whether path is covered by a trust decision. It is the
// method other modules use through the "trust" application module.
func (s *Service) Trusted(ctx context.Context, path string) (bool, error) {
	st, err := s.Get(ctx, path)
	if err != nil {
		return false, err
	}
	return st.Trusted, nil
}

// Set records a decision for exactly path (not its ancestors) and returns
// the resulting status. The path must be an existing directory. Trusting
// the home folder, or a folder containing it, fails with ErrHomeFolder,
// unless the folder is the root of a git repository.
func (s *Service) Set(ctx context.Context, path string, trusted bool, by string) (Status, error) {
	canon, err := Canonical(path)
	if err != nil {
		return Status{}, err
	}
	if fi, err := os.Stat(canon); err != nil || !fi.IsDir() {
		return Status{}, fmt.Errorf("%w: %s is not a directory", ErrBadPath, canon)
	}
	home := s.CoversHome(canon)
	if trusted && home && Repository(canon) != canon {
		// A repository's root that holds the home folder may be trusted
		// (Claude Code 2.1.341: "This repository holds your home
		// folder"); the record then covers that repository only.
		return Status{}, fmt.Errorf("%w: %s", ErrHomeFolder, canon)
	}
	rec := &sqlite.TrustRecord{Path: canon, Trusted: trusted, DecidedBy: by, DecidedAt: time.Now().UTC()}
	if err := s.db.WithTx(ctx, func(tx *sqlite.Tx) error { return s.repo.SetTx(ctx, tx, rec) }); err != nil {
		return Status{}, err
	}
	return Status{Path: canon, Trusted: trusted, Decided: true, DecidedPath: canon, DecidedBy: by, DecidedAt: rec.DecidedAt, Home: home}, nil
}
