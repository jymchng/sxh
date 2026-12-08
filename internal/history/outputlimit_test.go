package history

import (
	"context"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// OUT-14: a compaction summary cut at the output limit is continued
// (resume, then Claude Code's $Ao on the third attempt) and the
// compaction is sent with the model's default limit.
func TestSummaryOutputLimitRecovery(t *testing.T) {
	providers.ForgetMaxTokens()
	f := fake.New("claude-sonnet-5",
		fake.TextStep{Chunks: []string{"<summary>part one"}, StopReason: providers.StopMaxTokens},
		fake.TextStep{Chunks: []string{" part two"}, StopReason: providers.StopMaxTokens},
		fake.TextStep{Chunks: []string{" part three"}, StopReason: providers.StopMaxTokens},
		fake.TextStep{Chunks: []string{"<summary>short</summary>"}},
	)
	sum, _, err := Summarize(context.Background(), SummaryRequest{Provider: f, Model: "claude-sonnet-5"})
	if err != nil || sum != "<summary>short</summary>" {
		t.Fatalf("summary = %q %v", sum, err)
	}
	reqs := f.Requests()
	if len(reqs) != 4 || reqs[0].MaxTokens != 64000 {
		t.Fatalf("requests %d, max_tokens %d", len(reqs), reqs[0].MaxTokens)
	}
	if got := reqs[1].Messages[len(reqs[1].Messages)-1].Text(); got != summaryCutResume {
		t.Fatalf("second continuation %q", got)
	}
	if got := reqs[2].Messages[len(reqs[2].Messages)-1].Text(); got != summaryCutResume {
		t.Fatalf("second continuation %q", got)
	}
	// The third continuation, after text each time, is $Ao.
	if got := reqs[3].Messages[len(reqs[3].Messages)-1].Text(); got != SummaryRestate {
		t.Fatalf("third continuation %q", got)
	}

	// Two pieces joined when the second finishes.
	f = fake.New("m",
		fake.TextStep{Chunks: []string{"<summary>a"}, StopReason: providers.StopMaxTokens},
		fake.TextStep{Chunks: []string{"b</summary>"}},
	)
	if sum, _, err := Summarize(context.Background(), SummaryRequest{Provider: f, Model: "m"}); err != nil || sum != "<summary>ab</summary>" {
		t.Fatalf("joined summary = %q %v", sum, err)
	}

	// Spent: the compaction fails, it never keeps a cut summary.
	cut := fake.TextStep{Chunks: []string{"<summary>x"}, StopReason: providers.StopMaxTokens}
	f = fake.New("m", cut, cut, cut, cut)
	if _, _, err := Summarize(context.Background(), SummaryRequest{Provider: f, Model: "m"}); err == nil || !strings.Contains(err.Error(), "output token maximum") {
		t.Fatalf("exhausted: %v", err)
	}
}
