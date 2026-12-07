package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/sxh-io/sxh/internal/sxhhome"
)

// --ide (Claude Code's): connect to the editor at startup when exactly
// one valid editor is available. Editor extensions announce themselves
// with lock files, <port>.lock, in the ide/ folder of the home (sxh's,
// and Claude Code's, where the editor extensions write them):
// {pid, workspaceFolders, ideName, transport ("ws" or "sse"), authToken}.
// An editor is valid when its process runs and one of its workspace
// folders holds the current folder. The connection is the session's MCP
// server "ide" (added to the --mcp-config servers), as in Claude Code.

type ideLock struct {
	PID              int      `json:"pid"`
	WorkspaceFolders []string `json:"workspaceFolders"`
	IDEName          string   `json:"ideName"`
	Transport        string   `json:"transport"`
	AuthToken        string   `json:"authToken"`
	port             int
}

// ideDirs are the folders holding editor lock files.
func ideDirs() []string {
	dirs := []string{sxhhome.Path(sxhhome.IDEDir)}
	cc := os.Getenv("CLAUDE_CONFIG_DIR")
	if cc == "" {
		if home, err := os.UserHomeDir(); err == nil {
			cc = filepath.Join(home, ".claude")
		}
	}
	if cc != "" {
		dirs = append(dirs, filepath.Join(cc, "ide"))
	}
	return dirs
}

// validIDEs lists the editors available for cwd.
func validIDEs(dirs []string, cwd string) []ideLock {
	var out []ideLock
	seen := map[int]bool{}
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if !strings.HasSuffix(name, ".lock") {
				continue
			}
			port, err := strconv.Atoi(strings.TrimSuffix(name, ".lock"))
			if err != nil || port <= 0 || port > 65535 || seen[port] {
				continue
			}
			data, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				continue
			}
			var l ideLock
			if json.Unmarshal(data, &l) != nil || !processAlive(l.PID) || !folderMatch(l.WorkspaceFolders, cwd) {
				continue
			}
			l.port = port
			seen[port] = true
			out = append(out, l)
		}
	}
	return out
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return p.Signal(syscall.Signal(0)) == nil
}

func folderMatch(folders []string, cwd string) bool {
	for _, f := range folders {
		f = filepath.Clean(f)
		if cwd == f || strings.HasPrefix(cwd, f+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// ideMCPConfig is the --mcp-config document of the editor to connect
// to ("" unless exactly one is available).
func ideMCPConfig(dirs []string, cwd string) string {
	list := validIDEs(dirs, cwd)
	if len(list) != 1 {
		return ""
	}
	l := list[0]
	srv := map[string]any{"type": "ws", "url": "ws://127.0.0.1:" + strconv.Itoa(l.port)}
	if l.Transport == "sse" {
		srv = map[string]any{"type": "sse", "url": "http://127.0.0.1:" + strconv.Itoa(l.port) + "/sse"}
	}
	if l.AuthToken != "" {
		srv["headers"] = map[string]string{"X-Claude-Code-Ide-Authorization": l.AuthToken}
	}
	b, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"ide": srv}})
	return string(b)
}
