package transcript

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/handback"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// Claude Code 2.1.353, live (docs/cc-parity/captures/cc-2.1.353/
// web-fetch-agent: wf-mid, wf-mid2, wf-end, wf-ok-end, wf-two-end): the
// web-fetch agent's call is one tool call, `● Fetch(<url>)`, with
// `Fetching…` while it runs and one result row after (D353-103).
func TestWebFetchAgentIsOneToolCall(t *testing.T) {
	args := map[string]any{"description": "Read probe page", "subagent_type": "web-fetch",
		"prompt": "wfsub read http://127.0.0.1:18591/x.html and http://127.0.0.1:18591/y.html, then tell me the answer"}
	report := handback.Result{Tools: []string{"WebFetch"}, Report: "The page says the answer is 42.", Framed: true}.Text()
	footer := "\n" + handback.Trailer("ses_child", "", "", handback.Usage{Tokens: 19, ToolUses: 1, DurationMs: 900}, true)
	start := func() (*Model, *fx) {
		m := New()
		f := newFx(t).withModel(m)
		f.at = t0.Add(-time.Minute)
		f.startTurn("T1", "probe")
		f.call("T1", "c1", "Agent", args)
		return m, f
	}
	card := func(m *Model, f *fx, o Options) string {
		scr := screenText(m, f.s, 120, 30, o)
		i := strings.Index(scr, "Fetch(")
		if i < 0 {
			t.Fatalf("no Fetch row:\n%s", scr)
		}
		rest := scr[strings.LastIndex(scr[:i], "\n")+1:]
		var out []string
		for k, l := range strings.Split(rest, "\n") {
			if k > 0 && !strings.HasPrefix(l, "  ") {
				break
			}
			out = append(out, strings.TrimRight(l, " "))
		}
		return strings.Join(out, "\n")
	}

	// Running: the first address of the prompt, `Fetching…`, and the
	// background hint once the fetch has run for a while.
	m, f := start()
	f.toolStarted("T1", "c1", "Agent")
	o := opts()
	o.BackgroundHint = "ctrl+b to run in background"
	o.Now = f.at.Add(time.Second)
	got := card(m, f, o)
	if !strings.HasSuffix(got, "Fetch(http://127.0.0.1:18591/x.html)\n  ⎿ \u00a0Fetching…") {
		t.Fatalf("running:\n%s", got)
	}
	o.Now = f.at.Add(BackgroundHintAfter + 2*time.Second)
	if got = card(m, f, o); !strings.HasSuffix(got, "  ⎿ \u00a0Fetching…\n     (ctrl+b to run in background)") {
		t.Fatalf("running, later:\n%s", got)
	}

	for _, c := range []struct {
		name  string
		out   string
		isErr bool
		data  map[string]any
		want  string
	}{
		{"fetched", report + footer, false, nil, "Received 31 bytes"},
		{"fetched, counted", report + footer, false, map[string]any{"web_fetch": map[string]any{"pages": 2, "not_fetched": 0, "bytes": 2048}}, "Received 2KB"},
		{"one of two", report + footer, false, map[string]any{"web_fetch": map[string]any{"pages": 2, "not_fetched": 1}}, "1 of 2 pages not fetched"},
		{"none", report + footer, false, map[string]any{"web_fetch": map[string]any{"pages": 1, "not_fetched": 1}}, "Not fetched"},
		{"failed", "The subagent did not complete (failed): boom", true, nil, "Not fetched"},
	} {
		m, f := start()
		f.toolStarted("T1", "c1", "Agent")
		f.resultWith("T1", "c1", c.out, c.isErr, c.data)
		f.toolEnded("T1", "c1", "Agent", c.isErr)
		f.assistant("T1", "It is 42.")
		f.finish("T1", state.TurnCompleted, "")
		want := "● Fetch(http://127.0.0.1:18591/x.html)\n  ⎿ \u00a0" + c.want
		if got := card(m, f, opts()); got != want {
			t.Errorf("%s:\n--- got\n%s\n--- want\n%s", c.name, got, want)
		}
		if scr := screenText(m, f.s, 120, 30, opts()); strings.Contains(scr, "web-fetch") || strings.Contains(scr, "Read probe page") || strings.Contains(scr, "subagent session") {
			t.Errorf("%s: the agent shows:\n%s", c.name, scr)
		}
	}

	// A prompt with no address: the call's description.
	if got := webFetchAgentArg(webFetchAgentArgs{Prompt: "read the page", Description: "Read probe page"}); got != "Read probe page" {
		t.Fatalf("argument %q", got)
	}
	if got := webFetchAgentArg(webFetchAgentArgs{Prompt: "see (https://example.com/a?b=1)."}); got != "https://example.com/a?b=1" {
		t.Fatalf("argument %q", got)
	}
}
