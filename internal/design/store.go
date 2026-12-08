// Package design is sxh's local design-system store and Claude Code
// 2.1.337's DesignSync tool on it. Claude Code syncs a local component
// library with a claude.ai/design project; sxh sends nothing to
// Anthropic, so its projects are folders on this machine (by default
// <data_dir>/design, or the designSync.dir setting: a folder a team can
// share or keep in git), with the same methods, plan rules and limits.
package design

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// ProjectType is the type of a design-system project (Claude Code's
// PROJECT_TYPE_DESIGN_SYSTEM; immutable at creation).
const ProjectType = "PROJECT_TYPE_DESIGN_SYSTEM"

// Limits, as Claude Code's.
const (
	MaxPathLen   = 256      // a stored path
	MaxGetFile   = 262144   // get_file's content cap
	MaxFileBytes = 12582912 // one uploaded file
	MaxPerCall   = 256
)

// ErrNotFound is returned for an unknown project or file.
var ErrNotFound = errors.New("not found")

// Project is a project's metadata.
type Project struct {
	ProjectID        string    `json:"projectId"`
	Name             string    `json:"name"`
	Type             string    `json:"type"`
	OwnerDisplayName string    `json:"ownerDisplayName,omitempty"`
	CreatedAt        time.Time `json:"createdAt"`
	UpdatedAt        time.Time `json:"updatedAt"`
}

// Asset is a registered Design System pane card.
type Asset struct {
	Name     string         `json:"name"`
	Path     string         `json:"path"`
	Subtitle string         `json:"subtitle,omitempty"`
	Viewport map[string]int `json:"viewport,omitempty"`
	Group    string         `json:"group,omitempty"`
}

// Store is a directory of projects: <Dir>/<projectId>/project.json,
// files/<path> and assets.json.
type Store struct {
	Dir   string
	Owner string // ownerDisplayName of the projects it creates
	Now   func() time.Time
	mu    sync.Mutex
}

var idRE = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func newID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b[:])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

func (s *Store) projectDir(id string) (string, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	if !idRE.MatchString(id) {
		return "", fmt.Errorf("%w: project %s", ErrNotFound, id)
	}
	return filepath.Join(s.Dir, id), nil
}

// Create makes a design-system project.
func (s *Store) Create(name string) (*Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	p := &Project{ProjectID: newID(), Name: name, Type: ProjectType, OwnerDisplayName: s.Owner, CreatedAt: now, UpdatedAt: now}
	dir := filepath.Join(s.Dir, p.ProjectID)
	if err := os.MkdirAll(filepath.Join(dir, "files"), 0o700); err != nil {
		return nil, err
	}
	return p, writeJSON(filepath.Join(dir, "project.json"), p)
}

// Get reads a project's metadata.
func (s *Store) Get(id string) (*Project, error) {
	dir, err := s.projectDir(id)
	if err != nil {
		return nil, err
	}
	var p Project
	b, err := os.ReadFile(filepath.Join(dir, "project.json"))
	if err != nil {
		return nil, fmt.Errorf("%w: project %s", ErrNotFound, id)
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

// List returns the projects, most recently updated first.
func (s *Store) List() ([]*Project, error) {
	ents, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []*Project
	for _, e := range ents {
		if p, err := s.Get(e.Name()); err == nil {
			out = append(out, p)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out, nil
}

// FilesDir is the folder holding a project's files.
func (s *Store) FilesDir(id string) string {
	dir, err := s.projectDir(id)
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "files")
}

// Files lists a project's stored paths, sorted.
func (s *Store) Files(id string) ([]string, error) {
	if _, err := s.Get(id); err != nil {
		return nil, err
	}
	dir, _ := s.projectDir(id)
	root := filepath.Join(dir, "files")
	out := []string{}
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	sort.Strings(out)
	return out, err
}

// File is get_file's answer.
type File struct {
	Content     string
	ContentType string
	IsBase64    bool
	Truncated   bool
}

// TextExt are the extensions uploaded and read as UTF-8 text.
var TextExt = map[string]bool{"html": true, "css": true, "js": true, "jsx": true, "mjs": true, "cjs": true, "ts": true, "tsx": true, "mts": true, "cts": true, "json": true, "svg": true, "xml": true, "md": true, "txt": true, "csv": true, "yaml": true, "yml": true, "toml": true}

func ext(p string) string { return strings.TrimPrefix(strings.ToLower(path.Ext(p)), ".") }

// ContentType of a stored path.
func ContentType(p string) string {
	switch ext(p) {
	case "ts", "tsx", "mts", "cts", "jsx":
		return "text/plain; charset=utf-8"
	case "md":
		return "text/markdown; charset=utf-8"
	case "yaml", "yml":
		return "application/yaml"
	case "toml":
		return "application/toml"
	}
	if t := mime.TypeByExtension(path.Ext(p)); t != "" {
		return t
	}
	return "application/octet-stream"
}

func (s *Store) filePath(id, p string) (string, error) {
	dir, err := s.projectDir(id)
	if err != nil {
		return "", err
	}
	stored := StoredName(p)
	if stored == "" || strings.Contains(stored, "\x00") || containsDotDot(stored) {
		return "", fmt.Errorf("invalid path %q", p)
	}
	return filepath.Join(dir, "files", filepath.FromSlash(stored)), nil
}

func containsDotDot(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

// Read reads one file, capped at MaxGetFile bytes.
func (s *Store) Read(id, p string) (*File, error) {
	if _, err := s.Get(id); err != nil {
		return nil, err
	}
	fp, err := s.filePath(id, p)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(fp)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, p)
	}
	f := &File{ContentType: ContentType(p)}
	if len(b) > MaxGetFile {
		b, f.Truncated = b[:MaxGetFile], true
	}
	if TextExt[ext(p)] && utf8.Valid(b) || TextExt[ext(p)] && f.Truncated {
		f.Content = strings.ToValidUTF8(string(b), "")
	} else {
		f.Content, f.IsBase64 = base64.StdEncoding.EncodeToString(b), true
	}
	return f, nil
}

// Upload is one file to write.
type Upload struct {
	Path string
	Data []byte
}

// Write stores files (all or nothing: every file is staged first).
func (s *Store) Write(id string, ups []Upload) (int, error) {
	if _, err := s.Get(id); err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	type staged struct{ tmp, dst string }
	var st []staged
	cleanup := func() {
		for _, x := range st {
			_ = os.Remove(x.tmp)
		}
	}
	for _, u := range ups {
		dst, err := s.filePath(id, u.Path)
		if err != nil {
			cleanup()
			return 0, err
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			cleanup()
			return 0, err
		}
		f, err := os.CreateTemp(filepath.Dir(dst), ".up-*")
		if err != nil {
			cleanup()
			return 0, err
		}
		_, werr := f.Write(u.Data)
		cerr := f.Close()
		st = append(st, staged{f.Name(), dst})
		if werr != nil || cerr != nil {
			cleanup()
			return 0, errors.Join(werr, cerr)
		}
	}
	for _, x := range st {
		if err := os.Rename(x.tmp, x.dst); err != nil {
			cleanup()
			return 0, err
		}
	}
	return len(ups), s.touch(id)
}

// Delete removes stored files; a missing one is not an error. It
// returns how many existed.
func (s *Store) Delete(id string, paths []string) (int, error) {
	if _, err := s.Get(id); err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	dir, _ := s.projectDir(id)
	root := filepath.Join(dir, "files")
	n := 0
	for _, p := range paths {
		fp, err := s.filePath(id, p)
		if err != nil {
			continue
		}
		if err := os.Remove(fp); err == nil {
			n++
			for d := filepath.Dir(fp); d != root && strings.HasPrefix(d, root); d = filepath.Dir(d) {
				if os.Remove(d) != nil {
					break
				}
			}
		}
	}
	return n, s.touch(id)
}

// Assets reads the registered cards.
func (s *Store) Assets(id string) ([]Asset, error) {
	dir, err := s.projectDir(id)
	if err != nil {
		return nil, err
	}
	var out []Asset
	b, err := os.ReadFile(filepath.Join(dir, "assets.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return out, json.Unmarshal(b, &out)
}

// Register adds or replaces cards by path.
func (s *Store) Register(id string, as []Asset) (int, error) {
	return s.editAssets(id, func(cur []Asset) []Asset {
		for _, a := range as {
			a.Path = StoredName(a.Path)
			found := false
			for i := range cur {
				if cur[i].Path == a.Path {
					cur[i], found = a, true
				}
			}
			if !found {
				cur = append(cur, a)
			}
		}
		return cur
	}, len(as))
}

// Unregister removes the cards of paths (idempotent).
func (s *Store) Unregister(id string, paths []string) (int, error) {
	drop := map[string]bool{}
	for _, p := range paths {
		drop[StoredName(p)] = true
	}
	return s.editAssets(id, func(cur []Asset) []Asset {
		out := cur[:0]
		for _, a := range cur {
			if !drop[a.Path] {
				out = append(out, a)
			}
		}
		return out
	}, len(drop))
}

func (s *Store) editAssets(id string, f func([]Asset) []Asset, n int) (int, error) {
	if _, err := s.Get(id); err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := s.Assets(id)
	if err != nil {
		return 0, err
	}
	dir, _ := s.projectDir(id)
	if err := writeJSON(filepath.Join(dir, "assets.json"), f(cur)); err != nil {
		return 0, err
	}
	return n, s.touch(id)
}

func (s *Store) touch(id string) error {
	p, err := s.Get(id)
	if err != nil {
		return err
	}
	p.UpdatedAt = s.now()
	dir, _ := s.projectDir(id)
	return writeJSON(filepath.Join(dir, "project.json"), p)
}

func writeJSON(p string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// ---- names, as Claude Code stores them ----

// Normalize is Claude Code's path form: forward slashes, no empty or
// "." segments.
func Normalize(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	var segs []string
	for _, s := range strings.Split(p, "/") {
		if s != "" && s != "." {
			segs = append(segs, s)
		}
	}
	return strings.Join(segs, "/")
}

const droppedChars = "\u200B-\u200F\u2028\u2029\u00AD\uFEFF#?"

var plainer = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile("[\u2018\u2019\u201A\u201B\u2039\u203A]"), "'"},
	{regexp.MustCompile("[\u201C\u201D\u201E\u201F\u00AB\u00BB]"), `"`},
	{regexp.MustCompile("[\u2013\u2014]"), "-"},
	{regexp.MustCompile("\u2026"), "..."},
	{regexp.MustCompile("[\u00A0\u2000-\u200A\u202F\u205F\u3000]"), " "},
	{regexp.MustCompile("[" + droppedChars + "]"), ""},
}

// StoredName is the name a path is stored under: its file name (not its
// folders) loses '#', '?' and some invisible characters, and curly and
// angle quotes, long dashes, the ellipsis and unusual spaces become
// plain. "" means no usable name is left.
func StoredName(p string) string {
	segs := strings.Split(Normalize(p), "/")
	last := segs[len(segs)-1]
	for _, r := range plainer {
		last = r.re.ReplaceAllString(last, r.with)
	}
	if last == "" || last == "." || last == ".." {
		return ""
	}
	segs[len(segs)-1] = last
	return strings.Join(segs, "/")
}

// IsGlob reports whether a plan entry is a pattern.
func IsGlob(p string) bool { return strings.ContainsAny(p, "*?") }

// PlanEntry is a plan entry as stored: a pattern stays as written, an
// exact path becomes its stored name.
func PlanEntry(p string) string {
	n := Normalize(p)
	if IsGlob(n) {
		return n
	}
	return StoredName(n)
}

// MaxWildcards per pattern.
const MaxWildcards = 3

// GlobRE compiles a plan pattern: '*' within a segment, '**' at any
// depth, '?' one character.
func GlobRE(g string) (*regexp.Regexp, error) {
	var b strings.Builder
	n := 0
	for i := 0; i < len(g); {
		c := g[i]
		switch {
		case c == '*' && i+1 < len(g) && g[i+1] == '*':
			if n++; n > MaxWildcards {
				return nil, fmt.Errorf("glob %q exceeds %d '*'/'**' wildcards", g, MaxWildcards)
			}
			if i+2 < len(g) && g[i+2] == '/' {
				b.WriteString("(?:.*/)?")
				i += 3
			} else {
				b.WriteString(".*")
				i += 2
			}
		case c == '*':
			if n++; n > MaxWildcards {
				return nil, fmt.Errorf("glob %q exceeds %d '*'/'**' wildcards", g, MaxWildcards)
			}
			b.WriteString("[^/]*")
			i++
		case c == '?':
			b.WriteString("[^/]")
			i++
		default:
			_, size := utf8.DecodeRuneInString(g[i:])
			b.WriteString(regexp.QuoteMeta(g[i : i+size]))
			i += size
		}
	}
	return regexp.Compile("^" + b.String() + "$")
}

// InPlan reports whether a path is covered by plan entries.
func InPlan(p string, entries []string) bool {
	r := StoredName(p)
	if r == "" || len(r) > MaxPathLen || containsDotDot(r) || strings.Contains(r, "\x00") {
		return false
	}
	for _, e := range entries {
		o := PlanEntry(e)
		if IsGlob(o) {
			if re, err := GlobRE(o); err == nil && re.MatchString(r) {
				return true
			}
		} else if o == r {
			return true
		}
	}
	return false
}

// Reserved reports CLAUDE.md, CLAUDE.local.md and .claude/ paths, which
// carry agent instructions.
func Reserved(p string) bool {
	for _, x := range []string{Normalize(p), StoredName(p)} {
		t := strings.ToLower(x)
		for _, r := range []string{"claude.md", "claude.local.md", ".claude"} {
			if t == r || strings.HasPrefix(t, r+"/") {
				return true
			}
		}
	}
	return false
}
