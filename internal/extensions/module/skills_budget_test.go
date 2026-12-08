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
	if len(got) > 20000 || !strings.HasSuffix(got, skillTruncated) || !strings.HasPrefix(got, "éé") {
		t.Fatalf("cut skill: %d bytes, %q", len(got), got[len(got)-120:])
	}
}
