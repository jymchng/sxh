package usage_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/usage"
	"github.com/sxh-io/sxh/pkg/client"
)

// modelsEndpoint is a fake GET /v1/models whose listing a test can
// change; it counts the fetches and checks the bearer key.
type modelsEndpoint struct {
	srv  *httptest.Server
	hits atomic.Int64
	body atomic.Value // string
	fail atomic.Bool
	key  string
}

func newModelsEndpoint(t *testing.T, key string, ids ...string) *modelsEndpoint {
	t.Helper()
	e := &modelsEndpoint{key: key}
	e.set(ids...)
	e.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		e.hits.Add(1)
		if r.Header.Get("Authorization") != "Bearer "+e.key {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if e.fail.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = io.WriteString(w, e.body.Load().(string))
	}))
	t.Cleanup(e.srv.Close)
	return e
}

func (e *modelsEndpoint) set(ids ...string) {
	items := make([]string, len(ids))
	for i, id := range ids {
		items[i] = `{"id":"` + id + `"}`
	}
	e.body.Store(`{"data":[` + strings.Join(items, ",") + `]}`)
}

func providerModels(l *client.ModelList, provider string) []string {
	var out []string
	for _, m := range l.Models {
		if m.Provider == provider {
			out = append(out, m.Model)
		}
	}
	return out
}

func providerEntry(t *testing.T, l *client.ModelList, name string) client.ModelProvider {
	t.Helper()
	for _, p := range l.Providers {
		if p.Name == name {
			return p
		}
	}
	t.Fatalf("provider %s missing from %+v", name, l.Providers)
	return client.ModelProvider{}
}

// TestManyProvidersDiscoveryAllowListAndRefs (CONF-20..24): several
// providers, one that only discovers its models, one with a whitelist
// and aliases, one with both and an allow list; model.list groups them,
// refresh fetches again, and session.configure takes provider/model
// references and aliases across providers.
func TestManyProvidersDiscoveryAllowListAndRefs(t *testing.T) {
	t.Setenv("SXH_TEST_KEY_A", "ka")
	t.Setenv("SXH_TEST_KEY_B", "kb")
	a := newModelsEndpoint(t, "ka", "alpha-2", "alpha-1")
	b := newModelsEndpoint(t, "kb", "beta-large", "beta-small", "embed-1", "team/beta-x")
	e := start(t, func(c *config.Config) {
		// Models only from the endpoint: no "model", no "models".
		c.Providers.Registry["a"] = config.ProviderConfig{Type: "openai", BaseURL: a.srv.URL + "/v1", APIKeyEnv: "SXH_TEST_KEY_A", DiscoverModels: true}
		// Endpoint and whitelist combined, restricted by an allow list.
		c.Providers.Registry["b"] = config.ProviderConfig{Type: "openai", BaseURL: b.srv.URL + "/v1", APIKeyEnv: "SXH_TEST_KEY_B",
			DiscoverModels: true, AllowedModels: []string{"beta-*", "team/*"}, Model: "beta-large",
			Models: []config.ModelConfig{{ID: "beta-large", Aliases: []string{"big"}}}}
		// A whitelist only.
		c.Providers.Registry["c"] = config.ProviderConfig{Type: "fake", Model: "gamma-1",
			Models: []config.ModelConfig{{ID: "gamma-1", Aliases: []string{"g"}}, {ID: "gamma-2"}}}
	})
	ctx := context.Background()
	l, err := e.c.ModelList(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(providerModels(l, "a"), ","); got != "alpha-1,alpha-2" {
		t.Fatalf("a models = %s", got)
	}
	if got := strings.Join(providerModels(l, "b"), ","); got != "beta-large,beta-small,team/beta-x" {
		t.Fatalf("b models = %s (allow list drops embed-1)", got)
	}
	if got := strings.Join(providerModels(l, "c"), ","); got != "gamma-1,gamma-2" {
		t.Fatalf("c models = %s", got)
	}
	pa, pb, pc := providerEntry(t, l, "a"), providerEntry(t, l, "b"), providerEntry(t, l, "c")
	if pa.DefaultModel != "alpha-1" || !pa.Authoritative || pa.Discovery == nil || pa.Discovery.State != "ok" || pa.Discovery.FetchedAt == "" || pa.Auth != "env" {
		t.Fatalf("a = %+v discovery %+v", pa, pa.Discovery)
	}
	if strings.Join(pb.AllowedModels, ",") != "beta-*,team/*" || pb.DefaultModel != "beta-large" {
		t.Fatalf("b = %+v", pb)
	}
	if pc.Discovery != nil || pc.Auth != "" {
		t.Fatalf("c = %+v", pc)
	}

	// The listing is cached: nothing is fetched again until refresh.
	a.set("alpha-1", "alpha-2", "alpha-3")
	if l, _ = e.c.ModelList(ctx, ""); len(providerModels(l, "a")) != 2 || a.hits.Load() != 1 {
		t.Fatalf("cached listing: %v, %d fetches", providerModels(l, "a"), a.hits.Load())
	}
	l, err = e.c.ModelListWith(ctx, client.ModelListOptions{Refresh: true, Provider: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(providerModels(l, "a"), ","); got != "alpha-1,alpha-2,alpha-3" || a.hits.Load() != 2 || b.hits.Load() != 1 {
		t.Fatalf("after refresh of a: %s (a %d, b %d fetches)", got, a.hits.Load(), b.hits.Load())
	}
	if _, err := e.c.ModelListWith(ctx, client.ModelListOptions{Refresh: true, Provider: "nope"}); rpcCode(err) != -32602 {
		t.Fatalf("refresh of an unknown provider: %v", err)
	}
	// A failed refresh keeps the last listing and says why.
	a.fail.Store(true)
	l, err = e.c.ModelListWith(ctx, client.ModelListOptions{Refresh: true})
	if err != nil {
		t.Fatal(err)
	}
	if pa = providerEntry(t, l, "a"); len(providerModels(l, "a")) != 3 || pa.Discovery.Error == "" || !strings.Contains(pa.Discovery.Error, "502") {
		t.Fatalf("failed refresh: %v %+v", providerModels(l, "a"), pa.Discovery)
	}
	a.fail.Store(false)

	// The listing is on disk for the next daemon.
	raw, err := os.ReadFile(usage.ModelCachePath(e.d.Dir, "a"))
	if err != nil {
		t.Fatalf("no discovery cache file: %v", err)
	}
	if !strings.Contains(string(raw), "alpha-3") || strings.Contains(string(raw), "Bearer") {
		t.Fatalf("cache file = %s", raw)
	}

	// References: provider/model, an alias of another provider, an id
	// only one provider lists, provider/ (its default).
	sel := func(ref string) (string, string) {
		t.Helper()
		if _, err := e.c.SessionConfigure(ctx, e.sid, client.ConfigureOptions{Model: client.String(ref)}); err != nil {
			t.Fatalf("configure %q: %v", ref, err)
		}
		l, err := e.c.ModelList(ctx, e.sid)
		if err != nil {
			t.Fatal(err)
		}
		return l.Session.Provider, l.Session.Model
	}
	for _, tc := range []struct{ ref, provider, model string }{
		{"b/beta-small", "b", "beta-small"},
		{"g", "c", "gamma-1"},
		{"alpha-3", "a", "alpha-3"},
		{"big", "b", "beta-large"},
		{"b/team/beta-x", "b", "team/beta-x"},
		{"a/", "a", "alpha-1"},
	} {
		if p, m := sel(tc.ref); p != tc.provider || m != tc.model {
			t.Fatalf("%q selected %s/%s, want %s/%s", tc.ref, p, m, tc.provider, tc.model)
		}
	}
	// The allow list refuses a model the endpoint lists.
	if _, err := e.c.SessionConfigure(ctx, e.sid, client.ConfigureOptions{Model: client.String("b/embed-1")}); rpcCode(err) != -32602 {
		t.Fatalf("model outside the allow list: %v", err)
	}
}

// TestAPIKeyHelperSuppliesTheKey (CONF-25): a provider's apiKeyHelper
// prints the key of its requests; a 401 runs it again.
func TestAPIKeyHelperSuppliesTheKey(t *testing.T) {
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "key")
	if err := os.WriteFile(keyFile, []byte("first\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ep := newModelsEndpoint(t, "first", "h-1")
	e := start(t, func(c *config.Config) {
		c.Providers.Registry["h"] = config.ProviderConfig{Type: "openai", BaseURL: ep.srv.URL + "/v1",
			APIKeyHelper: "cat " + keyFile, DiscoverModels: true}
	})
	ctx := context.Background()
	l, err := e.c.ModelList(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if p := providerEntry(t, l, "h"); p.Auth != "helper" || strings.Join(providerModels(l, "h"), ",") != "h-1" {
		t.Fatalf("h = %+v models %v (discovery %+v)", p, providerModels(l, "h"), p.Discovery)
	}
}

// TestDaemonFlagSettingsAreTheSystemLayer (CONF-03): the per-session
// keys of the daemon's own flag settings are the lowest layer of every
// session; a "model" there selects the provider too.
func TestDaemonFlagSettingsAreTheSystemLayer(t *testing.T) {
	e := start(t, func(c *config.Config) {
		c.Providers.Registry["other"] = config.ProviderConfig{Type: "fake", Model: "other-1",
			Models: []config.ModelConfig{{ID: "other-1"}, {ID: "other-2", Aliases: []string{"two"}}}}
		c.SystemSettings = []byte(`{"model": "two", "effortLevel": "high"}`)
	})
	ctx := context.Background()
	l, err := e.c.ModelList(ctx, e.sid)
	if err != nil {
		t.Fatal(err)
	}
	if l.Session == nil || l.Session.Provider != "other" || l.Session.Model != "other-2" {
		t.Fatalf("session selection = %+v, want other/other-2 from the daemon's settings", l.Session)
	}
	// The session's own choice wins over the settings.
	if _, err := e.c.SessionConfigure(ctx, e.sid, client.ConfigureOptions{Model: client.String("fake/sxh-fake-1")}); err != nil {
		t.Fatal(err)
	}
	if l, _ = e.c.ModelList(ctx, e.sid); l.Session.Provider != "fake" || l.Session.Model != "sxh-fake-1" {
		t.Fatalf("after configure = %+v", l.Session)
	}
}

// Claude Code's model order below the session's own choice (docs
// "Model priority"): ANTHROPIC_MODEL, the model setting, then
// ANTHROPIC_DEFAULT_MODEL, each read from the session's environment
// (review C item 16).
func TestModelEnvOrder(t *testing.T) {
	e := start(t, func(c *config.Config) {
		c.Providers.Registry["other"] = config.ProviderConfig{Type: "fake", Model: "other-1",
			Models: []config.ModelConfig{{ID: "other-1"}, {ID: "other-2", Aliases: []string{"two"}}, {ID: "other-3", Aliases: []string{"three"}}}}
	})
	ctx := context.Background()
	sel := func(settings map[string]any) string {
		t.Helper()
		if _, err := e.c.SessionAttach(ctx, e.sid, "approver"); err != nil {
			t.Fatal(err)
		}
		if _, err := e.c.SessionConfigure(ctx, e.sid, client.ConfigureOptions{Settings: settings}); err != nil {
			t.Fatal(err)
		}
		l, err := e.c.ModelList(ctx, e.sid)
		if err != nil || l.Session == nil {
			t.Fatalf("model.list: %v %+v", err, l)
		}
		return l.Session.Provider + "/" + l.Session.Model
	}
	if got := sel(map[string]any{"env": map[string]any{"ANTHROPIC_DEFAULT_MODEL": "two"}}); got != "other/other-2" {
		t.Fatalf("ANTHROPIC_DEFAULT_MODEL alone: %s", got)
	}
	if got := sel(map[string]any{"model": "three", "env": map[string]any{"ANTHROPIC_DEFAULT_MODEL": "two"}}); got != "other/other-3" {
		t.Fatalf("the model setting is above ANTHROPIC_DEFAULT_MODEL: %s", got)
	}
	if got := sel(map[string]any{"model": "three", "env": map[string]any{"ANTHROPIC_MODEL": "other/other-1", "ANTHROPIC_DEFAULT_MODEL": "two"}}); got != "other/other-1" {
		t.Fatalf("ANTHROPIC_MODEL is above the model setting: %s", got)
	}
	// The SXH_ name wins over the Claude Code name.
	if got := sel(map[string]any{"env": map[string]any{"ANTHROPIC_MODEL": "two", "SXH_ANTHROPIC_MODEL": "three"}}); got != "other/other-3" {
		t.Fatalf("SXH_ANTHROPIC_MODEL: %s", got)
	}
	// The session's own choice wins over all of them.
	if _, err := e.c.SessionConfigure(ctx, e.sid, client.ConfigureOptions{Model: client.String("fake/sxh-fake-1")}); err != nil {
		t.Fatal(err)
	}
	if l, _ := e.c.ModelList(ctx, e.sid); l.Session.Provider != "fake" || l.Session.Model != "sxh-fake-1" {
		t.Fatalf("after configure = %+v", l.Session)
	}
}
