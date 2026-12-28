package app

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// /permissions as Claude Code 2.1.337: a rule is added to the settings
// file "Where should this rule be saved?" names (settings.update on
// permissions.<effect>), a rule is deleted after "Delete allow rule?",
// the Workspace tab adds and removes working directories, and when the
// dialog closes the changes are ONE user record joined by newlines (no
// toast per change). With no change nothing is kept ("Permissions dialog
// dismissed" is dropped in fullscreen).
func TestPermissionsChangesAreOneRecord(t *testing.T) {
	roots := []string{"/home/dev/src/lib"}
	f := newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		l.Handle("permission.rules.list", func(any) (any, error) {
			return json.RawMessage(`{"session_id":"ses-1","mode":"default","rules":[
				{"id":"settings:0","source":"settings","rule":"WebFetch","tool_pattern":"WebFetch","scope":"project","effect":"allow","removable":false}]}`), nil
		})
		l.Respond("settings.update", map[string]any{"changed": true})
		l.Handle("workspace.roots", func(any) (any, error) {
			return map[string]any{"primary": "/home/dev/src/calc", "roots": roots}, nil
		})
		l.Handle("session.remove_dir", func(any) (any, error) {
			roots = nil
			return map[string]any{"primary": "/home/dev/src/calc", "removed": "/home/dev/src/lib"}, nil
		})
	}), append([]string{"permission_rules", "settings", "workspace_roots"}, recFeatures...)...)

	// No change: nothing is kept.
	f.command("/permissions")
	f.key("esc")
	if recordCount(f) != 0 {
		t.Fatal("closing without a change recorded")
	}

	f.command("/permissions")
	f.mustContain("sxh won't ask before using allowed tools.", "❯ Add a new rule…", "WebFetch · Project settings")
	f.key("down") // the header has the focus first (Claude Code 2.1.341)
	f.key("enter")
	f.mustContain("Add allow permission rule", "e.g., WebFetch or Bash(ls:*)")
	f.typeText("Bash(npm test *)")
	f.key("enter")
	f.mustContain("Where should this rule be saved?", "Project settings (local)", "Saved in .sxh/settings.local.json")
	f.key("enter") // local
	p := rpcParams(t, f, "settings.update", 0)
	if p["scope"] != "local" || p["key"] != "permissions.allow" || p["op"] != "add" || !reflect.DeepEqual(p["value"], []any{"Bash(npm test *)"}) {
		t.Fatalf("add = %v", p)
	}
	if f.toastText() != "" {
		t.Fatalf("toast %q", f.toastText())
	}
	// Delete the settings rule.
	f.key("down")
	f.key("enter")
	f.mustContain("Delete allow rule?", "sxh stops applying this rule.", "Yes, delete")
	f.key("enter")
	p = rpcParams(t, f, "settings.update", 1)
	if p["scope"] != "project" || p["key"] != "permissions.allow" || p["op"] != "remove" || !reflect.DeepEqual(p["value"], []any{"WebFetch"}) {
		t.Fatalf("delete = %v", p)
	}
	// Ask and Deny intros.
	f.key("right")
	f.mustContain("sxh will always ask for confirmation before using these tools.")
	f.key("right")
	f.mustContain("sxh will always reject requests to use denied tools.")
	// Workspace: remove the additional directory.
	f.key("right")
	f.mustContain("Started in:  ~/src/calc", "Add directory…", "~/src/lib")
	f.key("down")
	f.key("enter")
	f.mustContain("Remove directory from workspace?", "sxh will no longer have access to files in this directory.")
	f.key("enter")
	if p := rpcParams(t, f, "session.remove_dir", 0); p["path"] != "/home/dev/src/lib" {
		t.Fatalf("remove_dir = %v", p)
	}
	if scr := f.screen(); strings.Contains(scr, "No additional working directories") || strings.Contains(scr, "~/src/lib") {
		t.Fatalf("the Workspace tab after the removal:\n%s", scr)
	}
	f.key("esc")
	wantRecord(t, f, "permissions", "", "Added allow rule Bash(npm test *)\nDeleted allow rule WebFetch\nRemoved directory ~/src/lib from workspace", "", false)
	if n := recordCount(f); n != 1 {
		t.Fatalf("%d records", n)
	}
}

// The Recently blocked tab without blocks reads Claude Code's text.
func TestPermissionsEmptyRecentlyBlocked(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Handle("permission.rules.list", func(any) (any, error) {
			return json.RawMessage(`{"session_id":"ses-1","mode":"default","rules":[]}`), nil
		})
		l.Respond("permission.blocked.list", map[string]any{"blocked": []any{}})
	}, "permission_rules", "permission_blocked")
	f.command("/permissions")
	f.key("left")
	f.mustContain("No recent blocks. Commands auto mode blocks will appear here.")
}
