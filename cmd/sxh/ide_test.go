package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// CONF-155: --ide connects to the one editor whose lock file names a
// running process and a workspace folder holding the current folder:
// MCP server "ide" over its transport, with its auth token.
func TestIDELockFiles(t *testing.T) {
	dir := t.TempDir()
	cwd := filepath.Join(t.TempDir(), "proj", "sub")
	write := func(port string, l map[string]any) {
		b, _ := json.Marshal(l)
		if err := os.WriteFile(filepath.Join(dir, port+".lock"), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if ideMCPConfig([]string{dir}, cwd) != "" {
		t.Fatal("no lock file: no IDE")
	}
	write("4100", map[string]any{"pid": os.Getpid(), "workspaceFolders": []string{filepath.Dir(cwd)}, "ideName": "Editor", "transport": "ws", "authToken": "tok"})
	write("4200", map[string]any{"pid": os.Getpid(), "workspaceFolders": []string{"/elsewhere"}, "transport": "ws"})
	write("4300", map[string]any{"pid": 999999999, "workspaceFolders": []string{filepath.Dir(cwd)}, "transport": "ws"})
	got := ideMCPConfig([]string{dir}, cwd)
	if !strings.Contains(got, `"url":"ws://127.0.0.1:4100"`) || !strings.Contains(got, `"X-Claude-Code-Ide-Authorization":"tok"`) || !strings.Contains(got, `"ide":`) {
		t.Fatalf("config %s", got)
	}
	write("4400", map[string]any{"pid": os.Getpid(), "workspaceFolders": []string{filepath.Dir(cwd)}, "transport": "sse"})
	if ideMCPConfig([]string{dir}, cwd) != "" {
		t.Fatal("two editors: no automatic connection")
	}
}
