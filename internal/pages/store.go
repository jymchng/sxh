// Package pages is sxh's self-hosted store for Claude Code's Artifact
// tool: pages published by the model, their supporting files, comment
// threads and a small document database, kept under the daemon's data
// directory and served by the daemon's HTTP server (or mirrored to a
// static directory). sxh has no claude.ai account, so nothing leaves
// the machine unless a static host serves the mirror.
//
// Layout (<data_dir>/pages):
//
//	<id>/meta.json       the page's record (title, versions, file list)
//	<id>/files/<path>    the published files; files/index.html is the page
//	<id>/comments.json   comment threads
//	<id>/db/<collection>/<doc_id>.json  database documents
//
// Ids are random UUIDs: a page's URL is its access key (unguessable,
// private by default).
package pages

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Limits (Claude Code's, from the tool's description).
const (
	// MaxPageBytes and MaxBinaryBytes: Claude Code 2.1.352 publishes
	// pages and files of up to 32 MiB (23 MiB in 2.1.351; before that
	// 16 MiB for pages and text files and 15 MiB for others).
	MaxPageBytes     = 32 << 20  // the page and each text file
	MaxBinaryBytes   = 32 << 20  // each other file
	MaxPublishFiles  = 255       // files of one publish
	MaxPublishBytes  = 64 << 20  // bytes of one publish
	MaxVersionFiles  = 511       // files of a version
	MaxVersionBytes  = 256 << 20 // bytes of a version
	MaxTitleScan     = 8 << 10   // a page's <title> is read from its first 8 KB
	PageFile         = "index.html"
	MaxCommentBytes  = 4096
	MaxBatchWrites   = 50
	DefaultListLimit = 25
)

// Errors.
var (
	ErrNotFound = errors.New("pages: not found")
	ErrConflict = errors.New("pages: the artifact changed since it was read")
)

// File is one published file.
type File struct {
	Size        int64  `json:"size"`
	ContentType string `json:"content_type"`
	SHA256      string `json:"sha256"`
}

// Version is one publish.
type Version struct {
	N         int       `json:"n"`
	At        time.Time `json:"at"`
	Label     string    `json:"label,omitempty"`
	SessionID string    `json:"session_id,omitempty"`
}

// Page is a published artifact.
type Page struct {
	ID          string          `json:"id"`
	Title       string          `json:"title"`
	Description string          `json:"description,omitempty"`
	Icon        string          `json:"icon,omitempty"`
	Markdown    bool            `json:"markdown,omitempty"`
	SessionID   string          `json:"session_id,omitempty"`
	Source      string          `json:"source,omitempty"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
	Version     int             `json:"version"`
	Versions    []Version       `json:"versions"`
	Files       map[string]File `json:"files"`
}

// Paths lists the published paths, sorted, the page first.
func (p *Page) Paths() []string {
	out := make([]string, 0, len(p.Files))
	for k := range p.Files {
		if k != PageFile {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	if _, ok := p.Files[PageFile]; ok {
		out = append([]string{PageFile}, out...)
	}
	return out
}

// Store is the page store.
type Store struct {
	// Dir holds the pages.
	Dir string

	mu sync.Mutex
}

// Open creates the store directory.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &Store{Dir: dir}, nil
}

var idRE = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// ValidID reports whether s is a page id.
func ValidID(s string) bool { return idRE.MatchString(s) }

func newID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b[:])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

func (s *Store) pageDir(id string) string { return filepath.Join(s.Dir, id) }

// CleanPath checks a published path: relative, slash-separated, no
// "." or ".." segment, no leading slash.
func CleanPath(p string) (string, error) {
	if p == "" || len(p) > 512 || strings.HasPrefix(p, "/") || strings.Contains(p, "\\") || strings.ContainsRune(p, 0) {
		return "", fmt.Errorf("invalid published path %q", p)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("invalid published path %q", p)
		}
	}
	return p, nil
}

// Get loads a page.
func (s *Store) Get(id string) (*Page, error) {
	if !ValidID(id) {
		return nil, ErrNotFound
	}
	b, err := os.ReadFile(filepath.Join(s.pageDir(id), "meta.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var p Page
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, err
	}
	if p.Files == nil {
		p.Files = map[string]File{}
	}
	return &p, nil
}

// List returns the pages, most recently updated first.
func (s *Store) List() ([]*Page, error) {
	ents, err := os.ReadDir(s.Dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var out []*Page
	for _, e := range ents {
		if !e.IsDir() || !ValidID(e.Name()) {
			continue
		}
		if p, err := s.Get(e.Name()); err == nil {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out, nil
}

// ReadFile returns a published file's bytes.
func (s *Store) ReadFile(id, p string) ([]byte, File, error) {
	pg, err := s.Get(id)
	if err != nil {
		return nil, File{}, err
	}
	f, ok := pg.Files[p]
	if !ok {
		return nil, File{}, ErrNotFound
	}
	b, err := os.ReadFile(filepath.Join(s.pageDir(id), "files", filepath.FromSlash(p)))
	if err != nil {
		return nil, File{}, ErrNotFound
	}
	return b, f, nil
}

// Delete removes a page and its copy in mirrorDir ("" for none).
func (s *Store) Delete(id, mirrorDir string) error {
	if _, err := s.Get(id); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if mirrorDir != "" {
		_ = os.RemoveAll(filepath.Join(mirrorDir, id))
	}
	return os.RemoveAll(s.pageDir(id))
}

// PublishRequest is one publish.
type PublishRequest struct {
	// ID updates that page; empty creates one.
	ID string
	// BaseVersion is the version the caller built on (0: none known).
	BaseVersion int
	// Force overwrites a newer version.
	Force bool

	Title, Description, Icon, Label string
	// Page is the page's content (nil keeps the current page on an
	// update). Markdown pages are rendered to HTML by the caller.
	Page     []byte
	Markdown bool
	// Files adds or replaces (non-nil) or removes (nil) published files.
	Files map[string][]byte
	// ContentTypes overrides the type inferred from a file's extension.
	ContentTypes map[string]string

	SessionID, Source string
	// MirrorDir, when set, receives a copy of the page's files at
	// <MirrorDir>/<id>/ for a static web server (artifacts.publishDir).
	MirrorDir string
}

// ConflictError is a refused publish: the page has a newer version.
type ConflictError struct {
	Live int
}

func (e *ConflictError) Error() string {
	return fmt.Sprintf("the artifact is at version %d, newer than the version this publish was built on", e.Live)
}

func (e *ConflictError) Unwrap() error { return ErrConflict }

// Publish writes a version.
func (s *Store) Publish(req PublishRequest) (*Page, error) {
	if len(req.Files) > MaxPublishFiles {
		return nil, fmt.Errorf("one publish sends at most %d files", MaxPublishFiles)
	}
	total := int64(len(req.Page))
	if len(req.Page) > MaxPageBytes {
		return nil, fmt.Errorf("the page is %d bytes; the limit is %dMB", len(req.Page), MaxPageBytes>>20)
	}
	for p, b := range req.Files {
		if _, err := CleanPath(p); err != nil {
			return nil, err
		}
		if p == PageFile {
			return nil, errors.New("index.html is the page itself: publish it as file_path")
		}
		ct := contentType(p, req.ContentTypes[p])
		limit := MaxPageBytes
		if !textType(ct) {
			limit = MaxBinaryBytes
		}
		if len(b) > limit {
			return nil, fmt.Errorf("%s is %d bytes; the limit is %dMB", p, len(b), limit>>20)
		}
		total += int64(len(b))
	}
	if total > MaxPublishBytes {
		return nil, errors.New("one publish sends at most 64MB")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	var pg *Page
	if req.ID != "" {
		got, err := s.Get(req.ID)
		if err != nil {
			return nil, err
		}
		if req.BaseVersion != 0 && req.BaseVersion != got.Version && !req.Force {
			return nil, &ConflictError{Live: got.Version}
		}
		pg = got
	} else {
		if req.Page == nil {
			return nil, errors.New("a new artifact needs a page")
		}
		pg = &Page{ID: newID(), CreatedAt: now, Files: map[string]File{}, SessionID: req.SessionID}
	}
	sizes := map[string]int64{}
	for p, f := range pg.Files {
		sizes[p] = f.Size
	}
	if req.Page != nil {
		sizes[PageFile] = int64(len(req.Page))
	}
	for p, b := range req.Files {
		if b == nil {
			delete(sizes, p)
		} else {
			sizes[p] = int64(len(b))
		}
	}
	var size int64
	for _, n := range sizes {
		size += n
	}
	if len(sizes) > MaxVersionFiles || size > MaxVersionBytes {
		return nil, errors.New("a version holds at most 511 files and 256MB in all: publish fewer or smaller files")
	}
	dir := s.pageDir(pg.ID)
	if err := os.MkdirAll(filepath.Join(dir, "files"), 0o700); err != nil {
		return nil, err
	}
	write := func(p string, b []byte, ct string) error {
		full := filepath.Join(dir, "files", filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			return err
		}
		if err := writeAtomic(full, b); err != nil {
			return err
		}
		sum := sha256.Sum256(b)
		pg.Files[p] = File{Size: int64(len(b)), ContentType: ct, SHA256: hex.EncodeToString(sum[:])}
		return nil
	}
	if req.Page != nil {
		if err := write(PageFile, req.Page, "text/html; charset=utf-8"); err != nil {
			return nil, err
		}
		pg.Markdown = req.Markdown
	}
	for p, b := range req.Files {
		if b == nil {
			delete(pg.Files, p)
			_ = os.Remove(filepath.Join(dir, "files", filepath.FromSlash(p)))
			continue
		}
		if err := write(p, b, contentType(p, req.ContentTypes[p])); err != nil {
			return nil, err
		}
	}
	if req.Title != "" {
		pg.Title = req.Title
	}
	if req.Description != "" {
		pg.Description = req.Description
	}
	if req.Icon != "" {
		pg.Icon = req.Icon
	}
	if req.Source != "" {
		pg.Source = req.Source
	}
	pg.Version++
	pg.UpdatedAt = now
	pg.Versions = append(pg.Versions, Version{N: pg.Version, At: now, Label: req.Label, SessionID: req.SessionID})
	if err := s.saveMeta(pg); err != nil {
		return nil, err
	}
	if req.MirrorDir != "" {
		if err := s.mirror(pg, req.MirrorDir); err != nil {
			return pg, fmt.Errorf("published, but the copy to artifacts.publishDir failed: %w", err)
		}
	}
	return pg, nil
}

func (s *Store) saveMeta(pg *Page) error {
	b, err := json.MarshalIndent(pg, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(s.pageDir(pg.ID), "meta.json"), b)
}

// mirror copies a page's files to <dir>/<id>/, removing files the
// page no longer has.
func (s *Store) mirror(pg *Page, dir string) error {
	dst := filepath.Join(dir, pg.ID)
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	keep := map[string]bool{}
	for p := range pg.Files {
		keep[filepath.FromSlash(p)] = true
		b, err := os.ReadFile(filepath.Join(s.pageDir(pg.ID), "files", filepath.FromSlash(p)))
		if err != nil {
			return err
		}
		full := filepath.Join(dst, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		if err := writeAtomic(full, b); err != nil {
			return err
		}
		_ = os.Chmod(full, 0o644)
	}
	return filepath.WalkDir(dst, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(dst, p)
		if !keep[rel] {
			_ = os.Remove(p)
		}
		return nil
	})
}

func writeAtomic(path string, b []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// contentType is a file's media type: the given one, else the one its
// extension names.
func contentType(p, given string) string {
	if given != "" {
		return given
	}
	ext := strings.ToLower(path.Ext(p))
	switch ext {
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".html", ".htm":
		return "text/html; charset=utf-8"
	case ".json", ".map":
		return "application/json"
	case ".md":
		return "text/markdown; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".txt", ".csv", ".tsv":
		return mime.TypeByExtension(ext)
	case ".wasm":
		return "application/wasm"
	case ".woff2":
		return "font/woff2"
	case ".woff":
		return "font/woff"
	}
	if t := mime.TypeByExtension(ext); t != "" {
		return t
	}
	return "application/octet-stream"
}

// textType reports a text media type.
func textType(ct string) bool {
	return strings.HasPrefix(ct, "text/") || strings.Contains(ct, "json") || strings.Contains(ct, "javascript") || strings.Contains(ct, "svg") || strings.Contains(ct, "xml")
}

// TextType is textType for callers.
func TextType(ct string) bool { return textType(ct) }
