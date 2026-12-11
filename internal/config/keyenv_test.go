package config

import (
	"path/filepath"
	"reflect"
	"testing"
)

func keyNames(vs []KeyEnvVar) []string {
	var out []string
	for _, v := range vs {
		out = append(out, v.Name)
	}
	return out
}

// AUTH-03: the variables `sxh daemon restart` may carry are the ones the
// configured providers name, with their aliases, and nothing else.
func TestKeyEnvNamesConfigured(t *testing.T) {
	xdg := cleanEnv(t)
	writeFile(t, filepath.Join(xdg, "sxh", "settings.json"), `{
	  "model": "gw/m",
	  "providers": {
	    "gw":  {"type": "openai", "model": "m", "baseUrl": "http://127.0.0.1:9/v1", "apiKeyEnv": "GW_KEY",
	            "headerEnv": {"X-Team": "GW_TEAM"}, "customHeadersEnv": "GW_HEADERS"},
	    "ant": {"type": "anthropic", "model": "claude-opus-5-5", "apiKeyEnv": "ANT_KEY"}
	  },
	  "daemon": {"web": {"search": {"backend": "brave"}}}
	}`)
	cfg, err := LoadRuntime("", nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Providers.Detected {
		t.Fatal("configured providers reported as detected")
	}
	got := keyNames(cfg.KeyEnvNames())
	want := []string{"ANTHROPIC_CUSTOM_HEADERS", "ANT_KEY", "BRAVE_API_KEY", "GW_HEADERS", "GW_KEY", "GW_TEAM", "SXH_ANTHROPIC_CUSTOM_HEADERS"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("KeyEnvNames = %v, want %v", got, want)
	}
	if a := cfg.KeyEnvAllowed(); a["OPENAI_API_KEY"] || a["PATH"] || a["ANTHROPIC_API_KEY"] {
		t.Fatalf("a variable no provider names is allowed: %v", a)
	}
	for _, v := range cfg.KeyEnvNames() {
		if v.Name == "GW_TEAM" && (v.Role != KeyRoleHeader || !reflect.DeepEqual(v.Providers, []string{"gw"})) {
			t.Fatalf("GW_TEAM = %+v", v)
		}
	}
}

// With no provider configured, the detection variables (and their SXH_
// names) are the credential variables.
func TestKeyEnvNamesDetected(t *testing.T) {
	cleanEnv(t)
	cfg, err := LoadRuntime("", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Providers.Detected || !cfg.Unconfigured() {
		t.Fatalf("detected=%v unconfigured=%v", cfg.Providers.Detected, cfg.Unconfigured())
	}
	a := cfg.KeyEnvAllowed()
	for _, n := range []string{"ANTHROPIC_API_KEY", "SXH_ANTHROPIC_API_KEY", "OPENAI_API_KEY"} {
		if !a[n] {
			t.Errorf("%s is not a credential variable of a detected configuration: %v", n, a)
		}
	}
}

// AUTH-02: a key stored for anthropic or openai selects that provider
// when nothing else configures one; the provider still names the usual
// variable, which wins when set.
func TestStoredKeySelectsProvider(t *testing.T) {
	cleanEnv(t)
	t.Cleanup(func() { StoredKey = nil })
	StoredKey = func(p string) bool { return p == "openai" }
	cfg, err := LoadRuntime("", nil)
	if err != nil {
		t.Fatal(err)
	}
	p := cfg.Providers.Registry[cfg.Providers.Default]
	if cfg.Providers.Default != "openai" || p.APIKeyEnv != EnvOpenAIKey {
		t.Fatalf("stored openai key: default %q %+v", cfg.Providers.Default, p)
	}
}

// AUTH-02: a provider may name no key source: it relies on a stored key.
func TestProviderWithoutKeySourceLoads(t *testing.T) {
	xdg := cleanEnv(t)
	writeFile(t, filepath.Join(xdg, "sxh", "settings.json"), `{"providers": {"p": {"type": "openai", "model": "m"}}}`)
	if _, err := LoadRuntime("", nil); err != nil {
		t.Fatalf("a provider without apiKeyEnv is refused: %v", err)
	}
}
