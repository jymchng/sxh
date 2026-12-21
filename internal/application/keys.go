package application

import (
	"context"
	"github.com/sxh-io/sxh/internal/netx"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/credstore"
	"github.com/sxh-io/sxh/internal/providers"
)

// Provider keys (docs/configuration.md, "API keys and the daemon").
//
// A request's key comes from, in order (Claude Code's order: its
// ANTHROPIC_API_KEY, then apiKeyHelper, then the key of its /login):
//
//  1. the provider's apiKeyEnv in the session's settings env;
//  2. the provider's apiKeyEnv in sxh-daemon's environment;
//  3. the provider's apiKeyHelper;
//  4. the key `sxh auth set <provider>` stored (Keychain, secret
//     service or credentials.json), read per request with a 10 s cache,
//     so set and remove need no restart.
//
// An authorization header (headerEnv, customHeadersEnv, a headers
// helper) replaces the key header whatever its source. Without any, a
// request fails with providers.NoKeyError, which names the fix.

// keyStore is the daemon's view of the stored keys (opened lazily: a
// daemon whose providers all have their key in the environment never
// runs security or secret-tool).
type keyStore struct {
	once   sync.Once
	open   func() *credstore.Store
	cache  *credstore.Cached
	opened atomic.Bool // cache is set
}

func newKeyStore(open func() *credstore.Store) *keyStore {
	if open == nil {
		open = credstore.Open
	}
	return &keyStore{open: open}
}

func (k *keyStore) get() *credstore.Cached {
	if k == nil {
		return nil
	}
	k.once.Do(func() {
		k.cache = credstore.NewCached(k.open())
		k.opened.Store(true)
	})
	return k.cache
}

// Key is provider's stored key ("" when none).
func (k *keyStore) Key(ctx context.Context, provider string, fresh bool) (string, string) {
	return k.get().Key(ctx, provider, fresh)
}

// Lookup is provider's stored key with the host it was stored for.
func (k *keyStore) Lookup(ctx context.Context, provider string, fresh bool) credstore.Stored {
	return k.get().Lookup(ctx, provider, fresh)
}

// reset drops the stored keys read so far (nothing when the store was
// never opened).
func (k *keyStore) reset() {
	if k == nil || !k.opened.Load() {
		return
	}
	k.cache.Reset()
}

// KeyID is the salted id of a key (credstore.KeyID).
func (k *keyStore) KeyID(key string) string { return k.get().KeyID(key) }

// storedFor is provider's stored key when it may be sent to target (an
// origin or URL; "" when the base URL cannot be parsed): a key stored
// for another origin, or any key when the target is unknown, is
// withheld (withheld true, stored names the key's origin). A key stored
// before origins were recorded has none and is sent.
func (k *keyStore) storedFor(ctx context.Context, provider, target string, fresh bool) (key, stored string, withheld bool) {
	st := k.Lookup(ctx, provider, fresh)
	if st.Key == "" {
		return "", "", false
	}
	if target == "" || (st.Origin != "" && !config.SameOrigin(st.Origin, target)) {
		return "", st.Origin, true
	}
	return st.Key, st.Origin, false
}

// keyTarget is the origin of a request's key: the URL the request goes
// to (providers.KeyTarget), else the provider's base URL under the
// session's environment that ctx carries (a project's settings env may
// move it), else under the daemon's ("" when it cannot be parsed).
func keyTarget(ctx context.Context, pc config.ProviderConfig) string {
	if t := providers.KeyTarget(ctx); t != "" {
		o, _ := config.OriginOf(t)
		return o
	}
	var lookup func(string) (string, bool)
	if e := netx.EnvFrom(ctx); e != nil && e.Lookup() != nil {
		lookup = e.Lookup()
	}
	o, _ := pc.KeyOrigin(lookup)
	return o
}

// providerKey is the key source of a provider's requests when its
// apiKeyEnv gives none: the helper, then the stored key, else a
// NoKeyError (Keyless when the provider names a key variable or its
// headers may authenticate: the request is then sent without a key).
func providerKey(name string, pc config.ProviderConfig, keys *keyStore) providers.KeyFunc {
	return func(ctx context.Context, refresh bool) (string, error) {
		if pc.APIKeyHelper != "" {
			providers.NoteKeySource(ctx, providers.KeyFromHelper)
			return pc.HelperKey(ctx, refresh)
		}
		target := keyTarget(ctx, pc)
		k, stored, withheld := keys.storedFor(ctx, name, target, refresh)
		if k != "" && stored == "" && shellMovedEndpoint(ctx, name) {
			// A key stored without an origin is not sent to an endpoint
			// the session's launching shell named (OWN-100).
			k, stored, withheld = "", "the provider's configured endpoint", true
		}
		if k != "" {
			providers.NoteKeySource(ctx, providers.KeyStored)
			return k, nil
		}
		if pc.HasAuthHeader() || pc.CustomHeadersHelper != "" {
			return "", nil
		}
		if withheld {
			return "", &providers.NoKeyError{Provider: name, Withheld: true, StoredOrigin: stored, Origin: target}
		}
		env := pc.APIKeyEnv
		if env == "" && pc.Type == "anthropic" {
			env = config.EnvAnthropicKey
		}
		return "", &providers.NoKeyError{Provider: name, Env: env, Keyless: pc.APIKeyEnv != ""}
	}
}

// ProviderKeyFunc is providerKey of a configured provider (nil for an
// unknown one), for the model catalog's discovery requests.
func (s *Services) ProviderKeyFunc(name string) providers.KeyFunc {
	pc, ok := s.cfg.Providers.Registry[name]
	if !ok || (pc.Type != "openai" && pc.Type != "anthropic") {
		return nil
	}
	return providerKey(name, pc, s.keys)
}

// ProviderKeyMissing reports whether a provider has no key for requests
// made under lookup (nil: the daemon's environment): no apiKeyEnv value,
// helper, stored key or authorization header.
func (s *Services) ProviderKeyMissing(ctx context.Context, name string, lookup func(string) (string, bool)) bool {
	pc, ok := s.cfg.Providers.Registry[name]
	if !ok || (pc.Type != "openai" && pc.Type != "anthropic") {
		return false
	}
	if pc.APIKeyFrom(lookup) != "" || pc.APIKeyHelper != "" || pc.CustomHeadersHelper != "" || authHeaderSet(pc, lookup) {
		return false
	}
	target, _ := pc.KeyOrigin(lookup)
	k, _, _ := s.keys.storedFor(ctx, name, target, false)
	return k == ""
}

// authHeaderSet reports whether the provider's header settings resolve
// to an authorization header under lookup.
func authHeaderSet(pc config.ProviderConfig, lookup func(string) (string, bool)) bool {
	h, err := pc.RequestHeadersFrom(lookup)
	if err != nil {
		return false
	}
	return h.Get("Authorization") != "" || (pc.Type == "anthropic" && h.Get("X-Api-Key") != "")
}

// SetCarriedKeyEnv records the variables the previous daemon's restart
// carried from its caller (runtime.keys reports them as "restart").
func (s *Services) SetCarriedKeyEnv(names []string) {
	s.keyEnvMu.Lock()
	defer s.keyEnvMu.Unlock()
	s.carriedKeyEnv = map[string]bool{}
	for _, n := range names {
		s.carriedKeyEnv[n] = true
	}
}

// CarriedKeyEnv lists the variables carried by restarts (sorted).
func (s *Services) CarriedKeyEnv() []string {
	s.keyEnvMu.Lock()
	defer s.keyEnvMu.Unlock()
	out := make([]string, 0, len(s.carriedKeyEnv))
	for n := range s.carriedKeyEnv {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// keyEnvVars is KeyEnvNames of the running configuration and of the
// settings files as they are now (what the successor of a restart will
// load), so a provider added since the start can get its key.
func (s *Services) keyEnvVars() []config.KeyEnvVar {
	vars := s.cfg.KeyEnvNames()
	if s.reloadConfig != nil {
		if fresh, err := s.reloadConfig(); err == nil && fresh != nil {
			seen := map[string]bool{}
			for _, v := range vars {
				seen[v.Name] = true
			}
			for _, v := range fresh.KeyEnvNames() {
				if !seen[v.Name] {
					vars = append(vars, v)
				}
			}
			sort.Slice(vars, func(i, j int) bool { return vars[i].Name < vars[j].Name })
		}
	}
	return vars
}

// SetConfigReloader installs how runtime.keys and runtime.restart read
// the settings files as the next daemon will (cmd/sxh-daemon: the same
// LoadRuntime call as at start).
func (s *Services) SetConfigReloader(fn func() (Config, error)) { s.reloadConfig = fn }

// RestartEnv filters the variables a runtime.restart caller sent: only
// credential variables are kept (with a value without NUL); the others
// are returned as ignored (names only).
func (s *Services) RestartEnv(in map[string]string) (keep map[string]string, ignored []string) {
	allowed := map[string]bool{}
	for _, v := range s.keyEnvVars() {
		allowed[v.Name] = true
	}
	keep = map[string]string{}
	for name, value := range in {
		if !allowed[name] || value == "" || strings.ContainsRune(value, 0) {
			ignored = append(ignored, name)
			continue
		}
		keep[name] = value
	}
	sort.Strings(ignored)
	return keep, ignored
}

// KeyStatus answers runtime.keys: each provider's key source and the
// credential variables of the daemon's environment, never a value; a
// caller's hashes are compared here (credstore.EnvHash).
func (s *Services) KeyStatus(ctx context.Context, p RuntimeKeysParams) RuntimeKeysResult {
	out := RuntimeKeysResult{Store: s.keys.get().Name(), Default: s.cfg.Providers.Default,
		Providers: []KeyProvider{}, Variables: []KeyVariable{}}
	names := make([]string, 0, len(s.cfg.Providers.Registry))
	for n := range s.cfg.Providers.Registry {
		names = append(names, n)
	}
	sort.Strings(names)
	// lookup is the session's environment (nil: the daemon's), shell
	// its launching shell's key layer.
	var lookup func(string) (string, bool)
	shell := map[string]string{}
	if p.SessionID != "" {
		if sess, err := s.SessionGet(ctx, p.SessionID); err == nil {
			if e := s.SessionNetEnv(ctx, sess); e != nil && e.Lookup() != nil {
				lookup = e.Lookup()
				if layers, ok := s.sessionLayers(ctx, sess); ok {
					shell = s.sessionKeyLayer(ctx, sess, layers, s.netEnvs.build(layers).Lookup())
				}
			}
		}
	}
	for _, name := range names {
		pc := s.cfg.Providers.Registry[name]
		if pc.Type != "openai" && pc.Type != "anthropic" {
			continue
		}
		kp := KeyProvider{Name: name, Type: pc.Type, Env: pc.APIKeyEnv, Helper: pc.APIKeyHelper != "",
			Headers: pc.HasAuthHeader() || pc.CustomHeadersHelper != ""}
		envKey := pc.APIKeyFrom(lookup)
		kp.EnvSet = envKey != ""
		if v, ok := shell[pc.APIKeyEnv]; ok && pc.APIKeyEnv != "" && v != "" && v == envKey {
			kp.Shell = true
		}
		st := s.keys.Lookup(ctx, name, false)
		kp.Stored, kp.StoredIn, kp.StoredOrigin = st.Key != "", st.Backend, st.Origin
		kp.Origin, _ = pc.KeyOrigin(lookup)
		stored, _, withheld := s.keys.storedFor(ctx, name, kp.Origin, false)
		kp.OriginMismatch = withheld
		kp.Unbound = kp.Stored && st.Origin == ""
		switch {
		case authHeaderSet(pc, lookup):
			kp.Source = "headers"
		case kp.EnvSet:
			kp.Source, kp.KeyID = "env", s.keys.KeyID(envKey)
		case kp.Helper:
			kp.Source = "helper"
		case stored != "":
			kp.Source, kp.KeyID = "stored", s.keys.KeyID(stored)
		case pc.CustomHeadersHelper != "":
			kp.Source = "headers"
		default:
			kp.Source = "none"
		}
		out.Providers = append(out.Providers, kp)
	}
	carried := map[string]bool{}
	for _, n := range s.CarriedKeyEnv() {
		carried[n] = true
	}
	for _, v := range s.keyEnvVars() {
		value := os.Getenv(v.Name)
		kv := KeyVariable{Name: v.Name, Role: v.Role, Providers: v.Providers, Set: value != ""}
		if kv.Set {
			kv.Source = "launch"
			if carried[v.Name] {
				kv.Source = "restart"
			}
		}
		if h, ok := p.Hashes[v.Name]; ok {
			m := value != "" && h != "" && credstore.EnvHash(p.Salt, v.Name, value) == h
			kv.Match = &m
		}
		out.Variables = append(out.Variables, kv)
	}
	return out
}

// discoveryKey completes a discovery request's headers with the
// provider's helper or stored key (providers.Discoverer.AddKey).
func discoveryKey(typ string, key providers.KeyFunc) func(context.Context, http.Header) (http.Header, error) {
	return func(ctx context.Context, h http.Header) (http.Header, error) {
		if h.Get("Authorization") != "" || h.Get("X-Api-Key") != "" {
			return h, nil
		}
		k, err := key(ctx, false)
		if nk, ok := providers.AsNoKey(err); ok && nk.Keyless {
			return h, nil
		}
		if err != nil || k == "" {
			return h, err
		}
		h = h.Clone()
		if h == nil {
			h = http.Header{}
		}
		if typ == "anthropic" {
			h.Set("x-api-key", k)
		} else {
			h.Set("Authorization", "Bearer "+k)
		}
		return h, nil
	}
}

// DiscoveryKey is discoveryKey of a configured provider (nil when it
// has no key function).
func (s *Services) DiscoveryKey(name string) func(context.Context, http.Header) (http.Header, error) {
	f := s.ProviderKeyFunc(name)
	if f == nil {
		return nil
	}
	return discoveryKey(s.cfg.Providers.Registry[name].Type, f)
}

// clearCredentialCaches is the settings.changed observer of OWN-101 row
// 5: as Claude Code clears its apiKeyHelper, AWS and GCP credential
// caches on every settings change (2.1.337 onChangeAppState), the next
// request runs the apiKeyHelper and customHeadersHelper again and reads
// the stored key again. sxh has no AWS or GCP credential cache.
func (s *Services) clearCredentialCaches(_ context.Context, _ ConfigChange) {
	config.ResetHelperCaches()
	s.keys.reset()
}
