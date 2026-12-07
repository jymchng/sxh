package cli

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/runtimedir"
)

// isolate gives the test a private home and clears what configuration
// discovery reads from the environment.
func isolate(t *testing.T) (xdg string) {
	t.Helper()
	home := t.TempDir()
	xdg = filepath.Join(home, ".config")
	t.Setenv("HOME", home)
	t.Setenv("SXH_CONFIG_DIR", filepath.Join(xdg, "sxh"))
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(home, ".run"))
	for _, k := range []string{
		"SXH_CONFIG", "SXH_DAEMON_SETTINGS", "SXH_DATA_DIR", "SXH_SOCKET_PATH", "SXH_RUNTIME_DIR", "SXH_DB_PATH", "SXH_HTTP_ENABLED",
		"SXH_PROVIDER_DEFAULT", "SXH_PROVIDER_TYPE", "SXH_PROVIDER_MODEL",
		"ANTHROPIC_API_KEY", "OPENAI_API_KEY",
	} {
		t.Setenv(k, "")
	}
	return xdg
}

func writeConfig(t *testing.T, path, dataDir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"daemon": {"dataDir": "` + dataDir + `", "http": {"enabled": false}}}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// `sxh daemon start` must hand the daemon the flag settings it resolved
// and the socket it will wait on. It used to pass neither, so with the
// environment variable the daemon started on built-in defaults while
// the CLI waited on the configured socket.
func TestDaemonStartForwardsSettingsAndSocket(t *testing.T) {
	xdg := isolate(t)
	envDir, flagDir, defDir := t.TempDir(), t.TempDir(), t.TempDir()
	envCfg := filepath.Join(t.TempDir(), "env.json")
	flagCfg := filepath.Join(t.TempDir(), "flag.json")
	defCfg := filepath.Join(xdg, "sxh", "settings.json")
	writeConfig(t, envCfg, envDir)
	writeConfig(t, flagCfg, flagDir)

	// Nothing configured: no -settings, the default socket (sxh.sock in
	// the runtime directory of the data dir).
	opts, err := startPlan(startFlags{})
	if err != nil {
		t.Fatal(err)
	}
	if opts.ConfigPath != "" || opts.Socket != runtimedir.ClientSocket(filepath.Join(xdg, "sxh")) || !strings.HasPrefix(opts.Socket, os.Getenv("XDG_RUNTIME_DIR")) {
		t.Fatalf("bare: settings %q socket %q", opts.ConfigPath, opts.Socket)
	}

	// The user settings file: the daemon reads it itself, so it is not
	// forwarded, and the socket follows its data directory.
	writeConfig(t, defCfg, defDir)
	if opts, err = startPlan(startFlags{}); err != nil || opts.ConfigPath != "" || opts.Socket != runtimedir.ClientSocket(defDir) {
		t.Fatalf("user settings: %v settings %q socket %q", err, opts.ConfigPath, opts.Socket)
	}

	// SXH_DAEMON_SETTINGS (the reported bug).
	t.Setenv("SXH_DAEMON_SETTINGS", envCfg)
	opts, err = startPlan(startFlags{})
	if err != nil {
		t.Fatal(err)
	}
	if opts.ConfigPath != envCfg || opts.Socket != runtimedir.ClientSocket(envDir) || opts.DataDir != envDir {
		t.Fatalf("SXH_DAEMON_SETTINGS: settings %q socket %q data %q", opts.ConfigPath, opts.Socket, opts.DataDir)
	}
	if opts.Disabled || opts.Wait <= 0 {
		t.Fatalf("start must spawn and must be bounded: %+v", opts)
	}

	// --settings wins; the other flags are forwarded.
	opts, err = startPlan(parseStartFlags([]string{"--settings", flagCfg, "-socket", "/tmp/x.sock", "-db", "/tmp/x.db", "-http", "127.0.0.1:0", "-log-level", "debug"}))
	if err != nil {
		t.Fatal(err)
	}
	if opts.ConfigPath != flagCfg || opts.Socket != "/tmp/x.sock" || opts.DataDir != flagDir {
		t.Fatalf("flags: settings %q socket %q data %q", opts.ConfigPath, opts.Socket, opts.DataDir)
	}
	if want := []string{"-db", "/tmp/x.db", "-http", "127.0.0.1:0", "-log-level", "debug"}; !reflect.DeepEqual(opts.ExtraArgs, want) {
		t.Fatalf("extra args = %q, want %q", opts.ExtraArgs, want)
	}

	// A named file that does not exist is an error, not a silent default.
	t.Setenv("SXH_DAEMON_SETTINGS", filepath.Join(t.TempDir(), "missing.json"))
	if _, err = startPlan(startFlags{}); err == nil || !strings.Contains(err.Error(), "missing.json") {
		t.Fatalf("missing SXH_DAEMON_SETTINGS: err = %v", err)
	}
	// config.json's variable is refused, not ignored.
	t.Setenv("SXH_DAEMON_SETTINGS", "")
	t.Setenv("SXH_CONFIG", envCfg)
	if _, err = startPlan(startFlags{}); err == nil || !strings.Contains(err.Error(), "SXH_DAEMON_SETTINGS") {
		t.Fatalf("SXH_CONFIG: err = %v", err)
	}
}

func TestCommands(t *testing.T) {
	for _, name := range Commands {
		if !IsCommand(name) {
			t.Errorf("IsCommand(%q) = false", name)
		}
		if !strings.Contains(Usage, "sxh "+name) {
			t.Errorf("usage lacks %q", name)
		}
	}
	for _, name := range []string{"", "tui", "help", "--version", "Session"} {
		if IsCommand(name) {
			t.Errorf("IsCommand(%q) = true", name)
		}
	}
	if Run(nil) != 2 || Run([]string{"nope"}) != 2 {
		t.Error("unknown commands should exit 2")
	}
	if Run([]string{"version"}) != 0 {
		t.Error("version should exit 0")
	}
}

// `sxh config` is a verb dispatch other streams extend; validate works
// with the flag before or after the verb.
func TestConfigValidate(t *testing.T) {
	isolate(t)
	cfg := filepath.Join(t.TempDir(), "c.json")
	writeConfig(t, cfg, t.TempDir())
	if _, ok := configVerbs["validate"]; !ok {
		t.Fatal("config validate is not registered")
	}
	for _, args := range [][]string{
		{"config", "validate"},
		{"config", "validate", "--settings", cfg},
		{"config", "--settings", cfg, "validate"},
		{"config", "--settings=" + cfg, "validate"},
	} {
		if code := Run(args); code != 0 {
			t.Errorf("%q: exit %d", args, code)
		}
	}
	if !strings.Contains(configUsage(), "validate") {
		t.Errorf("usage = %q", configUsage())
	}
}
