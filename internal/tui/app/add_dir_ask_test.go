package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// TOOL-75: /add-dir <path> checks the path first, then asks Claude Code's
// "Yes, for this session / Yes, and remember this directory / No".
func TestAddDirAsksFirst(t *testing.T) {
	var saved []any
	f := newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		l.Handle("session.add_dir", func(p any) (any, error) {
			m := p.(map[string]any)
			path := m["path"].(string)
			if path == "/nope" {
				return nil, &daemonlink.RPCError{Code: -32602, Message: "Path /nope was not found."}
			}
			return map[string]any{"primary": "/home/dev/src/calc", "roots": []string{}, "added": path}, nil
		})
		l.Handle("settings.update", func(p any) (any, error) {
			saved = append(saved, p.(map[string]any)["value"])
			return map[string]any{"scope": "local", "changed": true}, nil
		})
	}), append([]string{"workspace_roots", "add_dir_check"}, recFeatures...)...)

	f.command("/add-dir /nope")
	wantRecord(t, f, "add-dir", "/nope", "Path /nope was not found.", "", false)
	if f.topID() != "" {
		t.Fatalf("a bad path asked: top %q", f.topID())
	}

	f.command("/add-dir /opt/lib")
	if f.topID() != addDirAskID {
		t.Fatalf("top %q", f.topID())
	}
	f.mustContain("Add directory to workspace", "/opt/lib", "Yes, for this session", "Yes, and remember this directory", "No")
	f.key("esc")
	wantRecord(t, f, "add-dir", "/opt/lib", "Did not add /opt/lib as a working directory.", "", false)

	f.command("/add-dir /opt/lib")
	f.key("enter")
	wantRecord(t, f, "add-dir", "/opt/lib", "Added /opt/lib as a working directory for this session · /permissions to manage", "", false)
	if len(saved) != 0 {
		t.Fatal("a session-only addition was saved")
	}

	f.command("/add-dir /opt/lib")
	f.key("down")
	f.key("enter")
	wantRecord(t, f, "add-dir", "/opt/lib", "Added /opt/lib as a working directory and saved to local settings · /permissions to manage", "", false)
	if len(saved) != 1 {
		t.Fatalf("settings.update calls: %v", saved)
	}
	n := 0
	for _, c := range f.link.CallsTo("session.add_dir") {
		if len(c.Args) > 0 && strings.Contains(fmt.Sprint(c.Args[len(c.Args)-1]), "check:true") {
			n++
		}
	}
	if n != 4 {
		t.Fatalf("check calls = %d", n)
	}
}

// TOOL-76: the /add-dir dialog completes directory names.
func TestDirSuggest(t *testing.T) {
	base := t.TempDir()
	for _, d := range []string{"alpha", "Alps", "beta", ".hidden"} {
		if err := os.Mkdir(filepath.Join(base, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(base, "alfile"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	got := dirSuggest("al", base, "")
	if len(got) != 2 || got[0].Display != "Alps/" || got[1].Display != "alpha/" || got[1].Value != filepath.Join(base, "alpha")+"/" {
		t.Fatalf("al: %+v", got)
	}
	if got := dirSuggest(base+"/b", "/", ""); len(got) != 1 || got[0].Display != "beta/" {
		t.Fatalf("abs: %+v", got)
	}
	if got := dirSuggest(".", base, ""); len(got) != 0 {
		t.Fatalf("hidden shown: %+v", got)
	}
}

func TestAddDirDialogTabCompletes(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(nil), append([]string{"workspace_roots"}, recFeatures...)...)
	dir := shortTempDir(t) // the completed path is read off an 80-column field
	if err := os.Mkdir(filepath.Join(dir, "project"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.command("/add-dir")
	f.typeText(dir + "/pro")
	f.mustContain("project/", "tab to complete")
	f.key("tab")
	f.mustContain(dir + "/project/")
	if !strings.Contains(f.screen(), "Directory path") {
		t.Fatalf("no field label:\n%s", f.screen())
	}
}

// Claude Code asks "Adding a new directory:" before an untrusted
// directory is added; "No, leave it out" keeps "Did not add <path> as a
// working directory." with the path as typed.
func TestAddDirAsksForTrust(t *testing.T) {
	trusted := false
	f := newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		l.Handle("session.add_dir", func(p any) (any, error) {
			return map[string]any{"primary": "/home/dev/src/calc", "roots": []string{}, "added": p.(map[string]any)["path"]}, nil
		})
		l.Handle("workspace.trust.get", func(any) (any, error) {
			return map[string]any{"path": "/opt/lib", "trusted": trusted, "required": true, "repo_root": "/opt",
				"disclosures": map[string]any{"allow_rules": map[string]any{"count": 2, "items": []string{"Bash(make *)", "Read"}, "sources": []string{".sxh/settings.json"}},
					"additional_directories": map[string]any{"count": 0, "items": []string{}, "sources": []string{}},
					"hook_sources":           []string{".sxh/settings.json"}, "command_helper_sources": []string{}, "settings_files": []string{".sxh/settings.json"}}}, nil
		})
		l.Handle("workspace.trust.set", func(any) (any, error) {
			trusted = true
			return map[string]any{"path": "/opt/lib", "trusted": true}, nil
		})
	}), append([]string{"workspace_roots", "add_dir_check", "workspace_trust"}, recFeatures...)...)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/add-dir /opt/lib")
	if f.topID() != addDirTrustID {
		t.Fatalf("top %q", f.topID())
	}
	// Claude Code 2.1.341 (live, captures/cc-2.1.341/slash-mz/cc-add-dir-*):
	// the folder's settings are not named (they do not apply to an added
	// directory), and the guide follows the paragraph after a blank line.
	f.mustContain("Adding a new directory:", "/opt/lib", "This directory is part of the repository at /opt.",
		"Your answer holds for this session.", "everything below it.\n\n   Security guide\n\n   ❯ No, leave it out", "Yes, add it")
	for _, no := range []string{"1. No", "pre-approves", "configures hooks", "These will apply", "Trusting it loads"} {
		if strings.Contains(f.screen(), no) {
			t.Fatalf("%q in:\n%s", no, f.screen())
		}
	}
	f.key("2") // no numbers: a digit decides nothing
	if f.topID() != addDirTrustID {
		t.Fatalf("a digit answered: top %q", f.topID())
	}
	f.key("enter") // "No, leave it out" has the focus
	wantRecord(t, f, "add-dir", "/opt/lib", "Did not add /opt/lib as a working directory.", "", false)
	f.command("/add-dir /opt/lib")
	f.key("down")
	f.key("enter")
	if !trusted || f.topID() != addDirAskID {
		t.Fatalf("trusted %v top %q", trusted, f.topID())
	}
}
