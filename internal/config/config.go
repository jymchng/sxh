package config

import (
	"encoding/json"
	"fmt"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/envx"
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

	// Area sub-structs reserved for later workstreams. Each lives in its
	// own file (config/<area>.go) and validates itself through
	// RegisterValidator, so config.go does not need to change again.
	Hooks     Hooks     `json:"hooks"`
	MCP       MCP       `json:"mcp"`
	Agents    Agents    `json:"agents"`
	Workspace Workspace `json:"workspace"`
	Debug     Debug     `json:"debug"`
	// History configures compaction, context accounting, file snapshots
	// and tool-output tails (config/history.go).
	History History `json:"history"`

	Instructions Instructions `json:"instructions"`
	Memory       Memory       `json:"memory"`
	// Extensions configures the on-disk extension scopes (config/extensions.go).
	Extensions Extensions `json:"extensions"`
	// Background processes, monitors, schedules and goals (config/procs.go).
	Processes Processes `json:"processes"`
	Monitors  Monitors  `json:"monitors"`
	Schedules Schedules `json:"schedules"`
	Goals     Goals     `json:"goals"`

	// SocketDefault is set by Load when no socket path was configured
	// (file, SXH_SOCKET_PATH, override). Socket.Path then holds the legacy
	// path <data_dir>/sxh.sock until runtimedir.ForDaemon or ForClient
	// replaces it with the path in the runtime directory.
	SocketDefault bool `json:"-"`
	// Runtime describes the socket's directory (config/runtime.go).
	Runtime RuntimeInfo `json:"-"`
	// Sandbox confines the model's shell commands (config/sandbox.go).
	Sandbox Sandbox `json:"sandbox"`
	// Network configures outbound connections: proxy, TLS, model
	// request timeouts and retries (config/network.go).
	Network Network `json:"network"`
	// Web configures WebFetch and WebSearch (config/web.go).
	Web Web `json:"web"`
	// Worktree configures the worktrees EnterWorktree and isolated
	// subagents create (config/worktree.go).
	Worktree Worktree `json:"worktree"`
	// Remotes are the remote sxh daemons that run agents launched with
	// isolation "remote" (config/remotes.go).
	Remotes Remotes `json:"remotes"`

	// SystemSettings holds the per-session keys (permissions, env, ...)
	// of the daemon's own flag settings (sxh-daemon --settings): the
	// lowest layer of every session's settings (internal/settings,
	// ScopeSystem). Not part of the file format.
	SystemSettings json.RawMessage `json:"-"`
	// GatewaySignIn is the managed inferenceIdpOidc with its gateway
	// (gatewaysignin.go); nil when the managed settings set none.
	GatewaySignIn *GatewaySignIn `json:"-"`
	// APIKeyHelper is the top-level "apiKeyHelper" of the settings
	// (Claude Code's key): the helper of the default provider when that
	// provider names none of its own.
	APIKeyHelper string `json:"-"`
	// CustomHeadersHelper is the settings' top-level customHeadersHelper
	// (user, flag and managed settings): the header helper of the
	// default provider when that provider names none (headershelper.go).
	CustomHeadersHelper string `json:"-"`
	// ProcessWrapper is the settings' processWrapper (managed, flag and
	// user settings, in that order; processwrapper.go): the launcher
	// sxh-daemon puts in its environment at start unless
	// CLAUDE_CODE_PROCESS_WRAPPER is already set.
	ProcessWrapper string `json:"-"`
	// Sources lists the settings documents the configuration was built
	// from, lowest precedence first (LoadRuntime).
	Sources []SourceInfo `json:"-"`
	// SandboxRepairs lists the invalid values of the managed settings'
	// "sandbox" object that were read restrictively (sandboxrepair.go):
	// Path is "<file> (<key>)", Message what was done.
	SandboxRepairs []SandboxRepair `json:"-"`
	// AutoMode configures the classifier of the auto permission mode
	// (config/automode.go).
	AutoMode AutoMode `json:"auto_mode"`
}

// SourceInfo names one settings document of a loaded configuration.
type SourceInfo struct {
	Label string
	Path  string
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
	// NoSessionSockets turns the per-session sockets off (feature
	// session_sockets, docs/protocol/transport.md "Session sockets"):
	// every client then uses the control socket only.
	NoSessionSockets bool `json:"no_session_sockets,omitempty"`
}

// HTTP configures the HTTP + WebSocket transport.
//
// The transport is off by default: the Unix socket is the local
// transport. When enabled, every request must pass the Host, Origin and
// bearer-token checks described in docs/protocol/transport.md.
type HTTP struct {
	Enabled bool   `json:"enabled"`
	Listen  string `json:"listen"`
	// AllowedHosts lists extra Host header values ("name" or "name:port")
	// accepted besides loopback names and the listen address.
	AllowedHosts []string `json:"allowed_hosts,omitempty"`
	// AllowedOrigins lists the browser origins ("scheme://host[:port]",
	// exact match) that may call the transport. Empty: every request that
	// carries an Origin header is refused.
	AllowedOrigins []string `json:"allowed_origins,omitempty"`
	// InsecureNoAuth disables authentication on the transport. Only
	// accepted on a loopback listen address.
	InsecureNoAuth bool `json:"insecure_no_auth,omitempty"`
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
	MaxTurnIterations   uint64   `json:"max_turn_iterations"`
	// RespawnDelay is how long a turn that sxh-daemon lost in a crash
	// waits after the next start before it goes on (Claude Code 2.1.337
	// respawns a background worker that exited unexpectedly after 10 s,
	// `kt`); the agents view reads `exit -1; respawning` meanwhile. 0
	// resumes at once.
	RespawnDelay Duration `json:"respawn_delay"`
}

// Tools configures builtin tool execution limits.
type Tools struct {
	ShellTimeout   Duration `json:"shell_timeout"`
	MaxOutputBytes int      `json:"max_output_bytes"`
	ShellTools              // tools.shell*, see shell.go
	// AskUserQuestion configures AskUserQuestion (ask.go).
	AskUserQuestion AskUserQuestion `json:"ask_user_question"`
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

// Auth maps bearer tokens to client roles. Empty means local trust on
// the Unix socket; the HTTP transport then requires the generated token
// in <data_dir>/http.token (see HTTP).
type Auth struct {
	Tokens map[string]string `json:"tokens"` // token -> role: observer|controller|approver|admin
}

// Default returns the built-in default configuration.
func Default() Config {
	// The data directory is sxh's user directory (~/.sxh, or
	// $SXH_CONFIG_DIR): the daemon's stores sit beside the user's
	// settings, as Claude Code keeps everything under ~/.claude.
	dataDir := sxhhome.Dir()
	if dataDir == "" {
		dataDir = sxhhome.DirName
	}
	return Config{
		DataDir:         dataDir,
		ShutdownTimeout: Duration(20 * time.Second),
		Database:        Database{Path: filepath.Join(dataDir, "sxh.db"), BusyTimeout: Duration(5 * time.Second), MaxConns: 8},
		Socket:          Socket{Path: filepath.Join(dataDir, "sxh.sock")},
		HTTP:            HTTP{Enabled: false, Listen: "127.0.0.1:7600"},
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
			RespawnDelay:        Duration(10 * time.Second),
			MaxTurnIterations:   0, // no limit
		},
		Providers: Providers{
			Default: "fake",
			Registry: map[string]ProviderConfig{
				"fake": {Type: "fake", Model: "sxh-fake-1", Timeout: Duration(60 * time.Second)},
			},
		},
		Tools:       Tools{ShellTimeout: Duration(DefaultShellTimeout), MaxOutputBytes: 1 << 20},
		Permissions: Permissions{DefaultEffect: "allow", Rules: DefaultPermissionRules()},
		Workspace:   Workspace{RequireTrust: true}, // as Claude Code: no session in a folder nobody trusted
		Artifacts:   Artifacts{Dir: filepath.Join(dataDir, "artifacts"), MaxBytes: 64 << 20},
		Log:         Log{Level: "info", Format: "json"},
		// Claude Code 2.1.349 moves a command that waits by sleeping to the
		// background when a person writes (D349-45).
		Processes: Processes{MoveSleepingForMessage: true},
		Auth:      Auth{Tokens: map[string]string{}},
	}
}

// Load builds a configuration for programmatic use and tests: defaults
// (with the deterministic fake provider), then the settings file at path
// (if non-empty), then environment variables, then the override hook.
// The sxh binaries use LoadRuntime.
func Load(path string, overrides func(*Config)) (*Config, error) {
	cfg := Default()
	cfg.Socket.Path = "" // stays empty unless configured: see SocketDefault
	if path != "" {
		src, err := readSource(SourceFlag, path, true)
		if err != nil {
			return nil, err
		}
		if err := applySources(&cfg, []Source{*src}); err != nil {
			return nil, err
		}
	}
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

// DerivePaths re-derives the data-dir-relative paths (socket.path,
// database.path, artifacts.dir) from DataDir when DataDir differs from the
// built-in default and the path was left at its built-in default (B12):
// setting only data_dir / SXH_DATA_DIR moves everything under it, while
// explicitly configured paths are kept. Load calls it; programmatic
// configurations built from Default() may call it after changing DataDir.
func (c *Config) DerivePaths() {
	def := Default()
	if c.DataDir == "" || c.DataDir == def.DataDir {
		return
	}
	if c.Socket.Path == def.Socket.Path {
		c.Socket.Path = filepath.Join(c.DataDir, "sxh.sock")
	}
	if c.Database.Path == def.Database.Path {
		c.Database.Path = filepath.Join(c.DataDir, "sxh.db")
	}
	if c.Artifacts.Dir == def.Artifacts.Dir {
		c.Artifacts.Dir = filepath.Join(c.DataDir, "artifacts")
	}
}

func applyEnv(c *Config) {
	envStr("SXH_DATA_DIR", &c.DataDir)
	envStr("SXH_SUBAGENT_EFFORT", &c.Agents.SubagentEffort)
	envStr("SXH_SUBAGENT_MODEL", &c.Agents.SubagentModel)
	// CLAUDE_CODE_AUTO_MODE_MODEL pins the auto mode classifier's model
	// (an alias, a model id, or provider/model).
	envStr("SXH_AUTO_MODE_MODEL", &c.AutoMode.Model)
	envBool("SXH_SUBAGENT_MODEL_FORCE", &c.Agents.SubagentModelForce)
	envBool("SXH_SUBAGENT_NO_SMALL_MODELS", &c.Agents.SubagentNoSmallModels)
	envBool("SXH_DISABLE_BACKGROUND_TASKS", &c.Agents.DisableBackgroundTasks)
	envBool("SXH_DISABLE_EXPLORE_PLAN_AGENTS", &c.Agents.DisableExplorePlan)
	envBool("SXH_AGENT_SDK_DISABLE_BUILTIN_AGENTS", &c.Agents.DisableBuiltin)
	envBool("SXH_WEB_FETCH_AGENT", &c.Agents.WebFetchAgent)
	envBool("SXH_DISABLE_SUBAGENT_HANDBACK", &c.Agents.DisableSubagentHandback)
	// Fork mode is on unless the variable says false (Claude Code:
	// CLAUDE_CODE_FORK_SUBAGENT=0).
	envBool("SXH_EXPERIMENTAL_AGENT_TEAMS", &c.Agents.AgentTeams)
	forkOn := !c.Agents.DisableFork
	envBool("SXH_FORK_SUBAGENT", &forkOn)
	c.Agents.DisableFork = !forkOn
	if v, ok := envx.Lookup("SXH_FORK_SUBAGENT"); ok && v != "" && forkOn {
		c.Agents.ForkAsked = true
	}
	envCount("SXH_MAX_SUBAGENT_SPAWN_DEPTH", 8, &c.Agents.MaxDepth)
	envCount("SXH_MAX_CONCURRENT_SUBAGENTS", 256, &c.Agents.MaxParallel)
	envDur("SXH_SHUTDOWN_TIMEOUT", &c.ShutdownTimeout)
	envStr("SXH_DB_PATH", &c.Database.Path)
	envDur("SXH_DB_BUSY_TIMEOUT", &c.Database.BusyTimeout)
	envInt("SXH_DB_MAX_CONNS", &c.Database.MaxConns)
	envStr("SXH_SOCKET_PATH", &c.Socket.Path)
	envBool("SXH_NO_SESSION_SOCKETS", &c.Socket.NoSessionSockets)
	envBool("SXH_HTTP_ENABLED", &c.HTTP.Enabled)
	envStr("SXH_HTTP_LISTEN", &c.HTTP.Listen)
	applyHTTPEnv(c)
	envInt("SXH_MAILBOX_CAPACITY", &c.Actor.MailboxCapacity)
	envStr("SXH_MAILBOX_POLICY", &c.Actor.MailboxPolicy)
	envInt("SXH_SUPERVISION_MAX_RESTARTS", &c.Actor.Supervision.MaxRestarts)
	envInt("SXH_WORKERS_EMBEDDED", &c.Workers.Embedded)
	envDur("SXH_LEASE_TTL", &c.Workers.LeaseTTL)
	envDur("SXH_HEARTBEAT_INTERVAL", &c.Workers.HeartbeatInterval)
	envDur("SXH_APPROVAL_WAIT_TIMEOUT", &c.Workers.ApprovalWaitTimeout)
	envUint64("SXH_MAX_TURN_ITERATIONS", &c.Workers.MaxTurnIterations)
	envDur("SXH_RESPAWN_DELAY", &c.Workers.RespawnDelay)
	envStr("SXH_PROVIDER_DEFAULT", &c.Providers.Default)
	envDur("SXH_SHELL_TIMEOUT", &c.Tools.ShellTimeout)
	envInt("SXH_MAX_OUTPUT_BYTES", &c.Tools.MaxOutputBytes)
	applyShellEnv(c)
	applySandboxEnv(c)
	applyMCPEnv(c)
	envStr("SXH_DEFAULT_EFFECT", &c.Permissions.DefaultEffect)
	envBool("SXH_REQUIRE_TRUST", &c.Workspace.RequireTrust)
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
	applyAnthropicEnv(c)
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
	if v, ok := os.LookupEnv(CustomHeadersEnvOverride); ok && v != "" {
		p.CustomHeadersEnv = CustomHeadersEnvOverride
	}
	c.Providers.Registry[name] = p
}

// applyAnthropicEnv fills what an anthropic-type provider leaves unset
// from Claude Code's variables: ANTHROPIC_BASE_URL, ANTHROPIC_API_KEY
// (as api_key_env, so the key itself never enters the configuration)
// and ANTHROPIC_CUSTOM_HEADERS, each also read under its SXH_ name
// (SXH_ANTHROPIC_BASE_URL, ...; envx). Configured values win.
func applyAnthropicEnv(c *Config) {
	for name, p := range c.Providers.Registry {
		if p.Type != "anthropic" {
			continue
		}
		if p.BaseURL == "" {
			p.BaseURLEnv = "ANTHROPIC_BASE_URL"
			envStr("ANTHROPIC_BASE_URL", &p.BaseURL)
		}
		if p.APIKeyEnv == "" && !p.hasAuthHeader() {
			if v, ok := envx.Lookup("ANTHROPIC_API_KEY"); ok && v != "" {
				p.APIKeyEnv = "ANTHROPIC_API_KEY"
			}
		}
		if p.CustomHeadersEnv == "" {
			if v, ok := envx.Lookup("ANTHROPIC_CUSTOM_HEADERS"); ok && v != "" {
				p.CustomHeadersEnv = "ANTHROPIC_CUSTOM_HEADERS"
			}
		}
		c.Providers.Registry[name] = p
	}
}

func envStr(name string, dst *string) {
	if v, ok := envx.Lookup(name); ok && v != "" {
		*dst = v
	}
}

func envInt(name string, dst *int) {
	if v, ok := envx.Lookup(name); ok {
		if n, err := strconv.Atoi(v); err == nil {
			*dst = n
		}
	}
}

// envCount reads a count as Claude Code's digits-only integer variables
// do (at least 1, digits only, anything else ignored), capped at max (the
// validator's bound).
func envCount(name string, max int, dst *int) {
	v, ok := envx.Lookup(name)
	if !ok || v == "" || strings.Trim(v, "0123456789") != "" {
		return
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return
	}
	*dst = min(n, max)
}

// envUint64 reads an unsigned limit (0 = none, at most 18446744073709551615).
func envUint64(name string, dst *uint64) {
	if v, ok := envx.Lookup(name); ok {
		if n, err := strconv.ParseUint(strings.TrimSpace(v), 10, 64); err == nil {
			*dst = n
		}
	}
}

func envDur(name string, dst *Duration) {
	if v, ok := envx.Lookup(name); ok && v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			*dst = Duration(d)
		}
	}
}

func envBool(name string, dst *bool) {
	if v, ok := envx.Lookup(name); ok && v != "" {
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
	if err := validateHTTP(c); err != nil {
		return err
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
	if c.Workers.ApprovalWaitTimeout.D() <= 0 {
		return fmt.Errorf("config: workers approval_wait_timeout must be positive")
	}
	if c.Workers.RespawnDelay.D() < 0 {
		return fmt.Errorf("config: workers respawn_delay must not be negative")
	}
	// Providers and permissions run first (historical error order); the
	// remaining area validators run after the core checks below.
	if err := validateProviders(c); err != nil {
		return err
	}
	if c.Tools.ShellTimeout.D() <= 0 || c.Tools.MaxOutputBytes <= 0 {
		return fmt.Errorf("config: tools.shell_timeout and max_output_bytes must be positive")
	}
	if err := validatePermissions(c); err != nil {
		return err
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
	return runValidators(c)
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
