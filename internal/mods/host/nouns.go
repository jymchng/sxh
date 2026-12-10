package host

import (
	"sort"
	"sync"
)

var (
	nounMu   sync.RWMutex
	nouns    = map[string]Noun{}
	preludes []Prelude
)

// RegisterNoun adds a namespace to every mod's `$` (replacing one of the
// same name). Areas 2 to 5 call it from init in their noun files.
func RegisterNoun(n Noun) {
	nounMu.Lock()
	defer nounMu.Unlock()
	nouns[n.Name()] = n
}

// Nouns lists the registered nouns by name.
func Nouns() []Noun {
	nounMu.RLock()
	defer nounMu.RUnlock()
	names := make([]string, 0, len(nouns))
	for n := range nouns {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]Noun, 0, len(names))
	for _, n := range names {
		out = append(out, nouns[n])
	}
	return out
}

// NounByName returns a registered noun.
func NounByName(name string) (Noun, bool) {
	nounMu.RLock()
	defer nounMu.RUnlock()
	n, ok := nouns[name]
	return n, ok
}

// Prelude is JavaScript run in every mod's environment after the host's
// own globals and before the module: area 4 installs the element
// constructors behind $.ui.resolve this way. Source is a function
// expression `(host) => { ... }` called with an object of host helpers
// (`host.call(event, e)`: a promise of an op dispatch's value).
type Prelude struct {
	Name   string
	Source string
}

// RegisterPrelude adds a prelude to every mod's environment.
func RegisterPrelude(p Prelude) {
	nounMu.Lock()
	defer nounMu.Unlock()
	for i, q := range preludes {
		if q.Name == p.Name {
			preludes[i] = p
			return
		}
	}
	preludes = append(preludes, p)
}

func registeredPreludes() []Prelude {
	nounMu.RLock()
	defer nounMu.RUnlock()
	return append([]Prelude(nil), preludes...)
}

// NounFunc is a Noun built from a name and methods.
type NounFunc struct {
	N string
	M []Method
}

// Name implements Noun.
func (n NounFunc) Name() string { return n.N }

// Methods implements Noun.
func (n NounFunc) Methods() []Method { return n.M }
