package tui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// OWN-063: a skill written to disk while the TUI runs joins the "/"
// menu without a restart and without /reload-skills, as Claude Code
// 2.1.346's skill watcher reloads its commands live; an edit and a
// removal follow too.

// writeUserSkill writes a skill into the daemon's user skills folder.
func writeUserSkill(t *testing.T, f *fixture, name, description string) string {
	t.Helper()
	dir := filepath.Join(f.d.Dir, "home", ".sxh", "skills", name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := "---\nname: " + name + "\ndescription: " + description + "\n---\nDo it.\n"
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestSkillOnDiskJoinsTheMenu(t *testing.T) {
	f := newFixture(t)
	term := f.start(normal)

	term.Type("/fresh")
	term.WaitFor("No commands match")
	dir := writeUserSkill(t, f, "fresh-skill", "Fresh skill written while running")
	// The menu follows while it is open.
	term.WaitFor(harness.All("/fresh-skill", "Fresh skill written while running (user)"))
	term.Checkpoint("skill-watch-added")

	writeUserSkill(t, f, "fresh-skill", "Edited on disk")
	term.WaitFor("Edited on disk (user)")

	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	term.WaitFor(harness.All("No commands match", harness.Not("Edited on disk")))
	term.Send(harness.KeyEsc)
}

// /reload-skills reports the skills and the menu lists the new one.
func TestReloadSkillsFillsTheMenu(t *testing.T) {
	f := newFixture(t)
	term := f.start(normal)
	writeUserSkill(t, f, "manual-skill", "Loaded by reload-skills")
	submit(term, "/reload-skills")
	term.WaitFor("Reloaded skills:")
	waitIdle(term)
	term.Type("/manual")
	term.WaitFor(harness.All("/manual-skill", "Loaded by reload-skills (user)"))
	term.Send(harness.KeyEsc)
}
