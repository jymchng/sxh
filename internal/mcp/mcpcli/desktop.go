package mcpcli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/mcp"
)

// Claude Desktop keeps its MCP servers in claude_desktop_config.json
// ("mcpServers", the same entry shape). Claude Code imports them on a
// Mac and under WSL (from the Windows profile); elsewhere the command
// refuses.

// desktopFile is Claude Desktop's configuration file name.
const desktopFile = "claude_desktop_config.json"

// desktopPackages are the Microsoft Store packages of Claude Desktop.
var desktopPackages = []string{"Claude_pzs8sxrjxfjjc", "AnthropicPBC.Claude_fnn82j28hfe8t"}

// isWSL is Claude Code's test: WSL_DISTRO_NAME or WSL_INTEROP, else a
// kernel string that names Microsoft or WSL.
func (e *Env) isWSL() bool {
	if e.getenv("WSL_DISTRO_NAME") != "" || e.getenv("WSL_INTEROP") != "" {
		return true
	}
	v, err := os.ReadFile("/proc/version")
	if err != nil {
		return false
	}
	k := strings.ToLower(string(v))
	return strings.Contains(k, "microsoft") || strings.Contains(k, "wsl")
}

// windowsToWSL turns "C:\\Users\\me" into "/mnt/c/Users/me" ("" if it
// is not a drive path).
func windowsToWSL(p string) string {
	if len(p) < 2 || p[1] != ':' || !(p[0] >= 'a' && p[0] <= 'z' || p[0] >= 'A' && p[0] <= 'Z') {
		return ""
	}
	return "/mnt/" + strings.ToLower(p[:1]) + strings.ReplaceAll(p[2:], "\\", "/")
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// desktopIn finds Claude Desktop's file in a Windows profile.
func desktopIn(profile string) string {
	local := filepath.Join(profile, "AppData", "Local")
	var candidates []string
	for _, pkg := range desktopPackages {
		dir := filepath.Join(local, "Packages", pkg)
		if exists(dir) {
			candidates = append(candidates, filepath.Join(local, "Claude-Data", strings.ToLower(pkg), desktopFile),
				filepath.Join(dir, "LocalCache", "Roaming", "Claude", desktopFile))
		}
	}
	candidates = append(candidates, filepath.Join(profile, "AppData", "Roaming", "Claude", desktopFile))
	for _, c := range candidates {
		if exists(c) {
			return c
		}
	}
	return ""
}

// desktopConfig finds Claude Desktop's file as Claude Code does: on a
// Mac in ~/Library/Application Support/Claude; under WSL in the Windows
// profile (USERPROFILE, else every profile under /mnt/c/Users). path is
// "" when it is not found (Claude Code then reports no servers).
func (e *Env) desktopConfig() (path string, wsl bool, err error) {
	switch {
	case e.goos() == "darwin":
		home, herr := os.UserHomeDir()
		if herr != nil {
			return "", false, herr
		}
		return filepath.Join(home, "Library", "Application Support", "Claude", desktopFile), false, nil
	case e.goos() == "linux" && e.isWSL():
		if profile := windowsToWSL(e.getenv("USERPROFILE")); profile != "" && exists(profile) {
			return desktopIn(profile), true, nil
		}
		entries, _ := os.ReadDir("/mnt/c/Users")
		for _, d := range entries {
			switch d.Name() {
			case "Public", "Default", "Default User", "All Users":
				continue
			}
			if p := desktopIn(filepath.Join("/mnt/c/Users", d.Name())); p != "" {
				return p, true, nil
			}
		}
		return "", true, nil
	}
	return "", false, fmt.Errorf("Unsupported platform - Claude Desktop integration only works on macOS and WSL.")
}

// desktopEntry is the stdio entry of Claude Desktop.
type desktopEntry struct {
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
}

// windowsValue is Claude Code's test of a value that only works on
// Windows: a backslash, a drive path ("C:/"), a "-x:/" option value or
// "%/".
func windowsValue(v string) bool {
	if strings.Contains(v, "\\") || strings.Contains(v, "%/") {
		return true
	}
	word := func(c byte) bool {
		return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
	}
	for i := 0; i+2 < len(v); i++ {
		c := v[i]
		if (c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') && v[i+1] == ':' && v[i+2] == '/' &&
			(i == 0 || !(word(v[i-1]) && v[i-1] != '_')) {
			return true
		}
		if c == '-' && (i == 0 || !(word(v[i-1]) || v[i-1] == '-')) {
			j := i + 1
			for j < len(v) && (word(v[j]) || v[j] == '-') {
				j++
			}
			if j > i+1 && j+1 < len(v) && v[j] == ':' && v[j+1] == '/' {
				return true
			}
		}
	}
	return false
}

// windowsOnly reports a Desktop entry that cannot run under WSL: a
// value that looks like a Windows path, before or after ${VAR}
// expansion, or that names an unset variable.
func (e *Env) windowsOnly(d desktopEntry) bool {
	vals := append([]string{d.Command}, d.Args...)
	for _, v := range d.Env {
		vals = append(vals, v)
	}
	for _, v := range vals {
		expanded, missing := mcp.ExpandString(v, e.lookup)
		if len(missing) > 0 || windowsValue(v) || windowsValue(expanded) {
			return true
		}
	}
	return false
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

func cmdDesktop(ctx context.Context, p parsed, e *Env) error {
	scope, err := mcp.ParseScope(p.value("scope"))
	if err != nil {
		return e.failX(err.Error())
	}
	path, wsl, err := e.desktopConfig()
	if err != nil {
		return e.failX(err.Error())
	}
	servers := mcp.Object{}
	var leftOut []string
	if data, rerr := os.ReadFile(path); rerr == nil && path != "" {
		doc, perr := mcp.ParseObject(data)
		if perr == nil {
			if raw, ok := doc.Get("mcpServers"); ok {
				all, _ := mcp.ParseObject(raw)
				for _, f := range all {
					var d desktopEntry
					if json.Unmarshal(f.Value, &d) != nil || d.Command == "" {
						continue
					}
					if wsl && e.windowsOnly(d) {
						leftOut = append(leftOut, f.Key)
						continue
					}
					servers = servers.Set(f.Key, f.Value)
				}
			}
		}
	}
	if wsl && path != "" {
		fmt.Fprintf(e.Stdout, "Importing from %s\n", path)
	}
	leftMsg := ""
	if len(leftOut) > 0 {
		leftMsg = fmt.Sprintf("Couldn't import %s: A value looks like a Windows path or uses an unset variable. Use `sxh mcp add` with a Linux program and paths like /mnt/c/Users/you.", strings.Join(leftOut, ", "))
	}
	if len(servers) == 0 {
		if leftMsg != "" {
			return e.failX(leftMsg)
		}
		fmt.Fprintln(e.Stdout, "No MCP servers found in the Claude Desktop config, or the file doesn't exist.")
		return nil
	}
	if leftMsg != "" {
		fmt.Fprintln(e.Stdout, e.warning(leftMsg, ""))
	}
	// Names already configured in any scope (Claude Code reads them all).
	taken := map[string]bool{}
	for _, n := range e.load().usable() {
		taken[n] = true
	}
	names := servers.Keys()
	pk := &picker{e: e, names: names, taken: taken}
	for _, n := range names {
		if !taken[n] {
			pk.selected = append(pk.selected, n)
		}
	}
	if e.StdinTTY && e.Stdin != nil {
		if !pk.run(ctx) {
			return nil // Ctrl+C twice: Claude Code exits at once
		}
	}
	if pk.cancelled {
		fmt.Fprint(e.Stdout, "\nNo servers were imported.\n")
		return nil
	}
	imported := 0
	var failures []string
	rename := func(n string) string {
		if !taken[n] {
			return n
		}
		i := 1
		for taken[fmt.Sprintf("%s_%d", n, i)] || servers.Has(fmt.Sprintf("%s_%d", n, i)) {
			i++
		}
		return fmt.Sprintf("%s_%d", n, i)
	}
	for _, n := range names {
		if !pk.isSelected(n) {
			continue
		}
		raw, _ := servers.Get(n)
		target := rename(n)
		if _, err := e.addServer(target, raw, scope); err != nil {
			failures = append(failures, fmt.Sprintf("Could not import %s: %v", n, err))
			continue
		}
		taken[target] = true
		imported++
	}
	if imported > 0 {
		fmt.Fprintf(e.Stdout, "\n%s\n", e.paint(colSuccess, fmt.Sprintf("Imported %d MCP %s to %s config.", imported, plural(imported, "server"), scope)))
	} else {
		fmt.Fprint(e.Stdout, "\nNo servers were imported.\n")
	}
	for _, f := range failures {
		fmt.Fprintf(e.Stdout, "\n%s\n", e.paint(colError, f))
	}
	if len(failures) > 0 {
		return exitError{1}
	}
	return nil
}
