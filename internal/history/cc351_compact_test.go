package history

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// D347-11 (live 2.1.351): only an automatic compaction in the middle of
// a turn tells Claude to carry on without asking; a manual /compact, an
// idle one or one just before a new prompt does not. The summary then
// ends with the transcript line and a newline.
func TestSummaryResumeOnlyMidTurn(t *testing.T) {
	base := Compaction{Summary: "<summary>S1 summary.</summary>", TranscriptPath: "/p/s.jsonl"}
	manual := SummaryText(base)
	want := "This session is being continued from a previous conversation that ran out of context. The summary below covers the earlier portion of the conversation.\n\n<system-reminder>\n<tools-used-before-summary></tools-used-before-summary>\n</system-reminder>\nSummary:\nS1 summary.\n\nIf you need specific details from before compaction (like exact code snippets, error messages, or content you generated), read the full transcript at: /p/s.jsonl\n"
	if manual != want {
		t.Fatalf("manual:\ngot  %q\nwant %q", manual, want)
	}
	auto := base
	auto.Automatic = true
	if got := SummaryText(auto); got != want+summaryResume {
		t.Fatalf("mid-turn: %q", got)
	}
	for _, c := range []Compaction{{Automatic: true, NoResume: true}, {Automatic: true, Trigger: TriggerIdle}} {
		c.Summary, c.TranscriptPath = base.Summary, base.TranscriptPath
		if got := SummaryText(c); got != want {
			t.Fatalf("%+v: %q", c, got)
		}
	}
}

// S347-03 (live 2.1.351, the second /compact of a session): the prompt
// says the new summary replaces the earlier one.
func TestSummaryPromptReplacesEarlier(t *testing.T) {
	plain := guideFor(SummaryRequest{Messages: []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "hello"}}}}})
	if strings.Contains(plain, "takes the place") || !strings.Contains(plain, "</example>\n\nThe next context cannot see what happened here") {
		t.Fatalf("first compaction: %q", plain[len(plain)-400:])
	}
	earlier := guideFor(SummaryRequest{Messages: []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: SummaryText(Compaction{Summary: "x"})}}}}})
	if !strings.Contains(earlier, "</example>\n\nThis summary takes the place of any such earlier summary, which the next context cannot see either: carry over what is still needed from it. The next context cannot see what happened here, so record in the summary each check that was run and what it showed, pass or fail, and anything you changed that you did not create.\n\nREMINDER: Do NOT call any tools.") {
		t.Fatalf("second compaction: %q", earlier[len(earlier)-600:])
	}
}

// S347-02: the rapid refill note is 2.1.347's text.
func TestRefillNoticeText(t *testing.T) {
	if RefillNotice != "The context filled up again within 3 replies of the compaction before this one. If that came from a large file or a long output, read it in parts (with offset and limit, or a search) and keep outputs short. After 3 such refills in a row the turn is stopped." {
		t.Fatal(RefillNotice)
	}
}
