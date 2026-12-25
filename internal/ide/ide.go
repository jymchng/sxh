// Package ide finds the editors /ide can connect to (Claude Code
// 2.1.337's IDE detection). Editor extensions announce themselves with
// lock files, <port>.lock, in the ide/ folder of the home (sxh's, and
// Claude Code's, where the editor extensions write them): {pid,
// workspaceFolders, ideName, transport ("ws" or "sse"), authToken,
// runningInWindows}. An editor is valid when one of its workspace folders
// holds the current folder; the others are listed as "not open in the
// current directory". The connection is the session's MCP server "ide".
package ide

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/sxhhome"
)

// ServerName is the session MCP server of the connected editor.
const ServerName = "ide"

// AuthHeader carries the lock file's token.
const AuthHeader = "X-Claude-Code-Ide-Authorization"

// Editor is one running editor.
type Editor struct {
	Name      string
	Port      int
	PID       int
	URL       string
	Transport string // "ws" or "sse"
	AuthToken string
	Folders   []string
	// RunningInWindows: the editor runs in Windows (its lock file's
	// runningInWindows): in WSL it is given Windows paths.
	RunningInWindows bool
	// Valid: a workspace folder holds the current folder.
	Valid bool
}

type lock struct {
	PID              int      `json:"pid"`
	WorkspaceFolders []string `json:"workspaceFolders"`
	IDEName          string   `json:"ideName"`
	Transport        string   `json:"transport"`
	AuthToken        string   `json:"authToken"`
	RunningInWindows bool     `json:"runningInWindows"`
}

// Dirs are the folders holding editor lock files.
func Dirs() []string {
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

var windsurfRE = regexp.MustCompile(`(?i)windsurf`)

// Detect lists the running editors, valid ones (a workspace folder holds
// cwd) and the others, in port order. CLAUDE_CODE_IDE_SKIP_VALID_CHECK
// makes every editor valid.
func Detect(dirs []string, cwd string) []Editor {
	cwd = filepath.Clean(cwd)
	skip := envx.Get("CLAUDE_CODE_IDE_SKIP_VALID_CHECK") != ""
	var out []Editor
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
			var l lock
			if json.Unmarshal(data, &l) != nil || !alive(l.PID) {
				continue
			}
			seen[port] = true
			ed := Editor{Port: port, PID: l.PID, AuthToken: l.AuthToken, Folders: l.WorkspaceFolders, Transport: "ws", RunningInWindows: l.RunningInWindows}
			ed.Name = "IDE"
			if l.IDEName != "" {
				ed.Name = windsurfRE.ReplaceAllString(l.IDEName, "Devin Desktop")
			}
			if l.Transport == "sse" {
				ed.Transport = "sse"
				ed.URL = "http://127.0.0.1:" + strconv.Itoa(port) + "/sse"
			} else {
				ed.URL = "ws://127.0.0.1:" + strconv.Itoa(port)
			}
			ed.Valid = skip || holds(l.WorkspaceFolders, cwd)
			out = append(out, ed)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Port < out[j].Port })
	return out
}

func alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return p.Signal(syscall.Signal(0)) == nil
}

func holds(folders []string, cwd string) bool {
	for _, f := range folders {
		if f == "" {
			continue
		}
		f = filepath.Clean(f)
		if cwd == f || strings.HasPrefix(cwd, f+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// Server is the editor's MCP server entry (the session's dynamic server
// "ide").
func (e Editor) Server() map[string]any {
	srv := map[string]any{"type": e.Transport, "url": e.URL}
	if e.AuthToken != "" {
		srv["headers"] = map[string]string{AuthHeader: e.AuthToken}
	}
	return srv
}

// ServerURL is the url of the "ide" server of a --mcp-config document
// ("" = none).
func ServerURL(mcpConfig string) string {
	var doc struct {
		MCPServers map[string]struct {
			URL string `json:"url"`
		} `json:"mcpServers"`
	}
	if mcpConfig == "" || json.Unmarshal([]byte(mcpConfig), &doc) != nil {
		return ""
	}
	return doc.MCPServers[ServerName].URL
}

// WithServer returns the --mcp-config document with the "ide" server set
// to srv (nil removes it; "" when nothing is left).
func WithServer(mcpConfig string, srv map[string]any) (string, error) {
	doc := map[string]json.RawMessage{}
	if mcpConfig != "" {
		if err := json.Unmarshal([]byte(mcpConfig), &doc); err != nil {
			return "", err
		}
	}
	servers := map[string]json.RawMessage{}
	if raw, ok := doc["mcpServers"]; ok {
		if err := json.Unmarshal(raw, &servers); err != nil {
			return "", err
		}
	}
	if srv == nil {
		delete(servers, ServerName)
	} else {
		b, _ := json.Marshal(srv)
		servers[ServerName] = b
	}
	if len(servers) == 0 {
		delete(doc, "mcpServers")
	} else {
		b, _ := json.Marshal(servers)
		doc["mcpServers"] = b
	}
	if len(doc) == 0 {
		return "", nil
	}
	b, err := json.Marshal(doc)
	return string(b), err
}

// Kind is Claude Code's Kmd: the editor family whose command line opens
// a folder ("vscode", "cursor", "windsurf"; "" = none).
func Kind(name string) string {
	n := strings.ToLower(name)
	switch {
	case strings.Contains(n, "windsurf") || strings.Contains(n, "devin"):
		return "windsurf"
	case strings.Contains(n, "cursor"):
		return "cursor"
	case !strings.Contains(n, "insiders") && (strings.Contains(n, "vscode") || strings.Contains(n, "vs code") ||
		strings.Contains(n, "visual studio code") || strings.Contains(n, "vscodium") || strings.Contains(n, "code - oss")):
		return "vscode"
	}
	return ""
}

// OpenCommand is the command that opens a folder in the editor ("" =
// none): Claude Code's vri.
func OpenCommand(name string) string {
	switch Kind(name) {
	case "vscode":
		if strings.Contains(strings.ToLower(name), "vscodium") {
			return "codium"
		}
		return "code"
	case "cursor":
		return "cursor"
	case "windsurf":
		return "windsurf"
	}
	return ""
}

// Open opens dir in the editor (Claude Code's Un): the editor's command,
// then "code" when that failed and was not already a code command.
func Open(name, dir string) bool {
	cmd := OpenCommand(name)
	if cmd == "" {
		return false
	}
	if exec.Command(cmd, dir).Run() == nil {
		return true
	}
	if !strings.HasPrefix(filepath.Base(cmd), "code") {
		return exec.Command("code", dir).Run() == nil
	}
	return false
}

// InTerminal reports whether sxh runs in an editor's terminal (Claude
// Code's the(): VS Code's family, JetBrains, FORCE_CODE_TERMINAL), and
// whether that editor is a JetBrains one.
func InTerminal() (in, jetbrains bool) {
	if strings.Contains(os.Getenv("TERMINAL_EMULATOR"), "JetBrains") {
		return true, true
	}
	if os.Getenv("TERM_PROGRAM") == "vscode" || os.Getenv("FORCE_CODE_TERMINAL") != "" {
		return true, false
	}
	return false, false
}

// FormatFolders is Claude Code's me: the first two workspace folders,
// relative to cwd when inside it, each cut from the left to its share
// of width, ", …" when there are more.
func FormatFolders(folders []string, cwd string, width int) string {
	if len(folders) == 0 {
		return ""
	}
	shown := folders
	if len(shown) > 2 {
		shown = shown[:2]
	}
	more := len(folders) > 2
	extra := 0
	if more {
		extra = 3
	}
	room := width - (len(shown)-1)*2 - extra
	each := room / len(shown)
	parts := make([]string, len(shown))
	for i, f := range shown {
		if strings.HasPrefix(f, cwd+string(filepath.Separator)) {
			f = f[len(cwd)+1:]
		}
		r := []rune(f)
		if len(r) > each && each > 1 {
			f = "…" + string(r[len(r)-(each-1):])
		}
		parts[i] = f
	}
	s := strings.Join(parts, ", ")
	if more {
		s += ", …"
	}
	return s
}
