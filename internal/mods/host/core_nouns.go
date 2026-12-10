package host

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/jsrt"
)

// The core nouns this package implements: plugin, state, store, clock.
func init() {
	RegisterNoun(NounFunc{N: "plugin", M: []Method{
		{Name: "name", Kind: Property, Call: func(c *Call) (Value, error) { return c.Mod.Name, nil }},
		{Name: "root", Kind: Property, Call: func(c *Call) (Value, error) { return c.Mod.Root, nil }},
	}})
	RegisterNoun(NounFunc{N: "state", M: []Method{
		{Name: "get", Event: EventSame, Input: stateGetInput, Call: stateGet},
		{Name: "set", Event: EventSame, Input: stateSetInput, Call: stateSet},
	}})
	RegisterNoun(NounFunc{N: "store", M: []Method{
		{Name: "get", Event: EventSame, Input: func(c *Call) (Value, error) {
			e := jsrt.NewObject("key", keyArg(c))
			if b, _ := jsrt.Field(c.Arg(1), "isVersioned"); b == true {
				e.Set("isVersioned", true)
			}
			return e, nil
		}, Call: storeGet},
		{Name: "set", Event: EventSame, Input: func(c *Call) (Value, error) {
			e := jsrt.NewObject("key", keyArg(c), "value", c.Arg(1))
			if v, ok := jsrt.Field(c.Arg(2), "ifVersion"); ok {
				e.Set("ifVersion", v)
			}
			return e, nil
		}, Call: storeSet},
		{Name: "delete", Event: EventSame, Input: func(c *Call) (Value, error) {
			e := jsrt.NewObject("key", keyArg(c))
			if v, ok := jsrt.Field(c.Arg(1), "ifVersion"); ok {
				e.Set("ifVersion", v)
			}
			return e, nil
		}, Call: storeDelete},
		{Name: "keys", Event: EventSame, Input: func(*Call) (Value, error) { return jsrt.NewObject(), nil }, Call: storeKeys},
	}})
	clockMS := func(c *Call) (Value, error) {
		ms, ok := c.Arg(0).(float64)
		if !ok || math.IsNaN(ms) || ms < 0 {
			return nil, fmt.Errorf("takes a number of milliseconds")
		}
		return jsrt.NewObject("ms", ms), nil
	}
	wait := func(c *Call) (Value, error) {
		ms, _ := jsrt.Field(c.Input, "ms")
		f, _ := ms.(float64)
		t := time.NewTimer(time.Duration(f * float64(time.Millisecond)))
		defer t.Stop()
		select {
		case <-t.C:
			return jsrt.Undefined{}, nil
		case <-c.Ctx.Done():
			return nil, c.Ctx.Err()
		}
	}
	RegisterNoun(NounFunc{N: "clock", M: []Method{
		{Name: "now", Event: EventSame, Input: func(*Call) (Value, error) { return jsrt.NewObject(), nil }, Call: func(*Call) (Value, error) {
			return float64(time.Now().UnixMilli()), nil
		}},
		{Name: "sleep", Event: EventSame, OwnTime: true, Input: clockMS, Call: wait, Wrap: sleepWrap},
		{Name: "after", Event: EventSame, Input: clockMS, Call: wait, Wrap: afterWrap},
		{Name: "every", Event: EventSame, Input: func(c *Call) (Value, error) {
			v, err := clockMS(c)
			if err == nil {
				if ms, _ := jsrt.Field(v, "ms"); ms.(float64) < 1 {
					return nil, fmt.Errorf("takes at least 1 ms")
				}
			}
			return v, err
		}, Call: wait, Wrap: everyWrap},
	}})
}

const sleepWrap = `(call) => function sleep(ms, options) {
  const signal = options && options.signal;
  if (!signal) return call(ms);
  if (signal.aborted) return Promise.reject(signal.reason);
  return new Promise((resolve, reject) => {
    const onAbort = () => reject(signal.reason);
    signal.addEventListener('abort', onAbort, { once: true });
    call(ms).then((v) => { signal.removeEventListener('abort', onAbort); resolve(v); }, reject);
  });
}`

const afterWrap = `(call) => function after(ms, fn) {
  if (typeof fn !== 'function') throw new TypeError('$.clock.after takes (ms, fn)');
  let cancelled = false;
  call(ms).then(() => {
    if (cancelled) return;
    try { const r = fn(); if (r && typeof r.then === 'function') r.then(undefined, (err) => console.error(String(err && err.stack || err))); }
    catch (err) { console.error(String(err && err.stack || err)); }
  }, () => {});
  return Object.freeze({ cancel() { cancelled = true; } });
}`

const everyWrap = `(call) => function every(ms, fn) {
  if (typeof fn !== 'function') throw new TypeError('$.clock.every takes (ms, fn)');
  let cancelled = false;
  const tick = () => call(ms).then(() => {
    if (cancelled) return;
    try { const r = fn(); if (r && typeof r.then === 'function') r.then(undefined, (err) => console.error(String(err && err.stack || err))); }
    catch (err) { console.error(String(err && err.stack || err)); }
    tick();
  }, () => {});
  tick();
  return Object.freeze({ cancel() { cancelled = true; } });
}`

// StateRef addresses a $.state value.
type StateRef struct {
	Plugin string
	Key    string
	ID     string
}

func (r StateRef) String() string {
	s := r.Plugin + "." + r.Key
	if r.ID != "" {
		s += "[" + r.ID + "]"
	}
	return s
}

type stateEntry struct {
	value   Value
	version float64
	shape   string
	lasts   string
}

type stateStore struct {
	mu     sync.Mutex
	values map[StateRef]*stateEntry
	engine map[string]Value
}

func newStateStore() *stateStore {
	return &stateStore{values: map[StateRef]*stateEntry{}, engine: map[string]Value{}}
}

func refFrom(v Value) (StateRef, error) {
	p, k := jsrt.StringField(v, "plugin"), jsrt.StringField(v, "key")
	if p == "" || k == "" {
		return StateRef{}, errors.New("takes a reference { plugin, key } with string literals")
	}
	r := StateRef{Plugin: p, Key: k}
	if id, ok := jsrt.Field(v, "id"); ok {
		switch x := id.(type) {
		case string:
			r.ID = x
		case float64:
			r.ID = fmt.Sprint(x)
		}
	}
	return r, nil
}

func stateGetInput(c *Call) (Value, error) {
	r, err := refFrom(c.Arg(0))
	if err != nil {
		return nil, err
	}
	e := jsrt.NewObject("plugin", r.Plugin, "key", r.Key)
	if r.ID != "" {
		e.Set("id", r.ID)
	}
	if s := jsrt.StringField(c.Arg(0), "shape"); s != "" {
		e.Set("shape", s)
	}
	return e, nil
}

func stateSetInput(c *Call) (Value, error) {
	r, err := refFrom(c.Arg(0))
	if err != nil {
		return nil, err
	}
	e := jsrt.NewObject("plugin", r.Plugin, "key", r.Key)
	if r.ID != "" {
		e.Set("id", r.ID)
	}
	e.Set("value", c.Arg(1))
	if h := c.Host(); h != nil {
		if prev, ok := h.state.peek(r); ok {
			e.Set("previous", prev)
		}
	}
	opts := c.Arg(2)
	if v, ok := jsrt.Field(opts, "ifVersion"); ok {
		e.Set("ifVersion", v)
	}
	if l := jsrt.StringField(opts, "lasts"); l != "" {
		e.Set("lasts", l)
	}
	if s := jsrt.StringField(opts, "shape"); s != "" {
		e.Set("shape", s)
	}
	return e, nil
}

func (s *stateStore) peek(r StateRef) (Value, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.values[r]
	if !ok {
		return nil, false
	}
	return jsrt.Clone(e.value), true
}

func stateGet(c *Call) (Value, error) {
	r, err := refFrom(c.Input)
	if err != nil {
		return nil, err
	}
	if c.onStateRead != nil {
		c.onStateRead(r)
	}
	h := c.Host()
	if h == nil {
		return jsrt.NewObject("value", jsrt.Undefined{}, "version", 0.0), nil
	}
	return h.state.get(r), nil
}

func (s *stateStore) get(r StateRef) Value {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.Plugin == "engine" {
		v, ok := s.engine[r.Key]
		if !ok {
			return jsrt.NewObject("value", jsrt.Undefined{}, "version", 0.0)
		}
		return jsrt.NewObject("value", jsrt.Clone(v), "version", 1.0)
	}
	e, ok := s.values[r]
	if !ok {
		return jsrt.NewObject("value", jsrt.Undefined{}, "version", 0.0)
	}
	o := jsrt.NewObject("value", jsrt.Clone(e.value), "version", e.version)
	if e.shape != "" {
		o.Set("shape", e.shape)
	}
	return o
}

func stateSet(c *Call) (Value, error) {
	r, err := refFrom(c.Input)
	if err != nil {
		return nil, err
	}
	if r.Plugin != c.Mod.Name {
		return nil, fmt.Errorf("%s is %s's; a plugin writes its own values (hook its state.set and rewrite e.value)", r, r.Plugin)
	}
	if c.Dispatch.Event == "ui.render" {
		return nil, errors.New("refused while a ui.render hook draws; write from onPress or another event")
	}
	v, _ := jsrt.Field(c.Input, "value")
	if _, u := v.(jsrt.Undefined); u || v == nil && !has(c.Input, "value") {
		return nil, errors.New("takes a value, never undefined")
	}
	if b, err := jsrt.ToJSON(v); err != nil {
		return nil, fmt.Errorf("takes JSON data: %v", err)
	} else if len(b) > storeLimit {
		return nil, errors.New("the value is over 4 MiB of JSON text")
	}
	h := c.Host()
	if h == nil {
		return jsrt.NewObject("isSet", true, "version", 1.0), nil
	}
	var ifv *float64
	if x, ok := jsrt.Field(c.Input, "ifVersion"); ok {
		if f, ok := x.(float64); ok {
			ifv = &f
		}
	}
	res := h.state.set(r, roundTrip(v), ifv, jsrt.StringField(c.Input, "shape"), jsrt.StringField(c.Input, "lasts"))
	if set, _ := jsrt.Field(res, "isSet"); set == true && h.cfg.OnStateSet != nil {
		h.cfg.OnStateSet(r)
	}
	return res, nil
}

func has(v Value, k string) bool {
	_, ok := jsrt.Field(v, k)
	return ok
}

// roundTrip is JSON.parse(JSON.stringify(v)).
func roundTrip(v Value) Value {
	b, err := jsrt.ToJSON(v)
	if err != nil || b == nil {
		return v
	}
	x, err := jsrt.FromJSON(b)
	if err != nil {
		return v
	}
	return x
}

func (s *stateStore) set(r StateRef, v Value, ifVersion *float64, shape, lasts string) Value {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.values[r]
	cur := 0.0
	if ok {
		cur = e.version
	}
	if ifVersion != nil && *ifVersion != cur {
		return jsrt.NewObject("isSet", false, "version", cur)
	}
	if !ok {
		e = &stateEntry{}
		s.values[r] = e
	}
	e.value, e.version, e.shape = v, cur+1, shape
	if lasts != "" {
		e.lasts = lasts
	}
	return jsrt.NewObject("isSet", true, "version", e.version)
}

// SetEngineState sets a read-only engine value ({ plugin: "engine", key }):
// mode, rules, servers, focus, plugins.
func (h *Host) SetEngineState(key string, v Value) {
	h.state.mu.Lock()
	h.state.engine[key] = normalize(v)
	h.state.mu.Unlock()
	if h.cfg.OnStateSet != nil {
		h.cfg.OnStateSet(StateRef{Plugin: "engine", Key: key})
	}
}

// StateEntry is one $.state value kept with the conversation.
type StateEntry struct {
	Ref     StateRef
	Value   Value
	Version float64
}

// TranscriptState lists the values written with lasts: "transcript",
// for the session to persist.
func (h *Host) TranscriptState() []StateEntry {
	h.state.mu.Lock()
	defer h.state.mu.Unlock()
	var out []StateEntry
	for r, e := range h.state.values {
		if e.lasts == "transcript" {
			out = append(out, StateEntry{Ref: r, Value: jsrt.Clone(e.value), Version: e.version})
		}
	}
	return out
}

// RestoreState puts back values a resumed conversation kept.
func (h *Host) RestoreState(entries []StateEntry) {
	h.state.mu.Lock()
	defer h.state.mu.Unlock()
	for _, e := range entries {
		h.state.values[e.Ref] = &stateEntry{value: normalize(e.Value), version: e.Version, lasts: "transcript"}
	}
}

// ResetState drops every value (/clear: a new session).
func (h *Host) ResetState() {
	h.state.mu.Lock()
	h.state.values = map[StateRef]*stateEntry{}
	h.state.mu.Unlock()
}

// $.store: a JSON file per plugin id under <config>/plugins/store,
// <name>_<source>-<sha256(id)[:12]>.json, shared by every session.

const storeLimit = 4 << 20

type storeFiles struct{ dir string }

func newStoreFiles(dir string) *storeFiles { return &storeFiles{dir: dir} }

var (
	storeMu       sync.Mutex
	storeVersions = map[string]map[string]float64{}
)

// StoreFile is the file of a plugin id's store ("probe@inline" →
// probe_inline-ca1f4f47eb6d.json).
func StoreFile(dir, id string) string {
	sum := sha256.Sum256([]byte(id))
	return filepath.Join(dir, strings.ReplaceAll(id, "@", "_")+"-"+hex.EncodeToString(sum[:])[:12]+".json")
}

func keyArg(c *Call) string {
	s, _ := c.Arg(0).(string)
	return s
}

func storeOf(c *Call) (string, error) {
	h := c.Host()
	if h == nil || h.store.dir == "" {
		return "", errors.New("the store has no folder in this session")
	}
	return StoreFile(h.store.dir, c.Mod.Provenance), nil
}

func readStore(path string) (*jsrt.Object, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return jsrt.NewObject(), nil
	}
	if err != nil {
		return nil, err
	}
	v, err := jsrt.FromJSON(b)
	if err != nil {
		return jsrt.NewObject(), nil
	}
	o, ok := v.(*jsrt.Object)
	if !ok {
		return jsrt.NewObject(), nil
	}
	return o, nil
}

func writeStore(path string, o *jsrt.Object) error {
	b, err := json.MarshalIndent(o, "", "  ")
	if err != nil {
		return err
	}
	if len(b) > storeLimit {
		return errors.New("the store would be over 4 MiB of JSON text")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func versionOf(path, key string, o *jsrt.Object) float64 {
	vs := storeVersions[path]
	if vs == nil {
		vs = map[string]float64{}
		storeVersions[path] = vs
	}
	if v, ok := vs[key]; ok {
		if _, held := o.Get(key); held {
			return v
		}
		return 0
	}
	if _, held := o.Get(key); held {
		vs[key] = 1
		return 1
	}
	return 0
}

func bump(path, key string) float64 {
	vs := storeVersions[path]
	vs[key]++
	if vs[key] < 1 {
		vs[key] = 1
	}
	return vs[key]
}

func storeGet(c *Call) (Value, error) {
	path, err := storeOf(c)
	if err != nil {
		return nil, err
	}
	key := jsrt.StringField(c.Input, "key")
	storeMu.Lock()
	defer storeMu.Unlock()
	o, err := readStore(path)
	if err != nil {
		return nil, err
	}
	v, ok := o.Get(key)
	if !ok {
		v = jsrt.Undefined{}
	}
	if b, _ := jsrt.Field(c.Input, "isVersioned"); b == true {
		return jsrt.NewObject("value", jsrt.Clone(v), "version", versionOf(path, key, o)), nil
	}
	return jsrt.Clone(v), nil
}

func storeSet(c *Call) (Value, error) {
	path, err := storeOf(c)
	if err != nil {
		return nil, err
	}
	key := jsrt.StringField(c.Input, "key")
	v, _ := jsrt.Field(c.Input, "value")
	if _, err := jsrt.ToJSON(v); err != nil {
		return nil, fmt.Errorf("takes JSON data: %v", err)
	}
	storeMu.Lock()
	defer storeMu.Unlock()
	o, err := readStore(path)
	if err != nil {
		return nil, err
	}
	cur := versionOf(path, key, o)
	ifv, conditional := jsrt.Field(c.Input, "ifVersion")
	if conditional {
		if f, _ := ifv.(float64); f != cur {
			return jsrt.NewObject("isSet", false, "version", cur), nil
		}
	}
	if _, u := v.(jsrt.Undefined); u {
		o.Delete(key)
	} else {
		o.Set(key, roundTrip(v))
	}
	if err := writeStore(path, o); err != nil {
		return nil, err
	}
	nv := bump(path, key)
	if conditional {
		return jsrt.NewObject("isSet", true, "version", nv), nil
	}
	return jsrt.Undefined{}, nil
}

func storeDelete(c *Call) (Value, error) {
	path, err := storeOf(c)
	if err != nil {
		return nil, err
	}
	key := jsrt.StringField(c.Input, "key")
	storeMu.Lock()
	defer storeMu.Unlock()
	o, err := readStore(path)
	if err != nil {
		return nil, err
	}
	cur := versionOf(path, key, o)
	ifv, conditional := jsrt.Field(c.Input, "ifVersion")
	if conditional {
		if f, _ := ifv.(float64); f != cur {
			return jsrt.NewObject("isDeleted", false, "version", cur), nil
		}
	}
	_, held := o.Get(key)
	o.Delete(key)
	if held {
		if err := writeStore(path, o); err != nil {
			return nil, err
		}
	}
	storeVersions[path][key] = 0
	if conditional {
		return jsrt.NewObject("isDeleted", held, "version", 0.0), nil
	}
	return jsrt.Undefined{}, nil
}

func storeKeys(c *Call) (Value, error) {
	path, err := storeOf(c)
	if err != nil {
		return nil, err
	}
	storeMu.Lock()
	defer storeMu.Unlock()
	o, err := readStore(path)
	if err != nil {
		return nil, err
	}
	out := make([]any, 0, len(o.Keys))
	for _, k := range o.Keys {
		out = append(out, k)
	}
	return out, nil
}
