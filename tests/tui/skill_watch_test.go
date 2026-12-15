package tui

import (
	"os"
	"path/filepath"
	"regexp"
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

// OWN-069: a skill that joined the listing is announced right under the
// prompt of the next turn, "⎿  1 skill available" with no blank row
// above it, as Claude Code 2.1.341 draws it (captures
// cc-2.1.341/slash-a-l/add-dir-skills.txt, skill-invocation/
// 13-queued-done.txt); a blank row then comes before the answer.
func TestSkillsAvailableRowUnderThePrompt(t *testing.T) {
	f := newFixture(t)
	term := f.start(normal)
	submit(term, "hello there")
	waitIdle(term)
	writeUserSkill(t, f, "row-skill", "Announced under the prompt")
	// The watcher has the skill once the menu lists it.
	term.Type("/row-sk")
	term.WaitFor("/row-skill")
	for range len("/row-sk") {
		term.Send(harness.KeyBackspace)
	}
	term.WaitGone("/row-skill")
	submit(term, "hello again")
	row := regexp.MustCompile(`(?m)^❯ hello again[ ]*\n  ⎿  1 skill available[ ]*\n[ ]*\n● `)
	s := term.WaitFor(row)
	waitIdle(term)
	s = term.Checkpoint("skills-available-row")
	if !row.MatchString(s.String()) {
		t.Fatalf("the row does not hang under the prompt:\n%s", s.Framed())
	}
}
