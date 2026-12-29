package history

import (
	"os"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// The summary request of a conversation that holds an earlier summary,
// as Claude Code 2.1.358 sent it (the second /compact of a session).
func TestSecondSummaryRequestAsClaudeCode358(t *testing.T) {
	raw, err := os.ReadFile("../../docs/cc-parity/captures/cc-2.1.358/automation/second-summary-request.txt")
	if err != nil {
		t.Fatal(err)
	}
	want := string(raw)
	got := summaryGuideFor("", true)
	if !strings.HasSuffix(want, got) {
		t.Fatalf("the request does not end with the guide:\n%s", got)
	}
	if lead := strings.TrimSuffix(want, got); len(lead) > 80 {
		t.Fatalf("the guide is missing its start: %q", lead)
	}
	if strings.Contains(summaryGuideFor("", false), summaryThisRequest) {
		t.Fatal("the first summary request has the passages of the second")
	}
}

// After a compaction the files the session used are named, not attached
// (Claude Code 2.1.358, live): before the summary of an automatic
// compaction, after that of a /compact.
func TestFileNotesBesideTheSummary(t *testing.T) {
	note := `<system-reminder>
Note: the file "/w/a.txt" was read or changed before this conversation was summarized. Its contents are not included here; use the Read tool if you need them.
</system-reminder>`
	for _, auto := range []bool{true, false} {
		it, err := NewCompactionItem("s", "t", Compaction{Summary: "<summary>x</summary>", Automatic: auto, NoteFiles: []string{"/w/a.txt"}})
		if err != nil {
			t.Fatal(err)
		}
		msgs, ok := MapCompaction(*it)
		if !ok || len(msgs) != 1 || len(msgs[0].Blocks) != 2 {
			t.Fatalf("%+v", msgs)
		}
		at := 1
		if auto {
			at = 0
		}
		if got := msgs[0].Blocks[at].(providers.TextBlock).Text; got != note {
			t.Fatalf("automatic %v: %q", auto, got)
		}
	}
	if got := mergeTools([]string{"Read"}, []string{"Bash", "Read"}); strings.Join(got, ",") != "Bash,Read" {
		t.Fatal(got)
	}
}
