// Package credstore keeps the API keys `sxh auth set` stores, one per
// provider, as Claude Code keeps the key of its /login:
//
//   - macOS: the login Keychain, through /usr/bin/security (Claude
//     Code's generic password items; the value is passed on the
//     standard input of `security -i`, never on a command line);
//   - Linux: the desktop's secret service (libsecret) through
//     secret-tool, when it is installed and a secret service answers;
//   - otherwise: <sxh dir>/credentials.json, mode 0600 in a 0700
//     directory, as Claude Code's .credentials.json fallback.
//
// Item names: service "sxh-api-key-<provider>" (with "-<8 hex digits of
// SHA-256 of the directory>" appended when SXH_CONFIG_DIR names another
// directory, as Claude Code appends a hash of CLAUDE_CONFIG_DIR to
// "Claude Code"), account the login name (Claude Code's account). The
// file keys keys by provider name.
//
// No value ever reaches a log line, an error or a command line: errors
// name the provider and the backend only.
package credstore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/user"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/sxhhome"
)

// EnvStore names the variable that picks the backend: "keychain",
// "secret-tool" or "file" (default: the platform's, see Open).
const EnvStore = "SXH_CREDENTIAL_STORE"

// Backend names.
const (
	NameKeychain   = "keychain"
	NameSecretTool = "secret-tool"
	NameFile       = "file"
)

// Backend is one place keys are kept.
type Backend interface {
	// Name is NameKeychain, NameSecretTool or NameFile.
	Name() string
	// Get returns the key stored for provider (ok=false: none).
	Get(ctx context.Context, provider string) (key string, ok bool, err error)
	// Set stores key for provider, replacing any.
	Set(ctx context.Context, provider, key string) error
	// Delete removes provider's key; removed=false when there was none.
	Delete(ctx context.Context, provider string) (removed bool, err error)
}

// ErrInvalidKey is returned for a key that is empty or holds a line
// break or another control character.
var ErrInvalidKey = errors.New("the key is empty or holds a line break or a control character")

// CleanKey trims the key read from a prompt or a pipe and checks it.
func CleanKey(raw string) (string, error) {
	k := strings.TrimSpace(raw)
	if k == "" {
		return "", ErrInvalidKey
	}
	for _, r := range k {
		if r < 0x20 || r == 0x7f {
			return "", ErrInvalidKey
		}
	}
	return k, nil
}

// ValidProvider checks a provider name as the settings do (1 to 64
// characters, no spaces, no "/").
func ValidProvider(name string) error {
	if name == "" || len(name) > 64 || strings.ContainsAny(name, "/ \t\r\n\x00") {
		return fmt.Errorf("invalid provider name %q", name)
	}
	return nil
}

// ServiceName is the Keychain and secret-service item of provider.
func ServiceName(provider string) string {
	s := "sxh-api-key-" + provider
	if provider == pluginSecretsItem {
		s = "sxh-plugin-secrets"
	}
	if sxhhome.Overridden() {
		h := sha256.Sum256([]byte(sxhhome.Dir()))
		s += "-" + hex.EncodeToString(h[:])[:8]
	}
	return s
}

// Account is the item's account: the login name, as Claude Code uses.
func Account() string {
	if u := os.Getenv("USER"); u != "" {
		return u
	}
	if u, err := user.Current(); err == nil && u.Username != "" {
		return u.Username
	}
	return "sxh"
}

// EnvHash is the salted hash two programs compare to tell whether they
// hold the same value of a variable without sending it: the first 16
// hex digits of SHA-256 over a fixed tag, the salt, the name and the
// value. "" for an empty value.
func EnvHash(salt, name, value string) string {
	if value == "" {
		return ""
	}
	h := sha256.Sum256([]byte("sxh-env-hash\x00" + salt + "\x00" + name + "\x00" + value))
	return hex.EncodeToString(h[:8])
}

// Store reads and writes keys: Primary is the platform's backend, File
// the fallback (nil when Primary is the file), Meta the meta file (nil:
// none recorded). A key is read from the backend `sxh auth set` used
// (Meta), then the others; Set writes Primary and falls back to File
// when Primary fails.
type Store struct {
	Primary Backend
	File    Backend
	Meta    *Meta
}

// Stored is a stored key with where it is and what it was stored for.
type Stored struct {
	Key, Backend string
	// Origin is the origin of the provider's base URL at `sxh auth set`
	// ("" when not recorded).
	Origin string
}

// Open returns the store of this platform (or the one SXH_CREDENTIAL_STORE
// names): the Keychain on macOS, secret-tool on Linux when it answers,
// else the file.
func Open() *Store {
	file := NewFile(FilePath())
	meta := NewMeta(MetaPath())
	run := ExecRunner
	switch strings.ToLower(strings.TrimSpace(os.Getenv(EnvStore))) {
	case NameFile:
		return &Store{Primary: file, Meta: meta}
	case NameKeychain:
		return &Store{Primary: NewKeychain(run), File: file, Meta: meta}
	case NameSecretTool:
		return &Store{Primary: NewSecretTool(run), File: file, Meta: meta}
	}
	if goos == "darwin" {
		return &Store{Primary: NewKeychain(run), File: file, Meta: meta}
	}
	if st := NewSecretTool(run); st.Available(context.Background()) {
		return &Store{Primary: st, File: file, Meta: meta}
	}
	return &Store{Primary: file, Meta: meta}
}

// KeyID is KeyID with the store's salt (a process salt without a meta
// file).
func (s *Store) KeyID(key string) string {
	if s.Meta == nil {
		s.Meta = NewMeta("")
	}
	return KeyID(s.Meta.Salt(), key)
}

// Name is the primary backend's name.
func (s *Store) Name() string { return s.Primary.Name() }

// Get returns provider's key and the backend that holds it.
func (s *Store) Get(ctx context.Context, provider string) (key, backend string, err error) {
	st, err := s.Lookup(ctx, provider)
	return st.Key, st.Backend, err
}

// Lookup returns provider's key, read first from the backend that took
// it (the meta file), then from the others.
func (s *Store) Lookup(ctx context.Context, provider string) (Stored, error) {
	order := []Backend{s.Primary}
	if s.File != nil {
		order = append(order, s.File)
	}
	e, _ := s.Meta.Entry(provider)
	if e.Backend != "" && len(order) == 2 && order[1].Name() == e.Backend {
		order[0], order[1] = order[1], order[0]
	}
	var first error
	for _, b := range order {
		k, ok, err := b.Get(ctx, provider)
		if ok && k != "" {
			return Stored{Key: k, Backend: b.Name(), Origin: e.Origin}, nil
		}
		if err != nil && first == nil {
			first = err
		}
	}
	return Stored{}, first
}

// Set stores provider's key, for a provider whose base URL has host
// ("" when unknown). It returns the backend that took it; when the
// primary backend failed and the file took the key, warning says why
// (without the key).
func (s *Store) Set(ctx context.Context, provider, key, host string) (backend, warning string, err error) {
	if err := ValidProvider(provider); err != nil {
		return "", "", err
	}
	if key, err = CleanKey(key); err != nil {
		return "", "", err
	}
	return s.set(ctx, provider, key, host)
}

// set is Set without the checks of the provider name and key.
func (s *Store) set(ctx context.Context, provider, key, host string) (backend, warning string, err error) {
	perr := s.Primary.Set(ctx, provider, key)
	if perr == nil {
		if s.File != nil {
			// A copy an earlier fallback left in the file must not
			// linger.
			_, _ = s.File.Delete(ctx, provider)
		}
		_ = s.Meta.Put(provider, &Entry{Backend: s.Primary.Name(), Origin: host})
		return s.Primary.Name(), "", nil
	}
	if s.File == nil {
		return "", "", perr
	}
	if err := s.File.Set(ctx, provider, key); err != nil {
		return "", "", fmt.Errorf("%v; the file fallback failed too: %w", perr, err)
	}
	// The failed write may have left a stale or partial item behind.
	_, _ = s.Primary.Delete(ctx, provider)
	_ = s.Meta.Put(provider, &Entry{Backend: s.File.Name(), Origin: host})
	return s.File.Name(), fmt.Sprintf("the %s could not keep the key (%v); it is stored in %s (mode 0600) instead", s.Primary.Name(), perr, FilePath()), nil
}

// Delete removes provider's key from every backend.
func (s *Store) Delete(ctx context.Context, provider string) (bool, error) {
	removed, err := s.Primary.Delete(ctx, provider)
	if s.File != nil {
		r, ferr := s.File.Delete(ctx, provider)
		removed = removed || r
		if err == nil {
			err = ferr
		}
	}
	if err == nil {
		_ = s.Meta.Put(provider, nil)
	}
	return removed, err
}

// Cached reads a Store with a short cache, so the daemon reads a stored
// key on each request without running a command each time; `sxh auth
// set` and `remove` reach a running daemon within TTL.
type Cached struct {
	Store *Store
	TTL   time.Duration
	now   func() time.Time

	mu      sync.Mutex
	entries map[string]cacheEntry
}

type cacheEntry struct {
	st Stored
	at time.Time
}

// DefaultTTL is how long the daemon keeps a stored key it read.
const DefaultTTL = 10 * time.Second

// NewCached wraps s.
func NewCached(s *Store) *Cached { return &Cached{Store: s, TTL: DefaultTTL} }

// Key returns provider's stored key ("" when none or unreadable);
// fresh skips the cache (the endpoint refused the last key).
func (c *Cached) Key(ctx context.Context, provider string, fresh bool) (key, backend string) {
	st := c.Lookup(ctx, provider, fresh)
	return st.Key, st.Backend
}

// Lookup is Key with the host the key was stored for.
func (c *Cached) Lookup(ctx context.Context, provider string, fresh bool) Stored {
	if c == nil || c.Store == nil {
		return Stored{}
	}
	now := time.Now
	if c.now != nil {
		now = c.now
	}
	c.mu.Lock()
	e, ok := c.entries[provider]
	c.mu.Unlock()
	if ok && !fresh && now().Sub(e.at) < c.TTL {
		return e.st
	}
	st, _ := c.Store.Lookup(ctx, provider)
	c.mu.Lock()
	if c.entries == nil {
		c.entries = map[string]cacheEntry{}
	}
	c.entries[provider] = cacheEntry{st: st, at: now()}
	c.mu.Unlock()
	return st
}

// Reset drops every key kept in memory: the next Lookup reads the store
// (a settings change, OWN-101 row 5).
func (c *Cached) Reset() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.entries = nil
	c.mu.Unlock()
}

// KeyID is the store's KeyID ("" without a store).
func (c *Cached) KeyID(key string) string {
	if c == nil || c.Store == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.Store.KeyID(key)
}

// Name is the store's primary backend.
func (c *Cached) Name() string {
	if c == nil || c.Store == nil {
		return ""
	}
	return c.Store.Name()
}

// Probe reports whether a key is stored for provider: config.StoredKey
// of the sxh and sxh-daemon programs.
func Probe(provider string) bool {
	k, _, _ := Open().Get(context.Background(), provider)
	return k != ""
}
