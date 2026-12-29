package history_test

import (
	"context"
	"encoding/json"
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

// COMPACT-30 (Claude Code 2.1.358, live, probes z1 to z4): a summary
// request refused as too long is made again without the newer half of
// the model's rounds, whatever gap the refusal names: two of four
// leave it, then one of two (requests of 9, 5 and 3 messages); after
// three requests the compaction has failed and the turn goes on.
func TestL3SummaryTooLongReadsTheOlderHalf(t *testing.T) {
	e := claudeEnv(t)
	f := e.d.Fake()
	tooLong := &providers.Error{Provider: "fake", Kind: providers.ErrBadRequest, StatusCode: 400,
		Msg: "prompt is too long: 210000 tokens > 200000 maximum"}
	// A small first load: the window is not raised for it.
	small := providers.Usage{InputTokens: 1000}
	f.SetSteps(
		fake.TextStep{Chunks: []string{"answer one"}, Usage: small},
		fake.TextStep{Chunks: []string{"answer two"}, Usage: small},
		fake.TextStep{Chunks: []string{"answer three"}, Usage: small},
		fake.TextStep{Chunks: []string{"answer four"}, Usage: small},
		fake.TextStep{Chunks: []string{"answer five"}, Usage: providers.Usage{InputTokens: 368000}},
		fake.ErrorStep{Err: tooLong}, fake.ErrorStep{Err: tooLong}, fake.ErrorStep{Err: tooLong},
		fake.TextStep{Chunks: []string{"answer six"}},
	)
	for _, q := range []string{"question one", "question two", "question three", "question four", "question five", "question six"} {
		e.run(t, q)
	}
	var sums []string
	for _, r := range f.Requests() {
		if text := requestText(r); strings.Contains(text, history.ForkSummaryMarker) {
			sums = append(sums, text)
		}
	}
	if len(sums) != 3 {
		t.Fatalf("%d summary requests, want 3", len(sums))
	}
	// The first reads the four rounds before the kept one.
	for i, last := range []string{"question five", "question three", "question two"} {
		after := map[string]string{"question five": "answer five", "question three": "answer three", "question two": "answer two"}[last]
		if !hasLine(sums[i], "question one") || !hasLine(sums[i], last) || hasLine(sums[i], after) {
			t.Errorf("summary request %d: wants %q as its last message and no %q:\n%s", i+1, last, after, sums[i])
		}
	}
	// The failure is stored with its count of failures in a row, which
	// tells a client when compaction is given up (the third).
	evs, err := e.d.App.EventsReplay(context.Background(), e.sid, 0, 0, []string{"session.compaction_failed"})
	if err != nil || len(evs) != 1 {
		t.Fatalf("session.compaction_failed: %d events, %v", len(evs), err)
	}
	var p struct {
		ErrorCode string `json:"error_code"`
		Failures  int    `json:"failures"`
	}
	if json.Unmarshal(evs[0].Payload, &p) != nil || p.Failures != 1 || p.ErrorCode != history.CompactErrorExhausted {
		t.Fatalf("session.compaction_failed = %s", evs[0].Payload)
	}
	if c := e.compacted(t); len(c) != 0 {
		t.Fatalf("compacted: %v", c)
	}
}
