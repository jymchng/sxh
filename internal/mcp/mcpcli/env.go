package mcpcli

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/extensions/store"
	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/mcp/mcpsettings"
	"github.com/sxh-io/sxh/internal/plugins"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/sxhhome"
)

// isTerminal reports a terminal file descriptor.
func isTerminal(f *os.File) bool {
	_, err := unix.IoctlGetTermios(int(f.Fd()), ioctlGetTermios)
	return err == nil
}

// detectTerminal reads the terminal of standard output and error.
func detectTerminal() Terminal {
	t := Terminal{StdoutTTY: isTerminal(os.Stdout), StderrTTY: isTerminal(os.Stderr)}
	if t.StdoutTTY {
		t.Columns = 80
		if ws, err := unix.IoctlGetWinsize(int(os.Stdout.Fd()), unix.TIOCGWINSZ); err == nil && ws.Col > 0 {
			t.Columns = int(ws.Col)
		}
	}
	t.ColorLevel = ColorLevel(os.LookupEnv, t.StdoutTTY)
	switch strings.ToLower(os.Getenv("SXH_TUI_SCREEN_READER")) {
	case "1", "true", "yes", "on":
		t.ScreenReader = true
	}
	return t
}

// DefaultEnv is the environment of the "sxh mcp" process.
func DefaultEnv() *Env {
	cwd, _ := os.Getwd()
	if abs, err := filepath.Abs(cwd); err == nil {
		cwd = abs
	}
	e := &Env{
		Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr,
		StdinTTY:      isTerminal(os.Stdin),
		Term:          detectTerminal(),
		RawMode:       rawStdin,
		Cwd:           cwd,
		Home:          sxhhome.Default(),
		Getenv:        os.LookupEnv,
		LocalSettings: settings.LocalPath,
		OpenBrowser:   openBrowser,
		ReadSecret:    readSecret,
		Serve:         Serve,
	}
	if managed := settings.ResolvePaths().Managed; managed != "" {
		e.ManagedDir = filepath.Dir(managed)
	}
	home, _ := os.UserHomeDir()
	e.Settings = func(project string, trusted bool) mcpsettings.Values {
		return mcpsettings.ForCLI(project, trusted, home)
	}
	cfg, err := config.LoadRuntime("", nil)
	if err == nil && cfg.DataDir != "" {
		e.Tokens = &mcp.FileTokenStore{Path: filepath.Join(cfg.DataDir, "mcp-oauth.json")}
		e.Plugins = func(project string, trusted bool) []mcp.ServerConfig {
			return enabledPluginServers(cfg, project, trusted)
		}
	}
	return e
}

// enabledPluginServers lists the MCP servers of the plugins enabled in
// the daemon's database (read only; no daemon needs to run), as the
// daemon's extensions module selects them.
func enabledPluginServers(cfg *config.Config, project string, trusted bool) []mcp.ServerConfig {
	if testing.Testing() {
		return nil
	}
	dbPath := cfg.Database.Path
	if _, err := os.Stat(dbPath); err != nil {
		return nil
	}
	db, err := sql.Open("sqlite", "file:"+dbPath+"?mode=ro&_pragma=busy_timeout(2000)")
	if err != nil {
		return nil
	}
	defer db.Close()
	userDir := cfg.Extensions.UserDir
	if userDir == "" {
		if d := os.Getenv("SXH_EXTENSIONS_USER_DIR"); d != "" && filepath.IsAbs(d) {
			userDir = d
		} else {
			userDir = sxhhome.Dir()
		}
	}
	type scoped struct{ parent, scope, key string }
	var dirs []scoped
	if trusted {
		dirs = append(dirs, scoped{filepath.Join(project, ".sxh", "plugins"), plugins.ScopeProject, project})
	}
	if userDir != "" {
		dirs = append(dirs, scoped{plugins.UserPluginsDir(userDir), plugins.ScopeUser, store.UserScope})
	}
	var policy plugins.Policy
	if managed := settings.ResolvePaths().Managed; managed != "" {
		policy = plugins.LoadPolicy(filepath.Join(filepath.Dir(managed), plugins.PolicyFileName))
	}
	if policy.Err != "" {
		return nil
	}
	seen := map[string]bool{}
	var out []mcp.ServerConfig
	ctx := context.Background()
	for _, d := range dirs {
		list, _ := plugins.Discover(d.parent, d.scope)
		states, err := store.PluginStates(ctx, db, d.key)
		if err != nil {
			continue
		}
		for _, p := range list {
			st, ok := states[p.Name]
			if !ok || !st.Enabled || st.Digest != p.Digest || seen[p.Name] {
				continue
			}
			if ok, _ := policy.Check(p.Name, p.Digest); !ok {
				continue
			}
			seen[p.Name] = true
			servers, _ := plugins.ResolveBundles(p, userPluginConfigs())
			out = append(out, servers...)
		}
	}
	return out
}

func openBrowser(url string) error {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	cmd := exec.Command(name, url)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// readSecret reads a line from the terminal with echo off.
func readSecret(prompt string) (string, error) {
	fmt.Fprint(os.Stderr, prompt)
	fd := int(os.Stdin.Fd())
	old, err := unix.IoctlGetTermios(fd, ioctlGetTermios)
	if err == nil {
		quiet := *old
		quiet.Lflag &^= unix.ECHO
		_ = unix.IoctlSetTermios(fd, ioctlSetTermios, &quiet)
		defer func() { _ = unix.IoctlSetTermios(fd, ioctlSetTermios, old) }()
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	fmt.Fprintln(os.Stderr)
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

// rawStdin turns off line editing, echo and the signal keys of the input
// terminal (output processing stays on).
func rawStdin() (func(), error) {
	fd := int(os.Stdin.Fd())
	old, err := unix.IoctlGetTermios(fd, ioctlGetTermios)
	if err != nil {
		return nil, err
	}
	raw := *old
	raw.Lflag &^= unix.ECHO | unix.ICANON | unix.ISIG | unix.IEXTEN
	raw.Iflag &^= unix.ICRNL | unix.IXON
	raw.Cc[unix.VMIN], raw.Cc[unix.VTIME] = 1, 0
	if err := unix.IoctlSetTermios(fd, ioctlSetTermios, &raw); err != nil {
		return nil, err
	}
	return func() { _ = unix.IoctlSetTermios(fd, ioctlSetTermios, old) }, nil
}

// userPluginConfigs is the user settings' pluginConfigs (the saved
// options of plugins' MCPB servers).
func userPluginConfigs() map[string]any {
	f := settings.ResolvePaths().User
	if f == "" {
		return nil
	}
	b, err := os.ReadFile(f)
	if err != nil {
		return nil
	}
	var doc struct {
		PluginConfigs map[string]any `json:"pluginConfigs"`
	}
	_ = json.Unmarshal(b, &doc)
	return doc.PluginConfigs
}
