package extmodule

import (
	"strings"
	"testing"
)

// Claude Code's per-skill cut after a compaction (Kzs, COMPACT-19).
func TestTruncateSkill(t *testing.T) {
	short := strings.Repeat("a", 20000)
	if truncateSkill(short) != short {
		t.Fatal("a skill of 5000 tokens was cut")
	}
	long := strings.Repeat("é", 15000)
	got := truncateSkill(long)
	if len(got) > 19900+len(skillTruncated) || !strings.HasSuffix(got, skillTruncated) || !strings.HasPrefix(got, "éé") {
		t.Fatalf("cut skill: %d bytes, %q", len(got), got[len(got)-120:])
	}
	// D347-52 (live 2.1.351): 19900 characters are kept, then 2.1.347's
	// marker; the note names the skills cut short or left out.
	ascii := strings.Repeat("x", 30000)
	if got := truncateSkill(ascii); got != ascii[:19900]+"\n\n[... skill content truncated for compaction. Its Path is a label, not a file. Where the text above names the skill's base directory, the full text is normally in SKILL.md there]" {
		t.Fatalf("cut at %d", len(got))
	}
	if got := skillsCutShort([]string{"big", "other"}); got != "The text of these skills was cut short or left out to save room: big, other. The missing rules still apply, and you cannot see them until you reload. Before any tool call for work that one of them covers, a quick check included, call the Skill tool with its name, once. That call only brings the text back and runs nothing, so it is not the repeat run that you are told to avoid. Finished work needs no reload and no new check." {
		t.Fatal(got)
	}
}
