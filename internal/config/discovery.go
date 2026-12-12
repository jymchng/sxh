package config

import (
	"fmt"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"os"
	"path/filepath"
	"time"

	"github.com/sxh-io/sxh/internal/envx"
)

// Provider auto-detection (first run): the environment variables that
// select a provider when the configuration names none, and the models
// used with them. SXH_PROVIDER_MODEL overrides the model.
const (
	EnvAnthropicKey = "ANTHROPIC_API_KEY"
	EnvOpenAIKey    = "OPENAI_API_KEY"

	DefaultAnthropicModel = "claude-opus-5-5"
	DefaultOpenAIModel    = "gpt-5"

	// ProviderTypeUnconfigured is the type of the placeholder provider a
	// daemon runs with when no model provider is configured. It answers
	// no model call: turn.submit is rejected with UnconfiguredMessage.
	ProviderTypeUnconfigured = "unconfigured"
	// UnconfiguredName is the placeholder's provider name and model.
	UnconfiguredName = "unconfigured"
)

// UnconfiguredMessage is the one-line explanation clients get when a
// model call is attempted without a configured provider.
func UnconfiguredMessage() string {
	return fmt.Sprintf("no model provider is configured: set %s or %s, or configure a provider in %s (`sxh config init` writes a starter file), then restart the daemon (sxh daemon stop)",
		EnvAnthropicKey, EnvOpenAIKey, DefaultPath())
}

// DefaultPath is the file the daemon's configuration is written in: the
// user settings file, ~/.sxh/settings.json ($SXH_CONFIG_DIR/settings.json).
func DefaultPath() string {
	return filepath.Join(sxhhome.Dir(), SettingsFile)
}

// ResolvePath is the flag-level settings shared by sxh and sxh-daemon:
// the explicit value (a --settings argument: a file, or a JSON object),
// else $SXH_DAEMON_SETTINGS. It returns "" when there is none; the user
// and managed settings files are read in any case. A named file is
// returned even when it does not exist, so that loading it reports the
// error.
func ResolvePath(explicit string) string { return FlagSettings(explicit) }

// LoadRuntime builds the configuration the sxh binaries run with, from
// the settings files (settingsfile.go): the user file, the flag
// settings (path: a file or a JSON object; else $SXH_DAEMON_SETTINGS)
// and the managed policy, merged with Claude Code's rules, plus the
// user's MCP servers of the global state file. It differs from Load in
// two more ways:
//
//   - the deterministic fake provider is not built in: it exists only
//     when a settings file or SXH_PROVIDER_* names it;
//   - when no provider is configured, one is detected from the
//     environment (ANTHROPIC_API_KEY or SXH_ANTHROPIC_API_KEY, then
//     OPENAI_API_KEY; keys are
//     referenced by variable name, never copied). With no key either,
//     the default provider is the "unconfigured" placeholder: the daemon
//     starts, and clients are told how to configure a provider.
//
// Precedence: defaults < user settings < flag settings < managed
// settings < SXH_* environment < the overrides callback (command-line
// flags).
func LoadRuntime(path string, overrides func(*Config)) (*Config, error) {
	cfg := Default()
	cfg.Socket.Path = "" // stays empty unless configured: see SocketDefault
	cfg.Providers = Providers{Registry: map[string]ProviderConfig{}}
	if err := applyGlobalFile(&cfg); err != nil {
		return nil, err
	}
	sources, err := RuntimeSources(ResolvePath(path))
	if err != nil {
		return nil, err
	}
	if err := applySources(&cfg, sources); err != nil {
		return nil, err
	}
	if cfg.Providers.Registry == nil {
		cfg.Providers.Registry = map[string]ProviderConfig{}
	}
	resolveProviders(&cfg)
	applyEnv(&cfg)
	if overrides != nil {
		overrides(&cfg)
	}
	if cfg.Socket.Path == "" {
		cfg.SocketDefault = true
		cfg.Socket.Path = LegacySocketPath(cfg.DataDir)
	}
	cfg.DerivePaths()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// StoredKey, when set, reports whether `sxh auth set` stored a key for
// a provider name (internal/credstore). The sxh and sxh-daemon programs
// set it, so that a key stored for "anthropic" or "openai" selects that
// provider when no provider is configured and no key variable is set;
// the provider still names the usual variable (apiKeyEnv), which wins
// over the stored key when it is set. Nil (tests): no stored keys.
var StoredKey func(provider string) bool

// resolveProviders settles providers.default for LoadRuntime.
func resolveProviders(c *Config) {
	p := &c.Providers
	if v := os.Getenv("SXH_PROVIDER_DEFAULT"); v != "" {
		p.Default = v
	}
	if p.Default == "" && len(p.Registry) == 1 {
		for name := range p.Registry {
			p.Default = name
		}
	}
	timeout := Duration(60 * time.Second)
	if p.Default == "" && len(p.Registry) == 0 {
		// SXH_PROVIDER_TYPE alone configures a provider named after its
		// type (applyProviderEnv then fills model, base URL and key).
		if t := os.Getenv("SXH_PROVIDER_TYPE"); t != "" {
			p.Default = t
			p.Registry[t] = ProviderConfig{Type: t, Timeout: timeout}
		}
	}
	if p.Default == "" && len(p.Registry) == 0 {
		// The providers come from the environment (or are the
		// placeholder): `sxh daemon restart` may carry the detection
		// variables (KeyEnvNames).
		p.Detected = true
		switch {
		case envx.Get(EnvAnthropicKey) != "" || (StoredKey != nil && StoredKey("anthropic")):
			p.Default = "anthropic"
			p.Registry["anthropic"] = ProviderConfig{
				Type: "anthropic", Model: DefaultAnthropicModel, APIKeyEnv: EnvAnthropicKey,
				BaseURL: envx.Get("ANTHROPIC_BASE_URL"), BaseURLEnv: "ANTHROPIC_BASE_URL", Timeout: Duration(10 * time.Minute),
			}
		case c.APIKeyHelper != "" && os.Getenv(EnvOpenAIKey) == "":
			// Claude Code's apiKeyHelper alone: the Anthropic API with
			// the helper's key.
			p.Default = "anthropic"
			p.Registry["anthropic"] = ProviderConfig{
				Type: "anthropic", Model: DefaultAnthropicModel, APIKeyHelper: c.APIKeyHelper,
				BaseURL: envx.Get("ANTHROPIC_BASE_URL"), BaseURLEnv: "ANTHROPIC_BASE_URL", Timeout: Duration(10 * time.Minute),
			}
		case os.Getenv(EnvOpenAIKey) != "" || (StoredKey != nil && StoredKey("openai")):
			p.Default = "openai"
			p.Registry["openai"] = ProviderConfig{
				Type: "openai", Model: DefaultOpenAIModel, APIKeyEnv: EnvOpenAIKey,
				BaseURL: os.Getenv("OPENAI_BASE_URL"), Timeout: Duration(10 * time.Minute),
			}
		default:
			p.Default = UnconfiguredName
			p.Registry[UnconfiguredName] = ProviderConfig{Type: ProviderTypeUnconfigured, Model: UnconfiguredName}
		}
	}
	// The top-level apiKeyHelper serves the default provider when it
	// names no helper of its own.
	if c.APIKeyHelper != "" {
		if pc, ok := p.Registry[p.Default]; ok && pc.APIKeyHelper == "" && (pc.Type == "anthropic" || pc.Type == "openai") {
			pc.APIKeyHelper = c.APIKeyHelper
			p.Registry[p.Default] = pc
		}
	}
	// The top-level customHeadersHelper likewise; unlike apiKeyHelper it
	// never makes a provider (nothing reaches Anthropic because of it).
	if c.CustomHeadersHelper != "" {
		if pc, ok := p.Registry[p.Default]; ok && pc.CustomHeadersHelper == "" && (pc.Type == "anthropic" || pc.Type == "openai") {
			pc.CustomHeadersHelper = c.CustomHeadersHelper
			p.Registry[p.Default] = pc
		}
	}
	// Naming the fake provider as the default is explicit configuration:
	// supply the built-in entry when the registry omits it.
	if p.Default == "fake" {
		if pc, ok := p.Registry["fake"]; !ok || pc.Model == "" {
			p.Registry["fake"] = ProviderConfig{Type: "fake", Model: "sxh-fake-1", Timeout: timeout}
		}
	}
}

// Unconfigured reports whether the default provider is the placeholder
// LoadRuntime installs when no model provider is configured.
func (c *Config) Unconfigured() bool {
	pc, ok := c.Providers.Registry[c.Providers.Default]
	return ok && pc.Type == ProviderTypeUnconfigured
}
