package netx

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/workspace/facts"
)

// One daemon serves many workspaces, so the "env" of a project's
// settings files cannot become the daemon's process environment. An Env
// is instead the effective environment of one session (or workspace):
// the daemon's process environment overlaid by the settings layers of
// that session, with the outbound network built from it. Requests carry
// it in their context (WithEnv); ClientFor and LookupFor read it back.

// EnvLayer is one source of settings variables.
type EnvLayer struct {
	// Label names the layer in diagnostics ("claude-project", "project").
	Label string
	// Path is a settings file whose "env" object is read: only the
	// SettingsEnvKeys are taken from it (Claude Code's files, which sxh
	// reads for its network variables only).
	Path string
	// Values are variables given directly (sxh's own settings scopes,
	// whose whole "env" applies).
	Values map[string]string
}

// Env is the effective environment of a session's outbound requests.
type Env struct {
	lookup  Lookup
	network *Network
	key     string
	overlay map[string]string
	from    map[string]string
	err     error
}

// Lookup reads a variable of the effective environment (SXH_ / Claude
// Code pairs resolved per layer).
func (e *Env) Lookup() Lookup { return e.lookup }

// Network is the outbound network of the environment.
func (e *Env) Network() *Network { return e.network }

// Key fingerprints the settings variables of the environment ("" when no
// settings layer sets any): two environments with the same key behave
// alike.
func (e *Env) Key() string { return e.key }

// Overlay returns the variables set by the settings layers, with the
// label of the layer each comes from.
func (e *Env) Overlay() (values, from map[string]string) { return e.overlay, e.from }

// Err is the configuration error of the environment (an unusable proxy
// in a project's settings): its network then fails every request with it.
func (e *Env) Err() error { return e.err }

type envKey struct{}

// WithEnv returns ctx carrying e (nil leaves ctx unchanged).
func WithEnv(ctx context.Context, e *Env) context.Context {
	if e == nil {
		return ctx
	}
	return context.WithValue(ctx, envKey{}, e)
}

// EnvFrom returns the environment ctx carries (nil = none: the daemon's
// own).
func EnvFrom(ctx context.Context) *Env {
	if ctx == nil {
		return nil
	}
	e, _ := ctx.Value(envKey{}).(*Env)
	return e
}

// NetworkFor is the network of the environment ctx carries, else
// Default().
func NetworkFor(ctx context.Context) *Network {
	if e := EnvFrom(ctx); e != nil && e.network != nil {
		return e.network
	}
	return Default()
}

// ClientFor is NetworkFor(ctx).Client(timeout).
func ClientFor(ctx context.Context, timeout time.Duration) *http.Client {
	return NetworkFor(ctx).Client(timeout)
}

// LookupFor reads variables of the environment ctx carries, else of the
// process (aliases resolved in both cases).
func LookupFor(ctx context.Context) Lookup {
	if e := EnvFrom(ctx); e != nil && e.lookup != nil {
		return e.lookup
	}
	return Aliased(os.LookupEnv)
}

// Envs builds the environments of sessions and caches their networks by
// the fingerprint of their network settings, so sessions whose settings
// agree share one transport (and its connection pool). A network is
// rebuilt when the variables it depends on change. It is safe for
// concurrent use.
type Envs struct {
	cfg  Config
	base Lookup
	def  func() *Network

	mu    sync.Mutex
	nets  map[string]*Network
	order []string // least recently used first
	files map[string]*fileEnv
}

// maxNetworks bounds the cached networks.
const maxNetworks = 32

// NewEnvs returns a builder over the process environment base (nil =
// os.LookupEnv) and the daemon configuration cfg. def is the daemon's
// own network (nil = Default), used when the settings layers change no
// network setting.
func NewEnvs(cfg Config, base Lookup, def func() *Network) *Envs {
	if base == nil {
		base = os.LookupEnv
	}
	if def == nil {
		def = Default
	}
	return &Envs{cfg: cfg, base: base, def: def, nets: map[string]*Network{}, files: map[string]*fileEnv{}}
}

// For builds the environment of the given layers, lowest precedence
// first; every layer overrides the process environment, as Claude Code
// copies its settings' env over process.env. warnings report unreadable
// settings files and configuration problems.
func (p *Envs) For(layers []EnvLayer) (*Env, []string) {
	return p.ForKeys(layers, nil)
}

// ForKeys is For with the credential variables of a session's launching
// shell (OWN-100): keys sit between the process environment and the
// settings layers, as a new Claude Code reads its shell and then copies
// its settings' env over it. They are not part of the overlay (never
// exported to a command or named in diagnostics) and change no network
// setting; they enter Key, so caches keyed by it (model discovery) keep
// one entry per key.
func (p *Envs) ForKeys(layers []EnvLayer, keys map[string]string) (*Env, []string) {
	if len(keys) == 0 {
		return p.forSource(layers, nil, "")
	}
	return p.forSource(layers, envx.Map(keys), "+k"+fingerprint(keys))
}

// ForKeySource is ForKeys with the shell's variables read from src when
// they are looked up (a session whose keys are still on their way after
// a daemon restart, sessionkeys.go); tag stands for them in Key.
func (p *Envs) ForKeySource(layers []EnvLayer, src envx.Source, tag string) (*Env, []string) {
	return p.forSource(layers, src, "+k"+tag)
}

func (p *Envs) forSource(layers []EnvLayer, keys envx.Source, keyTag string) (*Env, []string) {
	var warnings []string
	srcs := make([]envx.Source, 0, len(layers)+1)
	overlay, from := map[string]string{}, map[string]string{}
	for i := len(layers) - 1; i >= 0; i-- {
		l := layers[i]
		vals := l.Values
		if l.Path != "" {
			var w []string
			vals, w = p.fileValues(l.Path)
			warnings = append(warnings, w...)
		}
		if len(vals) == 0 {
			continue
		}
		var w []string
		vals, w = dropSettingsExtraBody(vals)
		warnings = append(warnings, w...)
		srcs = append(srcs, envx.Map(vals))
		for k, v := range vals {
			if _, set := overlay[k]; !set {
				overlay[k], from[k] = v, l.Label
			}
		}
	}
	if keys != nil {
		srcs = append(srcs, keys)
	}
	srcs = append(srcs, envx.Source(p.base))
	lookup := Lookup(envx.Layered(srcs...))
	e := &Env{lookup: lookup, overlay: overlay, from: from}
	if len(overlay) > 0 {
		e.key = fingerprint(overlay)
	}
	e.key += keyTag

	def := p.def()
	if len(overlay) == 0 {
		e.network = def
		return e, warnings
	}
	s, err := FromEnv(lookup, p.cfg)
	if err != nil {
		e.err = err
		e.network = failing(err)
		return e, append(warnings, "settings env: "+err.Error()+"; outbound requests of this workspace fail until it is fixed")
	}
	fp := settingsFingerprint(s)
	if def != nil && fp == settingsFingerprint(def.Settings()) {
		e.network = def
		return e, warnings
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if n, ok := p.nets[fp]; ok {
		p.touchLocked(fp)
		e.network = n
		return e, warnings
	}
	n := New(s)
	warnings = append(warnings, n.Warnings()...)
	p.nets[fp] = n
	p.order = append(p.order, fp)
	for len(p.order) > maxNetworks {
		old := p.order[0]
		p.order = p.order[1:]
		if on := p.nets[old]; on != nil {
			on.base.CloseIdleConnections()
		}
		delete(p.nets, old)
	}
	e.network = n
	return e, warnings
}

// Networks reports how many distinct networks are cached (tests).
func (p *Envs) Networks() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.nets)
}

func (p *Envs) touchLocked(fp string) {
	for i, k := range p.order {
		if k == fp {
			p.order = append(append(p.order[:i:i], p.order[i+1:]...), fp)
			return
		}
	}
}

// fileEnv caches the network variables of one settings file, re-read
// when its size or modification time changes.
type fileEnv struct {
	mod    time.Time
	size   int64
	exists bool
	vals   map[string]string
	warn   []string
}

func (p *Envs) fileValues(path string) (map[string]string, []string) {
	fi, err := facts.Cached.Stat(path) // PERF-DMN-15: answered from the workspace fact cache until the file changes
	exists := err == nil && !fi.IsDir()
	if err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
		return nil, []string{fmt.Sprintf("settings env: %s: %v", path, err)}
	}
	p.mu.Lock()
	c := p.files[path]
	p.mu.Unlock()
	if c != nil && c.exists == exists && (!exists || (c.mod.Equal(fi.ModTime()) && c.size == fi.Size())) {
		return c.vals, c.warn
	}
	c = &fileEnv{exists: exists}
	if exists {
		c.mod, c.size = fi.ModTime(), fi.Size()
		env, w := ReadSettingsEnv([]SettingsEnvSource{{Path: path}}, IsSettingsEnvKey)
		c.vals, c.warn = env.Values, w
	}
	p.mu.Lock()
	if len(p.files) > 4096 {
		p.files = map[string]*fileEnv{}
	}
	p.files[path] = c
	p.mu.Unlock()
	return c.vals, c.warn
}

func fingerprint(m map[string]string) string {
	h := sha256.New()
	for _, k := range sortedNames(m) {
		fmt.Fprintf(h, "%d:%s=%d:%s\n", len(k), k, len(m[k]), m[k])
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// settingsFingerprint identifies the transport-relevant settings.
func settingsFingerprint(s Settings) string {
	proxy := ""
	if s.Proxy != nil {
		proxy = s.Proxy.String()
	}
	parts := []string{proxy, s.NoProxy, s.ExtraCACerts, s.CertStore, s.ClientCert, s.ClientKey, s.ClientKeyPassphrase,
		fmt.Sprint(s.InsecureSkipVerify), fmt.Sprint(s.DisableResponseCompression), fmt.Sprint(s.ProxyRefused), s.ProxyAuthHelper, s.ProxyAuthTTL.String()}
	h := sha256.New()
	for _, p := range parts {
		fmt.Fprintf(h, "%d:%s\n", len(p), p)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// failing is a network whose every request fails with err.
func failing(err error) *Network {
	t := &http.Transport{Proxy: func(*http.Request) (*url.URL, error) { return nil, err }}
	return &Network{base: t, rt: userAgent{t}, warnings: []string{err.Error()}}
}

// SortedOverlay lists an environment's settings variables as
// "NAME (label)" for logs, values omitted.
func (e *Env) SortedOverlay() string {
	names := make([]string, 0, len(e.overlay))
	for k := range e.overlay {
		names = append(names, k+" ("+e.from[k]+")")
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

// extraBodyNames are the two names of CLAUDE_CODE_EXTRA_BODY.
var extraBodyNames = envx.Names("CLAUDE_CODE_EXTRA_BODY")

// dropSettingsExtraBody applies Claude Code 2.1.346's rule for a
// CLAUDE_CODE_EXTRA_BODY that comes from a settings file: when its
// object names a use case ("program_use_case_id") or replaces the
// system text ("system"), the whole value is ignored, "which only the
// environment Claude Code is started with can do". vals is not changed;
// a copy without the variable is returned.
func dropSettingsExtraBody(vals map[string]string) (map[string]string, []string) {
	var warnings []string
	out := vals
	for _, name := range extraBodyNames {
		raw, ok := vals[name]
		if !ok {
			continue
		}
		var obj map[string]json.RawMessage
		if json.Unmarshal([]byte(raw), &obj) != nil {
			continue
		}
		_, useCase := obj["program_use_case_id"]
		_, system := obj["system"]
		if !useCase && !system {
			continue
		}
		if len(out) == len(vals) {
			out = make(map[string]string, len(vals))
			for k, v := range vals {
				out[k] = v
			}
		}
		delete(out, name)
		warnings = append(warnings, name+" in settings is ignored, all of it: it names a use case or replaces the system text, which only the environment sxh is started with can do.")
	}
	return out, warnings
}
