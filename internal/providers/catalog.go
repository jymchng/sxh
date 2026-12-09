package providers

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// ProviderSpec describes the model sources of one configured provider.
type ProviderSpec struct {
	Name string
	// Type is the adapter type (fake|openai|anthropic); it drives the
	// capability heuristic for models whose configuration is silent.
	Type string
	// DefaultModel is the provider's `model` setting.
	DefaultModel string
	// Models are the configured entries (capabilities already resolved).
	Models []ModelInfo
	// Discoverer optionally lists further models from the endpoint.
	Discoverer *Discoverer
	// FallbackModel ("model" or "provider/model", may be an alias) is
	// used when the provider stays overloaded after retries. "" = none.
	FallbackModel string
	// Allowed is the provider's allow list: when set, only the models
	// it admits (configured or discovered) are listed and accepted.
	Allowed func(id string) bool
}

// Catalog answers "which models exist, what can they do and what do they
// cost" for every configured provider. It merges configured entries,
// discovered entries and the provider's default model. Safe for
// concurrent use; immutable after construction apart from the
// discoverers' caches.
type Catalog struct {
	defaultProvider string
	specs           map[string]*ProviderSpec
	names           []string
}

// NewCatalog builds a catalog.
func NewCatalog(defaultProvider string, specs ...ProviderSpec) *Catalog {
	c := &Catalog{defaultProvider: defaultProvider, specs: map[string]*ProviderSpec{}}
	for i := range specs {
		s := specs[i]
		for j := range s.Models {
			s.Models[j].Provider = s.Name
			if s.Models[j].Source == "" {
				s.Models[j].Source = SourceConfig
			}
		}
		c.specs[s.Name] = &s
		c.names = append(c.names, s.Name)
	}
	sort.Strings(c.names)
	return c
}

// DefaultProvider returns the default provider name.
func (c *Catalog) DefaultProvider() string { return c.defaultProvider }

// Default returns the daemon default provider and its default model.
func (c *Catalog) Default() (provider, model string) {
	if s, ok := c.specs[c.defaultProvider]; ok {
		return s.Name, s.DefaultModel
	}
	return c.defaultProvider, ""
}

// Providers lists the provider names, sorted.
func (c *Catalog) Providers() []string { return append([]string(nil), c.names...) }

// Spec returns one provider's spec.
func (c *Catalog) Spec(provider string) (ProviderSpec, bool) {
	s, ok := c.specs[provider]
	if !ok {
		return ProviderSpec{}, false
	}
	return *s, true
}

// DefaultModel returns the provider's default model id ("" when the
// provider is unknown or names none).
func (c *Catalog) DefaultModel(provider string) string {
	if s, ok := c.specs[provider]; ok {
		return s.DefaultModel
	}
	return ""
}

// EffectiveDefault is the model a provider uses when none is named: its
// configured default, else the first model of its list (a provider that
// only discovers its models).
func (c *Catalog) EffectiveDefault(ctx context.Context, provider string) string {
	s, ok := c.specs[provider]
	if !ok {
		return ""
	}
	if s.DefaultModel != "" {
		return s.DefaultModel
	}
	if ms, _ := c.Models(ctx, provider); len(ms) > 0 {
		return ms[0].ID
	}
	return ""
}

// Refresh fetches the model listing of a provider's endpoint now
// ("" = every provider that discovers its models) and returns the
// errors by provider.
func (c *Catalog) Refresh(ctx context.Context, provider string) map[string]error {
	errs := map[string]error{}
	for _, n := range c.names {
		s := c.specs[n]
		if (provider != "" && n != provider) || s.Discoverer == nil {
			continue
		}
		if err := s.Discoverer.Refresh(ctx); err != nil {
			errs[n] = err
		}
	}
	return errs
}

// Discovery reports the state of a provider's endpoint listing (ok is
// false for a provider that does not discover its models).
func (c *Catalog) Discovery(ctx context.Context, provider string) (st DiscoveryStatus, ok bool) {
	s, found := c.specs[provider]
	if !found || s.Discoverer == nil {
		return DiscoveryStatus{}, false
	}
	return s.Discoverer.Status(ctx), true
}

// Models lists one provider's models: configured entries first (in
// configuration order), then discovered ones not configured (sorted by
// id), then the default model when nothing else names it. Discovery
// fills context_window/max_output/display that configuration leaves
// unset. authoritative reports whether the list is complete enough to
// reject unlisted names: true when models are configured or discovery
// succeeded, false when only the single default model is known.
func (c *Catalog) Models(ctx context.Context, provider string) (models []ModelInfo, authoritative bool) {
	s, ok := c.specs[provider]
	if !ok {
		return nil, false
	}
	out := make([]ModelInfo, 0, len(s.Models)+1)
	index := map[string]int{}
	allowed := func(id string) bool { return s.Allowed == nil || s.Allowed(id) }
	for _, m := range s.Models {
		if !allowed(m.ID) {
			continue
		}
		m.Aliases = append([]string(nil), m.Aliases...)
		index[m.ID] = len(out)
		out = append(out, m)
	}
	authoritative = len(s.Models) > 0 || s.Allowed != nil
	if s.Discoverer != nil {
		if found, ok, _ := s.Discoverer.Models(ctx); ok {
			authoritative = true
			sort.Slice(found, func(i, j int) bool { return found[i].ID < found[j].ID })
			for _, d := range found {
				if i, dup := index[d.ID]; dup {
					if out[i].ContextWindow == 0 {
						out[i].ContextWindow = d.ContextWindow
					}
					if out[i].MaxOutput == 0 {
						out[i].MaxOutput = d.MaxOutput
					}
					if out[i].Display == "" {
						out[i].Display = d.Display
					}
					continue
				}
				if !allowed(d.ID) {
					continue
				}
				m := c.synth(s, d.ID, SourceDiscovery)
				m.Display, m.ContextWindow, m.MaxOutput = d.Display, d.ContextWindow, d.MaxOutput
				index[m.ID] = len(out)
				out = append(out, m)
			}
		}
	}
	if s.DefaultModel != "" {
		if _, ok := index[s.DefaultModel]; !ok && !aliasOf(out, s.DefaultModel) {
			out = append(out, c.synth(s, s.DefaultModel, SourceDefault))
		}
	}
	return out, authoritative
}

func aliasOf(ms []ModelInfo, name string) bool {
	for _, m := range ms {
		for _, a := range m.Aliases {
			if a == name {
				return true
			}
		}
	}
	return false
}

// synth describes a model nothing was configured for.
func (c *Catalog) synth(s *ProviderSpec, id, source string) ModelInfo {
	effort, thinking, mode := GuessCapabilities(s.Type, id)
	if s.Type == "anthropic" {
		if e, t, m, ok := DeclaredCapabilities(nil, id); ok {
			effort, thinking, mode = e, t, m
		}
	}
	return ModelInfo{
		Provider: s.Name, ID: id, Source: source,
		SupportsEffort: effort, SupportsThinking: thinking, ThinkingMode: mode,
	}
}

// List returns every provider's models, ordered by provider name.
func (c *Catalog) List(ctx context.Context) []ModelInfo {
	var out []ModelInfo
	for _, n := range c.names {
		ms, _ := c.Models(ctx, n)
		out = append(out, ms...)
	}
	return out
}

// Resolve looks a model up by id or alias within one provider. An empty
// model means the provider's default model. known=false means the name
// is not in the provider's list; info then still describes it by the
// capability heuristic (unpriced), and authoritative tells the caller
// whether to treat that as an error.
func (c *Catalog) Resolve(ctx context.Context, provider, model string) (info ModelInfo, known, authoritative bool) {
	s, ok := c.specs[provider]
	if !ok {
		return ModelInfo{Provider: provider, ID: model}, false, true
	}
	ms, auth := c.Models(ctx, provider)
	if model == "" {
		model = s.DefaultModel
	}
	if model == "" && len(ms) > 0 {
		// A provider that only discovers its models: the first listed.
		return ms[0], true, auth
	}
	for _, m := range ms {
		if m.ID == model {
			return m, true, auth
		}
	}
	for _, m := range ms {
		for _, a := range m.Aliases {
			if a == model {
				return m, true, auth
			}
		}
	}
	return c.synth(s, model, ""), false, auth
}

// SplitRef splits a "provider/model" reference. Model ids may contain
// slashes themselves (gateway routes such as "openai/gpt-5"), so the
// prefix only counts as a provider when it names a configured one.
func (c *Catalog) SplitRef(ref string) (provider, model string) {
	if i := strings.Index(ref, "/"); i > 0 {
		if _, ok := c.specs[ref[:i]]; ok {
			return ref[:i], ref[i+1:]
		}
	}
	return "", ref
}

// ResolveRef finds the provider and model a reference names. A reference
// is "provider/model", "provider/" (that provider's default model), a
// model id or an alias. A bare name is looked up on current first (""
// = the default provider), then on the other providers in name order,
// the default provider first; a name no provider lists stays with
// current, so a provider whose list is not authoritative still takes
// any model name.
func (c *Catalog) ResolveRef(ctx context.Context, current, ref string) (provider, model string) {
	if p, m := c.SplitRef(ref); p != "" {
		return p, m
	}
	if current == "" {
		current = c.defaultProvider
	}
	if ref == "" {
		return current, ""
	}
	if _, known, _ := c.Resolve(ctx, current, ref); known {
		return current, ref
	}
	order := make([]string, 0, len(c.names))
	if c.defaultProvider != current {
		order = append(order, c.defaultProvider)
	}
	for _, n := range c.names {
		if n != current && n != c.defaultProvider {
			order = append(order, n)
		}
	}
	for _, n := range order {
		if _, ok := c.specs[n]; !ok {
			continue
		}
		if _, known, _ := c.Resolve(ctx, n, ref); known {
			return n, ref
		}
	}
	return current, ref
}

// Fallback returns the fallback target configured for a provider,
// resolved to a provider name and a canonical model id.
func (c *Catalog) Fallback(ctx context.Context, provider string) (fbProvider string, info ModelInfo, ok bool) {
	s, found := c.specs[provider]
	if !found || s.FallbackModel == "" {
		return "", ModelInfo{}, false
	}
	p, m := c.SplitRef(s.FallbackModel)
	if p == "" {
		p = provider
	}
	if _, found := c.specs[p]; !found || m == "" {
		return "", ModelInfo{}, false
	}
	info, _, _ = c.Resolve(ctx, p, m)
	return p, info, true
}

// Validate checks a (provider, model) selection the way session.configure
// does: the provider must exist and, when its model list is
// authoritative, the model must be listed (by id or alias).
func (c *Catalog) Validate(ctx context.Context, provider, model string) error {
	if provider == "" {
		provider = c.defaultProvider
	}
	if _, ok := c.specs[provider]; !ok {
		return fmt.Errorf("unknown provider %q (configured: %s)", provider, strings.Join(c.names, ", "))
	}
	if model == "" {
		return nil
	}
	if len(model) > 256 || strings.ContainsAny(model, "\n\r\t") {
		return fmt.Errorf("invalid model name")
	}
	_, known, auth := c.Resolve(ctx, provider, model)
	if known || !auth {
		return nil
	}
	ms, _ := c.Models(ctx, provider)
	ids := make([]string, 0, len(ms))
	for _, m := range ms {
		ids = append(ids, m.ID)
	}
	const maxShown = 12
	more := ""
	if len(ids) > maxShown {
		more = fmt.Sprintf(", ... (%d more)", len(ids)-maxShown)
		ids = ids[:maxShown]
	}
	return fmt.Errorf("unknown model %q for provider %q (available: %s%s)", model, provider, strings.Join(ids, ", "), more)
}
