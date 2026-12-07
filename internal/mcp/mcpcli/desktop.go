package mcpcli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/mcp"
)

// Claude Desktop keeps its MCP servers in claude_desktop_config.json
// ("mcpServers", the same entry shape). Claude Code imports them on a
// Mac and under WSL (from the Windows profile); elsewhere the command
// refuses.

// desktopConfig finds Claude Desktop's file and whether it is read from
// Windows under WSL.
func (e *Env) desktopConfig() (path string, wsl bool, err error) {
	switch e.goos() {
	case "darwin":
		home, herr := os.UserHomeDir()
		if herr != nil {
			return "", false, herr
		}
		return filepath.Join(home, "Library", "Application Support", "Claude", "claude_desktop_config.json"), false, nil
	case "linux":
		if v, rerr := os.ReadFile("/proc/version"); rerr == nil && strings.Contains(strings.ToLower(string(v)), "microsoft") {
			matches, _ := filepath.Glob("/mnt/c/Users/*/AppData/Roaming/Claude/claude_desktop_config.json")
			if user := e.getenv("USER"); user != "" {
				p := filepath.Join("/mnt/c/Users", user, "AppData", "Roaming", "Claude", "claude_desktop_config.json")
				if _, serr := os.Stat(p); serr == nil {
					return p, true, nil
				}
			}
			if len(matches) > 0 {
				return matches[0], true, nil
			}
			return "", true, nil
		}
	}
	return "", false, fmt.Errorf("Unsupported platform - Claude Desktop integration only works on macOS and WSL.")
}

var (
	windowsPathRE = regexp.MustCompile(`^[A-Za-z]:[\\/]|\\`)
	unsetVarRE    = regexp.MustCompile(`%[A-Za-z_][A-Za-z0-9_]*%`)
)

// windowsOnly reports a Desktop entry that cannot run under WSL: a
// Windows path or a %VARIABLE%.
func windowsOnly(raw json.RawMessage) bool {
	var s struct {
		Command string            `json:"command"`
		Args    []string          `json:"args"`
		Env     map[string]string `json:"env"`
	}
	if json.Unmarshal(raw, &s) != nil {
		return false
	}
	vals := append([]string{s.Command}, s.Args...)
	for _, v := range s.Env {
		vals = append(vals, v)
	}
	for _, v := range vals {
		if windowsPathRE.MatchString(v) || unsetVarRE.MatchString(v) {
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

func cmdDesktop(_ context.Context, p parsed, e *Env) error {
	scope, err := mcp.ParseScope(p.value("scope"))
	if err != nil {
		return e.fail(err.Error())
	}
	path, wsl, err := e.desktopConfig()
	if err != nil {
		return e.fail(err.Error())
	}
	servers := mcp.Object{}
	var leftOut []string
	if data, rerr := os.ReadFile(path); rerr == nil && path != "" {
		doc, perr := mcp.ParseObject(data)
		if perr == nil {
			if raw, ok := doc.Get("mcpServers"); ok {
				all, _ := mcp.ParseObject(raw)
				for _, f := range all {
					if wsl && windowsOnly(f.Value) {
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
			return e.fail(leftMsg)
		}
		fmt.Fprintln(e.Stdout, "No MCP servers found in the Claude Desktop config, or the file doesn't exist.")
		return nil
	}
	if leftMsg != "" {
		fmt.Fprintf(e.Stdout, "Warning: %s\n", leftMsg)
	}
	st := e.store()
	taken := map[string]bool{}
	for _, n := range st.Names(scope) {
		taken[n] = true
	}
	names := servers.Keys()
	selected := names
	if e.StdinTTY && e.Stdin != nil {
		fmt.Fprintf(e.Stdout, "Import MCP servers from Claude Desktop\nFound %d MCP %s in Claude Desktop.\n", len(names), plural(len(names), "server"))
		anyTaken := false
		for i, n := range names {
			mark := ""
			if taken[n] {
				mark, anyTaken = " (already exists)", true
			}
			fmt.Fprintf(e.Stdout, "  %d. %s%s\n", i+1, n, mark)
		}
		if anyTaken {
			fmt.Fprintln(e.Stdout, "Some of these names are taken. If selected, those servers get a number added to the name.")
		}
		fmt.Fprint(e.Stdout, "Which servers do you want to import? (numbers separated by spaces; Enter imports those not taken; q cancels) ")
		line, _ := bufio.NewReader(e.Stdin).ReadString('\n')
		line = strings.TrimSpace(line)
		switch {
		case line == "q":
			fmt.Fprintln(e.Stdout, "\nNo servers were imported.")
			return nil
		case line == "":
			selected = nil
			for _, n := range names {
				if !taken[n] {
					selected = append(selected, n)
				}
			}
		default:
			selected = nil
			for _, f := range strings.Fields(line) {
				i, cerr := strconv.Atoi(f)
				if cerr != nil || i < 1 || i > len(names) {
					return e.fail(fmt.Sprintf("Not a server number: %s", f))
				}
				selected = append(selected, names[i-1])
			}
		}
	}
	imported, failed := 0, 0
	for _, n := range selected {
		raw, _ := servers.Get(n)
		target := n
		if taken[n] {
			for i := 1; ; i++ {
				c := fmt.Sprintf("%s_%d", n, i)
				if !taken[c] && !servers.Has(c) {
					target = c
					break
				}
			}
		}
		if _, err := e.addServer(target, raw, scope); err != nil {
			fmt.Fprintf(e.Stdout, "\nCould not import %s: %v\n", n, err)
			failed++
			continue
		}
		taken[target] = true
		imported++
	}
	if imported > 0 {
		fmt.Fprintf(e.Stdout, "\nImported %d MCP %s to %s config.\n", imported, plural(imported, "server"), scope)
	} else {
		fmt.Fprintln(e.Stdout, "\nNo servers were imported.")
	}
	if failed > 0 {
		return exitError{1}
	}
	return nil
}
