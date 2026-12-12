package keymap

import (
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

// ChordTimeout is how long a pending chord prefix ("ctrl+x …") waits for
// its next keystroke (design §5.9): Claude Code's 3 seconds ("3-second
// timeout between keystrokes", its keybindings help, 2.1.341).
const ChordTimeout = 3 * time.Second

// Keymap is an effective binding table plus the pending-chord state. It is
// not safe for concurrent use: the bubbletea Update loop owns it.
type Keymap struct {
	contexts  []Context // Global first, then registration order
	parents   map[Context]Context
	actions   map[Action]ActionInfo
	bindings  map[Context][]Binding // per context: user bindings first, then defaults
	userN     map[Context]int       // number of leading user bindings per context
	hints     []hintSpec
	pending   []string // canonical keystrokes of a pending chord prefix
	pendingAt time.Time
}

// Result is the outcome of resolving one key press.
type Result struct {
	Action      Action // "" when unbound: the caller treats the key as text/editing input
	Key         string // canonical final keystroke, e.g. "3" for select:choose
	Seq         string // the whole canonical sequence, e.g. "ctrl+x ctrl+k"
	Pending     bool   // a chord prefix was consumed; waiting for the next key
	PendingKeys string // the pending prefix for the footer ("ctrl+x" → "ctrl+x …")
}

// Default builds a keymap from everything registered so far: the built-in
// defaults plus registrations from other packages' init functions.
func Default() *Keymap {
	reg.mu.RLock()
	defer reg.mu.RUnlock()
	k := &Keymap{
		contexts: append([]Context{Global}, reg.contexts...),
		parents:  make(map[Context]Context, len(reg.parents)),
		actions:  make(map[Action]ActionInfo, len(reg.actions)),
		bindings: map[Context][]Binding{},
		userN:    map[Context]int{},
		hints:    append([]hintSpec(nil), reg.hints...),
	}
	for c, p := range reg.parents {
		k.parents[c] = p
	}
	for a, info := range reg.actions {
		k.actions[a] = info
	}
	for _, b := range reg.defaults {
		k.bindings[b.Context] = append(k.bindings[b.Context], b)
	}
	return k
}

// Reset drops a pending chord prefix.
func (k *Keymap) Reset() { k.pending = nil }

// PendingKeys returns the pending chord prefix, or "" when there is none or
// it timed out at now.
func (k *Keymap) PendingKeys(now time.Time) string {
	if len(k.pending) == 0 || now.Sub(k.pendingAt) > ChordTimeout {
		return ""
	}
	return strings.Join(k.pending, " ")
}

// Resolve maps a key press to an action for the context stack (innermost
// first, e.g. []Context{Autocomplete, Composer}). Each stack entry is
// followed by its parent chain, and Global comes last.
//
// Chords: when a non-printing keystroke is bound alone nowhere earlier in
// the chain but prefixes a chord, Resolve returns Pending. The next key
// completes the chord; if it does not, or more than ChordTimeout passed,
// the prefix is dropped and that key resolves on its own.
func (k *Keymap) Resolve(stack []Context, msg tea.KeyPressMsg, now time.Time) Result {
	key := Normalize(msg)
	if len(k.pending) > 0 && now.Sub(k.pendingAt) > ChordTimeout {
		k.pending = nil
	}
	chain := k.chain(stack)
	if len(k.pending) > 0 {
		seq := strings.Join(k.pending, " ") + " " + key
		k.pending = nil
		if r, ok := k.match(chain, seq, key, now); ok {
			return r
		}
	}
	if r, ok := k.match(chain, key, key, now); ok {
		return r
	}
	return Result{Key: key, Seq: key}
}

// match looks seq up along chain. The first context that binds seq, or
// has a chord starting with it, decides.
func (k *Keymap) match(chain []Context, seq, key string, now time.Time) (Result, bool) {
	canPrefix := strings.Contains(seq, " ") || !isPrinting(seq)
	for _, c := range chain {
		if b, ok := k.lookup(c, seq); ok {
			return Result{Action: b.Action, Key: key, Seq: seq}, true
		}
		if canPrefix && k.hasPrefix(c, seq) {
			k.pending, k.pendingAt = strings.Fields(seq), now
			return Result{Key: key, Seq: seq, Pending: true, PendingKeys: seq}, true
		}
	}
	return Result{}, false
}

// chain expands an innermost-first stack into the ordered list of contexts
// to consult: each stack entry and its parents, then Global. A context
// seen twice keeps its first (innermost) position.
func (k *Keymap) chain(stack []Context) []Context {
	seen := map[Context]bool{}
	var out []Context
	for _, c := range stack {
		for depth := 0; c != "" && c != Global && depth < 16; depth++ { // depth guards against cycles
			if !seen[c] {
				seen[c] = true
				out = append(out, c)
			}
			c = k.parents[c]
		}
	}
	return append(out, Global)
}

func (k *Keymap) lookup(ctx Context, seq string) (Binding, bool) {
	for _, b := range k.bindings[ctx] {
		if b.Keys == seq {
			return b, true
		}
	}
	return Binding{}, false
}

func (k *Keymap) hasPrefix(ctx Context, seq string) bool {
	p := seq + " "
	for _, b := range k.bindings[ctx] {
		if strings.HasPrefix(b.Keys, p) {
			return true
		}
	}
	return false
}

// Contexts lists the keymap's contexts, Global first.
func (k *Keymap) Contexts() []Context { return append([]Context(nil), k.contexts...) }

// Parent returns a context's parent ("" for Global and unknown contexts).
func (k *Keymap) Parent(c Context) Context { return k.parents[c] }

// Action returns the info of an action known to this keymap.
func (k *Keymap) Action(a Action) (ActionInfo, bool) {
	info, ok := k.actions[a]
	return info, ok
}

func (k *Keymap) knownContext(c Context) bool {
	if c == Global {
		return true
	}
	_, ok := k.parents[c]
	return ok
}

// Bindings returns the effective bindings defined in one context (parents
// not included): user bindings first in file order, then the remaining
// defaults in definition order.
func (k *Keymap) Bindings(ctx Context) []Binding {
	return append([]Binding(nil), k.bindings[ctx]...)
}

// KeysFor returns the effective keys that trigger action a when ctx is the
// innermost context (ctx, its parents, then Global), skipping keys that an
// inner context binds to something else. User bindings come first.
func (k *Keymap) KeysFor(ctx Context, a Action) []string {
	chain := k.chain([]Context{ctx})
	seen := map[string]bool{}
	var out []string
	for i, c := range chain {
		for _, b := range k.bindings[c] {
			if b.Action != a || seen[b.Keys] {
				continue
			}
			seen[b.Keys] = true
			shadowed := false
			for _, inner := range chain[:i] {
				if _, ok := k.lookup(inner, b.Keys); ok {
					shadowed = true
					break
				}
			}
			if !shadowed {
				out = append(out, b.Keys)
			}
		}
	}
	return out
}

// Hints returns the ? panel / help entries in display order (design
// §2.4.6). Keys of binding hints come from the effective table, so a
// rebinding shows its new key and an entry whose action is unbound is
// omitted. avail filters feature-gated entries (nil = all available).
func (k *Keymap) Hints(avail func(feature string) bool) []Hint {
	specs := append([]hintSpec(nil), k.hints...)
	rank := func(h hintSpec) int {
		if h.order == 0 {
			return int(^uint(0) >> 1)
		}
		return h.order
	}
	sort.SliceStable(specs, func(i, j int) bool {
		if ri, rj := rank(specs[i]), rank(specs[j]); ri != rj {
			return ri < rj
		}
		return specs[i].seq < specs[j].seq
	})
	var out []Hint
	for _, h := range specs {
		if h.feature != "" && avail != nil && !avail(h.feature) {
			continue
		}
		keys := h.keys
		if len(h.actions) > 0 {
			parts := make([]string, 0, len(h.actions))
			for _, a := range h.actions {
				ks := k.KeysFor(h.view, a)
				if len(ks) == 0 {
					break
				}
				parts = append(parts, FormatKeys(ks[0]))
			}
			if len(parts) < len(h.actions) {
				continue // an action is unbound
			}
			keys = strings.Join(parts, "/")
		}
		out = append(out, Hint{Keys: keys, Text: h.text, Feature: h.feature, Order: h.order})
	}
	return out
}
