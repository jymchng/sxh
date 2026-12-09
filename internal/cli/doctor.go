package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/cli/cmdline"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/runtimedir"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/version"
	"github.com/sxh-io/sxh/pkg/client"
)

// `sxh doctor` is Claude Code's `claude doctor` for sxh: the
// installation (version, binaries, daemon), the providers, and the
// settings files with Claude Code's "Invalid settings" list. It
// replaces `sxh config validate`: the daemon settings are loaded the way
// sxh-daemon loads them (config.LoadRuntime), and the session settings
// files of the current directory are validated by the running daemon
// (settings.get diagnostics), without a trust prompt.
//
// It exits 0, as Claude Code's does, except when the daemon settings do
// not load: then sxh-daemon cannot start, and the status is 1 so that a
// script can check a configuration.

func doctorCommand() *cmdline.Command {
	return &cmdline.Command{
		Name: "doctor", AnyArgs: true, // Claude Code ignores extra operands (`claude -- doctor --help`)
		Summary: "Check the health of your sxh installation. Reads settings files in the current directory without a trust prompt.",
		Run: func(p *cmdline.Parsed) int {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			return doctor(ctx, os.Stdout)
		},
	}
}

func doctor(ctx context.Context, w io.Writer) int {
	var warnings, invalid []string
	status := 0
	exe, _ := os.Executable()
	fmt.Fprintln(w, "sxh doctor")
	fmt.Fprintln(w)
	fmt.Fprintf(w, "Running: native (%s)\n", version.String())
	fmt.Fprintf(w, "Commit: %s\n", version.Commit)
	fmt.Fprintf(w, "Platform: %s-%s\n", runtime.GOOS, runtime.GOARCH)
	fmt.Fprintf(w, "Path: %s\n", exe)
	if bin, err := daemonlink.FindDaemon(); err == nil {
		fmt.Fprintf(w, "Daemon binary: %s\n", bin)
	} else {
		fmt.Fprintln(w, "Daemon binary: not found")
		warnings = append(warnings, "sxh-daemon was not found next to sxh or on PATH\n  Fix: Run sxh install to install both binaries")
	}
	fmt.Fprintf(w, "Config directory: %s\n", sxhhome.Dir())

	// The daemon settings, loaded as sxh-daemon loads them.
	cfg, cfgErr := config.LoadRuntime("", nil)
	if cfgErr != nil {
		status = 1
		invalid = append(invalid, "- "+strings.ReplaceAll(cfgErr.Error(), "\n", "\n  "))
		fmt.Fprintln(w, "Daemon settings: invalid (sxh-daemon cannot start)")
	} else {
		runtimedir.ForClient(cfg)
		var names []string
		for _, s := range cfg.Sources {
			name := s.Path
			if name == "" {
				name = "$" + config.EnvSettings
			}
			names = append(names, name+" ("+s.Label+")")
		}
		if len(names) == 0 {
			names = []string{"none (built-in defaults and environment)"}
		}
		fmt.Fprintf(w, "Daemon settings: %s\n", strings.Join(names, ", "))
		if note := config.FormerConfigNote(); note != "" {
			warnings = append(warnings, note)
		}
		if cfg.Unconfigured() {
			warnings = append(warnings, config.UnconfiguredMessage())
		}
	}

	var c *client.Client
	if cfg != nil {
		dctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		cl, err := client.DialUnix(dctx, cfg.Socket.Path, client.Options{Token: os.Getenv("SXH_AUTH_TOKEN"), ClientID: fmt.Sprintf("sxh-doctor-%d", os.Getpid())})
		cancel()
		if err == nil {
			c = cl
			defer c.Close()
		}
		switch {
		case c == nil:
			fmt.Fprintf(w, "Daemon: not running (socket %s)\n", cfg.Socket.Path)
		default:
			h, _ := c.Health(ctx)
			v, _ := h["version"].(string)
			line := "Daemon: running"
			if v != "" {
				line += " · version " + v
			}
			if pid, ok := daemonPID(config.PIDPath(cfg.Socket.Path)); ok {
				line += fmt.Sprintf(" · pid %d", pid)
			}
			fmt.Fprintln(w, line+" · socket "+cfg.Socket.Path)
			if v != "" && v != version.String() {
				warnings = append(warnings, fmt.Sprintf("sxh-daemon runs version %s and sxh is %s\n  Fix: Run sxh daemon restart", v, version.String()))
			}
			// The runtime directories the daemon refused (the TUI's
			// /doctor showed them before /doctor became the bundled skill).
			var caps struct {
				Runtime daemonlink.RuntimeDir `json:"runtime"`
			}
			if c.Do(ctx, "runtime.capabilities", map[string]any{}, &caps) == nil {
				if caps.Runtime.Dir != "" {
					fmt.Fprintf(w, "Runtime directory: %s (%s)\n", caps.Runtime.Dir, caps.Runtime.Source)
				}
				for _, r := range caps.Runtime.Refused {
					warnings = append(warnings, fmt.Sprintf("runtime directory %s (%s) refused: %s", r.Dir, r.Source, r.Reason))
				}
			}
		}
	}

	if c != nil {
		// Providers and where each takes its key from.
		if ml, err := c.ModelListWith(ctx, client.ModelListOptions{}); err == nil {
			fmt.Fprintln(w)
			fmt.Fprintln(w, "Providers")
			for _, p := range ml.Providers {
				n := 0
				for _, m := range ml.Models {
					if m.Provider == p.Name {
						n++
					}
				}
				line := fmt.Sprintf("- %s (%s): %d models · key: %s", p.Name, p.Type, n, authSource(p.Auth))
				if p.Discovery != nil && p.Discovery.Error != "" {
					line += " · model listing failed: " + firstLine(p.Discovery.Error)
				}
				if p.Name == ml.Default.Provider {
					line += " · default " + ml.Default.Model
				}
				fmt.Fprintln(w, line)
			}
		}
	}
	// The settings files of this directory, validated by sxh-daemon's
	// settings package without a trust decision (and without a running
	// daemon, as Claude Code's doctor).
	cwd, _ := os.Getwd()
	if view, err := doctorSettingsView(ctx, cwd); err == nil {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "Settings files")
		for _, s := range view.Files {
			state := "not found"
			switch {
			case s.Exists && s.Loaded:
				state = "loaded"
			case s.Exists && s.Skipped != "":
				state = "not loaded (" + s.Skipped + ")"
			case s.Exists:
				state = "not loaded"
			}
			fmt.Fprintf(w, "- %s: %s · %s\n", s.Scope, s.Path, state)
		}
		invalid = append(invalid, view.Lines...)
	} else {
		warnings = append(warnings, "the settings files were not checked: "+err.Error())
	}

	// The terminal client's keybindings.json.
	kpath := filepath.Join(sxhhome.Dir(), "keybindings.json")
	if _, err := os.Stat(kpath); err == nil {
		_, diags := keymap.LoadFile(kpath)
		for _, d := range diags {
			if d.Kind == keymap.DiagFile {
				warnings = append(warnings, kpath+": "+d.String()+"\n  Fix: correct the file, or delete it to use the default keys")
			} else {
				warnings = append(warnings, kpath+": "+d.String())
			}
		}
	}

	if len(invalid) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "Invalid settings")
		for _, l := range invalid {
			fmt.Fprintln(w, l)
		}
	}
	fmt.Fprintln(w)
	switch n := len(warnings); n {
	case 0:
		if len(invalid) == 0 {
			fmt.Fprintln(w, "No installation issues found.")
		}
	default:
		s := "s"
		if n == 1 {
			s = ""
		}
		fmt.Fprintf(w, "%d warning%s found\n", n, s)
		for _, m := range warnings {
			fmt.Fprintln(w, "- "+m)
		}
	}
	return status
}

// authSource words a provider's auth source (model.list providers[].auth).
func authSource(a string) string {
	switch a {
	case "env":
		return "environment variable (apiKeyEnv)"
	case "helper":
		return "helper command (apiKeyHelper)"
	case "headers":
		return "request headers"
	}
	return "none"
}

// ---- auth ----

const noSignIn = "sxh has no account sign-in: each provider authenticates with apiKeyEnv, apiKeyHelper or headers in ~/.sxh/settings.json (see `sxh auth status`)"

func authCommand() *cmdline.Command {
	return &cmdline.Command{
		Name: "auth", Summary: "Manage authentication", HelpCommand: true,
		Commands: []*cmdline.Command{
			unavailable(&cmdline.Command{Name: "login", Summary: "Not available in sxh: providers authenticate with apiKeyEnv or apiKeyHelper in ~/.sxh/settings.json",
				Options: []*cmdline.Option{opt("--claudeai", "Accepted for Claude Code compatibility"), opt("--console", "Accepted for Claude Code compatibility"),
					opt("--email <email>", "Accepted for Claude Code compatibility"), opt("--sso", "Accepted for Claude Code compatibility")}}, noSignIn),
			unavailable(&cmdline.Command{Name: "logout", Summary: "Not available in sxh: providers authenticate with apiKeyEnv or apiKeyHelper in ~/.sxh/settings.json",
				Options: []*cmdline.Option{{Flags: "--json", Desc: "Write the result as one JSON line", Hidden: true}}}, noSignIn),
			{Name: "status", Summary: "Show authentication status",
				Options: []*cmdline.Option{opt("--json", "Output as JSON (default)"), opt("--text", "Output as plain text")},
				Run:     viaDaemon(authStatusCmd, nil)},
		},
	}
}

// authStatusCmd prints where each provider takes its credentials from
// (model.list providers[].auth). The JSON keeps Claude Code's keys
// (loggedIn, authMethod, configDirectory, projectsDirectory) and adds
// `providers`. As in Claude Code the status is 1 when nothing is
// signed in: here, when no provider has a credential source.
func authStatusCmd(ctx context.Context, c *client.Client, w io.Writer, p *cmdline.Parsed) error {
	ml, err := c.ModelListWith(ctx, client.ModelListOptions{})
	if err != nil {
		return err
	}
	type prov struct {
		Name         string `json:"name"`
		Type         string `json:"type"`
		Auth         string `json:"auth"`
		BaseURL      string `json:"baseUrl,omitempty"`
		DefaultModel string `json:"defaultModel,omitempty"`
		Default      bool   `json:"default,omitempty"`
	}
	var provs []prov
	logged, method := false, "none"
	for _, mp := range ml.Providers {
		if mp.Type == config.ProviderTypeUnconfigured {
			continue
		}
		auth := mp.Auth
		if auth == "" {
			auth = "none"
		} else {
			logged = true
		}
		isDefault := mp.Name == ml.Default.Provider
		if isDefault || method == "none" {
			switch mp.Auth {
			case "env":
				method = "api_key"
			case "helper":
				method = "api_key_helper"
			case "headers":
				method = "headers"
			}
		}
		provs = append(provs, prov{Name: mp.Name, Type: mp.Type, Auth: auth, BaseURL: mp.BaseURL, DefaultModel: mp.DefaultModel, Default: isDefault})
	}
	if p.Has("text") {
		if len(provs) == 0 {
			fmt.Fprintln(w, "No provider is configured. Add one under \"providers\" in ~/.sxh/settings.json.")
		}
		for _, pr := range provs {
			line := fmt.Sprintf("%s: key from %s", pr.Name, authSource(strings.TrimSuffix(pr.Auth, "none")))
			if pr.BaseURL != "" {
				line += " · " + pr.BaseURL
			}
			fmt.Fprintln(w, line)
		}
	} else {
		if provs == nil {
			provs = []prov{}
		}
		out := map[string]any{
			"loggedIn": logged, "authMethod": method, "providers": provs,
			"configDirectory": sxhhome.Dir(), "projectsDirectory": filepath.Join(sxhhome.Dir(), "projects"),
		}
		b, _ := json.MarshalIndent(out, "", "  ")
		fmt.Fprintln(w, string(b))
	}
	if !logged {
		return exitCode(1)
	}
	return nil
}

// doctorView is what `sxh-daemon doctor-settings` prints: the settings
// files and Claude Code's "Invalid settings" lines (with their
// "Suggested fix" lines), built by internal/settings (Check,
// DoctorLines).
type doctorView struct {
	Files []struct {
		Scope    string `json:"scope"`
		Path     string `json:"path"`
		Exists   bool   `json:"exists"`
		Loaded   bool   `json:"loaded"`
		Skipped  string `json:"skipped"`
		Fatal    int    `json:"fatal"`
		Warnings int    `json:"warnings"`
	} `json:"files"`
	Lines []string `json:"lines"`
}

// doctorSettingsView validates the settings files of dir with the
// sxh-daemon binary (replaced in tests): the validation lives in the
// daemon's settings package, which the client does not link (ARCH-01).
var doctorSettingsView = func(ctx context.Context, dir string) (*doctorView, error) {
	bin, err := daemonlink.FindDaemon()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, bin, "doctor-settings", dir)
	cmd.Stderr = io.Discard
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s doctor-settings: %v", bin, err)
	}
	var v doctorView
	if err := json.Unmarshal(out, &v); err != nil {
		return nil, fmt.Errorf("%s doctor-settings: %v", bin, err)
	}
	return &v, nil
}
