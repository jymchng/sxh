package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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
	return fmt.Sprintf("no model provider is configured: set %s or %s, or configure a provider in %s, then restart the daemon (sxh daemon stop)",
		EnvAnthropicKey, EnvOpenAIKey, DefaultPath())
}

// DefaultPath is the configuration file read when none is named:
// $XDG_CONFIG_HOME/sxh/config.json (normally ~/.config/sxh/config.json).
func DefaultPath() string {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "sxh", "config.json")
}

// ResolvePath is the configuration discovery order shared by sxh and
// sxh-daemon: the explicit path (a -config flag), else $SXH_CONFIG, else
// DefaultPath() when that file exists. It returns "" when there is no
// configuration file. A named file (flag or SXH_CONFIG) is returned even
// when it does not exist, so that loading it reports the error.
func ResolvePath(explicit string) string {
	if explicit != "" {
		return explicit
	}
	if p := os.Getenv("SXH_CONFIG"); p != "" {
		return p
	}
	if p := DefaultPath(); fileExists(p) {
		return p
	}
	return ""
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// LoadRuntime builds the configuration the sxh binaries run with. It
// differs from Load in three ways:
//
//   - path goes through ResolvePath (flag, SXH_CONFIG, the default file);
//   - the deterministic fake provider is not built in: it exists only
//     when the file or SXH_PROVIDER_* names it;
//   - when no provider is configured, one is detected from the
//     environment (ANTHROPIC_API_KEY or SXH_ANTHROPIC_API_KEY, then
//     OPENAI_API_KEY; keys are
//     referenced by variable name, never copied). With no key either,
//     the default provider is the "unconfigured" placeholder: the daemon
//     starts, and clients are told how to configure a provider.
//
// Load keeps the fake default for programmatic use and tests.
func LoadRuntime(path string, overrides func(*Config)) (*Config, error) {
	cfg := Default()
	cfg.Socket.Path = "" // stays empty unless configured: see SocketDefault
	cfg.Providers = Providers{Registry: map[string]ProviderConfig{}}
	path = ResolvePath(path)
	if path != "" {
		if err := decodeFile(path, &cfg); err != nil {
			return nil, err
		}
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
		switch {
		case envx.Get(EnvAnthropicKey) != "":
			p.Default = "anthropic"
			p.Registry["anthropic"] = ProviderConfig{
				Type: "anthropic", Model: DefaultAnthropicModel, APIKeyEnv: EnvAnthropicKey,
				BaseURL: envx.Get("ANTHROPIC_BASE_URL"), BaseURLEnv: "ANTHROPIC_BASE_URL", Timeout: Duration(10 * time.Minute),
			}
		case os.Getenv(EnvOpenAIKey) != "":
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

func decodeFile(path string, cfg *Config) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("config: read %s: %w", path, err)
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(cfg); err != nil {
		return fmt.Errorf("config: parse %s: %w", path, err)
	}
	return nil
}
