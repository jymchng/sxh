package history_test

import (
	"context"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/history"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
)

// claudeEnv is a session on a 1M Claude model with its tuned 400k
// window (threshold 367000, blocking limit 977000) and no background
// summary.
func claudeEnv(t *testing.T) *env {
	return setup(t, daemontest.Options{Configure: func(c *config.Config) {
		p := c.Providers.Registry["fake"]
		p.Model = "claude-opus-5-5"
		c.Providers.Registry["fake"] = p
		c.SystemSettings = []byte(`{"precomputeCompactionEnabled": false}`)
	}})
}

// COMPACT-29 (Claude Code 2.1.358, live): an automatic compaction whose
// summary request is answered without text fails, and the request it
// was made for is sent all the same: the turn goes on.
func TestL3FailedAutoCompactionSendsTheRequest(t *testing.T) {
	e := claudeEnv(t)
	f := e.d.Fake()
	f.SetSteps(
		fake.TextStep{Chunks: []string{"first answer"}, Usage: providers.Usage{InputTokens: 180000}},
		fake.TextStep{Chunks: []string{"second answer"}, Usage: providers.Usage{InputTokens: 368000}},
		fake.TextStep{Chunks: []string{""}, Usage: providers.Usage{InputTokens: 368000, OutputTokens: 1}}, // the summary: no text
		fake.TextStep{Chunks: []string{"third answer"}},
	)
	e.run(t, "first question")
	e.run(t, "second question")
	e.run(t, "third question")
	reqs := f.Requests()
	if len(reqs) != 4 || !strings.Contains(requestText(reqs[2]), history.ForkSummaryMarker) {
		t.Fatalf("requests = %d, the third is not the summary request", len(reqs))
	}
	if after := requestText(reqs[3]); !hasLine(after, "first question") || !hasLine(after, "third question") {
		t.Fatalf("the request after the failed compaction:\n%s", after)
	}
	if c := e.compacted(t); len(c) != 0 {
		t.Fatalf("compacted: %v", c)
	}
}

// COMPACT-29: at the blocking limit the request is not sent after a
// failed compaction, and the turn ends with Claude Code's message and
// its reason (error_api blocking_limit).
func TestL3FailedAutoCompactionAtTheBlockingLimit(t *testing.T) {
	e := claudeEnv(t)
	f := e.d.Fake()
	f.SetSteps(
		fake.TextStep{Chunks: []string{"first answer"}, Usage: providers.Usage{InputTokens: 180000}},
		fake.TextStep{Chunks: []string{"second answer"}, Usage: providers.Usage{InputTokens: 990000}},
		fake.TextStep{Chunks: []string{""}, Usage: providers.Usage{InputTokens: 990000, OutputTokens: 1}},
		fake.TextStep{Chunks: []string{"never sent"}},
	)
	e.run(t, "first question")
	e.run(t, "second question")
	id := e.submit(t, "third question")
	e.wait(t, id, "FAILED")
	if n := len(f.Requests()); n != 3 {
		t.Fatalf("requests = %d: the blocked request was sent", n)
	}
	tr, err := e.d.App.TurnGet(context.Background(), e.sid, id)
	if err != nil {
		t.Fatal(err)
	}
	want := "Prompt is too long · automatic compaction failed: summarization produced empty response"
	if tr.Metadata[application.MetaErrorMessage] != want || tr.Metadata[application.MetaErrorAPI] != history.APIErrorBlockingLimit ||
		tr.Metadata[application.MetaErrorClass] != "invalid_request" {
		t.Fatalf("turn metadata = %v", tr.Metadata)
	}
}

// COMPACT-29: at the blocking limit with a single exchange behind the
// prompt, everything is summarized, the exchange included, instead of
// ending the turn "Prompt is too long".
func TestL3WholeConversationCompactedAtTheBlockingLimit(t *testing.T) {
	e := claudeEnv(t)
	f := e.d.Fake()
	f.SetSteps(
		fake.TextStep{Chunks: []string{"first answer"}, Usage: providers.Usage{InputTokens: 990000}},
		fake.TextStep{Chunks: []string{"<summary>WHOLE-SUMMARY</summary>"}},
		fake.TextStep{Chunks: []string{"second answer"}},
	)
	e.run(t, "first question")
	e.run(t, "second question")
	reqs := f.Requests()
	if len(reqs) != 3 || !strings.Contains(requestText(reqs[1]), history.ForkSummaryMarker) {
		t.Fatalf("requests = %d, the second is not the summary request", len(reqs))
	}
	if after := requestText(reqs[2]); hasLine(after, "first question") || !strings.Contains(after, "WHOLE-SUMMARY") || !hasLine(after, "second question") {
		t.Fatalf("after the compaction:\n%s", after)
	}
}
