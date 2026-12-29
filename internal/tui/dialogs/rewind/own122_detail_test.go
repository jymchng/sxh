package rewind

import "testing"

// Claude Code 2.1.358 (live): a prompt cancelled before any output reads
// `No code changes` in the rewind list. sxh read `No code changes ·
// cancelled`. Other ends keep their word.
func TestCancelledPromptHasNoWord(t *testing.T) {
	if got := detail(Checkpoint{Status: "CANCELLED"}); got != "No code changes" {
		t.Fatalf("cancelled: %q", got)
	}
	if got := detail(Checkpoint{Status: "FAILED"}); got != "No code changes · failed" {
		t.Fatalf("failed: %q", got)
	}
	if got := detail(Checkpoint{Status: "COMPLETED"}); got != "No code changes" {
		t.Fatalf("completed: %q", got)
	}
}
