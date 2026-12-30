package history_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/history"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
)

// readerEnv is a session whose window is 200k (threshold 167000) and
// whose workspace has a file to read.
func readerEnv(t *testing.T) *env {
	return setup(t, daemontest.Options{Configure: func(c *config.Config) {
		c.History.DefaultContextWindow = 200000
	}})
}

const (
	filled  = 168000 // over the threshold
	noText  = ""
	summary = "<summary>PARITY-SUMMARY</summary>"
)

// say, call and sum are the steps of a conversation; every call reads a
// file that is not there, which is a result like any other.
func say(text string, usage int64) fake.TextStep {
	return fake.TextStep{Chunks: []string{text}, Usage: providers.Usage{InputTokens: usage}}
}

func call(id string, usage int64) fake.ToolCallStep {
	return fake.ToolCallStep{CallID: id, Tool: "Read", Args: json.RawMessage(`{"file_path":"` + id + `.txt"}`), Usage: providers.Usage{InputTokens: usage}}
}

// shape is the sequence of requests, "S<messages>" for a summary
// request and "<messages>" for the conversation's own; user messages in
// a row count as one, as the API gets them, and notices as none.
func shape(reqs []providers.Request) string {
	var out []string
	for _, r := range reqs {
		n, last := 0, providers.Role("")
		for _, m := range r.Messages {
			role := m.Role
			if role == providers.RoleSystem {
				continue
			}
			if role == providers.RoleTool {
				role = providers.RoleUser
			}
			if role != last {
				n++
			}
			last = role
		}
		s := fmt.Sprint(n)
		if strings.Contains(requestText(r), history.ForkSummaryMarker) {
			s = "S" + s
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

func (e *env) failures(t *testing.T) string {
	t.Helper()
	evs, err := e.d.App.EventsReplay(context.Background(), e.sid, 0, 0, []string{"session.compaction_failed"})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, ev := range evs {
		var p struct {
			Failures  int    `json:"failures"`
			ErrorCode string `json:"error_code"`
		}
		_ = json.Unmarshal(ev.Payload, &p)
		out = append(out, fmt.Sprintf("%d %s", p.Failures, p.ErrorCode))
	}
	return strings.Join(out, ", ")
}

// COMPACT-31 (Claude Code 2.1.358, live, probes a3, a4 to a6 and parity
// run autocompact/turns): the failed compactions are counted for each
// turn, which gives up at its third; the next prompt tries again.
// Before a turn's first and second call an attempt is two requests, the
// whole conversation and the same without the kept round; before its
// third it is one.
func TestL3FirstSummaryRequestOfAnAttempt(t *testing.T) {
	e := readerEnv(t)
	f := e.d.Fake()
	f.SetSteps(
		call("a", 100), call("b", filled), say(noText, filled), say("one done", filled),
		say(noText, filled), say(noText, filled), call("c", filled), // before the second turn's first call
		say(noText, filled), say(noText, filled), call("d", filled), // before its second
		say(noText, filled), call("e", filled), call("f", filled), say("two done", filled), // before its third: given up
		say(noText, filled), say(noText, filled), say("three done", filled), // the third turn tries again
	)
	e.run(t, "question one")
	e.run(t, "question two")
	e.run(t, "question three")
	if got, want := shape(f.Requests()), "1 3 S3 5 S7 S5 7 S9 S7 9 S9 11 13 15 S17 S15 17"; got != want {
		t.Errorf("requests:\n%s\nwant\n%s", got, want)
	}
	const empty = "summarization produced empty response"
	if got, want := e.failures(t), strings.Join([]string{"1 " + empty, "1 " + empty, "2 " + empty, "3 " + empty, "1 " + empty}, ", "); got != want {
		t.Errorf("failures: %s\nwant %s", got, want)
	}
	var sums []string
	for _, r := range f.Requests() {
		if text := requestText(r); strings.Contains(text, history.ForkSummaryMarker) {
			sums = append(sums, text)
		}
	}
	// The new prompt is in none of the requests made before its turn.
	if len(sums) != 8 || hasLine(sums[1], "question two") || !hasLine(sums[1], "one done") || hasLine(sums[2], "one done") {
		t.Errorf("%d summary requests; the second and third:\n%s\n---\n%s", len(sums), sums[1], sums[2])
	}
}

// COMPACT-31 (Claude Code 2.1.358, live, probes f1 to f4 of 2026-12-30,
// "round ladder exhausted, last resort (keeping 0 trailing messages")":
// a compaction one or two model calls after the turn's last one
// summarizes everything and keeps nothing; three calls after it, the
// last round is kept again.
func TestL3RefillKeepsNothing(t *testing.T) {
	for between, want := range map[int]string{
		1: "1 3 5 7 S7 3 S5 1",
		2: "1 3 5 7 S7 3 5 S7 1",
		3: "1 3 5 7 S7 3 5 7 S7 3",
	} {
		t.Run(fmt.Sprint(between), func(t *testing.T) {
			e := readerEnv(t)
			f := e.d.Fake()
			steps := []fake.Step{call("a", 100), call("b", 100), call("c", 100), call("d", filled), say(summary, 100)}
			for i := 1; i < between; i++ {
				steps = append(steps, call(fmt.Sprintf("m%d", i), 100))
			}
			steps = append(steps, call("z", filled), say(summary, 100), say("done", 100))
			f.SetSteps(steps...)
			e.run(t, "the question")
			if got := shape(f.Requests()); got != want {
				t.Errorf("requests:\n%s\nwant\n%s", got, want)
			}
		})
	}
}

// COMPACT-31 (Claude Code 2.1.358, live, probe g3: "no assistant
// messages in summarize set, bailing"): when only the starting prompt
// stands before the kept round there is no summary request, with a
// second prompt behind the round either; at the blocking limit
// everything but the new prompt is summarized (probe xb1).
func TestL3NoSummaryOfAPromptAlone(t *testing.T) {
	e := readerEnv(t)
	f := e.d.Fake()
	f.SetSteps(say("one done", filled), say("two done", 100))
	e.run(t, "question one")
	e.run(t, "question two")
	if got := shape(f.Requests()); got != "1 3" {
		t.Errorf("requests: %s", got)
	}
	if got := e.failures(t); got != "1 "+history.CompactErrorTooFewGroups {
		t.Errorf("failures: %s", got)
	}
}

// COMPACT-31 (Claude Code 2.1.358, live, probes x1t and x1u): a request
// refused as too long in the middle of the first turn. After one call
// the prompt and the round are summarized and nothing kept, the prompt
// standing as "[earlier conversation truncated for compaction retry]";
// after two the last round is kept and the prompt is read.
func TestL3RefusedInTheFirstTurn(t *testing.T) {
	const cut = "[earlier conversation truncated for compaction retry]"
	refused := fake.ErrorStep{Err: &providers.Error{Provider: "fake", Kind: providers.ErrBadRequest, StatusCode: 400,
		Msg: "prompt is too long: 210000 tokens > 200000 maximum"}}
	for name, c := range map[string]struct {
		steps []fake.Step
		want  string
		cut   bool
	}{
		"one call":  {[]fake.Step{call("a", 100), refused, say(summary, 100), say("done", 100)}, "1 3 S3 1", true},
		"two calls": {[]fake.Step{call("a", 100), call("b", 100), refused, say(summary, 100), say("done", 100)}, "1 3 5 S3 3", false},
	} {
		t.Run(name, func(t *testing.T) {
			e := setup(t, daemontest.Options{Configure: knownWindow(200000)})
			f := e.d.Fake()
			f.SetSteps(c.steps...)
			e.run(t, "the question")
			reqs := f.Requests()
			if got := shape(reqs); got != c.want {
				t.Fatalf("requests: %s, want %s", got, c.want)
			}
			sum := requestText(reqs[len(reqs)-2])
			if hasLine(sum, cut) != c.cut || hasLine(sum, "the question") == c.cut {
				t.Errorf("summary request:\n%s", sum)
			}
		})
	}
}

// A prompt refused as too long whose compaction fails ends the turn with
// the reason in the error, unless the summary request was too long
// itself; a compaction that left the starting prompt out says so to the
// model (Claude Code 2.1.358, live, probes rf1 to rf5 of 2026-12-30).
func TestL3RefusedPromptSaysWhatFailed(t *testing.T) {
	bad := func(msg string) fake.Step {
		return fake.ErrorStep{Err: &providers.Error{Provider: "fake", Kind: providers.ErrBadRequest, StatusCode: 400, Msg: msg}}
	}
	refused := bad("prompt is too long: 210000 tokens > 200000 maximum")
	const note = "Note: part of the earlier conversation was too large to include and is NOT covered by this summary"
	for name, c := range map[string]struct {
		summary fake.Step
		rounds  int
		want    string // the turn's error; "": the turn goes on
	}{
		"no text":    {say("", 100), 1, "Prompt is too long · automatic compaction failed: summarization produced empty response"},
		"API error":  {bad("summary not wanted"), 1, "Prompt is too long · automatic compaction failed: API Error: 400 summary not wanted"},
		"too long":   {refused, 1, "Prompt is too long"},
		"one round":  {say(summary, 100), 1, ""},
		"two rounds": {say(summary, 100), 2, ""},
	} {
		t.Run(name, func(t *testing.T) {
			e := setup(t, daemontest.Options{Configure: knownWindow(200000)})
			f := e.d.Fake()
			var steps []fake.Step
			for range c.rounds {
				steps = append(steps, say("fine", 100))
			}
			f.SetSteps(append(steps, refused, c.summary, say("done", 100))...)
			for i := range c.rounds {
				e.run(t, fmt.Sprintf("question %d", i))
			}
			if c.want == "" {
				e.run(t, "the last one")
				if text := requestText(lastRequest(t, f)); strings.Contains(text, note) != (c.rounds == 1) {
					t.Errorf("the note on what the summary leaves out, %d rounds:\n%s", c.rounds, text)
				}
				return
			}
			id := e.submit(t, "the last one")
			e.wait(t, id, "FAILED")
			if turn, err := e.c.TurnGet(ctx(t), e.sid, id); err != nil || turn.Metadata["error_text"] != c.want && turn.Error != c.want {
				t.Errorf("error %q %v (%v), want %q", turn.Error, turn.Metadata, err, c.want)
			}
		})
	}
}
