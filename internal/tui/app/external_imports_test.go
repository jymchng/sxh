package app

import (
	"context"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	cfgdlg "github.com/sxh-io/sxh/internal/tui/dialogs/config"
)

// The question is asked once, only about files that exist, and only where
// the daemon has it.
func TestExternalImportsNeeded(t *testing.T) {
	caps := daemonlink.CapabilitiesFrom("1", nil, []string{featureExternalImports})
	for _, c := range []struct {
		reply map[string]any
		want  bool
	}{
		{map[string]any{"files": []string{"/o/x.md"}}, true},
		{map[string]any{"files": []string{}}, false},
		{map[string]any{"files": []string{"/o/x.md"}, "asked": true}, false},
		{map[string]any{"files": []string{"/o/x.md"}, "approved": true}, false},
	} {
		l := daemonlink.NewFake()
		l.Respond("workspace.imports.get", c.reply)
		if _, need, err := ExternalImportsNeeded(context.Background(), l, caps, "/w"); err != nil || need != c.want {
			t.Errorf("%v: need %v %v", c.reply, need, err)
		}
	}
	l := daemonlink.NewFake()
	if _, need, err := ExternalImportsNeeded(context.Background(), l, daemonlink.CapabilitiesFrom("1", nil, nil), "/w"); need || err != nil || len(l.CallsTo("workspace.imports.get")) != 0 {
		t.Error("asked a daemon without the feature")
	}
}

// /config's "External CLAUDE.md includes" (Claude Code 2.1.354): shown for
// a project with such imports, Enter opens the question, the answer is
// noted when the dialog closes.
func TestConfigExternalImportsRow(t *testing.T) {
	f := plainCfg(t)
	row := func() string {
		for _, r := range f.m.settingRows() {
			if r.Label == "External CLAUDE.md includes" {
				return r.Shown()
			}
		}
		return "none"
	}
	if row() != "none" {
		t.Fatal("the row is shown without external imports")
	}
	externalImportsOf(f.m).info = ExternalImports{Files: []string{"/o/x.md"}, Asked: true}
	if row() != "off" {
		t.Fatalf("row = %s", row())
	}
	f.link.Respond("workspace.imports.get", map[string]any{"files": []string{"/o/x.md"}, "asked": true})
	f.link.Respond("workspace.imports.set", map[string]any{"files": []string{"/o/x.md"}, "approved": true, "asked": true})
	f.command("/config")
	f.send(cfgdlg.Opened{Key: "showExternalIncludesDialog"})
	if f.topID() != dialogs.ExternalImportsID {
		t.Fatalf("top dialog %q", f.topID())
	}
	f.send(dialogs.ExternalImportsMsg{Approved: true})
	calls := f.link.CallsTo("workspace.imports.set")
	if len(calls) != 1 || row() != "on" || f.topID() != cfgdlg.ID {
		t.Fatalf("calls %v, row %s, top %q", calls, row(), f.topID())
	}
	if o := f.m.opener(cfgdlg.ID); o == nil || !strings.Contains(strings.Join(o.changes, "\n"), "Set External CLAUDE.md includes to **on**") {
		t.Fatalf("no note of the change: %+v", o)
	}
}
