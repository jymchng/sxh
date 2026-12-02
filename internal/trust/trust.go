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
	"time"

	"github.com/sxh-io/sxh/internal/storage/sqlite"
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
}

// Inherited reports whether the decision comes from an ancestor.
func (s Status) Inherited() bool { return s.Decided && s.DecidedPath != s.Path }

// Service reads and records trust decisions.
type Service struct {
	db   *sqlite.DB
	repo sqlite.TrustRepo
}

// New builds a trust service over db.
func New(db *sqlite.DB) *Service { return &Service{db: db} }

// ErrBadPath is returned for paths that cannot name a workspace.
var ErrBadPath = errors.New("trust: invalid path")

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
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		return resolved, nil
	}
	return clean, nil
}

// Get returns the trust status of path: the nearest decision among the
// path and its ancestors wins, so trusting a directory covers its
// subdirectories and an explicit decision on a subdirectory overrides it.
func (s *Service) Get(ctx context.Context, path string) (Status, error) {
	canon, err := Canonical(path)
	if err != nil {
		return Status{}, err
	}
	st := Status{Path: canon}
	for dir := canon; ; dir = filepath.Dir(dir) {
		rec, err := s.repo.GetTx(ctx, s.db.SQL(), dir)
		if err == nil {
			st.Trusted, st.Decided = rec.Trusted, true
			st.DecidedPath, st.DecidedBy, st.DecidedAt = rec.Path, rec.DecidedBy, rec.DecidedAt
			return st, nil
		}
		if !errors.Is(err, sqlite.ErrNotFound) {
			return Status{}, err
		}
		if dir == filepath.Dir(dir) {
			return st, nil
		}
	}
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
// the resulting status. The path must be an existing directory.
func (s *Service) Set(ctx context.Context, path string, trusted bool, by string) (Status, error) {
	canon, err := Canonical(path)
	if err != nil {
		return Status{}, err
	}
	if fi, err := os.Stat(canon); err != nil || !fi.IsDir() {
		return Status{}, fmt.Errorf("%w: %s is not a directory", ErrBadPath, canon)
	}
	rec := &sqlite.TrustRecord{Path: canon, Trusted: trusted, DecidedBy: by, DecidedAt: time.Now().UTC()}
	if err := s.db.WithTx(ctx, func(tx *sqlite.Tx) error { return s.repo.SetTx(ctx, tx, rec) }); err != nil {
		return Status{}, err
	}
	return Status{Path: canon, Trusted: trusted, Decided: true, DecidedPath: canon, DecidedBy: by, DecidedAt: rec.DecidedAt}, nil
}
