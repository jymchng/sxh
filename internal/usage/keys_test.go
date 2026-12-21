package usage_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/credstore"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

// AUTH-05: model.list says why a provider's models cannot be listed: no
// key anywhere, or a key the endpoint refused; a stored key lists them
// (discovery uses it) and shows as auth "stored".
func TestModelListKeyProblems(t *testing.T) {
	t.Setenv("SXH_TEST_UNSET_KEY", "")
	t.Setenv("SXH_TEST_WRONG_KEY", "sk-test-wrong")
	ep := newModelsEndpoint(t, "sk-test-stored-good", "s-1")
	keys := filepath.Join(t.TempDir(), "credentials.json")
	if err := credstore.NewFile(keys).Set(context.Background(), "stored", "sk-test-stored-good"); err != nil {
		t.Fatal(err)
	}
	d := daemontest.Start(t, daemontest.Options{
		Configure: func(c *config.Config) {
			c.Providers.Registry["missing"] = config.ProviderConfig{Type: "openai", BaseURL: ep.srv.URL + "/v1", APIKeyEnv: "SXH_TEST_UNSET_KEY", DiscoverModels: true}
			c.Providers.Registry["wrong"] = config.ProviderConfig{Type: "openai", BaseURL: ep.srv.URL + "/v1", APIKeyEnv: "SXH_TEST_WRONG_KEY", DiscoverModels: true}
			c.Providers.Registry["stored"] = config.ProviderConfig{Type: "openai", BaseURL: ep.srv.URL + "/v1", DiscoverModels: true}
		},
		KeyStore: func() *credstore.Store { return &credstore.Store{Primary: credstore.NewFile(keys)} },
	})
	c := d.Client(t)
	l, err := c.ModelListWith(context.Background(), client.ModelListOptions{Refresh: true})
	if err != nil {
		t.Fatal(err)
	}
	if p := providerEntry(t, l, "missing"); p.KeyProblem != "missing" ||
		p.KeyHint != "no API key · export SXH_TEST_UNSET_KEY and start sxh from that shell, or run `sxh auth set missing`" {
		t.Errorf("missing = %+v", p)
	}
	if p := providerEntry(t, l, "wrong"); p.KeyProblem != "rejected" || !strings.HasPrefix(p.KeyHint, "the API key was refused (401) · ") {
		t.Errorf("wrong = %+v", p)
	}
	if p := providerEntry(t, l, "stored"); p.KeyProblem != "" || p.Auth != "stored" || strings.Join(providerModels(l, "stored"), ",") != "s-1" {
		t.Errorf("stored = %+v models %v", p, providerModels(l, "stored"))
	}
}
