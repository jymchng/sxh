package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// hubfollow: a crashed turn waits 10 s before it is resumed, as Claude
// Code 2.1.351 respawns a worker after 10 s (`kt`).
func TestDefaultRespawnDelay(t *testing.T) {
	if d := Default().Workers.RespawnDelay.D(); d != 10*time.Second {
		t.Fatalf("respawn delay %v", d)
	}
	c := Default()
	c.Workers.RespawnDelay = Duration(-time.Second)
	if c.Validate() == nil {
		t.Fatal("a negative respawn delay is accepted")
	}
}

func TestDefaultIsValid(t *testing.T) {
	cfg := Default()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default config must validate: %v", err)
	}
	if cfg.Actor.MailboxCapacity <= 0 || cfg.Workers.Embedded <= 0 {
		t.Fatal("expected positive defaults")
	}
	if cfg.Providers.Default != "fake" {
		t.Fatalf("default provider = %q, want fake", cfg.Providers.Default)
	}
}

func TestValidateRejectsBadValues(t *testing.T) {
	base := Default()
	cases := map[string]func(*Config){
		"mailbox capacity": func(c *Config) { c.Actor.MailboxCapacity = 0 },
		"mailbox policy":   func(c *Config) { c.Actor.MailboxPolicy = "explode" },
		"embedded workers": func(c *Config) { c.Workers.Embedded = 0 },
		"lease ttl":        func(c *Config) { c.Workers.LeaseTTL = 0 },
		"http listen":      func(c *Config) { c.HTTP.Enabled = true; c.HTTP.Listen = "" },
		"db path":          func(c *Config) { c.Database.Path = "" },
		"db maxconns":      func(c *Config) { c.Database.MaxConns = -1 },
		"socket path":      func(c *Config) { c.Socket.Path = " " },
		"data dir":         func(c *Config) { c.DataDir = "" },
		"provider default": func(c *Config) { c.Providers.Default = "missing" },
		"provider type": func(c *Config) {
			p := c.Providers.Registry["fake"]
			p.Type = "sorcery"
			c.Providers.Registry["fake"] = p
		},
		"provider model":    func(c *Config) { p := c.Providers.Registry["fake"]; p.Model = ""; c.Providers.Registry["fake"] = p },
		"shell timeout":     func(c *Config) { c.Tools.ShellTimeout = 0 },
		"default effect":    func(c *Config) { c.Permissions.DefaultEffect = "maybe" },
		"rule effect":       func(c *Config) { c.Permissions.Rules = []RuleConfig{{Tools: []string{"x"}, Effect: "perhaps"}} },
		"rule empty tools":  func(c *Config) { c.Permissions.Rules = []RuleConfig{{Effect: "allow"}} },
		"artifacts":         func(c *Config) { c.Artifacts.MaxBytes = 0 },
		"log level":         func(c *Config) { c.Log.Level = "loud" },
		"log format":        func(c *Config) { c.Log.Format = "yaml" },
		"auth role":         func(c *Config) { c.Auth.Tokens = map[string]string{"tok": "emperor"} },
		"shutdown timeout":  func(c *Config) { c.ShutdownTimeout = 0 },
		"supervision zero":  func(c *Config) { c.Actor.Supervision.BackoffInitial = 0 },
		"supervision minus": func(c *Config) { c.Actor.Supervision.MaxRestarts = -2 },
		"approval timeout":  func(c *Config) { c.Workers.ApprovalWaitTimeout = 0 },
	}
	for name, mutate := range cases {
		// Deep copy: registry/config maps are shared across cases by the
		// shallow struct copy, and map iteration order would otherwise
		// make cases interfere.
		cfg := base
		cfg.Providers.Registry = map[string]ProviderConfig{}
		for k, v := range base.Providers.Registry {
			cfg.Providers.Registry[k] = v
		}
		cfg.Auth.Tokens = map[string]string{}
		for k, v := range base.Auth.Tokens {
			cfg.Auth.Tokens[k] = v
		}
		mutate(&cfg)
		if err := cfg.Validate(); err == nil {
			t.Fatalf("%s: expected validation error", name)
		}
	}
}

func TestLoadFromJSON(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sxh.json")
	body := `{"daemon": {
	  "data_dir": "` + dir + `",
	  "database": {"path": "` + filepath.Join(dir, "db.sqlite") + `", "busy_timeout": "2s", "max_conns": 3},
	  "socket": {"path": "` + filepath.Join(dir, "s.sock") + `"},
	  "http": {"enabled": false},
	  "actor": {"mailbox_capacity": 16, "mailbox_policy": "fail",
	            "supervision": {"max_restarts": 1, "restart_window": "10s", "backoff_initial": "5ms", "backoff_max": "1s"}},
	  "workers": {"embedded": 2, "lease_ttl": "10s", "heartbeat_interval": "2s",
	              "approval_wait_timeout": "30s", "max_turn_iterations": 5},
	  "log": {"level": "debug", "format": "text"},
	  "shutdown_timeout": "5s"
	  },
	  "model": "fake/m",
	  "providers": {"fake": {"type": "fake", "timeout": "5s"}}
	}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path, nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Database.MaxConns != 3 || cfg.Database.BusyTimeout.D() != 2*time.Second {
		t.Fatalf("database config not applied: %+v", cfg.Database)
	}
	if cfg.Actor.MailboxCapacity != 16 || cfg.Actor.MailboxPolicy != "fail" {
		t.Fatalf("actor config not applied: %+v", cfg.Actor)
	}
	if cfg.HTTP.Enabled {
		t.Fatal("http should be disabled by file")
	}
	if cfg.Log.Level != "debug" {
		t.Fatalf("log level = %q", cfg.Log.Level)
	}
}

func TestLoadRejectsUnknownFields(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bad.json")
	// A config.json section (the format up to 0.1.27) and the "daemon"
	// section of a settings file are both checked key by key.
	for _, body := range []string{
		`{"http": {"totally_unknown": 1}}`,
		`{"data_dir": "/x", "totally_unknown": 1}`,
		`{"daemon": {"totally_unknown": 1}}`,
		`{"daemon": {"http": {"lisen": "127.0.0.1:1"}}}`,
		`{"providers": {"p": {"type": "fake", "nope": true}}}`,
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path, nil); err == nil {
			t.Fatalf("%s: expected error for unknown field", body)
		}
	}
	if _, err := Load(filepath.Join(dir, "missing.json"), nil); err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestEnvOverrides(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SXH_DATA_DIR", dir)
	t.Setenv("SXH_DB_PATH", filepath.Join(dir, "env.db"))
	t.Setenv("SXH_MAILBOX_CAPACITY", "8")
	t.Setenv("SXH_HTTP_ENABLED", "false")
	t.Setenv("SXH_LEASE_TTL", "7s")
	t.Setenv("SXH_LOG_LEVEL", "warn")
	t.Setenv("SXH_PROVIDER_MODEL", "env-model")
	t.Setenv("SXH_AUTH_TOKEN", "sekrit-token")
	t.Setenv("SXH_WORKERS_EMBEDDED", "3")
	t.Setenv("SXH_RESPAWN_DELAY", "2s")

	cfg, err := Load("", nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Database.Path != filepath.Join(dir, "env.db") {
		t.Fatalf("db path = %q", cfg.Database.Path)
	}
	if cfg.Actor.MailboxCapacity != 8 || cfg.HTTP.Enabled {
		t.Fatalf("env override not applied: %+v", cfg)
	}
	if cfg.Workers.LeaseTTL.D() != 7*time.Second || cfg.Workers.Embedded != 3 || cfg.Workers.RespawnDelay.D() != 2*time.Second {
		t.Fatalf("worker env overrides not applied: %+v", cfg.Workers)
	}
	if cfg.Log.Level != "warn" {
		t.Fatalf("log level = %q", cfg.Log.Level)
	}
	if cfg.Providers.Registry["fake"].Model != "env-model" {
		t.Fatalf("provider env override failed: %+v", cfg.Providers.Registry)
	}
	if cfg.Auth.Tokens["sekrit-token"] != "admin" {
		t.Fatalf("auth token not registered: %+v", cfg.Auth.Tokens)
	}
}

func TestOverridesHookRunsLast(t *testing.T) {
	t.Setenv("SXH_MAILBOX_CAPACITY", "99")
	cfg, err := Load("", func(c *Config) { c.Actor.MailboxCapacity = 3 })
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Actor.MailboxCapacity != 3 {
		t.Fatalf("override hook should win, got %d", cfg.Actor.MailboxCapacity)
	}
}

func TestDurationMarshal(t *testing.T) {
	b, err := Duration(90 * time.Second).MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != `"1m30s"` {
		t.Fatalf("marshal = %s", b)
	}
	var d Duration
	if err := d.UnmarshalJSON([]byte(`"250ms"`)); err != nil || d.D() != 250*time.Millisecond {
		t.Fatalf("unmarshal string: %v %v", d, err)
	}
	if err := d.UnmarshalJSON([]byte(`5000`)); err != nil || d.D() != 5*time.Microsecond {
		t.Fatalf("unmarshal numeric: %v %v", d, err)
	}
	if err := d.UnmarshalJSON([]byte(`"bogus"`)); err == nil {
		t.Fatal("expected error for bogus duration")
	}
}

func TestRedactToken(t *testing.T) {
	if got := redactToken("abcdef1234"); got != "ab****34" {
		t.Fatalf("redact = %q", got)
	}
	if got := redactToken("ab"); got != "****" {
		t.Fatalf("redact short = %q", got)
	}
}
