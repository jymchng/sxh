package config

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/sxhhome"
)

// isolate gives the test a private sxh directory and a clean
// environment, and returns the directory.
func isolate(t *testing.T) string {
	t.Helper()
	xdg := cleanEnv(t)
	for _, k := range []string{"SXH_SETTINGS_MANAGED_FILE", "SXH_DAEMON_SETTINGS"} {
		t.Setenv(k, "")
	}
	return filepath.Join(xdg, "sxh")
}

func TestSettingsFileProviders(t *testing.T) {
	dir := isolate(t)
	writeFile(t, filepath.Join(dir, "settings.json"), `{
	  "model": "work/terra",
	  "providers": {
	    "home": {"type": "anthropic", "apiKeyHelper": "print-key home", "discoverModels": true},
	    "work": {
	      "type": "openai",
	      "baseUrl": "https://llm.example.com/v1",
	      "apiKeyEnv": "WORK_LLM_KEY",
	      "discoverModels": true,
	      "allowedModels": ["gpt-6-*"],
	      "models": ["gpt-6-luna", {"id": "gpt-6-terra", "aliases": ["terra"], "contextWindow": 400000}]
	    }
	  },
	  "daemon": {
	    "http": {"enabled": true, "listen": "127.0.0.1:7712", "allowedHosts": ["box.example"]},
	    "workers": {"leaseTtl": "45s"},
	    "tools": {"shell_timeout": "3m"}
	  },
	  "sandbox": {"enabled": true, "autoAllowBashIfSandboxed": true, "network": {"allowedDomains": ["example.com"]}},
	  "permissions": {"allow": ["Bash(ls:*)"]}
	}`)
	cfg, err := LoadRuntime("", nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Providers.Default != "work" {
		t.Fatalf("default provider = %q, want work", cfg.Providers.Default)
	}
	work := cfg.Providers.Registry["work"]
	if work.Model != "terra" || work.BaseURL != "https://llm.example.com/v1" || work.APIKeyEnv != "WORK_LLM_KEY" || !work.DiscoverModels {
		t.Fatalf("work = %+v", work)
	}
	if len(work.Models) != 2 || work.Models[0].ID != "gpt-6-luna" || work.Models[1].ContextWindow != 400000 || work.Models[1].Aliases[0] != "terra" {
		t.Fatalf("work models = %+v", work.Models)
	}
	if work.Timeout.D() != 10*time.Minute {
		t.Fatalf("default timeout = %v", work.Timeout.D())
	}
	if !work.ModelAllowed("gpt-6-sol") || work.ModelAllowed("o9") {
		t.Fatal("allowedModels patterns")
	}
	home := cfg.Providers.Registry["home"]
	if home.APIKeyHelper != "print-key home" || home.Model != "" || !home.DiscoverModels {
		t.Fatalf("home = %+v", home)
	}
	if !cfg.HTTP.Enabled || cfg.HTTP.Listen != "127.0.0.1:7712" || len(cfg.HTTP.AllowedHosts) != 1 {
		t.Fatalf("http = %+v", cfg.HTTP)
	}
	if cfg.Workers.LeaseTTL.D() != 45*time.Second || cfg.Tools.ShellTimeout.D() != 3*time.Minute {
		t.Fatalf("camelCase and snake_case daemon keys: lease=%v shell=%v", cfg.Workers.LeaseTTL.D(), cfg.Tools.ShellTimeout.D())
	}
	if !cfg.Sandbox.Enabled || !cfg.Sandbox.AutoAllow || cfg.Sandbox.Network.AllowedDomains[0] != "example.com" {
		t.Fatalf("sandbox = %+v", cfg.Sandbox)
	}
	// Per-session keys of the user file are read per session, not here.
	if len(cfg.SystemSettings) != 0 {
		t.Fatalf("system settings from the user file: %s", cfg.SystemSettings)
	}
	if len(cfg.Sources) != 1 || cfg.Sources[0].Label != SourceUser || cfg.Sources[0].Path != filepath.Join(dir, "settings.json") {
		t.Fatalf("sources = %+v", cfg.Sources)
	}
}

func TestSettingsDefaultModel(t *testing.T) {
	providers := `"providers": {
	  "a": {"type": "openai", "apiKeyEnv": "K", "model": "a-1", "models": ["a-1", {"id": "a-2", "aliases": ["two"]}]},
	  "b": {"type": "openai", "apiKeyEnv": "K", "models": ["b-1", {"id": "b-2", "aliases": ["bee"]}]},
	  "c": {"type": "anthropic", "apiKeyEnv": "K", "discoverModels": true}
	}`
	for _, tc := range []struct{ model, provider, want string }{
		{"", "a", "a-1"},      // the first provider of the file
		{"b/b-2", "b", "b-2"}, // provider/model
		{"b/", "b", "b-1"},    // provider/: its own default
		{"bee", "b", "bee"},   // an alias: the provider that lists it
		{"a-2", "a", "a-2"},   // a model id
		{"c/claude-x", "c", "claude-x"},
		{"vendor/route", "a", "vendor/route"}, // "/" in a gateway id, no such provider
	} {
		dir := isolate(t)
		model := ""
		if tc.model != "" {
			model = `"model": "` + tc.model + `", `
		}
		writeFile(t, filepath.Join(dir, "settings.json"), `{`+model+providers+`}`)
		cfg, err := LoadRuntime("", nil)
		if err != nil {
			t.Fatalf("%q: %v", tc.model, err)
		}
		if got := cfg.Providers.Default; got != tc.provider {
			t.Errorf("model %q: default provider = %q, want %q", tc.model, got, tc.provider)
		}
		if got := cfg.Providers.Registry[cfg.Providers.Default].Model; got != tc.want {
			t.Errorf("model %q: default model = %q, want %q", tc.model, got, tc.want)
		}
	}
}

func TestSettingsPrecedenceAndMerge(t *testing.T) {
	dir := isolate(t)
	writeFile(t, filepath.Join(dir, "settings.json"), `{
	  "model": "one/m1",
	  "providers": {"one": {"type": "openai", "apiKeyEnv": "K1", "baseUrl": "https://one.example/v1", "models": ["m1"]}},
	  "daemon": {"log": {"level": "debug"}, "http": {"allowedHosts": ["user.example"], "listen": "127.0.0.1:1"}}
	}`)
	flag := filepath.Join(t.TempDir(), "flag.json")
	writeFile(t, flag, `{
	  "providers": {
	    "one": {"baseUrl": "https://flag.example/v1", "models": ["m2"]},
	    "two": {"type": "fake"}
	  },
	  "daemon": {"http": {"allowedHosts": ["flag.example"], "listen": "127.0.0.1:2"}},
	  "permissions": {"allow": ["Read"], "defaultMode": "plan"},
	  "env": {"FOO": "1"}
	}`)
	managed := filepath.Join(t.TempDir(), "managed-settings.json")
	writeFile(t, managed, `{"model": "two/", "daemon": {"http": {"allowedHosts": ["managed.example", "user.example"]}}}`)
	writeFile(t, filepath.Join(filepath.Dir(managed), "managed-settings.d", "10-log.json"), `{"daemon": {"log": {"level": "warn"}}}`)
	t.Setenv(EnvManagedFile, managed)

	cfg, err := LoadRuntime(flag, nil)
	if err != nil {
		t.Fatal(err)
	}
	one := cfg.Providers.Registry["one"]
	// Objects merge key by key, scalars of the higher source win, lists
	// are concatenated without repeats.
	if one.Type != "openai" || one.APIKeyEnv != "K1" || one.BaseURL != "https://flag.example/v1" {
		t.Fatalf("provider merged across sources: %+v", one)
	}
	if len(one.Models) != 2 || one.Models[0].ID != "m1" || one.Models[1].ID != "m2" {
		t.Fatalf("models concatenated: %+v", one.Models)
	}
	if got := strings.Join(cfg.HTTP.AllowedHosts, ","); got != "user.example,flag.example,managed.example" {
		t.Fatalf("allowedHosts = %s", got)
	}
	if cfg.HTTP.Listen != "127.0.0.1:2" {
		t.Fatalf("listen = %s", cfg.HTTP.Listen)
	}
	// Managed wins: the default model and the log level of the drop-in.
	if cfg.Providers.Default != "two" || cfg.Log.Level != "warn" {
		t.Fatalf("managed: default=%q log=%q", cfg.Providers.Default, cfg.Log.Level)
	}
	// The flag settings' per-session keys: defaultMode configures the
	// daemon, the rest is the system layer of the sessions' settings.
	if cfg.Permissions.DefaultMode != "plan" {
		t.Fatalf("defaultMode = %q", cfg.Permissions.DefaultMode)
	}
	var sys map[string]json.RawMessage
	if err := json.Unmarshal(cfg.SystemSettings, &sys); err != nil || len(sys) != 2 || string(sys["env"]) != `{"FOO": "1"}` && string(sys["env"]) != `{"FOO":"1"}` {
		t.Fatalf("system settings = %s (%v)", cfg.SystemSettings, err)
	}
	if strings.Contains(string(sys["permissions"]), "defaultMode") || !strings.Contains(string(sys["permissions"]), "Read") {
		t.Fatalf("system permissions = %s", sys["permissions"])
	}
	// Environment and command-line overrides beat every file.
	t.Setenv("SXH_LOG_LEVEL", "error")
	cfg, err = LoadRuntime(flag, func(c *Config) { c.HTTP.Listen = "127.0.0.1:9" })
	if err != nil || cfg.Log.Level != "error" || cfg.HTTP.Listen != "127.0.0.1:9" {
		t.Fatalf("env and flags: %v log=%q listen=%q", err, cfg.Log.Level, cfg.HTTP.Listen)
	}
	// An inline JSON object is flag settings too.
	t.Setenv("SXH_LOG_LEVEL", "")
	t.Setenv(EnvManagedFile, "")
	cfg, err = LoadRuntime(`{"daemon": {"log": {"level": "info"}}}`, nil)
	if err != nil || cfg.Log.Level != "info" {
		t.Fatalf("inline settings: %v %q", err, cfg.Log.Level)
	}
}

func TestSettingsErrorsNameFileAndKey(t *testing.T) {
	for body, want := range map[string]string{
		`{"daemon": {"http": {"lisen": "x"}}}`:                        `daemon.http.lisen: unknown key (did you mean "listen"?)`,
		`{"daemon": {"providers": {}}}`:                               `daemon.providers: "providers" is a top-level key`,
		`{"providers": {"p": {"model": "m"}}}`:                        `providers.p: type is required`,
		`{"providers": {"a/b": {"type": "fake"}}}`:                    `providers.a/b: a provider name`,
		`{"providers": {"p": {"type": "fake", "baseURL": "x"}}}`:      `providers.p.baseURL: unknown key (did you mean "baseUrl"?)`,
		`{"sandbox": {"enabled": "yes"}}`:                             `sandbox`,
		`{"daemon": {"workers": {"leaseTtl": "soon"}}}`:               `invalid duration`,
		"{\n  \"daemon\": {,}\n}":                                     `line 2, column 1`,
		`{"daemon": {"http": {"listen": "a", "listen ": "b"}}}`:       `unknown key`,
		`{"daemon": {"hooks": {}}}`:                                   `daemon.hooks: "hooks" is a top-level key`,
		`{"daemon": {"dataDir": "/x", "data_dir": "/y"}}`:             `set twice`,
		`{"providers": {"p": {"type": "fake", "apiKeyHelper": "x"}}}`: `apiKeyHelper needs an openai or anthropic provider`,
	} {
		dir := isolate(t)
		path := filepath.Join(dir, "settings.json")
		writeFile(t, path, body)
		_, err := LoadRuntime("", nil)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s:\n  err  = %v\n  want %q", body, err, want)
			continue
		}
		if !strings.Contains(err.Error(), "config:") {
			t.Errorf("%s: error lacks the config: prefix: %v", body, err)
		}
	}
}

// config.json is not read and not converted: a settings file that still
// carries one of its sections is refused, with the new place of the key.
func TestFormerConfigKeysRefused(t *testing.T) {
	for body, want := range map[string]string{
		`{"http": {"enabled": true}}`:                          `http: this is a key of config.json, which sxh no longer reads; in a settings file it is daemon.http`,
		`{"data_dir": "/x"}`:                                   `daemon.dataDir`,
		`{"providers": {"default": "a", "registry": {}}}`:      `config.json`,
		`{"providers": {"registry": {"a": {"type": "fake"}}}}`: `providers.registry: this is a key of config.json`,
		`{"permissions": {"allow_bypass": true}}`:              `daemon.permissions.allowBypass`,
		`{"permissions": {"default_mode": "plan"}}`:            `permissions.defaultMode`,
		`{"sandbox": {"auto_allow": true}}`:                    `sandbox.autoAllowBashIfSandboxed`,
		`{"mcp": {"servers": {}}}`:                             `mcpServers in ~/.sxh.json`,
		`{"artifacts": {"max_bytes": 5}}`:                      `daemon.artifacts.maxBytes`,
	} {
		dir := isolate(t)
		writeFile(t, filepath.Join(dir, "settings.json"), body)
		_, err := LoadRuntime("", nil)
		if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "Coming from config.json") {
			t.Errorf("%s:\n  err  = %v\n  want %q", body, err, want)
		}
	}
	// Providers may be called "default" or "registry".
	dir := isolate(t)
	writeFile(t, filepath.Join(dir, "settings.json"), `{"providers": {"default": {"type": "fake"}, "registry": {"type": "fake"}}}`)
	if cfg, err := LoadRuntime("", nil); err != nil || len(cfg.Providers.Registry) != 2 {
		t.Fatalf("providers named default and registry: %v", err)
	}
	// artifacts is also a settings key (the Artifact tool's publishDir
	// and baseUrl): it does not stop the daemon.
	dir = isolate(t)
	writeFile(t, filepath.Join(dir, "settings.json"), `{"artifacts": {"publishDir": "/srv/www", "baseUrl": "https://example.test/a"}}`)
	if _, err := LoadRuntime("", nil); err != nil {
		t.Fatalf("settings artifacts key refused: %v", err)
	}
	// A config.json left in the directory is not read; a note says so.
	dir = isolate(t)
	writeFile(t, filepath.Join(dir, "config.json"), `{"providers": {"default": "fake"}}`)
	cfg, err := LoadRuntime("", nil)
	if err != nil || !cfg.Unconfigured() {
		t.Fatalf("config.json was read: %v %+v", err, cfg.Providers)
	}
	if note := FormerConfigNote(); !strings.Contains(note, "config.json is not read any more") || !strings.Contains(note, "settings.json") {
		t.Fatalf("note = %q", note)
	}
	// $SXH_CONFIG fails loudly instead of being ignored.
	t.Setenv("SXH_CONFIG", filepath.Join(dir, "config.json"))
	if _, err := LoadRuntime("", nil); err == nil || !strings.Contains(err.Error(), "SXH_DAEMON_SETTINGS") {
		t.Fatalf("SXH_CONFIG: err = %v", err)
	}
}

// The user's MCP servers are the mcpServers of the global state file.
func TestGlobalFileMCPServers(t *testing.T) {
	dir := isolate(t)
	writeFile(t, filepath.Join(dir, sxhhome.GlobalName), `{"numStartups": 3, "mcpServers": {
	  "docs": {"type": "http", "url": "https://mcp.example.com/mcp", "headers": {"X-Team": "a"}},
	  "local": {"command": "srv", "args": ["--stdio"], "env": {"SRV_MODE": "x"}}
	}}`)
	writeFile(t, filepath.Join(dir, "settings.json"), `{"daemon": {"mcp": {"startupTimeout": "20s"}}}`)
	cfg, err := LoadRuntime("", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.MCP.Servers) != 2 || cfg.MCP.Servers["docs"].URL != "https://mcp.example.com/mcp" || cfg.MCP.Servers["docs"].Headers["X-Team"] != "a" ||
		cfg.MCP.Servers["local"].Env["SRV_MODE"] != "x" || cfg.MCP.StartupTimeout.D() != 20*time.Second {
		t.Fatalf("mcp = %+v", cfg.MCP)
	}
	writeFile(t, filepath.Join(dir, sxhhome.GlobalName), `{"mcpServers": {"bad": {"command": 3}}}`)
	if _, err := LoadRuntime("", nil); err == nil || !strings.Contains(err.Error(), sxhhome.GlobalName) {
		t.Fatalf("invalid mcpServers: err = %v", err)
	}
}

func TestCamelKey(t *testing.T) {
	for in, want := range map[string]string{
		"base_url": "baseUrl", "api_key_env": "apiKeyEnv", "lease_ttl": "leaseTtl", "ws_allow_private": "wsAllowPrivate",
		"listen": "listen", "statusMessage": "statusMessage", "PreToolUse": "PreToolUse", "input_per_mtok": "inputPerMtok",
	} {
		if got := CamelKey(in); got != want {
			t.Errorf("CamelKey(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMergeJSON(t *testing.T) {
	for _, tc := range []struct{ low, high, want string }{
		{`{"a":1,"b":{"x":1,"y":[1,2]}}`, `{"b":{"y":[2,3],"z":true},"c":"s"}`, `{"a":1,"b":{"x":1,"y":[1,2,3],"z":true},"c":"s"}`},
		{`{"a":[{"k":1}]}`, `{"a":[{"k": 1},{"k":2}]}`, `{"a":[{"k":1},{"k":2}]}`},
		{`{"a":{"x":1}}`, `{"a":"scalar"}`, `{"a":"scalar"}`},
		{``, `{"a":1}`, `{"a":1}`},
		{`{"a":1}`, ``, `{"a":1}`},
	} {
		if got := compactJSON(MergeJSON(json.RawMessage(tc.low), json.RawMessage(tc.high))); got != tc.want {
			t.Errorf("MergeJSON(%s, %s) = %s, want %s", tc.low, tc.high, got, tc.want)
		}
	}
}

// TestSandboxSettingsTakeClaudeCodeKeys (CONF-03): every key of Claude
// Code's sandbox schema is accepted; the ones sxh has a function for
// are applied, a misspelt one is still an error.
func TestSandboxSettingsTakeClaudeCodeKeys(t *testing.T) {
	cfg := Default()
	doc := `{"sandbox": {
	  "enabled": true, "failIfUnavailable": true, "autoAllowBashIfSandboxed": false,
	  "allowUnsandboxedCommands": false, "excludedCommands": ["docker"],
	  "enableWeakerNestedSandbox": true, "ripgrep": {"command": "rg"}, "socatPath": "/usr/bin/socat", "allowNewRepositories": true,
	  "credentials": {"envVars": []}, "ignoreViolations": {"*": ["/tmp"]},
	  "network": {"allowedDomains": ["example.com"], "deniedDomains": ["bad.example.com"],
	              "allowLocalBinding": true, "httpProxyPort": 8080, "tlsTerminate": {"caCertPath": "/x"}},
	  "filesystem": {"allowWrite": ["/tmp/out"], "denyRead": ["~/.ssh"], "disabled": false}
	}}`
	if err := applyDocument(&cfg, []byte(doc), false); err != nil {
		t.Fatal(err)
	}
	sb := cfg.Sandbox
	if !sb.Enabled || !sb.FailIfUnavailable || sb.AutoAllow || sb.AllowUnsandboxedCommands == nil || *sb.AllowUnsandboxedCommands ||
		len(sb.ExcludedCommands) != 1 || len(sb.Network.AllowedDomains) != 1 || len(sb.Network.DeniedDomains) != 1 ||
		len(sb.Filesystem.AllowWrite) != 1 {
		t.Fatalf("sandbox = %+v", sb)
	}
	err := applyDocument(&cfg, []byte(`{"sandbox": {"network": {"alowedDomains": []}}}`), false)
	if err == nil || !strings.Contains(err.Error(), "sandbox.network.alowedDomains") || !strings.Contains(err.Error(), "allowedDomains") {
		t.Fatalf("misspelt key: %v", err)
	}
	if got := strings.Join(SandboxStoredKeys(), " "); got != "sandbox.credentials sandbox.windows sandbox.ripgrep sandbox.socatPath sandbox.allowNewRepositories" {
		t.Fatalf("stored keys = %v", got)
	}
}

// TestSandboxSettingsKeysApplied (PERM-17): the sandbox keys Claude Code
// applies are read into the sandbox configuration; lists add up over the
// daemon's.
func TestSandboxSettingsKeysApplied(t *testing.T) {
	base := Sandbox{}
	base.Network.AllowUnixSockets = []string{"/run/base.sock"}
	base.Filesystem.DenyRead = []string{"/base/secret"}
	base.IgnoreViolations = map[string][]string{"*": {"/base"}}
	sb, err := SandboxWith(base, []byte(`{
		"ignoreViolations": {"*": ["/tmp/x"], "npm test": ["registry.npmjs.org"]},
		"enableWeakerNestedSandbox": true, "allowNestedUserNamespaces": true,
		"enableWeakerNetworkIsolation": true, "allowAppleEvents": true, "allowManagedExcludedCommandsOnly": true,
		"credentials": {"files": [{"path": "~/.netrc", "mode": "mask", "extract": "password (\\S+)"}, {"path": "~/.aws/", "mode": "deny"}],
			"envVars": [{"name": "GH_TOKEN", "mode": "deny"}, {"name": "NPM_TOKEN", "mode": "mask", "injectHosts": ["registry.npmjs.org"]}]},
		"windows": {"backend": "mxc"}, "ripgrep": {"command": "rg"},
		"network": {"strictAllowlist": true, "allowManagedDomainsOnly": true, "allowUnixSockets": ["/run/a.sock"],
			"allowAllUnixSockets": true, "allowLocalBinding": true, "allowMachLookup": ["com.example.*"],
			"httpProxyPort": 3128, "socksProxyPort": 1080, "tlsTerminate": {"caCertPath": "/ca.pem", "caKeyPath": "/ca.key"}},
		"filesystem": {"denyWrite": ["/w/keep"], "denyRead": ["~/.ssh"], "allowRead": ["~/.ssh/known_hosts"],
			"allowManagedReadPathsOnly": true, "disabled": true}}`))
	if err != nil {
		t.Fatal(err)
	}
	n, f := sb.Network, sb.Filesystem
	if !sb.EnableWeakerNestedSandbox || !sb.AllowNestedUserNamespaces || !sb.EnableWeakerNetworkIsolation || !sb.AllowAppleEvents ||
		!sb.AllowManagedExcludedCommandsOnly || !n.StrictAllowlist || !n.AllowManagedDomainsOnly || !n.AllowAllUnixSockets ||
		!n.AllowLocalBinding || n.HTTPProxyPort != 3128 || n.SocksProxyPort != 1080 || n.TLSTerminate == nil ||
		n.TLSTerminate.CACertPath != "/ca.pem" || !f.AllowManagedReadPathsOnly || !f.Disabled || !n.OwnProxy() || !n.HasNetwork() {
		t.Fatalf("scalars: %+v", sb)
	}
	for name, got := range map[string][]string{
		"/run/base.sock /run/a.sock": n.AllowUnixSockets, "com.example.*": n.AllowMachLookup, "/w/keep": f.DenyWrite,
		"/base/secret ~/.ssh": f.DenyRead, "~/.ssh/known_hosts": f.AllowRead, "/base /tmp/x": sb.IgnoreViolations["*"],
		"registry.npmjs.org": sb.IgnoreViolations["npm test"], "~/.netrc ~/.aws/": sb.Credentials.Paths(),
		"GH_TOKEN NPM_TOKEN": sb.Credentials.Names(),
	} {
		if strings.Join(got, " ") != name {
			t.Errorf("list = %v, want %s", got, name)
		}
	}
	if len(base.Filesystem.DenyRead) != 1 || len(base.IgnoreViolations["*"]) != 1 {
		t.Fatalf("base changed: %+v", base)
	}
}

// TestTopLevelAPIKeyHelper (CONF-25): Claude Code's apiKeyHelper key
// serves the default provider that names no helper, and alone selects
// the Anthropic API.
func TestTopLevelAPIKeyHelper(t *testing.T) {
	isolate(t)
	dir := t.TempDir()
	write := func(doc string) string {
		p := filepath.Join(dir, "s.json")
		writeFile(t, p, doc)
		return p
	}
	cfg, err := LoadRuntime(write(`{"apiKeyHelper": "print-key", "model": "b/",
	  "providers": {"a": {"type": "openai", "apiKeyHelper": "own", "models": ["m"]},
	                "b": {"type": "openai", "apiKeyEnv": "B_KEY", "models": ["n"]}}}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if a, b := cfg.Providers.Registry["a"], cfg.Providers.Registry["b"]; a.APIKeyHelper != "own" || b.APIKeyHelper != "print-key" {
		t.Fatalf("helpers: a=%q b=%q", a.APIKeyHelper, b.APIKeyHelper)
	}
	cfg, err = LoadRuntime(write(`{"apiKeyHelper": "print-key"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if pc := cfg.Providers.Registry[cfg.Providers.Default]; pc.Type != "anthropic" || pc.APIKeyHelper != "print-key" || pc.APIKeyEnv != "" {
		t.Fatalf("helper alone: default %q = %+v", cfg.Providers.Default, pc)
	}
}

// The providers' file order is kept (Providers.Order): a bare model
// name that several providers list goes to the first of them in the
// file, and a session resolves it in the same order
// (providers.Catalog.WithOrder).
func TestSettingsKeepProviderFileOrder(t *testing.T) {
	dir := isolate(t)
	writeFile(t, filepath.Join(dir, "settings.json"), `{"model": "shared", "providers": {
	  "main": {"type": "openai", "apiKeyEnv": "K", "models": ["m"]},
	  "zeta": {"type": "openai", "apiKeyEnv": "K", "models": ["z", "shared"]},
	  "alpha": {"type": "openai", "apiKeyEnv": "K", "models": ["a", "shared"]}
	}}`)
	cfg, err := LoadRuntime("", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(cfg.Providers.Order, ","); got != "main,zeta,alpha" {
		t.Fatalf("order = %q", got)
	}
	if cfg.Providers.Default != "zeta" || cfg.Providers.Registry["zeta"].Model != "shared" {
		t.Fatalf("default = %s/%s, want zeta/shared", cfg.Providers.Default, cfg.Providers.Registry[cfg.Providers.Default].Model)
	}
}

// OWN-122: a model that is not a string is ignored, as Claude Code
// 2.1.358 does (live, parity run oddsettings/model-number): the daemon
// starts.
func TestSettingsModelNotAString(t *testing.T) {
	dir := isolate(t)
	writeFile(t, filepath.Join(dir, "settings.json"), `{"model": 5, "daemon": {"log": {"level": "info"}}}`)
	cfg, err := LoadRuntime("", nil)
	if err != nil || cfg.Log.Level != "info" {
		t.Fatalf("settings with model 5: %v", err)
	}
}

// A "sandbox" setting that cannot be read stops the start (Claude Code
// 2.1.358 drops it and starts), and the error says which key, what it
// takes and why sxh refuses.
func TestSandboxSettingThatCannotBeReadSaysWhy(t *testing.T) {
	dir := isolate(t)
	writeFile(t, filepath.Join(dir, "settings.json"), `{"sandbox": {"enabled": "x"}}`)
	_, err := LoadRuntime("", nil)
	if err == nil {
		t.Fatal("the settings loaded")
	}
	for _, want := range []string{"settings.json: sandbox.enabled: must be true or false, not a string. ", "could leave commands running outside the sandbox"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q lacks %q", err, want)
		}
	}
}
