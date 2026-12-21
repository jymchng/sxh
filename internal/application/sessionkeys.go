package application

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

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
//
// The shell's base-URL variables (ANTHROPIC_BASE_URL for an Anthropic
// provider that configures no baseUrl) are sent too, as a new Claude
// Code reads ANTHROPIC_BASE_URL from its shell. The keys are bound to
// the origins under them. When the shell moves a provider to another
// origin, credentials the shell did not send are withheld from it: the
// daemon's own key and header variables are masked for that session,
// and a stored key is bound to its own origin already (keys.go), so
// neither reaches a host the shell named.
//
// A daemon restart: the store is handed to the next daemon
// (ExportSessionKeys, ImportSessionKeys; carried in the hand-over
// manifest, a pipe, never a file). Without that hand-over (a crash),
// the names of the variables each session held are in a file next to
// the socket (sessionKeysMarker; names only, never a value): until the
// clients send the keys again, a request of such a session waits for
// them, at most until sessionKeysWait after the daemon started, rather
// than use the daemon's own keys.

// sessionKeysWait bounds how long after the daemon's start a session
// whose keys are expected waits for them (a variable for the tests).
var sessionKeysWait = 10 * time.Second

// sessionKeyVar is one variable a session holds.
type sessionKeyVar struct {
	value string
	// origins are the base-URL origins of the providers that read the
	// variable, when it was set (none for a base URL).
	origins map[string]bool
	// base is true for a base-URL variable.
	base bool
}

type sessionKeyStore struct {
	mu   sync.RWMutex
	byID map[string]map[string]sessionKeyVar
	once sync.Once
	// pending maps the sessions whose keys are expected after a restart
	// to the end of their wait, and the names they held.
	pending map[string]pendingKeys
	// changed is closed (and replaced) when the store changes.
	changed chan struct{}
	// marker is the file of the names (sessionKeysMarker; "" = none).
	marker string
	// writeMu orders the writes of the marker.
	writeMu sync.Mutex
}

type pendingKeys struct {
	until time.Time
	names []string
}

// SessionKeysResult is session.keys.set's answer: names only.
type SessionKeysResult struct {
	Keys    []string `json:"keys"`
	Ignored []string `json:"ignored"`
}

// SessionKeyVars lists the variables session.keys.set accepts (sorted):
// the key and credential-header variables of the configured providers
// (config.KeyEnvNames without the web-search ones), ANTHROPIC_AUTH_TOKEN
// where an Anthropic provider reads it, and the providers' base-URL
// variables.
func (s *Services) SessionKeyVars() []string {
	seen := map[string]bool{}
	for n := range s.sessionKeyProviders() {
		seen[n] = true
	}
	for n := range s.sessionBaseProviders() {
		seen[n] = true
	}
	out := make([]string, 0, len(seen))
	for n := range seen {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// sessionKeyProviders maps each accepted credential variable to the
// providers that read it.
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

// sessionBaseProviders maps each base-URL variable a provider reads
// (its BaseURLEnv, under both names of an SXH_ pair) to the providers.
func (s *Services) sessionBaseProviders() map[string][]string {
	out := map[string][]string{}
	if s.cfg == nil {
		return out
	}
	for name, pc := range s.cfg.Providers.Registry {
		if pc.BaseURLEnv == "" || (pc.Type != "anthropic" && pc.Type != "openai") {
			continue
		}
		for _, n := range envx.Names(pc.BaseURLEnv) {
			out[n] = append(out[n], name)
		}
	}
	for n := range out {
		sort.Strings(out[n])
	}
	return out
}

// SessionSetKeys replaces the launching shell's key and base-URL
// variables of a session (session.keys.set): names the daemon does not
// read for a provider, empty values and base URLs that are not http(s)
// URLs are ignored. The values stay in memory; the answer names the
// variables kept.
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
	allowed, bases := s.sessionKeyProviders(), s.sessionBaseProviders()
	res := SessionKeysResult{Keys: []string{}, Ignored: []string{}}
	kept := map[string]sessionKeyVar{}
	baseVals := map[string]string{}
	for name, value := range keys {
		if _, ok := bases[name]; !ok {
			continue
		}
		v := strings.TrimSpace(value)
		if _, ok := config.OriginOf(v); !ok || strings.ContainsAny(v, "\x00\r\n") {
			res.Ignored = append(res.Ignored, name)
			continue
		}
		baseVals[name] = v
		kept[name] = sessionKeyVar{value: v, base: true}
		res.Keys = append(res.Keys, name)
	}
	// The keys are bound to the origins of the session's environment
	// with the shell's base URLs (a key variable never moves one).
	var lookup netx.Lookup
	if layers, ok := s.sessionLayers(ctx, sess); ok {
		lookup = s.netEnvs.buildKeys(layers, baseVals).Lookup()
	}
	for name, value := range keys {
		if _, ok := bases[name]; ok {
			continue
		}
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
	s.storeSessionKeys(map[string]map[string]sessionKeyVar{sess.ID: kept}, true)
	if s.log != nil {
		// Names only: a value never reaches the log.
		s.log.Info("session keys set from the launching shell", "session_id", sess.ID, "keys", strings.Join(res.Keys, ","))
	}
	return res, nil
}

// storeSessionKeys records the variables of sessions (an empty set
// drops a session's), ends their wait and writes the marker. replace
// false keeps a session's variables already set (an import does not
// undo a newer session.keys.set).
func (s *Services) storeSessionKeys(sets map[string]map[string]sessionKeyVar, replace bool) {
	st := &s.sessKeys
	st.once.Do(func() {
		s.RegisterSessionDeleteObserver(func(_ context.Context, sess *session.Session) { s.dropSessionKeys(sess.ID) })
	})
	st.mu.Lock()
	if st.byID == nil {
		st.byID = map[string]map[string]sessionKeyVar{}
	}
	for id, kept := range sets {
		if _, set := st.byID[id]; set && !replace {
			continue
		}
		if len(kept) == 0 {
			delete(st.byID, id)
		} else {
			st.byID[id] = kept
		}
		delete(st.pending, id)
	}
	st.changedLocked()
	st.mu.Unlock()
	s.writeSessionKeysMarker()
}

// changedLocked wakes the requests waiting for keys.
func (st *sessionKeyStore) changedLocked() {
	if st.changed != nil {
		close(st.changed)
	}
	st.changed = make(chan struct{})
}

func (s *Services) dropSessionKeys(id string) {
	st := &s.sessKeys
	st.mu.Lock()
	delete(st.byID, id)
	delete(st.pending, id)
	st.changedLocked()
	st.mu.Unlock()
	s.writeSessionKeysMarker()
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

// keyRootID is the session whose keys sess uses: its main session's for
// a subagent.
func (s *Services) keyRootID(ctx context.Context, sess *session.Session) string {
	if sess == nil {
		return ""
	}
	if session.Kind(sess.Kind) == session.KindSubagent && s.repos != nil {
		return s.rootSession(ctx, sess).ID
	}
	return sess.ID
}

// sessionKeysOf is the variables of sess's main session (nil when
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

// sessionKeyLayer is the shell's variables of sess that apply over
// layers; lookup is the session's environment without them. A base URL
// applies as sent. A key applies only while every provider reading it
// still goes to an origin it was set for. A provider the shell moves to
// another origin gets no credential the shell did not send: those
// variables are masked (set empty), so the daemon's own key and headers
// are not sent there.
func (s *Services) sessionKeyLayer(ctx context.Context, sess *session.Session, layers []netx.EnvLayer, lookup netx.Lookup) map[string]string {
	vars := s.sessionKeysOf(ctx, sess)
	if len(vars) == 0 {
		return nil
	}
	out := map[string]string{}
	for name, v := range vars {
		if v.base {
			out[name] = v.value
		}
	}
	shellLookup := lookup
	if len(out) > 0 {
		shellLookup = s.netEnvs.buildKeys(layers, out).Lookup()
	}
	provs := s.sessionKeyProviders()
	for name, v := range vars {
		if v.base {
			continue
		}
		ok := true
		for _, p := range provs[name] {
			pc, found := s.cfg.Providers.Registry[p]
			if !found {
				continue
			}
			if o, parsed := pc.KeyOrigin(shellLookup); !parsed || !v.origins[o] {
				ok = false
				break
			}
		}
		if ok && len(provs[name]) > 0 {
			out[name] = v.value
		}
	}
	if !hasBase(vars) {
		return out
	}
	// Providers whose origin the shell's base URL moved.
	moved := map[string]bool{}
	for name, pc := range s.cfg.Providers.Registry {
		if pc.BaseURLEnv == "" {
			continue
		}
		shellOrigin, ok := pc.KeyOrigin(shellLookup)
		daemonOrigin, _ := pc.KeyOrigin(lookup)
		if !ok || shellOrigin != daemonOrigin {
			moved[name] = true
		}
	}
	for p := range moved {
		out[shellEndpointVar(p)] = "1"
	}
	for name, ps := range provs {
		if _, sent := out[name]; sent {
			continue
		}
		for _, p := range ps {
			if moved[p] {
				out[name] = ""
				break
			}
		}
	}
	return out
}

// shellEndpointVar is the entry of a session's shell layer that says
// the shell moved provider p to another origin (no variable can have
// this name): a stored key not bound to that origin is withheld
// (providerKey).
func shellEndpointVar(p string) string { return "\x00sxh-shell-endpoint:" + p }

// shellMovedEndpoint reports whether the request's session environment
// has provider p at an endpoint its launching shell named.
func shellMovedEndpoint(ctx context.Context, p string) bool {
	e := netx.EnvFrom(ctx)
	if e == nil || e.Lookup() == nil {
		return false
	}
	v, _ := e.Lookup()(shellEndpointVar(p))
	return v == "1"
}

func hasBase(vars map[string]sessionKeyVar) bool {
	for _, v := range vars {
		if v.base {
			return true
		}
	}
	return false
}

// isPending reports whether a session's keys are expected and its wait
// has not ended.
func (st *sessionKeyStore) isPending(id string) bool {
	if id == "" {
		return false
	}
	st.mu.RLock()
	defer st.mu.RUnlock()
	p, ok := st.pending[id]
	return ok && time.Now().Before(p.until)
}

// anyPending reports whether some session's keys are expected.
func (st *sessionKeyStore) anyPending() bool {
	st.mu.RLock()
	defer st.mu.RUnlock()
	return len(st.pending) > 0
}

// waitSessionKeys waits until session id has keys, its wait ends or
// they are dropped.
func (s *Services) waitSessionKeys(id string) {
	st := &s.sessKeys
	for {
		st.mu.RLock()
		_, has := st.byID[id]
		p, pending := st.pending[id]
		ch := st.changed
		st.mu.RUnlock()
		left := time.Until(p.until)
		if has || !pending || left <= 0 || ch == nil {
			return
		}
		t := time.NewTimer(left)
		select {
		case <-ch:
			t.Stop()
		case <-t.C:
			return
		}
	}
}

// pendingKeySource is the shell layer of a session whose keys are
// expected: the first lookup of one of the variables it accepts waits
// for them (waitSessionKeys), then reads them as sessionKeyLayer does.
// Other variables never wait.
func (s *Services) pendingKeySource(sess *session.Session, root string, layers []netx.EnvLayer, lookup netx.Lookup) envx.Source {
	accepted := map[string]bool{}
	for _, n := range s.SessionKeyVars() {
		for _, a := range envx.Names(n) {
			accepted[a] = true
		}
	}
	var once sync.Once
	var layer map[string]string
	return func(name string) (string, bool) {
		if !accepted[name] && !strings.HasPrefix(name, shellEndpointVar("")) {
			return "", false
		}
		once.Do(func() {
			s.waitSessionKeys(root)
			layer = s.sessionKeyLayer(context.Background(), sess, layers, lookup)
		})
		v, ok := layer[name]
		return v, ok
	}
}

// sessionKeysExport is the hand-over form of the store.
type sessionKeysExport struct {
	V        int                                       `json:"v"`
	Sessions map[string]map[string]sessionKeyExportVar `json:"sessions"`
}

type sessionKeyExportVar struct {
	Value   string   `json:"value"`
	Origins []string `json:"origins,omitempty"`
	Base    bool     `json:"base,omitempty"`
}

// ExportSessionKeys returns the sessions' shell variables, values
// included, for the next daemon of a planned restart (nil when there
// are none). It holds secrets: pass it to the successor only through
// the hand-over manifest (a pipe, internal/server/handover.go), never
// a file, an argument, the environment or a log.
func (s *Services) ExportSessionKeys() []byte {
	st := &s.sessKeys
	st.mu.RLock()
	defer st.mu.RUnlock()
	if len(st.byID) == 0 {
		return nil
	}
	out := sessionKeysExport{V: 1, Sessions: map[string]map[string]sessionKeyExportVar{}}
	for id, vars := range st.byID {
		m := map[string]sessionKeyExportVar{}
		for name, v := range vars {
			ev := sessionKeyExportVar{Value: v.value, Base: v.base}
			for o := range v.origins {
				ev.Origins = append(ev.Origins, o)
			}
			sort.Strings(ev.Origins)
			m[name] = ev
		}
		out.Sessions[id] = m
	}
	raw, _ := json.Marshal(out)
	return raw
}

// ImportSessionKeys takes the sessions' shell variables a previous
// daemon exported (ExportSessionKeys); nil or empty is nothing. A
// session that set its keys since keeps them.
func (s *Services) ImportSessionKeys(raw []byte) error {
	if len(raw) == 0 {
		return nil
	}
	var in sessionKeysExport
	if err := json.Unmarshal(raw, &in); err != nil {
		return fmt.Errorf("session keys: %w", err)
	}
	if in.V != 1 {
		return fmt.Errorf("session keys: version %d", in.V)
	}
	sets := map[string]map[string]sessionKeyVar{}
	for id, vars := range in.Sessions {
		m := map[string]sessionKeyVar{}
		for name, ev := range vars {
			v := sessionKeyVar{value: ev.Value, base: ev.Base}
			if !ev.Base {
				v.origins = map[string]bool{}
				for _, o := range ev.Origins {
					v.origins[o] = true
				}
			}
			m[name] = v
		}
		if len(m) > 0 {
			sets[id] = m
		}
	}
	s.storeSessionKeys(sets, false)
	return nil
}

// sessionKeysMarker is the file of the variable names each session
// holds, next to the daemon's socket ("" without one): sxh.sock.keys.
func (s *Services) sessionKeysMarker() string {
	if s.cfg == nil || s.cfg.Socket.Path == "" {
		return ""
	}
	return config.SessionKeysPath(s.cfg.Socket.Path)
}

type sessionKeysMarkerFile struct {
	V        int                 `json:"v"`
	Sessions map[string][]string `json:"sessions"`
}

// loadSessionKeysMarker reads the names the previous daemon's sessions
// held: those sessions wait for their keys, at most sessionKeysWait
// (called once at the daemon's start).
func (s *Services) loadSessionKeysMarker() {
	path := s.sessionKeysMarker()
	if path == "" {
		return
	}
	st := &s.sessKeys
	st.mu.Lock()
	st.marker = path
	st.mu.Unlock()
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var m sessionKeysMarkerFile
	if json.Unmarshal(raw, &m) != nil || m.V != 1 {
		return
	}
	until := time.Now().Add(sessionKeysWait)
	st.mu.Lock()
	if st.pending == nil {
		st.pending = map[string]pendingKeys{}
	}
	for id, names := range m.Sessions {
		if _, set := st.byID[id]; !set && len(names) > 0 {
			st.pending[id] = pendingKeys{until: until, names: names}
		}
	}
	if st.changed == nil {
		st.changed = make(chan struct{})
	}
	st.mu.Unlock()
}

// writeSessionKeysMarker writes the names of the variables the sessions
// hold, and of those still expected (never a value).
func (s *Services) writeSessionKeysMarker() {
	st := &s.sessKeys
	st.writeMu.Lock()
	defer st.writeMu.Unlock()
	st.mu.RLock()
	path := st.marker
	m := sessionKeysMarkerFile{V: 1, Sessions: map[string][]string{}}
	for id, vars := range st.byID {
		for n := range vars {
			m.Sessions[id] = append(m.Sessions[id], n)
		}
		sort.Strings(m.Sessions[id])
	}
	now := time.Now()
	for id, p := range st.pending {
		if _, set := m.Sessions[id]; !set && now.Before(p.until) {
			m.Sessions[id] = p.names
		}
	}
	st.mu.RUnlock()
	if path == "" {
		return
	}
	if len(m.Sessions) == 0 {
		_ = os.Remove(path)
		return
	}
	raw, _ := json.Marshal(m)
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*")
	if err != nil {
		return
	}
	_, werr := tmp.Write(raw)
	cerr := tmp.Close()
	if werr != nil || cerr != nil || os.Rename(tmp.Name(), path) != nil {
		_ = os.Remove(tmp.Name())
	}
}
