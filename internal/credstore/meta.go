package credstore

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/sxh-io/sxh/internal/sxhhome"
)

// The meta file keeps what is not secret about the stored keys, beside
// the store (security review 2026-12-11):
//
//   - keyIdSalt: a random per-install salt of the key ids `sxh auth
//     status` shows (KeyID), so an 8-hex id cannot confirm a guess of a
//     short key offline: the salt is as private as the store (mode
//     0600, closed to the model's tools);
//   - entries: per provider, the backend `sxh auth set` used (Get reads
//     it first, so a failed Keychain write that fell back to the file
//     cannot leave a stale copy that shadows the file) and the host of
//     the provider's base URL the key was stored for (a key is not sent
//     to another host).

// MetaName is the meta file, in sxh's directory.
const MetaName = "credentials-meta.json"

// MetaPath is <sxh dir>/credentials-meta.json ("" without a home).
func MetaPath() string {
	d := sxhhome.Dir()
	if d == "" {
		return ""
	}
	return filepath.Join(d, MetaName)
}

// Entry is what the meta file records of one stored key.
type Entry struct {
	// Backend took the key (NameKeychain, NameSecretTool, NameFile).
	Backend string `json:"backend,omitempty"`
	// Origin is the origin (scheme, host, port) of the provider's base
	// URL when the key was stored ("" for a key stored before origins
	// were recorded).
	Origin string `json:"origin,omitempty"`
}

// Meta is the meta file.
type Meta struct {
	path string
	mu   sync.Mutex
	// salt is kept once read (or the process's own when path is "").
	salt string
}

// NewMeta returns the meta file at path ("": in memory only, a fresh
// salt per process; for tests).
func NewMeta(path string) *Meta { return &Meta{path: path} }

type metaDoc struct {
	KeyIDSalt string           `json:"keyIdSalt,omitempty"`
	Entries   map[string]Entry `json:"entries,omitempty"`
}

func (m *Meta) read() (metaDoc, error) {
	var d metaDoc
	if m.path == "" {
		return d, nil
	}
	b, err := os.ReadFile(m.path)
	if errors.Is(err, os.ErrNotExist) {
		return d, nil
	}
	if err != nil {
		return d, fmt.Errorf("credentials meta: %v", err)
	}
	if err := json.Unmarshal(b, &d); err != nil {
		return metaDoc{}, fmt.Errorf("credentials meta %s: not valid JSON", m.path)
	}
	return d, nil
}

func (m *Meta) write(d metaDoc) error {
	if m.path == "" {
		return nil
	}
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return errors.New("credentials meta: cannot encode")
	}
	dir := filepath.Dir(m.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("credentials meta: %v", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("credentials meta: %v", err)
	}
	if err := sxhhome.WriteFileAtomic(m.path, append(b, '\n'), 0o600); err != nil {
		return fmt.Errorf("credentials meta: %v", err)
	}
	return nil
}

func newSalt() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Salt is the per-install key id salt, created on first use. A meta
// file that cannot be read or written gives a salt of this process
// only (ids then differ between programs, never a weaker id).
func (m *Meta) Salt() string {
	if m == nil {
		return ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.salt != "" {
		return m.salt
	}
	d, err := m.read()
	if err == nil && d.KeyIDSalt != "" {
		m.salt = d.KeyIDSalt
		return m.salt
	}
	m.salt = newSalt()
	if err == nil {
		d.KeyIDSalt = m.salt
		_ = m.write(d)
	}
	return m.salt
}

// Entry returns what is recorded of provider's key.
func (m *Meta) Entry(provider string) (Entry, bool) {
	if m == nil {
		return Entry{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	d, err := m.read()
	if err != nil {
		return Entry{}, false
	}
	e, ok := d.Entries[provider]
	return e, ok
}

// Put records provider's key (nil e: forget it).
func (m *Meta) Put(provider string, e *Entry) error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	d, err := m.read()
	if err != nil {
		return err
	}
	if d.KeyIDSalt == "" {
		if m.salt == "" {
			m.salt = newSalt()
		}
		d.KeyIDSalt = m.salt
	}
	if e == nil {
		if _, ok := d.Entries[provider]; !ok {
			return nil
		}
		delete(d.Entries, provider)
	} else {
		if d.Entries == nil {
			d.Entries = map[string]Entry{}
		}
		d.Entries[provider] = *e
	}
	return m.write(d)
}

// KeyID is what `sxh auth status` shows of a key: 8 hex digits of a
// hash salted with this install's secret salt, never a part of the
// key, and useless to check a guess without the salt.
func KeyID(salt, key string) string {
	if key == "" {
		return ""
	}
	h := sha256.Sum256([]byte("sxh-key-id\x00" + salt + "\x00" + key))
	return hex.EncodeToString(h[:4])
}

// SecretPaths are the files that hold stored keys or their salt: the
// credentials and meta files of sxh's directory and of the daemon's
// data directory dataDir (when that is another one). They are closed to
// the model's tools.
func SecretPaths(dataDir string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(p string) {
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	add(FilePath())
	add(MetaPath())
	if dataDir != "" {
		add(filepath.Join(dataDir, FileName))
		add(filepath.Join(dataDir, MetaName))
	}
	return out
}
