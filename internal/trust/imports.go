package trust

import (
	"encoding/json"
	"errors"
	"path/filepath"

	"github.com/sxh-io/sxh/internal/sxhhome"
)

// The answer to "Allow external CLAUDE.md file imports?" (Claude Code
// 2.1.354, live: docs/cc-parity/captures/cc-2.1.354/external-imports). It
// is kept in the global state file, for the repository (its main
// worktree's folder) or, outside one, for the folder itself, under Claude
// Code's keys.
const (
	keyExternalApproved = "hasClaudeMdExternalIncludesApproved"
	keyExternalAsked    = "hasClaudeMdExternalIncludesWarningShown"
)

// ErrNoGlobalFile is returned when there is no global state file to keep
// an answer in.
var ErrNoGlobalFile = errors.New("trust: no global state file")

// importsKey is the folder whose record answers for canon.
func importsKey(canon string) string {
	if repo := Repository(canon); repo != "" {
		return repo
	}
	return canon
}

// ExternalImports reads the answer for path: whether external imports are
// allowed, and whether the question was answered. As with trust, a file
// inside the project itself is not read (a project cannot answer), except
// in the home folder, where the file is the user's own.
func (s *Service) ExternalImports(path string) (approved, asked bool) {
	canon, err := Canonical(path)
	if err != nil {
		return false, false
	}
	key := importsKey(canon)
	if s.global == "" || (within(key, s.global) || within(canon, s.global)) && !s.CoversHome(key) {
		return false, false
	}
	g := s.readGlobal()
	if g == nil {
		return false, false
	}
	for dir, p := range g.Projects {
		if p == nil || !filepath.IsAbs(dir) {
			continue
		}
		if c, err := Canonical(dir); err != nil || c != key {
			continue
		}
		approved = approved || string(p.Raw(keyExternalApproved)) == "true"
		asked = asked || string(p.Raw(keyExternalAsked)) == "true"
	}
	return approved, asked
}

// SetExternalImports records the answer for path.
func (s *Service) SetExternalImports(path string, approved bool) error {
	canon, err := Canonical(path)
	if err != nil {
		return err
	}
	if s.global == "" {
		return ErrNoGlobalFile
	}
	key := importsKey(canon)
	raw := func(b bool) json.RawMessage {
		if b {
			return json.RawMessage("true")
		}
		return json.RawMessage("false")
	}
	return (sxhhome.Layout{Root: filepath.Dir(s.global), Global: s.global}).UpdateGlobal(func(g *sxhhome.Global) error {
		g.ProjectState(key)
		for dir, p := range g.Projects {
			if c, err := Canonical(dir); p == nil || err != nil || c != key {
				continue // every spelling of the folder gets the answer
			}
			p.SetRaw(keyExternalApproved, raw(approved))
			p.SetRaw(keyExternalAsked, raw(true))
		}
		return nil
	})
}

// ExternalImportsAllowed reports whether the instruction files of path
// may import files outside it.
func (m *Module) ExternalImportsAllowed(path string) bool {
	approved, _ := m.svc.ExternalImports(path)
	return approved
}
