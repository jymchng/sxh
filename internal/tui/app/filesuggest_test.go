package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/prefs"
)

// CONF-165: fileSuggestion {type: command} replaces workspace.files for
// "@" completion: stdin carries the query, stdout lists the paths.
func TestFileSuggestionCommand(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.json")
	link := newScriptLink("workspace_files")
	link.on("workspace.files", func(p map[string]any) (any, error) {
		if p["include_dirs"] != true {
			return map[string]any{}, nil // the file of the `Try "…"` example
		}
		t.Error("workspace.files called with a fileSuggestion command")
		return map[string]any{}, nil
	})
	f := newFixtureWith(t, fixtureOpts{link: link})
	cmd := "cat > '" + in + "'; printf 'lib/alpha.go\\n\\n  lib/beta.go  \\n'"
	raw, _ := json.Marshal(map[string]any{"type": "command", "command": cmd})
	f.m.prefs = f.m.prefs.With(prefs.FileSuggestion, json.RawMessage(raw))
	f.typeText("read @lib")
	scr := f.screen()
	if !strings.Contains(scr, "lib/alpha.go") || !strings.Contains(scr, "lib/beta.go") {
		t.Fatalf("menu:\n%s", scr)
	}
	b, err := os.ReadFile(in)
	if err != nil || !strings.Contains(string(b), `"query":"lib"`) {
		t.Fatalf("stdin = %s (%v)", b, err)
	}

}

// CONF-166: respectGitignore false asks workspace.files for ignored
// files too.
func TestRespectGitignoreReachesWorkspaceFiles(t *testing.T) {
	link := newScriptLink("workspace_files", "workspace_files_ignored")
	link.on("workspace.files", ok(map[string]any{"files": []map[string]any{}}))
	f := newFixtureWith(t, fixtureOpts{link: link})
	f.m.prefs = f.m.prefs.With(prefs.RespectGitignore, false)
	f.typeText("@x")
	calls := link.callsTo("workspace.files")
	if len(calls) == 0 || calls[len(calls)-1].params["respect_gitignore"] != false {
		t.Fatalf("calls %+v", calls)
	}
}
