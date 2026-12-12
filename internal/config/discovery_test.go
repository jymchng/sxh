package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// cleanEnv isolates a test from the developer's environment: a private
// home whose sxh directory is <xdg>/sxh (SXH_CONFIG_DIR), and none of
// the variables discovery reads.
func cleanEnv(t *testing.T) (xdg string) {
	t.Helper()
	home := t.TempDir()
	xdg = filepath.Join(home, ".config")
	t.Setenv("HOME", home)
	t.Setenv("SXH_CONFIG_DIR", filepath.Join(xdg, "sxh"))
	for _, k := range []string{
		"SXH_CONFIG", "SXH_DAEMON_SETTINGS", "SXH_SETTINGS_USER_FILE", "SXH_DATA_DIR", "SXH_SOCKET_PATH", "SXH_DB_PATH",
		"SXH_PROVIDER_DEFAULT", "SXH_PROVIDER_TYPE", "SXH_PROVIDER_MODEL",
		"SXH_PROVIDER_BASE_URL", "SXH_PROVIDER_API_KEY_ENV",
		EnvAnthropicKey, EnvOpenAIKey, "ANTHROPIC_BASE_URL", "OPENAI_BASE_URL",
	} {
		t.Setenv(k, "")
	}
	return xdg
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestResolvePathOrder(t *testing.T) {
	xdg := cleanEnv(t)
	def := filepath.Join(xdg, "sxh", "settings.json")
	if got := DefaultPath(); got != def {
		t.Fatalf("DefaultPath = %q, want %q", got, def)
	}
	if got := UserSettingsPath(); got != def {
		t.Fatalf("UserSettingsPath = %q, want %q", got, def)
	}
	// No flag settings: the user file is read in any case.
	writeFile(t, def, `{}`)
	if got := ResolvePath(""); got != "" {
		t.Fatalf("no flag settings: ResolvePath = %q", got)
	}
	// SXH_DAEMON_SETTINGS names flag settings, even when the file does
	// not exist (loading then reports the missing file).
	env := filepath.Join(t.TempDir(), "env.json")
	t.Setenv("SXH_DAEMON_SETTINGS", env)
	if got := ResolvePath(""); got != env {
		t.Fatalf("SXH_DAEMON_SETTINGS: ResolvePath = %q, want %q", got, env)
	}
	if _, err := LoadRuntime("", nil); err == nil || !strings.Contains(err.Error(), env) {
		t.Fatalf("missing SXH_DAEMON_SETTINGS file: err = %v", err)
	}
	// It may hold the JSON itself; an explicit value wins.
	t.Setenv("SXH_DAEMON_SETTINGS", `{"daemon":{"log":{"level":"debug"}}}`)
	if cfg, err := LoadRuntime("", nil); err != nil || cfg.Log.Level != "debug" {
		t.Fatalf("inline SXH_DAEMON_SETTINGS: %v", err)
	}
	if got := ResolvePath("/flag.json"); got != "/flag.json" {
		t.Fatalf("flag: ResolvePath = %q", got)
	}
	// Without SXH_CONFIG_DIR the default is ~/.sxh/settings.json, and
	// the data directory is ~/.sxh (STORE-01).
	t.Setenv("SXH_CONFIG_DIR", "")
	if got, want := DefaultPath(), filepath.Join(os.Getenv("HOME"), ".sxh", "settings.json"); got != want {
		t.Fatalf("DefaultPath = %q, want %q", got, want)
	}
	if d := Default(); d.DataDir != filepath.Join(os.Getenv("HOME"), ".sxh") || d.Database.Path != filepath.Join(os.Getenv("HOME"), ".sxh", "sxh.db") {
		t.Fatalf("default data dir = %q, db = %q", d.DataDir, d.Database.Path)
	}
}

func TestLoadRuntimeReadsDiscoveredFile(t *testing.T) {
	xdg := cleanEnv(t)
	data := t.TempDir()
	writeFile(t, filepath.Join(xdg, "sxh", "settings.json"), `{"daemon": {"dataDir": "`+data+`"}}`)
	cfg, err := LoadRuntime("", nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DataDir != data || cfg.Socket.Path != filepath.Join(data, "sxh.sock") {
		t.Fatalf("default file not applied: data_dir=%q socket=%q", cfg.DataDir, cfg.Socket.Path)
	}
	// Flag settings win over it.
	other := t.TempDir()
	env := filepath.Join(t.TempDir(), "c.json")
	writeFile(t, env, `{"daemon": {"dataDir": "`+other+`"}}`)
	t.Setenv("SXH_DAEMON_SETTINGS", env)
	if cfg, err = LoadRuntime("", nil); err != nil || cfg.DataDir != other {
		t.Fatalf("SXH_DAEMON_SETTINGS not applied: %v %+v", err, cfg)
	}
}

func TestLoadRuntimeUnconfigured(t *testing.T) {
	cleanEnv(t)
	cfg, err := LoadRuntime("", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Unconfigured() {
		t.Fatalf("no key, no file: default provider = %q, want the unconfigured placeholder", cfg.Providers.Default)
	}
	// Never the fake model on a bare install.
	for name, pc := range cfg.Providers.Registry {
		if pc.Type == "fake" {
			t.Fatalf("fake provider %q present without being configured", name)
		}
	}
	msg := UnconfiguredMessage()
	for _, want := range []string{EnvAnthropicKey, EnvOpenAIKey, DefaultPath(), "sxh config init"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message lacks %q: %s", want, msg)
		}
	}
	// Load (programmatic, tests) keeps the fake default.
	lib, err := Load("", nil)
	if err != nil || lib.Providers.Default != "fake" || lib.Unconfigured() {
		t.Fatalf("Load changed: %v %+v", err, lib.Providers)
	}
}

func TestLoadRuntimeDetectsProviderFromEnv(t *testing.T) {
	cleanEnv(t)
	t.Setenv(EnvOpenAIKey, "sk-openai")
	cfg, err := LoadRuntime("", nil)
	if err != nil {
		t.Fatal(err)
	}
	p := cfg.Providers.Registry[cfg.Providers.Default]
	if cfg.Providers.Default != "openai" || p.Type != "openai" || p.Model != DefaultOpenAIModel || p.APIKeyEnv != EnvOpenAIKey {
		t.Fatalf("OPENAI_API_KEY: %q %+v", cfg.Providers.Default, p)
	}
	if len(cfg.Providers.Registry) != 1 {
		t.Fatalf("registry = %v, want only the detected provider", cfg.Providers.Registry)
	}

	// Anthropic wins when both keys are set.
	t.Setenv(EnvAnthropicKey, "sk-ant")
	t.Setenv("ANTHROPIC_BASE_URL", "https://proxy.example/anthropic")
	cfg, err = LoadRuntime("", nil)
	if err != nil {
		t.Fatal(err)
	}
	p = cfg.Providers.Registry[cfg.Providers.Default]
	if cfg.Providers.Default != "anthropic" || p.Type != "anthropic" || p.Model != DefaultAnthropicModel ||
		p.APIKeyEnv != EnvAnthropicKey || p.BaseURL != "https://proxy.example/anthropic" {
		t.Fatalf("ANTHROPIC_API_KEY: %q %+v", cfg.Providers.Default, p)
	}
	// The key itself is never part of the configuration.
	rawJSON, _ := json.Marshal(cfg)
	raw := string(rawJSON)
	if strings.Contains(raw, "sk-ant") || strings.Contains(raw, "sk-openai") {
		t.Fatalf("an API key leaked into the configuration: %s", raw)
	}
	// SXH_PROVIDER_MODEL overrides the detected model.
	t.Setenv("SXH_PROVIDER_MODEL", "claude-haiku-5-5")
	if cfg, err = LoadRuntime("", nil); err != nil || cfg.Providers.Registry["anthropic"].Model != "claude-haiku-5-5" {
		t.Fatalf("SXH_PROVIDER_MODEL: %v %+v", err, cfg.Providers.Registry)
	}
}

func TestLoadRuntimeConfiguredProviderWins(t *testing.T) {
	xdg := cleanEnv(t)
	t.Setenv(EnvAnthropicKey, "sk-ant") // must not override the file
	writeFile(t, filepath.Join(xdg, "sxh", "settings.json"), `{"providers": {"main": {
		"type": "openai", "model": "gpt-6-luna", "baseUrl": "http://localhost:4000/v1", "apiKeyEnv": "MY_KEY"}}}`)
	cfg, err := LoadRuntime("", nil)
	if err != nil {
		t.Fatal(err)
	}
	// A single provider is the default without naming it.
	if cfg.Providers.Default != "main" || len(cfg.Providers.Registry) != 1 {
		t.Fatalf("providers = %+v", cfg.Providers)
	}
	if p := cfg.Providers.Registry["main"]; p.BaseURL != "http://localhost:4000/v1" || p.APIKeyEnv != "MY_KEY" {
		t.Fatalf("main = %+v", p)
	}
}

func TestLoadRuntimeFakeOnlyWhenNamed(t *testing.T) {
	xdg := cleanEnv(t)
	path := filepath.Join(xdg, "sxh", "settings.json")
	// Naming a fake provider is explicit: its model is supplied.
	writeFile(t, path, `{"providers": {"fake": {"type": "fake"}}}`)
	cfg, err := LoadRuntime("", nil)
	if err != nil {
		t.Fatal(err)
	}
	if p := cfg.Providers.Registry["fake"]; cfg.Providers.Default != "fake" || p.Type != "fake" || p.Model == "" {
		t.Fatalf("providers = %+v", cfg.Providers)
	}
	// So is SXH_PROVIDER_TYPE=fake without a file.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SXH_PROVIDER_TYPE", "fake")
	if cfg, err = LoadRuntime("", nil); err != nil || cfg.Providers.Default != "fake" {
		t.Fatalf("SXH_PROVIDER_TYPE=fake: %v %+v", err, cfg)
	}
	// SXH_PROVIDER_TYPE with the other SXH_PROVIDER_* variables configures
	// a real provider without a file.
	t.Setenv("SXH_PROVIDER_TYPE", "openai")
	t.Setenv("SXH_PROVIDER_MODEL", "gpt-6-luna")
	t.Setenv("SXH_PROVIDER_BASE_URL", "http://localhost:4000/v1")
	t.Setenv("SXH_PROVIDER_API_KEY_ENV", "GATEWAY_KEY")
	cfg, err = LoadRuntime("", nil)
	if err != nil {
		t.Fatal(err)
	}
	if p := cfg.Providers.Registry["openai"]; cfg.Providers.Default != "openai" || p.Model != "gpt-6-luna" || p.APIKeyEnv != "GATEWAY_KEY" {
		t.Fatalf("SXH_PROVIDER_*: %+v", cfg.Providers)
	}
}

// LoadRuntime marks an unconfigured socket the way Load does, so that
// internal/runtimedir moves it to the runtime directory (RUNDIR-1).
func TestLoadRuntimeSocketDefault(t *testing.T) {
	cleanEnv(t)
	cfg, err := LoadRuntime("", nil)
	if err != nil || !cfg.SocketDefault || cfg.Socket.Path != LegacySocketPath(cfg.DataDir) {
		t.Fatalf("unconfigured: %v default=%v path=%q", err, cfg.SocketDefault, cfg.Socket.Path)
	}
	t.Setenv("SXH_SOCKET_PATH", "/tmp/x.sock")
	if cfg, err = LoadRuntime("", nil); err != nil || cfg.SocketDefault || cfg.Socket.Path != "/tmp/x.sock" {
		t.Fatalf("SXH_SOCKET_PATH: %v default=%v path=%q", err, cfg.SocketDefault, cfg.Socket.Path)
	}
}
