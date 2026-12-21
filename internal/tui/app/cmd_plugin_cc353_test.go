package app

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// Claude Code 2.1.353 (captures/cc-2.1.353/plugin-lfs): a plugin
// installed from /plugin whose repository keeps files in Git LFS closes
// the dialog with the install's note before the last sentence: "✓
// Installed lq. Note: "lq" came with Git LFS pointers in place of some
// files. If it doesn't work, ask its author to move them out of Git
// LFS. Plugin is now active.".
func TestPluginDiscoverInstallLFSNote(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		l.Respond("plugin.list", obj{"trusted": true, "marketplaces": []obj{{
			"name": "lfsmk", "source": "directory", "install_location": "/m/lfsmk",
			"plugins": []obj{{"id": "lq@lfsmk", "name": "lq", "description": "lfs plugin"}},
		}}})
		l.Respond("plugin.install", obj{"id": "lq@lfsmk", "scope": "user", "message": `Successfully installed plugin: lq@lfsmk (scope: user). Note: "lq" came with Git LFS pointers in place of some files. If it doesn't work, ask its author to move them out of Git LFS`})
	}), append([]string{"plugins", "plugin_marketplaces"}, recFeatures...)...)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 50})
	f.command("/plugin")
	f.mustContain("[ ] lq")
	f.key("enter")
	f.mustContain("Install for you (user scope)")
	f.key("enter")
	wantRecord(t, f, "plugin", "", `✓ Installed lq. Note: "lq" came with Git LFS pointers in place of some files. If it doesn't work, ask its author to move them out of Git LFS. Plugin is now active.`, "", false)
}

// /plugin validate shows the daemon's report as Claude Code 2.1.353
// prints it in a session when the result carries it ("text").
func TestPluginValidateSessionText(t *testing.T) {
	text := "Validating plugin manifest: /abs/p/.claude-plugin/plugin.json\n\n⚠ Found 1 warning:\n\n  • author: No author information provided. Consider adding author details for plugin attribution.\n\n✔ Validation passed with warnings"
	f := newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		l.Respond("plugin.validate", obj{"path": "/abs/p", "valid": true, "warnings": []string{"author: No author information provided."}, "text": text})
	}), append([]string{"plugins"}, recFeatures...)...)
	f.command("/plugin validate /abs/p")
	wantRecord(t, f, "plugin", "validate /abs/p", text, "", false)
}
