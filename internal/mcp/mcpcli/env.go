package mcpcli

import (
	"bufio"
	"context"
	"database/sql"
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

// DefaultEnv is the environment of the "sxh mcp" process.
func DefaultEnv() *Env {
	cwd, _ := os.Getwd()
	if abs, err := filepath.Abs(cwd); err == nil {
		cwd = abs
	}
	e := &Env{
		Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr,
		StdinTTY:      isTerminal(os.Stdin),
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
		dirs = append(dirs, scoped{filepath.Join(userDir, "plugins"), plugins.ScopeUser, store.UserScope})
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
			out = append(out, p.MCPServers...)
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
