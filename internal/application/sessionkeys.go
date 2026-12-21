package application

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/netx"
)

// Per-session keys from the launching shell (OWN-100, owner decision
// 2026-12-21; docs/configuration.md "API keys and the daemon").
//
// Claude Code is one process per terminal: it reads ANTHROPIC_API_KEY
// from the shell that started it, so a key exported there applies to
// the next `claude`. sxh-daemon outlives that shell, so a client sends
// the provider key variables of its shell with session.keys.set when it
// starts or resumes a session. They are kept in memory only (never in
// the session database, an event or a log) and apply to the model and
// discovery requests of that session and of its subagents, nowhere else:
// not to other sessions, the session's shell commands, hooks or MCP
// servers (they are not part of the settings overlay that those read).
//
// A request's key comes from, highest first: the settings env (Claude
// Code copies it over process.env), the launching shell's variable, the
// daemon's own environment, the apiKeyHelper, the key stored with `sxh
// auth set`. Each variable is bound to the origins its providers had
// when it was set: when a settings env moves a provider's base URL to
// another origin later, the variable is withheld from that session's
// requests (as a stored key is bound to its origin).

// sessionKeyVar is one variable a session holds.
type sessionKeyVar struct {
	value string
	// origins are the base-URL origins of the providers that read the
	// variable, when it was set.
	origins map[string]bool
}

type sessionKeyStore struct {
	mu   sync.RWMutex
	byID map[string]map[string]sessionKeyVar
	once sync.Once
}

// SessionKeysResult is session.keys.set's answer: names only.
type SessionKeysResult struct {
	Keys    []string `json:"keys"`
	Ignored []string `json:"ignored"`
}

// SessionKeyVars lists the variables session.keys.set accepts (sorted):
// the key and credential-header variables of the configured providers
// (config.KeyEnvNames without the web-search ones) and
// ANTHROPIC_AUTH_TOKEN where an Anthropic provider reads it.
func (s *Services) SessionKeyVars() []string {
	vars := s.sessionKeyProviders()
	out := make([]string, 0, len(vars))
	for n := range vars {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// sessionKeyProviders maps each accepted variable to the providers that
// read it.
func (s *Services) sessionKeyProviders() map[string][]string {
	out := map[string][]string{}
	if s.cfg == nil {
		return out
	}
	for _, v := range s.cfg.KeyEnvNames() {
		if v.Role == config.KeyRoleWebSearch || len(v.Providers) == 0 {
			continue
		}
		out[v.Name] = append([]string(nil), v.Providers...)
	}
	var token []string
	for name, pc := range s.cfg.Providers.Registry {
		if pc.Type == "anthropic" && (pc.APIKeyEnv == "" || pc.APIKeyEnv == config.EnvAnthropicKey) {
			token = append(token, name)
		}
	}
	if len(token) > 0 {
		sort.Strings(token)
		for _, n := range envx.Names("ANTHROPIC_AUTH_TOKEN") {
			out[n] = token
		}
	}
	return out
}

// SessionSetKeys replaces the launching shell's key variables of a
// session (session.keys.set): names the daemon does not read for a
// provider, and empty values, are ignored. The values stay in memory;
// the answer names the variables kept.
func (s *Services) SessionSetKeys(ctx context.Context, sessionID string, keys map[string]string) (SessionKeysResult, error) {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return SessionKeysResult{}, err
	}
	if sess.Status.Terminal() {
		return SessionKeysResult{}, fmt.Errorf("%w: session %s is %s", ErrConflict, sess.ID, sess.Status)
	}
	if sess.Kind == session.KindSubagent {
		return SessionKeysResult{}, invalidParams("session.keys.set: %s is a subagent session; its keys are its main session's", sess.ID)
	}
	allowed := s.sessionKeyProviders()
	res := SessionKeysResult{Keys: []string{}, Ignored: []string{}}
	kept := map[string]sessionKeyVar{}
	// The origins are those of the session's environment without any
	// shell key (a key variable never moves a base URL).
	var lookup netx.Lookup
	if e := s.sessionNetEnvNoKeys(ctx, sess); e != nil {
		lookup = e.Lookup()
	}
	for name, value := range keys {
		provs, ok := allowed[name]
		if !ok || strings.TrimSpace(value) == "" || strings.ContainsAny(value, "\x00\r\n") {
			res.Ignored = append(res.Ignored, name)
			continue
		}
		v := sessionKeyVar{value: value, origins: map[string]bool{}}
		for _, p := range provs {
			if pc, ok := s.cfg.Providers.Registry[p]; ok {
				if o, ok := pc.KeyOrigin(lookup); ok {
					v.origins[o] = true
				}
			}
		}
		kept[name] = v
		res.Keys = append(res.Keys, name)
	}
	sort.Strings(res.Keys)
	sort.Strings(res.Ignored)
	st := &s.sessKeys
	st.once.Do(func() {
		s.RegisterSessionDeleteObserver(func(_ context.Context, sess *session.Session) { s.dropSessionKeys(sess.ID) })
	})
	st.mu.Lock()
	if st.byID == nil {
		st.byID = map[string]map[string]sessionKeyVar{}
	}
	if len(kept) == 0 {
		delete(st.byID, sess.ID)
	} else {
		st.byID[sess.ID] = kept
	}
	st.mu.Unlock()
	if s.log != nil {
		// Names only: a value never reaches the log.
		s.log.Info("session keys set from the launching shell", "session_id", sess.ID, "keys", strings.Join(res.Keys, ","))
	}
	return res, nil
}

func (s *Services) dropSessionKeys(id string) {
	s.sessKeys.mu.Lock()
	delete(s.sessKeys.byID, id)
	s.sessKeys.mu.Unlock()
}

// SessionKeyNames lists the variables a session (or its main session,
// for a subagent) holds from its launching shell (names only).
func (s *Services) SessionKeyNames(ctx context.Context, sess *session.Session) []string {
	vars := s.sessionKeysOf(ctx, sess)
	out := make([]string, 0, len(vars))
	for n := range vars {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// sessionKeysOf is the key variables of sess's main session (nil when
// none).
func (s *Services) sessionKeysOf(ctx context.Context, sess *session.Session) map[string]sessionKeyVar {
	if sess == nil {
		return nil
	}
	st := &s.sessKeys
	st.mu.RLock()
	empty := len(st.byID) == 0
	vars := st.byID[sess.ID]
	st.mu.RUnlock()
	if empty {
		return nil
	}
	if vars == nil && session.Kind(sess.Kind) == session.KindSubagent && s.repos != nil {
		root := s.rootSession(ctx, sess)
		st.mu.RLock()
		vars = st.byID[root.ID]
		st.mu.RUnlock()
	}
	return vars
}

// sessionKeyLayer is the shell keys of sess that apply under lookup (the
// session's environment without them): a variable is kept only while
// every provider reading it still goes to an origin it was set for.
func (s *Services) sessionKeyLayer(ctx context.Context, sess *session.Session, lookup netx.Lookup) map[string]string {
	vars := s.sessionKeysOf(ctx, sess)
	if len(vars) == 0 {
		return nil
	}
	provs := s.sessionKeyProviders()
	out := make(map[string]string, len(vars))
	for name, v := range vars {
		ok := true
		for _, p := range provs[name] {
			pc, found := s.cfg.Providers.Registry[p]
			if !found {
				continue
			}
			if o, parsed := pc.KeyOrigin(lookup); !parsed || !v.origins[o] {
				ok = false
				break
			}
		}
		if ok && len(provs[name]) > 0 {
			out[name] = v.value
		}
	}
	return out
}
