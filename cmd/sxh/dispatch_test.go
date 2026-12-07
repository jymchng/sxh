package main

import (
	"bytes"
	"context"
	"flag"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/cli"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// LAUNCH-20: the first argument alone decides between the command-line
// client and the terminal UI.
func TestDispatchRouting(t *testing.T) {
	for _, c := range []struct {
		args []string
		cli  bool
	}{
		{nil, false},
		{[]string{"daemon", "status"}, true},
		{[]string{"session", "list"}, true},
		{[]string{"turn"}, true},
		{[]string{"events", "replay"}, true},
		{[]string{"worker", "list"}, true},
		{[]string{"permission", "list"}, true},
		{[]string{"config", "validate"}, true},
		{[]string{"version"}, true},
		// Flags and prompts start the TUI.
		{[]string{"--version"}, false},
		{[]string{"-p", "session"}, false},
		{[]string{"fix the bug"}, false},
		{[]string{"session list"}, false}, // one quoted argument is a prompt
		{[]string{"--", "session"}, false},
		{[]string{"-n", "scratch", "session"}, false},
		{[]string{"Session"}, false},
		{[]string{"sessions"}, false},
		{[]string{"agents"}, false}, // the agent hub is a TUI start mode
	} {
		if got := isCommand(c.args); got != c.cli {
			t.Errorf("isCommand(%q) = %v, want %v", c.args, got, c.cli)
		}
	}
	// Every documented subcommand is routed.
	for _, name := range []string{"daemon", "session", "turn", "events", "worker", "permission", "config", "version"} {
		if !cli.IsCommand(name) {
			t.Errorf("%q is not a subcommand", name)
		}
	}
}

// A prompt that equals a subcommand name reaches the TUI as the prompt.
func TestPromptNamedLikeASubcommand(t *testing.T) {
	for _, args := range [][]string{{"--", "session"}, {"-n", "scratch", "session"}, {"-c", "--", "daemon"}} {
		if isCommand(args) {
			t.Fatalf("%q routed to the CLI", args)
		}
		o, err := parseFlags(args, io.Discard)
		if err != nil {
			t.Fatalf("%q: %v", args, err)
		}
		if len(o.args) != 1 || !cli.IsCommand(o.args[0]) {
			t.Fatalf("%q: prompt args = %q", args, o.args)
		}
	}
}

// --daemon-settings and --socket before a subcommand apply to it (`sxh
// --daemon-settings s.json daemon stop` used to start the terminal UI with the prompt
// "daemon stop", which auto-started a daemon). Other leading flags, and
// these two before a prompt, still start the TUI.
func TestLeadingDaemonFlagsBeforeASubcommand(t *testing.T) {
	for _, c := range []struct {
		args []string
		env  map[string]string
		rest []string
		cli  bool
	}{
		{[]string{"--daemon-settings", "c.json", "daemon", "stop"}, map[string]string{"SXH_DAEMON_SETTINGS": "c.json"}, []string{"daemon", "stop"}, true},
		{[]string{"-daemon-settings=c.json", "session", "list"}, map[string]string{"SXH_DAEMON_SETTINGS": "c.json"}, []string{"session", "list"}, true},
		{[]string{"--socket", "/s", "--daemon-settings", "c.json", "daemon", "status"}, map[string]string{"SXH_SOCKET_PATH": "/s", "SXH_DAEMON_SETTINGS": "c.json"}, []string{"daemon", "status"}, true},
		{[]string{"--daemon-settings", "c.json", "fix the bug"}, map[string]string{"SXH_DAEMON_SETTINGS": "c.json"}, []string{"fix the bug"}, false},
		{[]string{"--daemon-settings", "c.json"}, map[string]string{"SXH_DAEMON_SETTINGS": "c.json"}, []string{}, false},
		{[]string{"-n", "x", "daemon"}, nil, nil, false},
		{[]string{"--daemon-settings"}, nil, nil, false},
		{[]string{"--daemon-settings=", "daemon"}, nil, nil, false},
		{[]string{"config", "validate"}, nil, nil, false}, // the config command itself
	} {
		env, rest, ok := leadingDaemonFlags(c.args)
		cli := ok && isCommand(rest)
		if cli != c.cli {
			t.Errorf("%q: routed to the CLI = %v, want %v", c.args, cli, c.cli)
		}
		if c.env == nil {
			if ok {
				t.Errorf("%q: took leading flags %v", c.args, env)
			}
			continue
		}
		if !ok || len(env) != len(c.env) || strings.Join(rest, " ") != strings.Join(c.rest, " ") {
			t.Errorf("%q: env %v rest %q ok %v", c.args, env, rest, ok)
		}
		for k, v := range c.env {
			if env[k] != v {
				t.Errorf("%q: %s = %q, want %q", c.args, k, env[k], v)
			}
		}
	}
}

func TestHelpListsCommandsAndFlags(t *testing.T) {
	var buf bytes.Buffer
	if _, err := parseFlags([]string{"--help"}, &buf); err != flag.ErrHelp {
		t.Fatalf("err = %v, want flag.ErrHelp", err)
	}
	help := buf.String()
	for _, want := range []string{
		"sxh [flags] [prompt]", "sxh <command> [args]",
		"sxh daemon start|stop|status", "sxh session create|list|get|attach|archive",
		"sxh turn submit|cancel", "sxh events replay|subscribe", "sxh worker list",
		"sxh permission list|approve|deny", "sxh config validate", "sxh version",
		"sxh -- session",
		"-resume", "-continue", "-print", "-no-autostart", "-daemon-settings",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("--help lacks %q:\n%s", want, help)
		}
	}
	if run([]string{"--help"}) != exitOK {
		t.Fatal("--help should exit 0")
	}
}

// LAUNCH-22: sxh learns from model.list that the daemon has no model
// provider, and the daemon refuses prompts in that state.
func TestFirstRunDetection(t *testing.T) {
	t.Setenv("SXH_CONFIG_DIR", "/home/dev/.sxh")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// A configured daemon (here: the explicitly configured fake): no notice.
	d := daemontest.Start(t, daemontest.Options{})
	link, err := daemonlink.Dial(ctx, daemonlink.Options{Socket: d.Socket, ClientID: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer link.Close()
	if n := firstRun(ctx, link, "/home/dev"); n != "" {
		t.Fatalf("configured daemon: notice = %q", n)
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
	notice := firstRun(ctx, ulink, "/home/dev")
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
