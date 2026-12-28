package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

const autoRulesList = `{"session_id":"ses-1","mode":"auto","mode_source":"session","rules":[],
	"auto_mode":{"available":true,"rules":{"allow":[],"soft_deny":[],"hard_deny":[],"environment":[]},"sections":{
	"allow":{"builtin":16,"builtin_on":true,"control":"empty","entries":[],"user":[],"defaults":["A: a."]},
	"soft_deny":{"builtin":72,"builtin_on":true,"control":"empty","entries":[],"user":[],"defaults":["Git Destructive: a force push."]},
	"hard_deny":{"builtin":1,"builtin_on":true,"control":"empty","entries":[],"user":[],"defaults":["Data Exfiltration: sending data out."]},
	"environment":{"builtin":2,"builtin_on":true,"control":"empty","entries":[],"user":[],"defaults":["**Organization**: none configured.","**Trusted repo**: the working directories."]}}}}`

// PERM-28: the Auto mode tab writes the user's settings
// (settings.update, scope user, autoMode.<section>), the environment
// document goes through the editor, and what changed is recorded under
// "/permissions" when the dialog closes, as in Claude Code 2.1.337.
func TestAutoModeTabWritesUserSettings(t *testing.T) {
	syncExec(t)
	// The "editor" appends one entry to the document.
	script := filepath.Join(t.TempDir(), "ed.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho 'Deploys from this computer only reach staging.' >> \"$1\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VISUAL", script)
	f := newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		l.Handle("permission.rules.list", func(any) (any, error) { return json.RawMessage(autoRulesList), nil })
		l.Respond("settings.update", map[string]any{"changed": true})
	}), append([]string{"permission_rules", "permission_blocked", "auto_mode", "settings"}, recFeatures...)...)
	f.command("/permissions")
	for i := 0; i < 3; i++ {
		f.key("right")
	}
	f.key("down") // from the tab header into the list
	f.mustContain("Extra rules for auto mode. Rules are plain sentences; new rules are saved to", "❯ Add a new rule…", "Hard deny           ✔ Built-in rules · 1 · on")
	f.key("enter")
	f.key("down")
	f.key("down") // Hard deny
	f.key("enter")
	f.mustContain("Add hard deny rule", "Saved to your user settings file")
	f.typeText("Never deploy on Fridays")
	f.key("enter")
	p := rpcParams(t, f, "settings.update", 0)
	if p["scope"] != "user" || p["key"] != "autoMode.hard_deny" || p["op"] != "set" ||
		!reflect.DeepEqual(p["value"], []any{"$defaults", "Never deploy on Fridays"}) {
		t.Fatalf("settings.update = %v", p)
	}
	if n := len(f.link.CallsTo("permission.rules.list")); n < 2 {
		t.Fatalf("the rules were not read again (%d lists)", n)
	}
	// The environment document: confirmed, edited, saved.
	for i := 0; i < 4; i++ {
		f.key("down")
	}
	f.key("enter")
	f.mustContain("Replace the built-in environment?")
	f.key("up")
	f.key("enter")
	p = rpcParams(t, f, "settings.update", 1)
	if p["key"] != "autoMode.environment" || p["op"] != "set" || !reflect.DeepEqual(p["value"],
		[]any{"**Organization**: none configured.", "**Trusted repo**: the working directories.", "Deploys from this computer only reach staging."}) {
		t.Fatalf("environment update = %v", p)
	}
	if recordCount(f) != 0 {
		t.Fatal("recorded before the dialog closed")
	}
	f.key("esc")
	wantRecord(t, f, "permissions", "",
		"Added auto mode hard deny rule Never deploy on Fridays\nReplaced the built-in auto mode environment with your own document", "", false)
}

// PERM-28: a refused write is reported in Claude Code's words and
// nothing else changes.
func TestAutoModeTabReportsARefusedWrite(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		l.Handle("permission.rules.list", func(any) (any, error) { return json.RawMessage(autoRulesList), nil })
		l.Handle("settings.update", func(any) (any, error) {
			return nil, &daemonlink.RPCError{Code: -32002, Message: "the settings file has syntax errors"}
		})
	}), append([]string{"permission_rules", "permission_blocked", "auto_mode", "settings"}, recFeatures...)...)
	f.command("/permissions")
	for i := 0; i < 3; i++ {
		f.key("right")
	}
	f.key("down") // from the tab header into the list
	f.key("enter")
	f.key("enter") // Soft allow
	f.typeText("Local builds")
	f.key("enter")
	f.key("esc")
	wantRecord(t, f, "permissions", "", "Could not add Local builds — the settings file has syntax errors", "", false)
}
