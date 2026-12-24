// Package memory implements the daemon-managed memory store: plain files
// the model and the user write to keep facts across sessions.
//
// There are two scopes, each a directory owned by the daemon:
//
//   - project: <data_dir>/memory/<workspace-hash>/, shared by every
//     session (and linked git worktree) of one repository;
//   - user: <data_dir>/memory/user/, shared by every project.
//
// A session that runs an agent definition with a `memory:` key has a
// third scope, agent: <data_dir>/memory/agents/<agent>/user/ (memory:
// user) or <data_dir>/memory/agents/<agent>/<workspace-hash>/ (memory:
// project or local), shared by every run of that agent type.
//
// The store is the only code that touches those directories. Every path
// it accepts is relative to a scope root and is validated before use:
// traversal ("..", absolute paths, backslashes, control characters) is
// rejected, and so is any path that passes through or ends at a symbolic
// link, so a memory operation can never read or write outside the two
// roots. There is no memory tool: as in Claude Code, the model reads
// and writes the memory files with its file tools (Read, Write, Edit),
// which the memory prompt tells it (index.go); clients reach the store
// through the memory.* protocol methods.
package memory

import (
	"errors"
	"fmt"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/workspace/facts"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Scopes.
const (
	ScopeProject = "project"
	ScopeUser    = "user"
	// ScopeAgent exists only in the store of a session whose agent
	// definition opted into its own memory.
	ScopeAgent = "agent"
)

// Agent memory modes (the `memory:` key of an agent definition).
const (
	AgentMemoryUser    = "user"    // one directory per agent type, every project
	AgentMemoryProject = "project" // one directory per agent type and project
	AgentMemoryLocal   = "local"   // as project: daemon-managed files are never committed
)

// ValidAgentMemory reports whether mode is a legal `memory:` value.
func ValidAgentMemory(mode string) bool {
	return mode == AgentMemoryUser || mode == AgentMemoryProject || mode == AgentMemoryLocal
}

// IndexFile is the index the model maintains in each scope; its content
// is injected into the system prompt.
const IndexFile = "MEMORY.md"

// Limits.
const (
	MaxFileBytes   = 256 << 10
	MaxFiles       = 1000 // per scope
	MaxPathLength  = 240
	MaxPathDepth   = 8
	maxSegmentSize = 100
)

// Errors. Use errors.Is; messages carry the virtual path.
var (
	ErrInvalidPath = errors.New("memory: invalid path")
	ErrNotFound    = errors.New("memory: not found")
	ErrExists      = errors.New("memory: already exists")
	ErrTooLarge    = errors.New("memory: too large")
	ErrIsDirectory = errors.New("memory: is a directory")
	ErrUnknown     = errors.New("memory: unknown scope")
)

// Entry describes one stored file or directory.
type Entry struct {
	Scope string `json:"scope"`
	// Path is relative to the scope root, slash-separated.
	Path       string    `json:"path"`
	Dir        bool      `json:"dir,omitempty"`
	Bytes      int64     `json:"bytes"`
	ModifiedAt time.Time `json:"modified_at"`
}

// Store is the memory of one project plus the user scope. It is safe for
// concurrent use; operations are serialized per store, and stores of the
// same directories must be obtained through one Manager so they share the
// lock.
type Store struct {
	mu    *sync.Mutex
	roots map[string]string // scope -> absolute directory
	// agent is the agent type owning the agent scope ("" = no such scope).
	agent string
	// agentMode is the agent memory's scope (AgentMemory*).
	agentMode string
}

// Manager hands out stores below one data directory (~/.sxh), in Claude
// Code's places:
//
//	projects/<slug>/memory/               a project's memory
//	agent-memory/<agent>/                 an agent's memory of the user
//	memory/user/                          the user's memory
//
// and, in the project itself, in sxh's project folder where Claude Code
// 2.1.337 uses its own (.claude becomes .sxh, docs/differences-from-cc.md
// §3; owner decision 2026-12-09, question 19):
//
//	<project>/.sxh/agent-memory/<agent>/       memory: project
//	<project>/.sxh/agent-memory-local/<agent>/ memory: local
//
// Versions up to 0.1.50 kept both project scopes of an agent under
// projects/<slug>/agent-memory/<agent>/, and 0.1.71 under
// <project>/.claude/; AgentStore moves the first to the new place, or
// copies the second there (a .claude folder may be Claude Code's own,
// which is left alone), the first time the agent's store is asked for
// and only when the new directory does not exist yet.
//
// <slug> is the repository key with every character that is not a
// letter or a digit replaced by "-" (sxhhome.ProjectSlug). Versions up
// to 0.1.27 kept the scopes under memory/<hash>/ and
// memory/agents/<agent>/<hash|user>/; those directories are not read
// (docs/cc-parity/claude-storage.md §7 says how to move them by hand).
type Manager struct {
	root string // the data directory
	base string // <data_dir>/memory: the user scope
	mu   sync.Mutex
}

// NewManager returns a manager rooted at dataDir.
func NewManager(dataDir string) *Manager {
	return &Manager{root: dataDir, base: filepath.Join(dataDir, "memory")}
}

// ProjectDir is the memory directory of a project.
func (m *Manager) ProjectDir(repoKey string) string {
	return filepath.Join(m.root, sxhhome.ProjectsDir, sxhhome.ProjectSlug(repoKey), sxhhome.MemoryDir)
}

// Store returns the store for a project. The manager's lock is shared by
// all stores it returns, which also serializes the user scope across
// projects.
func (m *Manager) Store(repoKey string) *Store {
	project := m.ProjectDir(repoKey)
	return &Store{mu: &m.mu, roots: map[string]string{
		ScopeProject: project,
		ScopeUser:    filepath.Join(m.base, "user"),
	}}
}

// AgentStore returns the store of a session running the agent type
// agent with the given memory mode: the project's store plus the agent
// scope. projectDir is the project's directory (the session tree's
// workspace), where the project and local scopes live. An invalid mode,
// or a project or local scope without a project directory, yields the
// plain project store, so a corrupt session setting can never name a
// directory.
func (m *Manager) AgentStore(repoKey, projectDir, agent, mode string) *Store {
	s := m.Store(repoKey)
	if agent == "" || !ValidAgentMemory(mode) {
		return s
	}
	name := AgentDirName(agent)
	var dir string
	switch mode {
	case AgentMemoryUser:
		dir = filepath.Join(m.root, agentMemoryDir, name)
	default:
		if projectDir == "" || !filepath.IsAbs(projectDir) {
			return s
		}
		sub := agentMemoryDir
		if mode == AgentMemoryLocal {
			sub = agentMemoryLocalDir
		}
		dir = filepath.Join(projectDir, sxhhome.DirName, sub, name)
		m.migrateAgentDir(filepath.Join(m.root, sxhhome.ProjectsDir, sxhhome.ProjectSlug(repoKey), agentMemoryDir, name), dir, true)
		m.migrateAgentDir(filepath.Join(projectDir, ".claude", sub, name), dir, false)
	}
	s.roots[ScopeAgent] = dir
	s.agent, s.agentMode = agent, mode
	return s
}

const (
	agentMemoryDir      = "agent-memory"
	agentMemoryLocalDir = "agent-memory-local"
)

// AgentDirName is the directory name of an agent type's memory: every
// character that is not a letter, a digit, "-" or "_" becomes "-", as
// Claude Code does ("unknown" for an empty result).
func AgentDirName(agent string) string {
	var b strings.Builder
	for _, r := range agent {
		if r < 0x80 && (r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	if b.Len() == 0 {
		return "unknown"
	}
	return b.String()
}

// migrateAgentDir moves (move) or copies an agent's project memory from
// a place earlier versions used to its new place, once: only when the
// old directory exists and the new one does not. A symbolic link at
// either place is left alone.
func (m *Manager) migrateAgentDir(old, dir string, move bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := os.Lstat(dir); err == nil || !errors.Is(err, os.ErrNotExist) {
		return
	}
	if fi, err := os.Lstat(old); err != nil || !fi.IsDir() {
		return
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return
	}
	if !move {
		if err := os.CopyFS(dir, os.DirFS(old)); err != nil {
			_ = os.RemoveAll(dir)
		}
		return
	}
	if err := os.Rename(old, dir); err == nil {
		return
	}
	// Another file system: copy, then remove the old directory.
	if err := os.CopyFS(dir, os.DirFS(old)); err != nil {
		_ = os.RemoveAll(dir)
		return
	}
	_ = os.RemoveAll(old)
}

// Root returns the directory of a scope ("" for an unknown scope).
func (s *Store) Root(scope string) string { return s.roots[scope] }

// Agent returns the agent type owning the agent scope ("" = none).
func (s *Store) Agent() string { return s.agent }

// Scopes lists the scopes every store has, in prompt order.
func Scopes() []string { return []string{ScopeUser, ScopeProject} }

// Scopes lists the scopes of this store in prompt order.
func (s *Store) Scopes() []string {
	if s.agent != "" {
		return []string{ScopeUser, ScopeProject, ScopeAgent}
	}
	return Scopes()
}

// CleanPath validates a scope-relative path and returns its canonical
// slash-separated form. The empty path (the scope root) is rejected
// unless allowRoot is set.
func CleanPath(p string, allowRoot bool) (string, error) {
	if !utf8.ValidString(p) {
		return "", fmt.Errorf("%w: not valid UTF-8", ErrInvalidPath)
	}
	if strings.ContainsRune(p, '\\') {
		return "", fmt.Errorf("%w: %q contains a backslash", ErrInvalidPath, p)
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("%w: %q contains a control character", ErrInvalidPath, p)
		}
	}
	if strings.HasPrefix(p, "/") {
		return "", fmt.Errorf("%w: %q is absolute", ErrInvalidPath, p)
	}
	trimmed := strings.TrimSuffix(p, "/")
	if trimmed == "" || trimmed == "." {
		if allowRoot {
			return "", nil
		}
		return "", fmt.Errorf("%w: a file path is required", ErrInvalidPath)
	}
	if len(trimmed) > MaxPathLength {
		return "", fmt.Errorf("%w: longer than %d bytes", ErrInvalidPath, MaxPathLength)
	}
	segs := strings.Split(trimmed, "/")
	if len(segs) > MaxPathDepth {
		return "", fmt.Errorf("%w: %q is nested deeper than %d levels", ErrInvalidPath, p, MaxPathDepth)
	}
	for _, seg := range segs {
		switch {
		case seg == "" || seg == ".":
			return "", fmt.Errorf("%w: %q has an empty segment", ErrInvalidPath, p)
		case seg == "..":
			return "", fmt.Errorf("%w: %q leaves the memory directory", ErrInvalidPath, p)
		case strings.HasPrefix(seg, "."):
			return "", fmt.Errorf("%w: %q has a hidden segment", ErrInvalidPath, p)
		case len(seg) > maxSegmentSize:
			return "", fmt.Errorf("%w: a segment of %q is longer than %d bytes", ErrInvalidPath, p, maxSegmentSize)
		case strings.TrimSpace(seg) != seg:
			return "", fmt.Errorf("%w: a segment of %q starts or ends with a space", ErrInvalidPath, p)
		}
	}
	clean := path.Clean(trimmed)
	if clean != trimmed {
		return "", fmt.Errorf("%w: %q", ErrInvalidPath, p)
	}
	return clean, nil
}

// resolve maps (scope, relative path) onto the filesystem. It refuses a
// path with a symbolic link anywhere between the scope root and the
// target (inclusive): the store never creates links, so one can only have
// been planted from outside.
func (s *Store) resolve(scope, rel string, allowRoot bool) (full, clean string, err error) {
	root, ok := s.roots[scope]
	if !ok {
		return "", "", fmt.Errorf("%w: %q (use %s)", ErrUnknown, scope, strings.Join(s.Scopes(), ", "))
	}
	clean, err = CleanPath(rel, allowRoot)
	if err != nil {
		return "", "", err
	}
	if info, lerr := facts.Cached.Lstat(root); lerr == nil && info.Mode()&os.ModeSymlink != 0 { // PERF-DMN-15
		return "", "", fmt.Errorf("%w: the %s memory directory is a symbolic link", ErrInvalidPath, scope)
	}
	full = root
	if clean == "" {
		return full, clean, nil
	}
	for _, seg := range strings.Split(clean, "/") {
		full = filepath.Join(full, seg)
		info, lerr := facts.Cached.Lstat(full)
		if lerr != nil {
			continue // not there yet: nothing to follow
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", "", fmt.Errorf("%w: %q passes through a symbolic link", ErrInvalidPath, rel)
		}
	}
	return full, clean, nil
}

// List returns every file of a scope (recursively), sorted by path. A
// scope that has no directory yet is empty.
func (s *Store) List(scope string) ([]Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.list(scope, false)
}

func (s *Store) list(scope string, withDirs bool) ([]Entry, error) {
	root, _, err := s.resolve(scope, "", true)
	if err != nil {
		return nil, err
	}
	out := []Entry{}
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == root && os.IsNotExist(err) {
				return filepath.SkipAll
			}
			return nil
		}
		if p == root {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil // temp files and anything hidden
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return nil
		}
		if d.IsDir() {
			if withDirs {
				out = append(out, Entry{Scope: scope, Path: filepath.ToSlash(rel), Dir: true, ModifiedAt: info.ModTime().UTC()})
			}
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		out = append(out, Entry{Scope: scope, Path: filepath.ToSlash(rel), Bytes: info.Size(), ModifiedAt: info.ModTime().UTC()})
		return nil
	})
	if err != nil && err != filepath.SkipAll {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// Stat describes one file or directory.
func (s *Store) Stat(scope, rel string) (Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stat(scope, rel)
}

func (s *Store) stat(scope, rel string) (Entry, error) {
	full, clean, err := s.resolve(scope, rel, true)
	if err != nil {
		return Entry{}, err
	}
	info, err := os.Lstat(full)
	if err != nil {
		if os.IsNotExist(err) {
			if clean == "" {
				return Entry{Scope: scope, Dir: true}, nil // an empty scope
			}
			return Entry{}, fmt.Errorf("%w: %s", ErrNotFound, VirtualPath(scope, clean))
		}
		return Entry{}, err
	}
	return Entry{Scope: scope, Path: clean, Dir: info.IsDir(), Bytes: sizeOf(info), ModifiedAt: info.ModTime().UTC()}, nil
}

func sizeOf(info os.FileInfo) int64 {
	if info.IsDir() {
		return 0
	}
	return info.Size()
}

// Read returns a file's content.
func (s *Store) Read(scope, rel string) (string, Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read(scope, rel)
}

func (s *Store) read(scope, rel string) (string, Entry, error) {
	full, clean, err := s.resolve(scope, rel, false)
	if err != nil {
		return "", Entry{}, err
	}
	info, err := os.Lstat(full)
	if err != nil {
		if os.IsNotExist(err) {
			return "", Entry{}, fmt.Errorf("%w: %s", ErrNotFound, VirtualPath(scope, clean))
		}
		return "", Entry{}, err
	}
	if info.IsDir() {
		return "", Entry{}, fmt.Errorf("%w: %s", ErrIsDirectory, VirtualPath(scope, clean))
	}
	if !info.Mode().IsRegular() {
		return "", Entry{}, fmt.Errorf("%w: %s is not a regular file", ErrInvalidPath, VirtualPath(scope, clean))
	}
	if info.Size() > MaxFileBytes {
		return "", Entry{}, fmt.Errorf("%w: %s is %d bytes", ErrTooLarge, VirtualPath(scope, clean), info.Size())
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return "", Entry{}, err
	}
	return string(data), Entry{Scope: scope, Path: clean, Bytes: info.Size(), ModifiedAt: info.ModTime().UTC()}, nil
}

// WriteMode selects how Write treats an existing file.
type WriteMode int

const (
	// WriteAny creates or replaces.
	WriteAny WriteMode = iota
	// WriteCreate fails with ErrExists when the file exists.
	WriteCreate
	// WriteReplace fails with ErrNotFound when the file does not exist.
	WriteReplace
)

// Write stores content atomically (temp file plus rename) and reports
// whether the file was created.
func (s *Store) Write(scope, rel, content string, mode WriteMode) (Entry, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.write(scope, rel, content, mode)
}

func (s *Store) write(scope, rel, content string, mode WriteMode) (Entry, bool, error) {
	full, clean, err := s.resolve(scope, rel, false)
	if err != nil {
		return Entry{}, false, err
	}
	if len(content) > MaxFileBytes {
		return Entry{}, false, fmt.Errorf("%w: %d bytes exceed the limit of %d", ErrTooLarge, len(content), MaxFileBytes)
	}
	if !utf8.ValidString(content) || strings.ContainsRune(content, 0) {
		return Entry{}, false, fmt.Errorf("%w: memory files must be text", ErrInvalidPath)
	}
	created := false
	info, err := os.Lstat(full)
	switch {
	case err == nil && info.IsDir():
		return Entry{}, false, fmt.Errorf("%w: %s", ErrIsDirectory, VirtualPath(scope, clean))
	case err == nil && mode == WriteCreate:
		return Entry{}, false, fmt.Errorf("%w: %s", ErrExists, VirtualPath(scope, clean))
	case err == nil:
	case !os.IsNotExist(err):
		return Entry{}, false, err
	case mode == WriteReplace:
		return Entry{}, false, fmt.Errorf("%w: %s", ErrNotFound, VirtualPath(scope, clean))
	default:
		created = true
		existing, lerr := s.list(scope, false)
		if lerr != nil {
			return Entry{}, false, lerr
		}
		if len(existing) >= MaxFiles {
			return Entry{}, false, fmt.Errorf("%w: the %s memory already holds %d files", ErrTooLarge, scope, MaxFiles)
		}
	}
	dir := filepath.Dir(full)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Entry{}, false, fmt.Errorf("%w: cannot create the directory of %s (a parent may be a file)", ErrInvalidPath, VirtualPath(scope, clean))
	}
	tmp, err := os.CreateTemp(dir, ".mem-*")
	if err != nil {
		return Entry{}, false, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.WriteString(content); err != nil {
		tmp.Close()
		return Entry{}, false, err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return Entry{}, false, err
	}
	if err := tmp.Close(); err != nil {
		return Entry{}, false, err
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		return Entry{}, false, err
	}
	if err := os.Rename(tmpName, full); err != nil {
		return Entry{}, false, err
	}
	now := time.Now().UTC()
	if fi, err := os.Lstat(full); err == nil {
		now = fi.ModTime().UTC()
	}
	return Entry{Scope: scope, Path: clean, Bytes: int64(len(content)), ModifiedAt: now}, created, nil
}

// Append adds text to the end of a file (creating it), separated from
// existing content by a newline.
func (s *Store) Append(scope, rel, text string) (Entry, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, _, err := s.read(scope, rel)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return Entry{}, false, err
	}
	if cur != "" && !strings.HasSuffix(cur, "\n") {
		cur += "\n"
	}
	return s.write(scope, rel, cur+text, WriteAny)
}

// Delete removes a file, or a directory with everything in it. It
// returns the files that were removed. The scope root cannot be deleted.
func (s *Store) Delete(scope, rel string) ([]Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	full, clean, err := s.resolve(scope, rel, false)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(full)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: %s", ErrNotFound, VirtualPath(scope, clean))
		}
		return nil, err
	}
	removed := []Entry{{Scope: scope, Path: clean, Dir: info.IsDir()}}
	if info.IsDir() {
		all, lerr := s.list(scope, false)
		if lerr != nil {
			return nil, lerr
		}
		removed = removed[:0]
		for _, e := range all {
			if strings.HasPrefix(e.Path, clean+"/") {
				removed = append(removed, e)
			}
		}
	}
	if err := os.RemoveAll(full); err != nil {
		return nil, err
	}
	return removed, nil
}

// Rename moves a file or directory within one scope or between scopes.
// The destination must not exist.
func (s *Store) Rename(fromScope, fromRel, toScope, toRel string) (Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	src, srcClean, err := s.resolve(fromScope, fromRel, false)
	if err != nil {
		return Entry{}, err
	}
	dst, dstClean, err := s.resolve(toScope, toRel, false)
	if err != nil {
		return Entry{}, err
	}
	info, err := os.Lstat(src)
	if err != nil {
		if os.IsNotExist(err) {
			return Entry{}, fmt.Errorf("%w: %s", ErrNotFound, VirtualPath(fromScope, srcClean))
		}
		return Entry{}, err
	}
	if _, err := os.Lstat(dst); err == nil {
		return Entry{}, fmt.Errorf("%w: %s", ErrExists, VirtualPath(toScope, dstClean))
	}
	if info.IsDir() && fromScope == toScope && strings.HasPrefix(dstClean+"/", srcClean+"/") {
		return Entry{}, fmt.Errorf("%w: cannot move a directory into itself", ErrInvalidPath)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return Entry{}, fmt.Errorf("%w: cannot create the directory of %s (a parent may be a file)", ErrInvalidPath, VirtualPath(toScope, dstClean))
	}
	if err := os.Rename(src, dst); err != nil {
		return Entry{}, err
	}
	return Entry{Scope: toScope, Path: dstClean, Dir: info.IsDir(), Bytes: sizeOf(info), ModifiedAt: info.ModTime().UTC()}, nil
}

// VirtualRoot is the root of the path namespace the model sees.
const VirtualRoot = "/memories"

// VirtualPath renders (scope, relative path) in the model's namespace:
// /memories/<scope>/<path>.
func VirtualPath(scope, rel string) string {
	if rel == "" {
		return VirtualRoot + "/" + scope
	}
	return VirtualRoot + "/" + scope + "/" + rel
}

// ParseVirtual splits a model-supplied path into scope and relative path.
// "/memories" itself returns an empty scope. The path must lie under
// /memories and name a known scope; traversal is rejected before any
// normalisation, so "/memories/project/../../etc" never reaches the
// filesystem.
func ParseVirtual(p string) (scope, rel string, err error) {
	if !utf8.ValidString(p) {
		return "", "", fmt.Errorf("%w: not valid UTF-8", ErrInvalidPath)
	}
	lower := strings.ToLower(p)
	if strings.Contains(lower, "%2e") || strings.Contains(lower, "%2f") || strings.Contains(lower, "%5c") {
		return "", "", fmt.Errorf("%w: %q contains an encoded path separator or dot", ErrInvalidPath, p)
	}
	trimmed := strings.TrimSuffix(p, "/")
	if trimmed == VirtualRoot {
		return "", "", nil
	}
	if !strings.HasPrefix(trimmed, VirtualRoot+"/") {
		return "", "", fmt.Errorf("%w: %q is outside %s (paths look like %s/project/notes.md or %s/user/preferences.md)",
			ErrInvalidPath, p, VirtualRoot, VirtualRoot, VirtualRoot)
	}
	rest := strings.TrimPrefix(trimmed, VirtualRoot+"/")
	scope, rel, _ = strings.Cut(rest, "/")
	// The agent scope is syntactically valid everywhere; a store without
	// one refuses it when the path is resolved.
	if scope != ScopeProject && scope != ScopeUser && scope != ScopeAgent {
		return "", "", fmt.Errorf("%w: %q must start with %s/%s/ or %s/%s/", ErrInvalidPath, p, VirtualRoot, ScopeProject, VirtualRoot, ScopeUser)
	}
	if rel, err = CleanPath(rel, true); err != nil {
		return "", "", err
	}
	return scope, rel, nil
}
