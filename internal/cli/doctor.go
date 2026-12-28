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
	for _, l := range updaterLines(ctx) {
		fmt.Fprintln(w, l)
	}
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
	// Each provider's key: where it comes from, whether sxh-daemon has
	// it, and the command that fixes it (values never; this shell's are
	// compared by salted hash).
	if cfg != nil && !cfg.Unconfigured() {
		if rows, _, err := keyRows(ctx, c, cfg); err == nil && len(rows) > 0 {
			fmt.Fprintln(w)
			fmt.Fprintln(w, "API keys")
			for _, r := range rows {
				fmt.Fprintln(w, "- "+keyLine(r))
				switch {
				case r.OriginMismatch && r.Origin == "":
					warnings = append(warnings, fmt.Sprintf("the base URL of provider %s cannot be parsed, so its stored key is not sent\n  Fix: correct baseUrl in the settings", r.Name))
				case r.OriginMismatch:
					warnings = append(warnings, fmt.Sprintf("the key stored for %s was stored for %s, but the provider now sends to %s, so it is not sent\n  Fix: if %s is right, sxh auth set %s", r.Name, r.StoredOrigin, r.Origin, r.Origin, r.Name))
				case r.Unbound:
					warnings = append(warnings, fmt.Sprintf("the key stored for %s is bound to no endpoint (stored before sxh recorded one), so it goes wherever the provider points\n  Fix: sxh auth set %s (stores it again, bound to %s)", r.Name, r.Name, r.Origin))
				case r.Source == "none":
					warnings = append(warnings, fmt.Sprintf("provider %s has no API key\n  Fix: %s", r.Name, keyFix(r)))
				case r.Daemon && r.Env != "" && r.InShell && !r.InDaemon && r.Source != "headers":
					warnings = append(warnings, fmt.Sprintf("this shell has $%s but sxh-daemon does not\n  Fix: sxh daemon restart (it carries the provider key variables of this shell)", r.Env))
				case r.Daemon && r.SameAsShell != nil && !*r.SameAsShell:
					warnings = append(warnings, fmt.Sprintf("$%s differs between this shell and sxh-daemon\n  Fix: sxh daemon restart (it carries the provider key variables of this shell)", r.Env))
				}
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
		warnings = append(warnings, sandboxWarnings(view)...)
	} else {
		warnings = append(warnings, "the settings files were not checked: "+err.Error())
	}

	// Checks of the machine itself (Claude Code 2.1.352).
	if lines := machineLines(ctx, cwd); len(lines) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "This machine")
		for _, l := range lines {
			fmt.Fprintln(w, l)
		}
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
	// Claude Code 2.1.358 ends with where the fuller check is.
	fmt.Fprintln(w)
	fmt.Fprintln(w, "For a full setup checkup that can also fix issues, run /doctor in an sxh session on this machine.")
	return status
}

// updaterLines are the lines of Claude Code's doctor about how sxh was
// installed and whether it updates itself (2.1.358, live):
//
//	Config install method: native
//	Auto-updates: disabled (set by env: DISABLE_AUTOUPDATER)
//	Auto-update channel: latest
//
// The method is installMethod of the global file ("not set" without
// it); the reason is AutoUpdateOff's, worded as Claude Code words it.
func updaterLines(ctx context.Context) []string {
	g := autoUpdateGlobal()
	method := "not set"
	if g != nil {
		var m string
		if json.Unmarshal(g.Raw(sxhhome.KeyInstallMethod), &m) == nil && m != "" {
			method = m
		}
	}
	u, _ := ReadUpdaterSettings(ctx, "")
	updates := "enabled"
	switch why := AutoUpdateOff(os.Getenv, u, g); why {
	case "":
	case "config", "development build":
		updates = "disabled (" + why + ")"
	default:
		updates = "disabled (set by env: " + why + ")"
	}
	channel := "latest"
	if u != nil && u.AutoUpdatesChannel != "" {
		channel = u.AutoUpdatesChannel
	}
	return []string{"Config install method: " + method, "Auto-updates: " + updates, "Auto-update channel: " + channel}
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
	case "stored":
		return "stored key (sxh auth set)"
	}
	return "none"
}

// ---- auth ----

const noSignIn = "sxh has no account sign-in: each provider authenticates with apiKeyEnv, apiKeyHelper or headers in ~/.sxh/settings.json, or a key stored with `sxh auth set <provider>` (see `sxh auth status`)"

func authCommand() *cmdline.Command {
	return &cmdline.Command{
		Name: "auth", Summary: "Manage authentication", HelpCommand: true,
		Commands: []*cmdline.Command{
			{Name: "login", Summary: "Not available in sxh: providers authenticate with apiKeyEnv or apiKeyHelper in ~/.sxh/settings.json",
				Options: []*cmdline.Option{opt("--claudeai", "Accepted for Claude Code compatibility"), opt("--console", "Accepted for Claude Code compatibility"),
					opt("--email <email>", "Accepted for Claude Code compatibility"), opt("--sso", "Accepted for Claude Code compatibility"),
					// Hidden, as in Claude Code 2.1.351; managed settings with
					// inferenceIdpOidc make login sign in to the gateway either way.
					{Flags: "--organization-gateway", Desc: "Sign in to the gateway that managed settings name (inferenceIdpOidc)", Hidden: true}},
				Run: authLoginRun},
			{Name: "logout", Summary: "Not available in sxh: providers authenticate with apiKeyEnv or apiKeyHelper in ~/.sxh/settings.json",
				Options: []*cmdline.Option{{Flags: "--json", Desc: "Write the result as one JSON line", Hidden: true}},
				Run:     authLogoutRun},
			{Name: "status", Summary: "Show authentication status",
				Options: []*cmdline.Option{opt("--json", "Output as JSON (default)"), opt("--text", "Output as plain text")},
				Run:     authStatusRun},
			authSetCommand(), authRemoveCommand(),
		},
	}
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
