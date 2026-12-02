package providers

import (
	"fmt"
	"sort"
	"sync"
)

// Registry holds the configured provider adapters. Registration happens
// once at daemon startup; lookups are concurrent-safe.
type Registry struct {
	mu        sync.RWMutex
	providers map[string]Provider
	default_  string
}

// NewRegistry creates an empty registry with the given default name.
func NewRegistry(defaultName string) *Registry {
	return &Registry{providers: map[string]Provider{}, default_: defaultName}
}

// Register adds or replaces a provider adapter.
func (r *Registry) Register(p Provider) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.providers[p.Name()] = p
}

// Get returns the named provider.
func (r *Registry) Get(name string) (Provider, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.providers[name]
	if !ok {
		return nil, fmt.Errorf("providers: unknown provider %q", name)
	}
	return p, nil
}

// Default returns the default provider.
func (r *Registry) Default() (Provider, error) { return r.Get(r.default_) }

// DefaultName returns the configured default provider name.
func (r *Registry) DefaultName() string { return r.default_ }

// Names lists registered provider names, sorted.
func (r *Registry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.providers))
	for n := range r.providers {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}
