package main

import (
	"testing"

	"github.com/sxh-io/sxh/internal/history"
)

// The continuation message of a print-mode /compact is the text the
// daemon gives the model (history.SummaryText).
func TestCompactionContentText(t *testing.T) {
	for _, c := range []history.Compaction{
		{Summary: "<analysis>Short.</analysis>\n<summary>Parity summary of the conversation.</summary>", TranscriptPath: "/x/s.jsonl"},
		{Summary: "<summary>\nA\n</summary>", ToolsUsed: []string{"Bash", "Read"}, Kept: true},
	} {
		got := compactionContent{Summary: c.Summary, ToolsUsed: c.ToolsUsed, Kept: c.Kept, TranscriptPath: c.TranscriptPath}.text()
		if want := history.SummaryText(c); got != want {
			t.Errorf("text:\n%q\nwant\n%q", got, want)
		}
	}
}

func TestCCRetryError(t *testing.T) {
	for kind, want := range map[string]string{"server": "server_error", "rate_limit": "rate_limit", "overloaded": "overloaded", "network": "unknown"} {
		if got := ccRetryError(kind); got != want {
			t.Errorf("%s: %s, want %s", kind, got, want)
		}
	}
}
