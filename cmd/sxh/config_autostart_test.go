package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/cli"
	"github.com/sxh-io/sxh/internal/sxhhome"
)

// The commands that start sxh-daemon on their own (`sxh auto-mode`,
// `sxh purge`) obey sxhTui.autostart of the user settings, as sxh does.
func TestCliAutostartFollowsThePreference(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SXH_CONFIG_DIR", dir)
	if !cli.AutostartAllowed() {
		t.Fatal("autostart is on by default")
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"sxhTui":{"autostart":false}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if cli.AutostartAllowed() {
		t.Fatal("sxhTui.autostart false ignored")
	}
}

// A -p run is not a counted start and does not complete the first-run
// steps, as Claude Code 2.1.358: only the first-start stamp is written.
func TestPrintStartupIsNotCounted(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SXH_CONFIG_DIR", dir)
	recordPrintStartup()
	g, err := sxhhome.Default().ReadGlobal()
	if err != nil {
		t.Fatal(err)
	}
	if g.NumStartups != 0 || g.HasCompletedOnboarding || g.FirstStartTime == "" || g.FirstStartVersion == "" || g.MigrationVersion != sxhhome.CurrentMigrationVersion {
		t.Fatalf("after -p on a new home: %+v", g)
	}
	if onboardingDone() {
		t.Fatal("-p completed the first-run steps")
	}
	first := g.FirstStartTime
	recordStartup(true)
	recordPrintStartup()
	if g, _ = sxhhome.Default().ReadGlobal(); g.NumStartups != 1 || !g.HasCompletedOnboarding || g.FirstStartTime != first {
		t.Fatalf("after an interactive start and another -p: %+v", g)
	}
}
