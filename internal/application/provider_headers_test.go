package application

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers"
)

// The daemon builds openai providers with the configured custom headers:
// header_env supplies the full Authorization value (for gateways whose key
// variable already holds "Bearer …"), replacing the api_key_env bearer.
func TestBuildProvidersSendsCustomHeaders(t *testing.T) {
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	t.Setenv("TEST_GW_KEY", "Bearer gw-secret")
	t.Setenv("TEST_PLACEHOLDER_KEY", "UNUSED")
	cfg := config.Default()
	cfg.Providers.Default = "gw"
	cfg.Providers.Registry["gw"] = config.ProviderConfig{
		Type: "openai", Model: "m", BaseURL: srv.URL, APIKeyEnv: "TEST_PLACEHOLDER_KEY",
		Headers:   map[string]string{"X-Client": "sxh"},
		HeaderEnv: map[string]string{"Authorization": "TEST_GW_KEY"},
	}
	reg, err := buildProviders(&cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	p, err := reg.Get("gw")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = p.CreateResponse(context.Background(), providers.Request{})
	if v := got.Values("Authorization"); len(v) != 1 || v[0] != "Bearer gw-secret" || got.Get("X-Client") != "sxh" {
		t.Fatalf("headers sent: %v", got)
	}
}
