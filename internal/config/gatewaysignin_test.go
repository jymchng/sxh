package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/gatewayidp"
)

// D347-05: inferenceIdpOidc is read from managed settings only, with the
// ANTHROPIC_BASE_URL of the managed env, and checked with Claude Code
// 2.1.351's messages.
func TestGatewaySignInFrom(t *testing.T) {
	idp := `"inferenceIdpOidc": {"clientId": "c", "issuer": "https://idp.example.com"}`
	base := `"env": {"ANTHROPIC_BASE_URL": "https://gw.example.com/"}`
	for name, c := range map[string]struct {
		sources []Source
		nilWant bool
		err     string
	}{
		"none":           {[]Source{{Label: SourceManaged, Doc: []byte(`{` + base + `}`)}}, true, ""},
		"user ignored":   {[]Source{{Label: SourceUser, Doc: []byte(`{` + idp + `,` + base + `}`)}}, true, ""},
		"helper ignored": {[]Source{{Label: SourceManaged, PolicyHelper: true, Doc: []byte(`{` + idp + `,` + base + `}`)}}, true, ""},
		"no base":        {[]Source{{Label: SourceManaged, Doc: []byte(`{` + idp + `}`)}}, false, gatewayidp.ErrNeedsBaseURL},
		"user base":      {[]Source{{Label: SourceUser, Doc: []byte(`{` + base + `}`)}, {Label: SourceManaged, Doc: []byte(`{` + idp + `}`)}}, false, gatewayidp.ErrNeedsBaseURL},
		"no client":      {[]Source{{Label: SourceManaged, Doc: []byte(`{"inferenceIdpOidc": {"issuer": "https://i"},` + base + `}`)}}, false, gatewayidp.ErrNeedsClient},
		"usable":         {[]Source{{Label: SourceManaged, Doc: []byte(`{` + idp + `,` + base + `}`)}}, false, ""},
	} {
		g := GatewaySignInFrom(c.sources)
		if (g == nil) != c.nilWant {
			t.Errorf("%s: %+v", name, g)
			continue
		}
		if g != nil && g.Err != c.err {
			t.Errorf("%s: Err %q, want %q", name, g.Err, c.err)
		}
		if name == "usable" && (!g.Usable() || g.BaseURL != "https://gw.example.com") {
			t.Errorf("usable: %+v", g)
		}
	}
}

// With no provider configured, the managed gateway becomes the default
// Anthropic provider and uses the sign-in.
func TestGatewaySignInProvider(t *testing.T) {
	dir := t.TempDir()
	managed := filepath.Join(dir, "managed-settings.json")
	if err := os.WriteFile(managed, []byte(`{"inferenceIdpOidc": {"clientId": "c", "issuer": "https://idp.example.com"}, "env": {"ANTHROPIC_BASE_URL": "https://gw.example.com"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvManagedFile, managed)
	t.Setenv(EnvUserFile, filepath.Join(dir, "none.json"))
	t.Setenv("HOME", dir)
	for _, k := range []string{"ANTHROPIC_API_KEY", "SXH_ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "SXH_ANTHROPIC_AUTH_TOKEN", "OPENAI_API_KEY", "SXH_PROVIDER_TYPE", "ANTHROPIC_BASE_URL", "SXH_ANTHROPIC_BASE_URL", EnvManagedSettingsPath, "SXH_MANAGED_SETTINGS_PATH"} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
	cfg, err := LoadRuntime("", nil)
	if err != nil {
		t.Fatal(err)
	}
	pc := cfg.Providers.Registry[cfg.Providers.Default]
	if pc.Type != "anthropic" || pc.BaseURL != "https://gw.example.com" || !pc.GatewaySignIn {
		t.Fatalf("default provider %q: %+v", cfg.Providers.Default, pc)
	}
}
