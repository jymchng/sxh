package main

import (
	"bytes"
	"context"
	"github.com/sxh-io/sxh/internal/credstore"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// LAUNCH-20, CONF-43: commander's routing, as Claude Code's: the first
// operand selects a command when it names one, also after known options
// and after "--"; anything else is the prompt of a session.
func TestDispatchRouting(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
	}{
		{nil, "sxh"},
		{[]string{"daemon", "status"}, "sxh daemon"},
		{[]string{"session", "list"}, "sxh session"},
		{[]string{"turn"}, "sxh turn"},
		{[]string{"events", "replay"}, "sxh events"},
		{[]string{"worker", "list"}, "sxh worker"},
		{[]string{"permission", "list"}, "sxh permission"},
		{[]string{"version"}, "sxh version"},
		{[]string{"doctor"}, "sxh doctor"},
		{[]string{"plugins", "list"}, "sxh plugin"},
		{[]string{"kill", "abc"}, "sxh stop"},
		{[]string{"upgrade"}, "sxh update"},
		{[]string{"auth", "status"}, "sxh auth status"},
		{[]string{"agents", "--json"}, "sxh agents"},
		{[]string{"attach", "abc"}, "sxh attach"},
		// Claude Code: options before a command, and "--", still select it.
		{[]string{"-p", "doctor"}, "sxh doctor"},
		{[]string{"-n", "scratch", "session"}, "sxh session"},
		{[]string{"--", "doctor"}, "sxh doctor"},
		// Prompts start a session.
		{[]string{"--version"}, "sxh"},
		{[]string{"fix the bug"}, "sxh"},
		{[]string{"session list"}, "sxh"}, // one quoted argument is a prompt
		{[]string{"Session"}, "sxh"},
		{[]string{"sessions"}, "sxh"},
		// `sxh config` is a command (sxh only, D22). In Claude Code
		// 2.1.339 the word is a prompt: a marked difference
		// (docs/differences-from-cc.md).
		{[]string{"config", "list"}, "sxh config"},
		{[]string{"config"}, "sxh config"},
		{[]string{"--model", "m", "config", "set", "model", "x"}, "sxh config"},
		// The word inside one quoted argument is still a prompt.
		{[]string{"config list"}, "sxh"},
	} {
		got, err := route(c.args)
		if err != nil || got != c.want {
			t.Errorf("route(%q) = %q, %v; want %q", c.args, got, err, c.want)
		}
	}
}

// --daemon-settings and --socket before a command apply to it.
func TestLeadingDaemonFlagsBeforeASubcommand(t *testing.T) {
	for _, c := range []struct {
		args []string
		env  map[string]string
	}{
		{[]string{"--daemon-settings", "c.json", "daemon", "stop"}, map[string]string{"SXH_DAEMON_SETTINGS": "c.json"}},
		{[]string{"--daemon-settings=c.json", "session", "list"}, map[string]string{"SXH_DAEMON_SETTINGS": "c.json"}},
		{[]string{"--socket", "/s", "--daemon-settings", "c.json", "daemon", "status"}, map[string]string{"SXH_SOCKET_PATH": "/s", "SXH_DAEMON_SETTINGS": "c.json"}},
		{[]string{"-n", "x", "daemon"}, map[string]string{}},
	} {
		p, err := rootCommand().Parse(c.args)
		if err != nil {
			t.Fatalf("%q: %v", c.args, err)
		}
		env := daemonEnv(p)
		if len(env) != len(c.env) {
			t.Errorf("%q: env %v, want %v", c.args, env, c.env)
		}
		for k, v := range c.env {
			if env[k] != v {
				t.Errorf("%q: %s = %q, want %q", c.args, k, env[k], v)
			}
		}
	}
}

// CONF-41: `sxh --help` is Claude Code's page: usage, arguments,
// options, then the commands, sxh's own marked "(sxh only)".
func TestHelpListsCommandsAndFlags(t *testing.T) {
	var buf bytes.Buffer
	root := rootCommand()
	help := root.Help(80)
	_ = buf
	for _, want := range []string{
		"Usage: sxh [options] [command] [prompt]", "Arguments:\n  prompt", "Options:", "Commands:",
		"--resume [value]", "-c, --continue", "-p, --print", "--no-autostart", "--daemon-settings",
		"--settings <file-or-json>", "--setting-sources <sources>", "--mcp-config <configs...>", "--strict-mcp-config",
		"accept-program [path]", "agents [options]", "attach <id|name>", "auth", "auto-mode", "doctor",
		"gateway [options]", "import [options] [source]", "install [options] [target]", "logs <id|name>",
		"plugin|plugins", "purge [options] [path]", "respawn [options] [id]", "rm <id>", "setup-token",
		"stop|kill <id>", "ultrareview [options] [target]", "update|upgrade",
		"daemon", "(sxh only)",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("--help lacks %q:\n%s", want, help)
		}
	}
	for _, hidden := range []string{"--max-turns", "--system-prompt-file", "--config <file>"} {
		if strings.Contains(help, hidden) {
			t.Errorf("--help shows hidden %q", hidden)
		}
	}
	if _, err := parseFlags([]string{"--help"}, &buf); err != errHelp {
		t.Fatalf("err = %v, want errHelp", err)
	}
}

// LAUNCH-22: sxh learns from model.list that the daemon has no model
// provider, and the daemon refuses prompts in that state.
func TestFirstRunDetection(t *testing.T) {
	t.Setenv("SXH_CONFIG_DIR", "/home/dev/.sxh")
	// Several daemons start under this one deadline: room for a slow
	// machine (go test -race).
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	// A configured daemon (here: the explicitly configured fake): no notice.
	d := daemontest.Start(t, daemontest.Options{})
	link, err := daemonlink.Dial(ctx, daemonlink.Options{Socket: d.Socket, ClientID: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer link.Close()
	if n, k := firstRun(ctx, link, "/home/dev"); n != "" || k != "" {
		t.Fatalf("configured daemon: notice = %q %q", n, k)
	}

	// AUTH-05: a default provider with no key anywhere gets the no-key
	// notice (not the first-run one); a stored key makes it go away.
	keys := filepath.Join(t.TempDir(), "credentials.json")
	nk := daemontest.Start(t, daemontest.Options{
		Configure: func(c *config.Config) {
			c.Providers.Default = "gw"
			c.Providers.Registry["gw"] = config.ProviderConfig{Type: "openai", Model: "m", BaseURL: "http://127.0.0.1:9/v1", APIKeyEnv: "SXH_TEST_UNSET_GW_KEY"}
		},
		KeyStore: func() *credstore.Store { return &credstore.Store{Primary: credstore.NewFile(keys)} },
	})
	nklink, err := daemonlink.Dial(ctx, daemonlink.Options{Socket: nk.Socket, ClientID: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer nklink.Close()
	if n, k := firstRun(ctx, nklink, "/home/dev"); n != "" || !strings.Contains(k, "sxh auth set gw") || !strings.Contains(k, "SXH_TEST_UNSET_GW_KEY") {
		t.Fatalf("no key: notice = %q / %q", n, k)
	}
	stored := filepath.Join(t.TempDir(), "credentials.json")
	if err := credstore.NewFile(stored).Set(ctx, "gw", "sk-test-stored"); err != nil {
		t.Fatal(err)
	}
	sk := daemontest.Start(t, daemontest.Options{
		Configure: func(c *config.Config) {
			c.Providers.Default = "gw"
			c.Providers.Registry["gw"] = config.ProviderConfig{Type: "openai", Model: "m", BaseURL: "http://127.0.0.1:9/v1"}
		},
		KeyStore: func() *credstore.Store { return &credstore.Store{Primary: credstore.NewFile(stored)} },
	})
	sklink, err := daemonlink.Dial(ctx, daemonlink.Options{Socket: sk.Socket, ClientID: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer sklink.Close()
	if _, k := firstRun(ctx, sklink, "/home/dev"); k != "" {
		t.Fatalf("stored key: notice = %q", k)
	}

	// The placeholder LoadRuntime installs on a bare machine.
	u := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Providers = config.Providers{Default: config.UnconfiguredName, Registry: map[string]config.ProviderConfig{
			config.UnconfiguredName: {Type: config.ProviderTypeUnconfigured, Model: config.UnconfiguredName},
		}}
	}})
	ulink, err := daemonlink.Dial(ctx, daemonlink.Options{Socket: u.Socket, ClientID: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer ulink.Close()
	notice, _ := firstRun(ctx, ulink, "/home/dev")
	for _, want := range []string{"No model provider is configured", "ANTHROPIC_API_KEY", "OPENAI_API_KEY", "~/.sxh/settings.json", "baseUrl"} {
		if !strings.Contains(notice, want) {
			t.Errorf("notice lacks %q:\n%s", want, notice)
		}
	}

	// The daemon serves sessions but rejects a prompt before any turn exists.
	c := u.Client(t)
	var sess struct {
		ID string `json:"id"`
	}
	if err := c.Do(ctx, "session.create", map[string]any{"name": "first", "workspace_path": t.TempDir()}, &sess); err != nil {
		t.Fatalf("session.create on an unconfigured daemon: %v", err)
	}
	if _, err := c.SessionAttach(ctx, sess.ID, "controller"); err != nil {
		t.Fatal(err)
	}
	err = c.Do(ctx, "turn.submit", map[string]any{"session_id": sess.ID, "input": "hello"}, nil)
	if err == nil || !strings.Contains(err.Error(), "no model provider is configured") || !strings.Contains(err.Error(), "ANTHROPIC_API_KEY") {
		t.Fatalf("turn.submit: err = %v, want the no-provider explanation", err)
	}
	var turns struct {
		Turns []map[string]any `json:"turns"`
	}
	if err := c.Do(ctx, "turn.list", map[string]any{"session_id": sess.ID}, &turns); err == nil && len(turns.Turns) != 0 {
		t.Fatalf("a rejected prompt left a turn behind: %v", turns.Turns)
	}
}

// The help names the instruction file sxh loads, CLAUDE.md as Claude
// Code's page does (with AGENTS.md and .sxh/instructions.md,
// internal/instructions). It named SXH.md, a file nothing reads.
func TestHelpNamesALoadedInstructionFile(t *testing.T) {
	help := strings.Join(strings.Fields(rootCommand().Help(80)), " ")
	if strings.Contains(help, "SXH.md") {
		t.Error("--help names SXH.md, which sxh does not load")
	}
	for _, want := range []string{"and CLAUDE.md auto-discovery", "--add-dir (CLAUDE.md dirs)", "Start with all customizations (CLAUDE.md, skills,"} {
		if !strings.Contains(help, want) {
			t.Errorf("--help lacks %q", want)
		}
	}
}
