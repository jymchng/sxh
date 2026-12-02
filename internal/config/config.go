// Package config defines the explicit, typed sxh configuration: defaults,
// file loading (JSON), environment overrides and validation. Precedence is
// defaults < file < environment < programmatic overrides.
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Duration wraps time.Duration so JSON can carry either a number of
// nanoseconds or a string like "90s".
type Duration time.Duration

// UnmarshalJSON implements flexible duration decoding.
func (d *Duration) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "null" || s == "" {
		return nil
	}
	if v, err := strconv.ParseInt(s, 10, 64); err == nil {
		*d = Duration(v)
		return nil
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("config: invalid duration %s: %w", s, err)
	}
	*d = Duration(v)
	return nil
}

// MarshalJSON encodes the duration as a human-readable string.
func (d Duration) MarshalJSON() ([]byte, error) { return json.Marshal(time.Duration(d).String()) }

// D returns the underlying time.Duration.
func (d Duration) D() time.Duration { return time.Duration(d) }

// Config is the complete daemon configuration.
type Config struct {
	DataDir         string      `json:"data_dir"`
	ShutdownTimeout Duration    `json:"shutdown_timeout"`
	Database        Database    `json:"database"`
	Socket          Socket      `json:"socket"`
	HTTP            HTTP        `json:"http"`
	Actor           Actor       `json:"actor"`
	Workers         Workers     `json:"workers"`
	Providers       Providers   `json:"providers"`
	Tools           Tools       `json:"tools"`
	Permissions     Permissions `json:"permissions"`
	Artifacts       Artifacts   `json:"artifacts"`
	Log             Log         `json:"log"`
	Auth            Auth        `json:"auth"`
}

// Database configures the SQLite control-plane store.
type Database struct {
	Path        string   `json:"path"`
	BusyTimeout Duration `json:"busy_timeout"`
	MaxConns    int      `json:"max_conns"`
}

// Socket configures the Unix domain socket transport.
type Socket struct {
	Path string `json:"path"`
}

// HTTP configures the HTTP + WebSocket transport.
type HTTP struct {
	Enabled bool   `json:"enabled"`
	Listen  string `json:"listen"`
}

// Actor configures the embedded actor runtime defaults.
type Actor struct {
	MailboxCapacity int               `json:"mailbox_capacity"`
	MailboxPolicy   string            `json:"mailbox_policy"` // block|fail|drop
	Supervision     SupervisionPolicy `json:"supervision"`
}

// SupervisionPolicy configures restart behaviour for supervised actors.
type SupervisionPolicy struct {
	MaxRestarts    int      `json:"max_restarts"`
	RestartWindow  Duration `json:"restart_window"`
	BackoffInitial Duration `json:"backoff_initial"`
	BackoffMax     Duration `json:"backoff_max"`
}

// Workers configures embedded execution workers and leases.
type Workers struct {
	Embedded            int      `json:"embedded"`
	LeaseTTL            Duration `json:"lease_ttl"`
	HeartbeatInterval   Duration `json:"heartbeat_interval"`
	ApprovalWaitTimeout Duration `json:"approval_wait_timeout"`
	MaxTurnIterations   int      `json:"max_turn_iterations"`
}

// Providers configures model providers; secrets come from environment
// variables referenced by name (APIKeyEnv), never from config files.
type Providers struct {
	Default  string                    `json:"default"`
	Registry map[string]ProviderConfig `json:"registry"`
}

// ProviderConfig describes one provider adapter instance.
type ProviderConfig struct {
	Type      string   `json:"type"` // fake|openai|anthropic
	Model     string   `json:"model"`
	BaseURL   string   `json:"base_url"`
	APIKeyEnv string   `json:"api_key_env"`
	Timeout   Duration `json:"timeout"`
}

// Tools configures builtin tool execution limits.
type Tools struct {
	ShellTimeout   Duration `json:"shell_timeout"`
	MaxOutputBytes int      `json:"max_output_bytes"`
}

// Permissions configures the policy engine.
type Permissions struct {
	DefaultEffect string       `json:"default_effect"` // allow|deny|ask
	Rules         []RuleConfig `json:"rules"`
}

// RuleConfig maps tool-name patterns to an effect.
type RuleConfig struct {
	Tools  []string `json:"tools"`
	Effect string   `json:"effect"` // allow|deny|ask
}

// Artifacts configures the content-addressed artifact store.
type Artifacts struct {
	Dir      string `json:"dir"`
	MaxBytes int64  `json:"max_bytes"`
}

// Log configures structured logging.
type Log struct {
	Level  string `json:"level"`
	Format string `json:"format"` // json|text
}

// Auth maps bearer tokens to client roles. Empty disables remote auth
// (local unix-socket trust only).
type Auth struct {
	Tokens map[string]string `json:"tokens"` // token -> role: observer|controller|approver|admin
}

// Default returns the built-in default configuration.
func Default() Config {
	home, _ := os.UserHomeDir()
	dataDir := filepath.Join(home, ".local", "share", "sxh")
	return Config{
		DataDir:         dataDir,
		ShutdownTimeout: Duration(20 * time.Second),
		Database:        Database{Path: filepath.Join(dataDir, "sxh.db"), BusyTimeout: Duration(5 * time.Second), MaxConns: 8},
		Socket:          Socket{Path: filepath.Join(dataDir, "sxh.sock")},
		HTTP:            HTTP{Enabled: true, Listen: "127.0.0.1:7600"},
		Actor: Actor{
			MailboxCapacity: 1024,
			MailboxPolicy:   "block",
			Supervision: SupervisionPolicy{
				MaxRestarts:    3,
				RestartWindow:  Duration(30 * time.Second),
				BackoffInitial: Duration(50 * time.Millisecond),
				BackoffMax:     Duration(2 * time.Second),
			},
		},
		Workers: Workers{
			Embedded:            4,
			LeaseTTL:            Duration(30 * time.Second),
			HeartbeatInterval:   Duration(10 * time.Second),
			ApprovalWaitTimeout: Duration(5 * time.Minute),
			MaxTurnIterations:   25,
		},
		Providers: Providers{
			Default: "fake",
			Registry: map[string]ProviderConfig{
				"fake": {Type: "fake", Model: "sxh-fake-1", Timeout: Duration(60 * time.Second)},
			},
		},
		Tools:       Tools{ShellTimeout: Duration(60 * time.Second), MaxOutputBytes: 1 << 20},
		Permissions: Permissions{DefaultEffect: "allow", Rules: []RuleConfig{{Tools: []string{"execute_shell"}, Effect: "ask"}}},
		Artifacts:   Artifacts{Dir: filepath.Join(dataDir, "artifacts"), MaxBytes: 64 << 20},
		Log:         Log{Level: "info", Format: "json"},
		Auth:        Auth{Tokens: map[string]string{}},
	}
}

// Load builds the final configuration: defaults, then the JSON file at
// path (if non-empty), then environment variables, then the override hook.
func Load(path string, overrides func(*Config)) (*Config, error) {
	cfg := Default()
	if path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("config: read %s: %w", path, err)
		}
		dec := json.NewDecoder(strings.NewReader(string(raw)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&cfg); err != nil {
			return nil, fmt.Errorf("config: parse %s: %w", path, err)
		}
	}
	applyEnv(&cfg)
	if overrides != nil {
		overrides(&cfg)
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func applyEnv(c *Config) {
	envStr("SXH_DATA_DIR", &c.DataDir)
	envDur("SXH_SHUTDOWN_TIMEOUT", &c.ShutdownTimeout)
	envStr("SXH_DB_PATH", &c.Database.Path)
	envDur("SXH_DB_BUSY_TIMEOUT", &c.Database.BusyTimeout)
	envInt("SXH_DB_MAX_CONNS", &c.Database.MaxConns)
	envStr("SXH_SOCKET_PATH", &c.Socket.Path)
	envBool("SXH_HTTP_ENABLED", &c.HTTP.Enabled)
	envStr("SXH_HTTP_LISTEN", &c.HTTP.Listen)
	envInt("SXH_MAILBOX_CAPACITY", &c.Actor.MailboxCapacity)
	envStr("SXH_MAILBOX_POLICY", &c.Actor.MailboxPolicy)
	envInt("SXH_SUPERVISION_MAX_RESTARTS", &c.Actor.Supervision.MaxRestarts)
	envInt("SXH_WORKERS_EMBEDDED", &c.Workers.Embedded)
	envDur("SXH_LEASE_TTL", &c.Workers.LeaseTTL)
	envDur("SXH_HEARTBEAT_INTERVAL", &c.Workers.HeartbeatInterval)
	envDur("SXH_APPROVAL_WAIT_TIMEOUT", &c.Workers.ApprovalWaitTimeout)
	envInt("SXH_MAX_TURN_ITERATIONS", &c.Workers.MaxTurnIterations)
	envStr("SXH_PROVIDER_DEFAULT", &c.Providers.Default)
	envDur("SXH_SHELL_TIMEOUT", &c.Tools.ShellTimeout)
	envInt("SXH_MAX_OUTPUT_BYTES", &c.Tools.MaxOutputBytes)
	envStr("SXH_DEFAULT_EFFECT", &c.Permissions.DefaultEffect)
	envStr("SXH_ARTIFACTS_DIR", &c.Artifacts.Dir)
	envStr("SXH_LOG_LEVEL", &c.Log.Level)
	envStr("SXH_LOG_FORMAT", &c.Log.Format)
	if v, ok := os.LookupEnv("SXH_AUTH_TOKEN"); ok && v != "" {
		if c.Auth.Tokens == nil {
			c.Auth.Tokens = map[string]string{}
		}
		c.Auth.Tokens[v] = "admin"
	}
	// Single-provider env overrides target the default provider entry.
	applyProviderEnv(c)
}

func applyProviderEnv(c *Config) {
	name := c.Providers.Default
	if name == "" {
		return
	}
	if c.Providers.Registry == nil {
		c.Providers.Registry = map[string]ProviderConfig{}
	}
	p := c.Providers.Registry[name]
	if v, ok := os.LookupEnv("SXH_PROVIDER_TYPE"); ok && v != "" {
		p.Type = v
	}
	if v, ok := os.LookupEnv("SXH_PROVIDER_MODEL"); ok && v != "" {
		p.Model = v
	}
	if v, ok := os.LookupEnv("SXH_PROVIDER_BASE_URL"); ok && v != "" {
		p.BaseURL = v
	}
	if v, ok := os.LookupEnv("SXH_PROVIDER_API_KEY_ENV"); ok && v != "" {
		p.APIKeyEnv = v
	}
	c.Providers.Registry[name] = p
}

func envStr(name string, dst *string) {
	if v, ok := os.LookupEnv(name); ok && v != "" {
		*dst = v
	}
}

func envInt(name string, dst *int) {
	if v, ok := os.LookupEnv(name); ok {
		if n, err := strconv.Atoi(v); err == nil {
			*dst = n
		}
	}
}

func envDur(name string, dst *Duration) {
	if v, ok := os.LookupEnv(name); ok && v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			*dst = Duration(d)
		}
	}
}

func envBool(name string, dst *bool) {
	if v, ok := os.LookupEnv(name); ok && v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			*dst = b
		}
	}
}

var validPolicies = map[string]bool{"block": true, "fail": true, "drop": true}
var validEffects = map[string]bool{"allow": true, "deny": true, "ask": true}
var validLevels = map[string]bool{"debug": true, "info": true, "": true, "warn": true, "warning": true, "error": true}

// Validate checks the configuration for internal consistency before the
// runtime starts. It returns the first problem found.
func (c *Config) Validate() error {
	if strings.TrimSpace(c.DataDir) == "" {
		return fmt.Errorf("config: data_dir is required")
	}
	if strings.TrimSpace(c.Database.Path) == "" {
		return fmt.Errorf("config: database.path is required")
	}
	if c.Database.BusyTimeout.D() <= 0 || c.Database.MaxConns <= 0 {
		return fmt.Errorf("config: database busy_timeout and max_conns must be positive")
	}
	if strings.TrimSpace(c.Socket.Path) == "" {
		return fmt.Errorf("config: socket.path is required")
	}
	if c.HTTP.Enabled && strings.TrimSpace(c.HTTP.Listen) == "" {
		return fmt.Errorf("config: http.listen is required when http is enabled")
	}
	if c.Actor.MailboxCapacity <= 0 {
		return fmt.Errorf("config: actor.mailbox_capacity must be positive")
	}
	if !validPolicies[c.Actor.MailboxPolicy] {
		return fmt.Errorf("config: actor.mailbox_policy must be block|fail|drop")
	}
	if err := validateSupervision(c.Actor.Supervision); err != nil {
		return err
	}
	if c.Workers.Embedded <= 0 {
		return fmt.Errorf("config: workers.embedded must be positive")
	}
	if c.Workers.LeaseTTL.D() <= 0 || c.Workers.HeartbeatInterval.D() <= 0 {
		return fmt.Errorf("config: workers lease_ttl and heartbeat_interval must be positive")
	}
	if c.Workers.ApprovalWaitTimeout.D() <= 0 || c.Workers.MaxTurnIterations <= 0 {
		return fmt.Errorf("config: workers approval_wait_timeout and max_turn_iterations must be positive")
	}
	if c.Providers.Default == "" || len(c.Providers.Registry) == 0 {
		return fmt.Errorf("config: providers.default and at least one provider are required")
	}
	if _, ok := c.Providers.Registry[c.Providers.Default]; !ok {
		return fmt.Errorf("config: default provider %q is not defined", c.Providers.Default)
	}
	seen := map[string]bool{}
	for name, p := range c.Providers.Registry {
		switch p.Type {
		case "fake", "openai", "anthropic":
		default:
			return fmt.Errorf("config: provider %q has unsupported type %q", name, p.Type)
		}
		if p.Model == "" {
			return fmt.Errorf("config: provider %q requires a model", name)
		}
		if (p.Type == "openai" || p.Type == "anthropic") && p.APIKeyEnv == "" {
			return fmt.Errorf("config: provider %q of type %s requires api_key_env", name, p.Type)
		}
		seen[p.Type] = true
	}
	if !seen["fake"] {
		return fmt.Errorf("config: the deterministic fake provider must remain configured")
	}
	if c.Tools.ShellTimeout.D() <= 0 || c.Tools.MaxOutputBytes <= 0 {
		return fmt.Errorf("config: tools.shell_timeout and max_output_bytes must be positive")
	}
	if !validEffects[c.Permissions.DefaultEffect] {
		return fmt.Errorf("config: permissions.default_effect must be allow|deny|ask")
	}
	for i, r := range c.Permissions.Rules {
		if len(r.Tools) == 0 {
			return fmt.Errorf("config: permissions rule %d lists no tools", i)
		}
		if !validEffects[r.Effect] {
			return fmt.Errorf("config: permissions rule %d has invalid effect %q", i, r.Effect)
		}
	}
	if strings.TrimSpace(c.Artifacts.Dir) == "" || c.Artifacts.MaxBytes <= 0 {
		return fmt.Errorf("config: artifacts.dir and max_bytes are required")
	}
	if !validLevels[strings.ToLower(strings.TrimSpace(c.Log.Level))] {
		return fmt.Errorf("config: log.level must be debug|info|warn|error")
	}
	switch strings.ToLower(c.Log.Format) {
	case "json", "text", "":
	default:
		return fmt.Errorf("config: log.format must be json|text")
	}
	for tok, role := range c.Auth.Tokens {
		switch role {
		case "observer", "controller", "approver", "admin":
		default:
			return fmt.Errorf("config: auth token %q has unknown role %q", redactToken(tok), role)
		}
	}
	if c.ShutdownTimeout.D() <= 0 {
		return fmt.Errorf("config: shutdown_timeout must be positive")
	}
	return nil
}

func validateSupervision(s SupervisionPolicy) error {
	if s.MaxRestarts < 0 {
		return fmt.Errorf("config: supervision.max_restarts must be >= 0")
	}
	if s.RestartWindow.D() <= 0 || s.BackoffInitial.D() <= 0 || s.BackoffMax.D() <= 0 {
		return fmt.Errorf("config: supervision windows and backoff must be positive")
	}
	return nil
}

// RedactToken renders a token safely for logs and errors.
func RedactToken(tok string) string { return redactToken(tok) }

func redactToken(tok string) string {
	if len(tok) <= 4 {
		return "****"
	}
	return tok[:2] + "****" + tok[len(tok)-2:]
}
