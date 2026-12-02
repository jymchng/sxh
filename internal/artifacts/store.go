// Package artifacts implements the content-addressed artifact store.
// Large tool outputs and binaries are stored as files (sha256-addressed,
// deduplicated, atomically written) with metadata in SQLite; event
// payloads carry references, never raw bytes.
package artifacts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/sxh-io/sxh/internal/domain"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// Ref is a stored artifact reference.
type Ref struct {
	ID          string `json:"id"`
	SHA256      string `json:"sha256"`
	Size        int64  `json:"size"`
	ContentType string `json:"content_type"`
	Path        string `json:"-"`
}

// Marshal renders the protocol-safe reference (no filesystem path).
func (r *Ref) Marshal() json.RawMessage {
	b, _ := json.Marshal(struct {
		ID          string `json:"id"`
		SHA256      string `json:"sha256"`
		Size        int64  `json:"size"`
		ContentType string `json:"content_type"`
	}{r.ID, r.SHA256, r.Size, r.ContentType})
	return b
}

// Store is the content-addressed store.
type Store struct {
	dir      string
	repos    *sqlite.Repos
	maxBytes int64
}

// New creates (or opens) the store under dir.
func New(dir string, repos *sqlite.Repos, maxBytes int64) (*Store, error) {
	if dir == "" {
		return nil, fmt.Errorf("artifacts: dir is required")
	}
	if maxBytes <= 0 {
		maxBytes = 64 << 20
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("artifacts: mkdir %s: %w", dir, err)
	}
	return &Store{dir: dir, repos: repos, maxBytes: maxBytes}, nil
}

// MaxBytes is the configured size cap.
func (s *Store) MaxBytes() int64 { return s.maxBytes }

// Put stores data under its content hash, deduplicating by (session,
// sha256). The file is written atomically before the metadata row commits.
func (s *Store) Put(ctx context.Context, sessionID string, data []byte, contentType string) (*Ref, error) {
	if int64(len(data)) > s.maxBytes {
		return nil, fmt.Errorf("artifacts: payload %d exceeds cap %d", len(data), s.maxBytes)
	}
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])

	// Dedupe within the session.
	if existing, err := s.repos.Artifacts.GetBySHTx(ctx, s.repos.DB.SQL(), sessionID, sha); err == nil {
		return &Ref{ID: existing.ID, SHA256: existing.SHA256, Size: existing.Size, ContentType: existing.ContentType, Path: existing.Path}, nil
	}

	rel := filepath.Join(sha[:2], sha)
	full := filepath.Join(s.dir, rel)
	if _, err := os.Stat(full); err != nil {
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return nil, err
		}
		tmp, err := os.CreateTemp(filepath.Dir(full), ".art-*")
		if err != nil {
			return nil, err
		}
		tmpName := tmp.Name()
		defer os.Remove(tmpName)
		if _, err := tmp.Write(data); err != nil {
			tmp.Close()
			return nil, err
		}
		if err := tmp.Sync(); err != nil {
			tmp.Close()
			return nil, err
		}
		if err := tmp.Close(); err != nil {
			return nil, err
		}
		if err := os.Rename(tmpName, full); err != nil {
			return nil, err
		}
	}

	meta := &sqlite.ArtifactMeta{
		ID:          domain.NewArtifactID(),
		SessionID:   sessionID,
		SHA256:      sha,
		Size:        int64(len(data)),
		ContentType: contentType,
		Path:        rel,
		CreatedAt:   time.Now().UTC(),
	}
	if err := s.repos.DB.WithTx(ctx, func(tx *sqlite.Tx) error {
		return s.repos.Artifacts.InsertTx(ctx, tx, meta)
	}); err != nil {
		return nil, fmt.Errorf("artifacts: insert meta: %w", err)
	}
	return &Ref{ID: meta.ID, SHA256: sha, Size: meta.Size, ContentType: contentType, Path: full}, nil
}

// Open returns a reader over the artifact bytes, verifying integrity on
// EOF (a tampered file surfaces as a read error).
func (s *Store) Open(ctx context.Context, id string) (io.ReadCloser, *Ref, error) {
	meta, err := s.repos.Artifacts.GetTx(ctx, s.repos.DB.SQL(), id)
	if err != nil {
		return nil, nil, err
	}
	full := filepath.Join(s.dir, meta.Path)
	f, err := os.Open(full)
	if err != nil {
		return nil, nil, fmt.Errorf("artifacts: open %s: %w", id, err)
	}
	ref := &Ref{ID: meta.ID, SHA256: meta.SHA256, Size: meta.Size, ContentType: meta.ContentType, Path: full}
	return newVerifyingReader(f, meta.SHA256, ref), ref, nil
}

// ReadAll returns the artifact bytes after integrity verification.
func (s *Store) ReadAll(ctx context.Context, id string) ([]byte, *Ref, error) {
	rc, ref, err := s.Open(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		return nil, nil, err
	}
	return data, ref, nil
}

// Verify re-hashes an artifact and reports corruption.
func (s *Store) Verify(ctx context.Context, id string) error {
	_, _, err := s.ReadAll(ctx, id)
	return err
}

// verifyingReader hashes while reading and fails the read on mismatch.
type verifyingReader struct {
	r        io.ReadCloser
	h        hash.Hash
	want     string
	ref      *Ref
	verified bool
}

func newVerifyingReader(r io.ReadCloser, want string, ref *Ref) *verifyingReader {
	return &verifyingReader{r: r, h: sha256.New(), want: want, ref: ref}
}

func (v *verifyingReader) Read(p []byte) (int, error) {
	n, err := v.r.Read(p)
	if n > 0 {
		v.h.Write(p[:n])
	}
	if err == io.EOF && !v.verified {
		v.verified = true
		if got := hex.EncodeToString(v.h.Sum(nil)); got != v.want {
			return n, fmt.Errorf("artifacts: integrity mismatch for %s: got %s want %s", v.ref.ID, got, v.want)
		}
	}
	return n, err
}

func (v *verifyingReader) Close() error { return v.r.Close() }
