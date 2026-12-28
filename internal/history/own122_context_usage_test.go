package history_test

import (
	"sync/atomic"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
)

// Claude Code 2.1.358's /context after a response (live on the stub,
// 2026-12-28): the total is the input the API reported for it and
// Messages is what the other categories leave of it: input_tokens
// 40000 gave "40k/400k tokens" and "Messages: 16.2k" over 23.8k of
// system prompt, tools and skills; input_tokens 100 gave 23.8k and no
// Messages row. After /compact the conversation is counted again.
// sxh counted the conversation in every case.
func TestContextCountedAfterAResponseFollowsItsUsage(t *testing.T) {
	e := setup(t, daemontest.Options{})
	var counted atomic.Int64
	e.d.Fake().SetCounter(func(_, text string, _ []providers.ToolDef) (int, error) {
		counted.Add(1)
		return 1000 + len(text), nil
	})
	type report struct {
		Counted   bool             `json:"counted"`
		Total     int64            `json:"estimated_tokens"`
		Breakdown map[string]int64 `json:"breakdown"`
	}
	read := func() report {
		t.Helper()
		var r report
		if err := e.c.Do(ctx(t), "session.context", map[string]any{"session_id": e.sid, "count": true}, &r); err != nil {
			t.Fatal(err)
		}
		if !r.Counted {
			t.Fatalf("not counted: %+v", r)
		}
		return r
	}
	empty := read()
	others := empty.Total - empty.Breakdown["messages"]
	if empty.Breakdown["messages"] == 0 || others <= 0 {
		t.Fatalf("empty conversation: %+v", empty)
	}
	e.d.Fake().SetSteps(
		fake.TextStep{Chunks: []string{"first answer"}, Usage: providers.Usage{InputTokens: others + 7000, OutputTokens: 500}},
		fake.TextStep{Chunks: []string{"second answer"}, Usage: providers.Usage{InputTokens: 100, OutputTokens: 10}},
		fake.TextStep{Chunks: []string{"<summary>SUMMARY</summary>"}},
	)
	e.run(t, "hello")
	r := read()
	if r.Breakdown["messages"] != 7000 || r.Total != others+7000 {
		t.Fatalf("after a response of %d input tokens: messages %d, total %d (others %d)", others+7000, r.Breakdown["messages"], r.Total, others)
	}
	e.run(t, "and again")
	r = read()
	if r.Breakdown["messages"] != 0 || r.Total != others {
		t.Fatalf("after a response of 100 input tokens: messages %d, total %d (others %d)", r.Breakdown["messages"], r.Total, others)
	}
	// A second /context asks no count again (2.1.358, live: 28 count
	// requests for the first /context of a session, none for those
	// after it, another turn between them or not).
	before := counted.Load()
	if again := read(); again.Total != r.Total {
		t.Fatalf("second read: %+v, first %+v", again, r)
	}
	if n := counted.Load() - before; n != 0 {
		t.Fatalf("the second /context asked %d counts", n)
	}
	e.compact(t)
	r = read()
	if r.Breakdown["messages"] < 1000 {
		t.Fatalf("after a compaction the conversation is counted: %+v", r)
	}
}
