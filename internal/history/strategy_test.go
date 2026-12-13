package history

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers"
)

func strategyItem(seq int64, typ conversation.ItemType, id string, content map[string]any) conversation.Item {
	raw, _ := json.Marshal(content)
	return conversation.Item{ID: id, Seq: seq, Type: typ, Content: raw}
}

// Rounds cut as Claude Code's zne (COMPACT-08): a round starts at each
// model response; tool calls of a response, their results and the
// prompts after a response stay in its round.
func TestRounds(t *testing.T) {
	items := []conversation.Item{
		strategyItem(1, conversation.UserMessage, "u1", map[string]any{"text": "q1"}),
		strategyItem(2, conversation.Reasoning, "r1", map[string]any{"text": "thinking"}),
		strategyItem(3, conversation.AssistantMessage, "a1", map[string]any{"text": "looking"}),
		strategyItem(4, conversation.ToolCall, "c1", map[string]any{"call_id": "x", "response_id": "a1"}),
		strategyItem(5, conversation.ToolCall, "c2", map[string]any{"call_id": "y", "response_id": "a1"}),
		strategyItem(6, conversation.ToolResult, "t1", map[string]any{"call_id": "x"}),
		strategyItem(7, conversation.ToolResult, "t2", map[string]any{"call_id": "y"}),
		// A tool-only response: its calls name the response.
		strategyItem(8, conversation.ToolCall, "c3", map[string]any{"call_id": "z", "response_id": "a2"}),
		strategyItem(9, conversation.ToolResult, "t3", map[string]any{"call_id": "z"}),
		strategyItem(10, conversation.AssistantMessage, "a3", map[string]any{"text": "done"}),
		strategyItem(11, conversation.UserMessage, "u2", map[string]any{"text": "q2"}),
		// Older rows: calls without a response id follow their response.
		strategyItem(12, conversation.AssistantMessage, "a4", map[string]any{"text": "again"}),
		strategyItem(13, conversation.ToolCall, "c4", map[string]any{"call_id": "w"}),
		strategyItem(14, conversation.ToolResult, "t4", map[string]any{"call_id": "w"}),
	}
	var got []string
	for _, r := range Rounds(items) {
		var ids []string
		for _, it := range r {
			ids = append(ids, it.ID)
		}
		got = append(got, strings.Join(ids, ","))
	}
	want := []string{"u1", "r1,a1,c1,c2,t1,t2", "c3,t3", "a3,u2", "a4,c4,t4"}
	if strings.Join(got, " | ") != strings.Join(want, " | ") {
		t.Fatalf("rounds = %q, want %q", got, want)
	}
	p := keepLast(Rounds(items), 1)
	if p.from != 1 || p.through != 11 || len(p.items) != 11 {
		t.Fatalf("keep last round: %+v", p)
	}
	if p := keepLast(Rounds(items[:1]), 1); len(p.items) != 0 {
		t.Fatalf("one round compacts nothing: %+v", p)
	}
	// A compaction entry opening the view joins round 0 and counts by
	// the range it covers.
	sum := strategyItem(20, ItemCompaction, "s", map[string]any{"summary": "S", "through_seq": 11})
	view := []conversation.Item{sum, items[11], items[12], items[13]}
	if r := Rounds(view); len(r) != 2 || lastSeq(r[0]) != 11 {
		t.Fatalf("rounds after a summary: %v", r)
	}
}

// keepFor is Claude Code's aNt (COMPACT-12).
func TestKeepFor(t *testing.T) {
	sizes := []int64{1000, 500, 300, 200, 100}
	cases := []struct {
		n    int
		need int64
		want int
	}{
		{4, 250, 2},  // 200 + 300
		{4, 200, 1},  // 200
		{4, 900, 2},  // 200+300+500 keeps all but one: half
		{4, 5000, 2}, // never all of them
		{2, 5000, 1},
	}
	for _, c := range cases {
		if got := keepFor(sizes, c.n, c.need); got != c.want {
			t.Errorf("keepFor(%d, %d) = %d, want %d", c.n, c.need, got, c.want)
		}
	}
}

// Claude Code's context levels (gDt, COMPACT-04): warn 20000 below the
// threshold, compact at it, blocked at the blocking limit; percent left
// of the threshold (of the effective window when auto-compact is off).
func TestPolicyLevel(t *testing.T) {
	p := compactPolicy{Enabled: true, Effective: 180000, Threshold: 167000, WarnAt: 147000, Blocking: 177000}
	cases := []struct {
		tokens int64
		level  string
		pct    int
	}{
		{100000, LevelOK, 0},
		{147000, LevelWarn, 12},
		{167000, LevelCompact, 0},
		{177000, LevelBlocked, 0},
	}
	for _, c := range cases {
		if l, pct := p.Level(c.tokens); l != c.level || pct != c.pct {
			t.Errorf("Level(%d) = %s %d, want %s %d", c.tokens, l, pct, c.level, c.pct)
		}
	}
	off := compactPolicy{Effective: 180000, Threshold: 167000, WarnAt: 160000, Blocking: 177000}
	if l, pct := off.Level(170000); l != LevelWarn || pct != 6 {
		t.Fatalf("auto-compact off: %s %d", l, pct)
	}
}

// The partial compaction prompts (zEd, COMPACT-11).
func TestPartialGuide(t *testing.T) {
	from := guideFor(SummaryRequest{Scope: ScopeFrom, Instructions: "the API"})
	if !strings.HasPrefix(from, "- Do NOT use Read") || !strings.Contains(from, "RECENT portion of the conversation") ||
		!strings.Contains(from, "\n\nAdditional Instructions:\nUser context: the API") || !strings.HasSuffix(from, summaryReminder) {
		t.Fatalf("from prompt:\n%s", from)
	}
	upTo := guideFor(SummaryRequest{Scope: ScopeUpTo})
	if !strings.Contains(upTo, "newer messages that build on this context will follow after your summary") || strings.Contains(upTo, "Additional Instructions") {
		t.Fatalf("up_to prompt:\n%s", upTo)
	}
	if guideFor(SummaryRequest{Scope: ScopeAll, Instructions: "x"}) != summaryGuide("x") {
		t.Fatal("full prompt changed")
	}
}

// COMPACT-11: both partial prompts are Claude Code's word for word, as
// captured live with /rewind "Summarize from here" (2.1.346, S346-11:
// with the paragraph that names the recent portion) and "Summarize up to
// here" (2.1.341, with the optional context).
func TestPartialGuideMatchesClaudeCode(t *testing.T) {
	for _, c := range []struct {
		file string
		req  SummaryRequest
	}{
		{"compact-prompt-from.txt", SummaryRequest{Scope: ScopeFrom, FromText: "second question"}},
		{"compact-prompt-upto.txt", SummaryRequest{Scope: ScopeUpTo, Instructions: "keep the greek letters"}},
	} {
		want, err := os.ReadFile(filepath.Join("testdata", c.file))
		if err != nil {
			t.Fatal(err)
		}
		if got := ForkSummaryMarker + "\n\n" + guideFor(c.req); got != string(want) {
			t.Errorf("%s drifted:\n got %q\nwant %q", c.file, got, want)
		}
	}
}

// S346-11: the picked message is quoted as a JSON string, cut at 100
// characters (live 2.1.346).
func TestRecentStartOfSummarizeFromHere(t *testing.T) {
	long := `long "quoted" msg with back\slash  word1-abcdefghij word2-abcdefghij word3-abcdefghij word4-abcdefghij word5-abcdefghij`
	want := `where the user first wrote "long \"quoted\" msg with back\\slash  word1-abcdefghij word2-abcdefghij word3-abcdefghij word4-abcdefgh" or, if you cannot find that, `
	if got := recentStart(long); got != want {
		t.Fatalf("recentStart:\n%s\nwant\n%s", got, want)
	}
	if got := guideFor(SummaryRequest{Scope: ScopeFrom}); !strings.Contains(got, "\n\nThe recent portion starts at the very beginning of the conversation. Your summary replaces everything from there to the end.") {
		t.Fatalf("without a text:\n%s", got)
	}
	if got := guideFor(SummaryRequest{Scope: ScopeUpTo, FromText: "x"}); strings.Contains(got, "The recent portion starts") {
		t.Fatal("the up-to prompt names a recent portion")
	}
}

// A reply without a <summary> block is asked for once more with Claude
// Code's paragraph (JDa); a second reply without one is kept (owner
// decision; Claude Code fails), COMPACT-21.
func TestSummaryBlockRetry(t *testing.T) {
	prov := &scriptedProvider{text: "plain summary", usage: &providers.Usage{InputTokens: 10, OutputTokens: 3}}
	sum, usage, err := Summarize(context.Background(), SummaryRequest{Provider: prov, Model: "m"})
	if err != nil || sum != "plain summary" || usage.InputTokens != 20 || usage.OutputTokens != 6 {
		t.Fatalf("summarize = %q %+v %v", sum, usage, err)
	}
	if text := prov.last.Messages[0].Text(); !strings.HasSuffix(text, summaryBlockNote) {
		t.Fatalf("second request does not end with the paragraph:\n%s", text[len(text)-200:])
	}
	for text, want := range map[string]bool{
		"<analysis>a</analysis>\n<summary>s</summary>": true,
		"<summary>\n1. Primary":                        true,
		"no block here":                                false,
		"see <summary> above":                          false,
	} {
		if hasSummaryBlock(text) != want {
			t.Errorf("hasSummaryBlock(%q) != %v", text, want)
		}
	}
}
