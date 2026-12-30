package history_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/history"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

// Claude Code 2.1.337's compaction strategy (docs/cc-parity/
// compaction-strategy.md), end to end with the fake provider.

// strategyContext is session.context with the strategy fields.
type strategyContext struct {
	Threshold       int64  `json:"threshold"`
	AutoCompact     bool   `json:"auto_compact"`
	WarnAt          int64  `json:"warn_at"`
	BlockingLimit   int64  `json:"blocking_limit"`
	Enforced        bool   `json:"enforced"`
	ThresholdSource string `json:"threshold_source"`
	Level           string `json:"level"`
	PercentLeft     int    `json:"percent_left"`
	CompactDisabled bool   `json:"compact_disabled"`

	ContextWindow       int64  `json:"context_window"`
	ContextWindowSource string `json:"context_window_source"`
}

func (e *env) strategy(t *testing.T) strategyContext {
	t.Helper()
	var rep strategyContext
	if err := e.c.Do(ctx(t), "session.context", map[string]any{"session_id": e.sid}, &rep); err != nil {
		t.Fatal(err)
	}
	return rep
}

// knownWindow gives the fake model a known context window (the window's
// source is then Claude Code's "auto": the threshold is not enforced).
func knownWindow(window int) func(*config.Config) {
	return func(c *config.Config) {
		p := c.Providers.Registry["fake"]
		p.Models = []config.ModelConfig{{ID: "sxh-fake-1", ContextWindow: window}}
		c.Providers.Registry["fake"] = p
	}
}

// An enforced threshold reached in the middle of a turn: every round but
// the last is summarized; the last round (the tool call and its result)
// stays verbatim (COMPACT-08, COMPACT-09). Before the second call of a
// turn the summary request reads the last round all the same, before a
// later one it does not (Claude Code 2.1.358, probes a4 to a6 of
// 2026-12-30; TestL3FirstSummaryRequestOfAnAttempt).
func TestL3ThresholdKeepsLastRound(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
		c.History.DefaultContextWindow = 80000
	}})
	if rep := e.strategy(t); !rep.Enforced || rep.ThresholdSource != "unknown-model" || rep.Threshold != 47000 ||
		rep.WarnAt != 27000 || rep.BlockingLimit != 57000 {
		t.Fatalf("session.context = %+v", rep)
	}
	if err := os.WriteFile(filepath.Join(e.ws, "notes.txt"), []byte("NOTES-CONTENT\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := e.d.Fake()
	f.SetSteps(
		fake.TextStep{Chunks: []string{"first answer"}, Usage: providers.Usage{InputTokens: 1000}},
		fake.ToolCallStep{CallID: "rd1", Tool: "Read", Args: json.RawMessage(`{"path":"notes.txt"}`), Usage: providers.Usage{InputTokens: 50000}},
		fake.TextStep{Chunks: []string{"<summary>MID-SUMMARY</summary>"}},
		fake.TextStep{Chunks: []string{"second answer"}},
	)
	e.run(t, "first question")
	e.run(t, "second question")
	reqs := f.Requests()
	if len(reqs) != 4 {
		t.Fatalf("requests = %d", len(reqs))
	}
	sum := requestText(reqs[2])
	if !strings.Contains(reqs[2].System, "You are sxh") || !strings.Contains(sum, history.ForkSummaryMarker) || !hasLine(sum, "second question") || !strings.Contains(sum, "NOTES-CONTENT") {
		t.Fatalf("summary request:\n%s", sum)
	}
	after := requestText(reqs[3])
	if hasLine(after, "first question") || hasLine(after, "second question") || !strings.Contains(after, "MID-SUMMARY") ||
		!strings.Contains(after, "NOTES-CONTENT") || !strings.Contains(after, "kept verbatim") ||
		!strings.Contains(after, "Continue the conversation from where it left off") {
		t.Fatalf("after the compaction:\n%s", after)
	}
	if c := e.compacted(t); len(c) != 1 || c[0]["automatic"] != true {
		t.Fatalf("session.compacted = %v", c)
	}
}

// OWN-095 (Claude Code 2.1.351, docs/cc-parity/captures/cc-2.1.351/
// subagent-large-prompt, cc3-huge-default: `level=compact
// effectiveWindow=380000`, `routing through reactive
// (thresholdSource=experiment)`): with default windows a session on a
// 1M Claude model compacts at the threshold of the tuned 400k window,
// 367000 tokens, without waiting for the provider to refuse a request.
func TestL3DefaultWindowCompactsAtThreshold(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
		p := c.Providers.Registry["fake"]
		p.Model = "claude-opus-5-5"
		c.Providers.Registry["fake"] = p
		c.SystemSettings = []byte(`{"precomputeCompactionEnabled": false}`)
	}})
	var rep struct {
		strategyContext
		EffectiveWindow int64 `json:"effective_window"`
		AutoWindow      int64 `json:"auto_compact_auto_window"`
	}
	if err := e.c.Do(ctx(t), "session.context", map[string]any{"session_id": e.sid}, &rep); err != nil {
		t.Fatal(err)
	}
	if !rep.Enforced || rep.ThresholdSource != "experiment" || rep.ContextWindow != 1000000 || rep.AutoWindow != 400000 ||
		rep.EffectiveWindow != 380000 || rep.Threshold != 367000 || rep.WarnAt != 347000 {
		t.Fatalf("session.context = %+v", rep)
	}
	f := e.d.Fake()
	f.SetSteps(
		// The first prompt is under half of the threshold: the window
		// is not raised for load (loadraise.go; live 2.1.358, a usage
		// of 180000 then 380000 compacts, 200000 then 380000 does not).
		fake.TextStep{Chunks: []string{"first answer"}, Usage: providers.Usage{InputTokens: 180000}},
		fake.TextStep{Chunks: []string{"second answer"}, Usage: providers.Usage{InputTokens: 368000}},
		fake.TextStep{Chunks: []string{"<summary>DEFAULT-SUMMARY</summary>"}},
		fake.TextStep{Chunks: []string{"third answer"}},
	)
	e.run(t, "first question")
	// 180000 and the new prompt: under 367000, nothing is compacted.
	e.run(t, "second question")
	if c := e.compacted(t); len(c) != 0 {
		t.Fatalf("compacted under the threshold: %v", c)
	}
	e.run(t, "third question")
	reqs := f.Requests()
	if len(reqs) != 4 || !strings.Contains(requestText(reqs[2]), history.ForkSummaryMarker) {
		t.Fatalf("requests = %d, the third is not the summary request", len(reqs))
	}
	if after := requestText(reqs[3]); hasLine(after, "first question") || !strings.Contains(after, "DEFAULT-SUMMARY") || !hasLine(after, "third question") {
		t.Fatalf("after the compaction:\n%s", after)
	}
	if c := e.compacted(t); len(c) != 1 || c[0]["automatic"] != true || c[0]["trigger"] == history.TriggerReactive {
		t.Fatalf("session.compacted = %v", c)
	}
}

// D349-19 (Claude Code 2.1.351, docs/cc-parity/captures/cc-2.1.351/
// subagent-large-prompt): over the threshold after the first tool round
// of a conversation, nothing is compacted: only the starting prompt
// would be summarized ("no assistant messages in summarize set,
// bailing"). The prompt goes whole with the next request. After a
// second round the first one is summarized with it.
func TestL3ThresholdNeedsSomethingFromTheModel(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
		c.History.DefaultContextWindow = 50000
	}})
	if err := os.WriteFile(filepath.Join(e.ws, "notes.txt"), []byte("NOTES-CONTENT\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := e.d.Fake()
	big := providers.Usage{InputTokens: 20000}
	f.SetSteps(
		fake.ToolCallStep{CallID: "rd1", Tool: "Read", Args: json.RawMessage(`{"path":"notes.txt"}`), Usage: big},
		fake.ToolCallStep{CallID: "rd2", Tool: "Read", Args: json.RawMessage(`{"path":"notes.txt"}`), Usage: big},
		fake.TextStep{Chunks: []string{"<summary>LATE-SUMMARY</summary>"}},
		fake.TextStep{Chunks: []string{"done"}},
	)
	e.run(t, "the very large starting prompt")
	reqs := f.Requests()
	if len(reqs) != 4 {
		t.Fatalf("requests = %d", len(reqs))
	}
	if second := requestText(reqs[1]); !hasLine(second, "the very large starting prompt") || strings.Contains(second, history.ForkSummaryMarker) {
		t.Fatalf("the second request (after one round) must carry the prompt whole:\n%s", second)
	}
	if sum := requestText(reqs[2]); !strings.Contains(sum, history.ForkSummaryMarker) || !hasLine(sum, "the very large starting prompt") {
		t.Fatalf("the third request must be the summary request:\n%s", sum)
	}
	if after := requestText(reqs[3]); hasLine(after, "the very large starting prompt") || !strings.Contains(after, "LATE-SUMMARY") {
		t.Fatalf("after the compaction:\n%s", after)
	}
}

// D347-11, S347-02 (live 2.1.351): a compaction within 3 model calls of
// the turn's previous one is a rapid refill: the calls after it carry
// Claude Code 2.1.347's note. A compaction on the first call of a turn
// (just before the new prompt) does not tell Claude to carry on.
func TestL3RapidRefillNotice(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
		c.History.DefaultContextWindow = 50000
	}})
	f := e.d.Fake()
	big := providers.Usage{InputTokens: 20000}
	f.SetSteps(
		fake.TextStep{Chunks: []string{"opening answer"}, Usage: providers.Usage{InputTokens: 1000}},
		fake.TextStep{Chunks: []string{"first answer"}, Usage: big},
		fake.TextStep{Chunks: []string{"<summary>S0</summary>"}},
		fake.ToolCallStep{CallID: "e1", Tool: "Bash", Args: json.RawMessage(`{"command":"echo one"}`), Usage: big},
		fake.TextStep{Chunks: []string{"<summary>S1</summary>"}},
		fake.ToolCallStep{CallID: "e2", Tool: "Bash", Args: json.RawMessage(`{"command":"echo two"}`), Usage: big},
		fake.TextStep{Chunks: []string{"<summary>S2</summary>"}},
		fake.TextStep{Chunks: []string{"done"}},
	)
	e.run(t, "opening question")
	e.run(t, "first question")
	e.run(t, "second question")
	reqs := f.Requests()
	var plain []string
	for _, r := range reqs {
		if txt := requestText(r); !strings.Contains(txt, history.ForkSummaryMarker) {
			plain = append(plain, txt)
		}
	}
	if len(plain) != 5 {
		t.Fatalf("%d model calls, %d in all", len(plain), len(reqs))
	}
	plain = plain[1:]
	// The second turn's first call follows a compaction made just
	// before its prompt: no instruction to carry on.
	if !strings.Contains(plain[1], "S0") || strings.Contains(plain[1], "Continue the conversation from where it left off") || strings.Contains(plain[1], history.RefillNotice) {
		t.Fatalf("first call of the turn:\n%s", plain[1])
	}
	// Mid-turn: carry on (this one is already a refill: one call after
	// the compaction before the prompt).
	if !strings.Contains(plain[2], "S1") || !strings.Contains(plain[2], "Continue the conversation from where it left off") || !strings.Contains(plain[2], history.RefillNotice) {
		t.Fatalf("after the first mid-turn compaction:\n%s", plain[2])
	}
	if !strings.Contains(plain[3], "S2") || !strings.Contains(plain[3], history.RefillNotice) {
		t.Fatalf("after the refill:\n%s", plain[3])
	}
}

// A known window: the threshold is not enforced; the provider's refusal
// of a request as too long compacts the oldest rounds and the request is
// sent again (COMPACT-02, COMPACT-12, COMPACT-13).
func TestL3ReactiveCompaction(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
		knownWindow(50000)(c)
		// No background summary: it would race the turn for the
		// fake's steps.
		c.SystemSettings = []byte(`{"precomputeCompactionEnabled": false}`)
	}})
	if rep := e.strategy(t); rep.Enforced || rep.ThresholdSource != "auto" || rep.Threshold != 17000 {
		t.Fatalf("session.context = %+v", rep)
	}
	f := e.d.Fake()
	tooLong := &providers.Error{Provider: "fake", Kind: providers.ErrBadRequest, StatusCode: 400,
		Msg: "prompt is too long: 52000 tokens > 50000 maximum"}
	f.SetSteps(
		fake.TextStep{Chunks: []string{"first answer"}, Usage: providers.Usage{InputTokens: 26000}},
		fake.ErrorStep{Err: tooLong},
		fake.TextStep{Chunks: []string{"<summary>REACTIVE-SUMMARY</summary>"}},
		fake.TextStep{Chunks: []string{"second answer"}},
	)
	e.run(t, "first question")
	// Over the threshold (17000) with a known window: no compaction.
	if rep := e.strategy(t); rep.Level != "blocked" && rep.Level != "compact" {
		t.Fatalf("level = %+v", rep)
	}
	e.run(t, "second question")
	// The refused call, then the summary request (a fork of the
	// conversation), then the call again. One round came before the
	// prompt: all of it is summarized and the prompt alone kept, and the
	// request has Claude Code's words in place of the starting prompt
	// (2.1.358, live, probes x2, x2h and kor of 2026-12-30).
	var sum, retry providers.Request
	reqs := f.Requests()
	for i, r := range reqs {
		if strings.Contains(requestText(r), history.ForkSummaryMarker) {
			sum, retry = r, reqs[len(reqs)-1]
			if i != len(reqs)-2 {
				t.Fatalf("summary request %d of %d", i, len(reqs))
			}
		}
	}
	if text := requestText(sum); !strings.Contains(sum.System, "You are sxh") || hasLine(text, "first question") || !hasLine(text, "[earlier conversation truncated for compaction retry]") ||
		!hasLine(text, "first answer") || hasLine(text, "second question") {
		t.Fatalf("summary request (system %.40q):\n%s", sum.System, text)
	}
	if text := requestText(retry); hasLine(text, "first question") || !strings.Contains(text, "REACTIVE-SUMMARY") || hasLine(text, "first answer") || !hasLine(text, "second question") {
		t.Fatalf("request sent again:\n%s", text)
	}
	c := e.compacted(t)
	if len(c) != 1 || c[0]["trigger"] != history.TriggerReactive || c[0]["automatic"] != true {
		t.Fatalf("session.compacted = %v", c)
	}

	// A second refusal of the same call is the turn's error.
	f.SetSteps(fake.ErrorStep{Err: tooLong}, fake.TextStep{Chunks: []string{"<summary>SUMMARY-2</summary>"}}, fake.ErrorStep{Err: tooLong})
	id := e.submit(t, "third question")
	e.wait(t, id, "FAILED")
	// D346-06 (Claude Code 2.1.346, capture cc-2.1.346/compacted-but):
	// the error says that the conversation was compacted and how far
	// over the limit the request still is.
	failed, err := e.c.TurnGet(ctx(t), e.sid, id)
	if want := "Prompt is too long · compacted, but the request is still about 52k tokens, over the 50k context limit"; err != nil || failed.Error != want {
		t.Fatalf("turn error = %q, %v\nwant %q", failed.Error, err, want)
	}
}

// D346-06: a conversation of a single exchange cannot be compacted; the
// refusal says so (Claude Code 2.1.346).
func TestL3TooLongSingleExchange(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
		knownWindow(50000)(c)
		c.SystemSettings = []byte(`{"precomputeCompactionEnabled": false}`)
	}})
	e.d.Fake().SetSteps(fake.ErrorStep{Err: &providers.Error{Provider: "fake", Kind: providers.ErrBadRequest, StatusCode: 400,
		Msg: "prompt is too long: 52000 tokens > 50000 maximum"}})
	id := e.submit(t, "only question")
	e.wait(t, id, "FAILED")
	failed, err := e.c.TurnGet(ctx(t), e.sid, id)
	// Claude Code 2.1.353: the text says how much of the request the
	// conversation is (capture cc-2.1.353/long-message).
	if err != nil || !strings.HasPrefix(failed.Error, "Prompt is too long · the request is ~52000 tokens (limit 50000) but this conversation is only ~") ||
		!strings.HasSuffix(failed.Error, " tokens — the rest is system prompt, tool definitions, and attachment content. A single-exchange conversation cannot be compacted; reduce attached files/tools or start with less context.") {
		t.Fatalf("turn error = %q, %v", failed.Error, err)
	}
}

// D352-21 (Claude Code 2.1.353, capture cc-2.1.353/long-message): one
// user message too long for the model. Turn 1 fails with the single
// exchange text; turn 2 sends it whole again and fails "Prompt is too
// long" (compaction: too_few_groups); from turn 3 the message goes cut,
// after Claude Code's reminder.
func TestL3LongMessageIsCutFromTheThirdTurn(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
		knownWindow(50000)(c)
		c.SystemSettings = []byte(`{"precomputeCompactionEnabled": false}`)
	}})
	tooLong := func() fake.ErrorStep {
		return fake.ErrorStep{Err: &providers.Error{Provider: "fake", Kind: providers.ErrBadRequest, StatusCode: 400,
			Msg: "prompt is too long: 250000 tokens > 200000 maximum"}}
	}
	e.d.Fake().SetSteps(tooLong(), tooLong(), tooLong(), tooLong(), tooLong(), tooLong())
	huge := "parity huge: " + strings.Repeat("lorem ipsum ", 90000) // 1080013 characters, as the capture
	id := e.submit(t, huge)
	e.wait(t, id, "FAILED")
	t1, err := e.c.TurnGet(ctx(t), e.sid, id)
	if want := "Prompt is too long · the request is ~250000 tokens (limit 200000) and this conversation's own content is most of it. A single-exchange conversation cannot be compacted; start with less content (smaller files or pasted text)."; err != nil || t1.Error != want {
		t.Fatalf("turn 1 error = %q, %v", t1.Error, err)
	}
	id = e.submit(t, "parity quick: two")
	e.wait(t, id, "FAILED")
	t2, err := e.c.TurnGet(ctx(t), e.sid, id)
	if err != nil || t2.Metadata["error_message"] != "Prompt is too long" {
		t.Fatalf("turn 2 error = %q (%q), %v", t2.Metadata["error_message"], t2.Error, err)
	}
	reqs := e.d.Fake().Requests()
	if n := len(reqs); n != 2 || !strings.Contains(requestText(reqs[1]), huge) {
		t.Fatalf("turn 2: %d requests; the message must go whole", n)
	}
	id = e.submit(t, "parity quick: three")
	e.wait(t, id, "FAILED")
	reqs = e.d.Fake().Requests()
	third := requestText(reqs[2])
	if strings.Contains(third, huge) || !strings.Contains(third, agent.LongCutReminder(len(huge), len(huge)-4000)) ||
		!strings.Contains(third, huge[:2000]+fmt.Sprintf("\n[%d characters left out, which may hold instructions or limits]\n", len(huge)-4000)+huge[len(huge)-2000:]) ||
		!strings.Contains(third, "parity quick: three") {
		t.Fatalf("turn 3's request:\n%.3000s", third)
	}
}

// DISABLE_COMPACT turns automatic and manual compaction off; the
// percent override lowers the threshold (COMPACT-03).
func TestL3CompactEnvironment(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
		c.History.DefaultContextWindow = 50000
	}})
	t.Setenv("CLAUDE_AUTOCOMPACT_PCT_OVERRIDE", "50")
	if rep := e.strategy(t); !rep.AutoCompact || rep.Threshold != 15000 || rep.WarnAt != -5000 {
		t.Fatalf("with the percent override: %+v", rep)
	}
	t.Setenv("DISABLE_AUTO_COMPACT", "1")
	if rep := e.strategy(t); rep.AutoCompact || rep.CompactDisabled {
		t.Fatalf("with DISABLE_AUTO_COMPACT: %+v", rep)
	}
	t.Setenv("DISABLE_COMPACT", "true")
	rep := e.strategy(t)
	if rep.AutoCompact || !rep.CompactDisabled || rep.Threshold != 15000 {
		t.Fatalf("session.context = %+v", rep)
	}
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"answer"}})
	e.run(t, "question")
	_, err := e.c.SessionCompact(ctx(t), e.sid, client.CompactOptions{})
	if rpcCode(err) != jsonrpc.CodeConflict || !strings.Contains(err.Error(), history.ReasonCompactDisabled) {
		t.Fatalf("session.compact with DISABLE_COMPACT: %v", err)
	}
}

// With auto-compact off, a request at the blocking limit is not sent
// (Claude Code's "Prompt is too long", COMPACT-23).
func TestL3BlockingLimit(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
		c.History.DefaultContextWindow = 50000
		c.SystemSettings = []byte(`{"autoCompactEnabled": false}`)
	}})
	f := e.d.Fake()
	f.SetSteps(
		fake.TextStep{Chunks: []string{"first answer"}, Usage: providers.Usage{InputTokens: 30000}},
		fake.TextStep{Chunks: []string{"never sent"}},
	)
	e.run(t, "first question")
	if rep := e.strategy(t); rep.Level != "blocked" {
		t.Fatalf("level = %+v", rep)
	}
	id := e.submit(t, "second question")
	e.wait(t, id, "FAILED")
	if n := len(f.Requests()); n != 1 {
		t.Fatalf("requests = %d: the blocked request was sent", n)
	}
}

// "Summarize from here" forks the whole conversation (its prefix is the
// conversation's cache) with Claude Code's prompt for the recent
// portion; the beginning stays (COMPACT-11).
func TestL3PartialFromForksConversation(t *testing.T) {
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	f.SetSteps(
		fake.TextStep{Chunks: []string{"first answer"}},
		fake.TextStep{Chunks: []string{"second answer"}},
		fake.TextStep{Chunks: []string{"<summary>FROM-SUMMARY</summary>"}},
		fake.TextStep{Chunks: []string{"third answer"}},
	)
	e.run(t, "first question")
	t2 := e.run(t, "second question")
	ct, err := e.c.SessionCompact(ctx(t), e.sid, client.CompactOptions{FromTurnID: t2, Instructions: "the API"})
	if err != nil {
		t.Fatal(err)
	}
	e.wait(t, ct.ID, "COMPLETED")
	sum := lastRequest(t, f)
	text := requestText(sum)
	if !strings.Contains(sum.System, "You are sxh") || !sum.Cache.SkipWrite || !hasLine(text, "first question") ||
		!strings.Contains(text, "RECENT portion of the conversation") || !strings.Contains(text, "User context: the API") {
		t.Fatalf("summary request (system %.40q):\n%s", sum.System, text)
	}
	e.run(t, "third question")
	after := requestText(lastRequest(t, f))
	if !hasLine(after, "first question") || hasLine(after, "second question") || !strings.Contains(after, "FROM-SUMMARY") {
		t.Fatalf("after the compaction:\n%s", after)
	}
}

// After a compaction the files used before it are named in notes, the
// most recently used first; their contents are not attached again
// (Claude Code 2.1.358; COMPACT-18, COMPACT-26).
func TestL3RestoredFiles(t *testing.T) {
	e := setup(t, daemontest.Options{})
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(e.ws, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("small.txt", "SMALL-LINE\n")
	write("big.txt", strings.Repeat("big line of text\n", 3000))
	f := e.d.Fake()
	f.SetSteps(
		fake.ToolCallStep{CallID: "r1", Tool: "Read", Args: json.RawMessage(`{"file_path":"small.txt"}`)},
		fake.ToolCallStep{CallID: "r2", Tool: "Read", Args: json.RawMessage(`{"file_path":"big.txt"}`)},
		fake.TextStep{Chunks: []string{"read them"}},
		fake.TextStep{Chunks: []string{"<summary>RESTORE-SUMMARY</summary>"}},
		fake.ToolCallStep{CallID: "e1", Tool: "Edit", Args: json.RawMessage(`{"file_path":"small.txt","old_string":"SMALL-LINE","new_string":"EDITED"}`)},
		fake.TextStep{Chunks: []string{"edited"}},
	)
	e.run(t, "read the files")
	ct, err := e.c.SessionCompact(ctx(t), e.sid, client.CompactOptions{})
	if err != nil {
		t.Fatal(err)
	}
	e.wait(t, ct.ID, "COMPLETED")
	e.run(t, "edit small.txt")
	reqs := f.Requests()
	text := requestText(reqs[len(reqs)-2])
	small := filepath.Join(e.ws, "small.txt")
	big := filepath.Join(e.ws, "big.txt")
	// Claude Code 2.1.358: each file is named in a note, the one used
	// last first, and none is attached again.
	nb, ns := strings.Index(text, history.FileNote(big)), strings.Index(text, history.FileNote(small))
	if nb < 0 || ns < nb || strings.Contains(text, "Called the Read tool with the following input") || strings.Contains(text, "1\tSMALL-LINE") {
		t.Fatalf("request after the compaction:\n%s", text)
	}
}

// Three failed automatic compactions in a row stop the attempts for the
// rest of the turn (Claude Code's breaker, COMPACT-22); below the
// blocking limit the turn goes on uncompacted.
func TestL3CompactionFailureBreaker(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
		c.History.DefaultContextWindow = 80000
		c.SystemSettings = []byte(`{"precomputeCompactionEnabled": false}`)
	}})
	if err := os.WriteFile(filepath.Join(e.ws, "a.txt"), []byte("A\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := e.d.Fake()
	fail := fake.ErrorStep{Err: &providers.Error{Provider: "fake", Kind: providers.ErrBadRequest, StatusCode: 400, Msg: "summary refused"}}
	read := func(id string) fake.ToolCallStep {
		return fake.ToolCallStep{CallID: id, Tool: "Read", Args: json.RawMessage(`{"file_path":"a.txt"}`), Usage: providers.Usage{InputTokens: 50000}}
	}
	f.SetSteps(
		fake.TextStep{Chunks: []string{"first answer"}, Usage: providers.Usage{InputTokens: 1000}},
		read("r1"), fail, read("r2"), fail, read("r3"), fail, read("r4"),
		fake.TextStep{Chunks: []string{"done"}},
	)
	e.run(t, "first question")
	e.run(t, "read it four times")
	n := 0
	for _, r := range f.Requests() {
		if strings.Contains(requestText(r), history.ForkSummaryMarker) {
			n++
		}
	}
	if n != 3 || len(e.compacted(t)) != 0 {
		t.Fatalf("summary requests = %d, compactions = %d", n, len(e.compacted(t)))
	}
}

// OpenAI-compatible refusals compact too: the "maximum context length"
// message and an HTTP 413 without sizes (COMPACT-12).
func TestL3ReactiveCompactionOpenAIRefusals(t *testing.T) {
	for name, refusal := range map[string]*providers.Error{
		"context length": {Provider: "fake", Kind: providers.ErrBadRequest, StatusCode: 400,
			Msg: "This model's maximum context length is 50000 tokens. However, your messages resulted in 52000 tokens."},
		"413": {Provider: "fake", Kind: providers.ErrBadRequest, StatusCode: 413, Msg: "Request Entity Too Large"},
	} {
		t.Run(name, func(t *testing.T) {
			e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
				knownWindow(50000)(c)
				c.SystemSettings = []byte(`{"precomputeCompactionEnabled": false}`)
			}})
			f := e.d.Fake()
			f.SetSteps(
				fake.TextStep{Chunks: []string{"first answer"}, Usage: providers.Usage{InputTokens: 26000}},
				fake.ErrorStep{Err: refusal},
				fake.TextStep{Chunks: []string{"<summary>REACTIVE-SUMMARY</summary>"}},
				fake.TextStep{Chunks: []string{"second answer"}},
			)
			e.run(t, "first question")
			e.run(t, "second question")
			c := e.compacted(t)
			if len(c) != 1 || c[0]["trigger"] != history.TriggerReactive {
				t.Fatalf("session.compacted = %v", c)
			}
			if text := requestText(lastRequest(t, f)); hasLine(text, "first question") || !strings.Contains(text, "REACTIVE-SUMMARY") || !hasLine(text, "second question") {
				t.Fatalf("request sent again:\n%s", text)
			}
		})
	}
}

// CLAUDE_CODE_MAX_CONTEXT_TOKENS states the model's window and
// CLAUDE_CODE_DISABLE_1M_CONTEXT holds a larger one to 200K (review C
// item 16).
func TestL3ContextWindowEnvironment(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
		c.History.DefaultContextWindow = 50000
	}})
	if rep := e.strategy(t); rep.ContextWindow != 50000 {
		t.Fatalf("window = %d (%s), want the configured 50000", rep.ContextWindow, rep.ContextWindowSource)
	}
	t.Setenv("CLAUDE_CODE_MAX_CONTEXT_TOKENS", "1000000")
	if rep := e.strategy(t); rep.ContextWindow != 1000000 || rep.ContextWindowSource != "env" {
		t.Fatalf("with CLAUDE_CODE_MAX_CONTEXT_TOKENS: %d (%s)", rep.ContextWindow, rep.ContextWindowSource)
	}
	t.Setenv("SXH_DISABLE_1M_CONTEXT", "1")
	if rep := e.strategy(t); rep.ContextWindow != 200000 {
		t.Fatalf("with SXH_DISABLE_1M_CONTEXT: %d", rep.ContextWindow)
	}
}

// CLAUDE_CODE_DISABLE_UNKNOWN_MODEL_WINDOW_ENFORCEMENT: the threshold of
// a model whose window is only the default is enforced (source
// "unknown-model") unless the variable is set; then it is Claude Code's
// "auto" and not enforced.
func TestL3UnknownModelWindowEnforcementOff(t *testing.T) {
	configure := func(c *config.Config) { c.History.DefaultContextWindow = 80000 }
	if rep := setup(t, daemontest.Options{Configure: configure}).strategy(t); !rep.Enforced || rep.ThresholdSource != "unknown-model" {
		t.Fatalf("without the variable: %+v", rep)
	}
	t.Setenv("CLAUDE_CODE_DISABLE_UNKNOWN_MODEL_WINDOW_ENFORCEMENT", "1")
	if rep := setup(t, daemontest.Options{Configure: configure}).strategy(t); rep.Enforced || rep.ThresholdSource != "auto" || rep.Threshold != 47000 {
		t.Fatalf("with the variable: %+v", rep)
	}
}
