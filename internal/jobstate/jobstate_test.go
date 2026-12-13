package jobstate

import (
	"errors"
	"strings"
	"testing"
)

// Knowledge 06:220, OWN-036: the markers and closing shapes of Claude
// Code 2.1.337's cQr decide a state without the model.
func TestPreclassifyBranches(t *testing.T) {
	for _, c := range []struct {
		text, branch, state, tempo string
	}{
		{"All tests pass.\nresult: fixed the race in middleware.ts", "result-marker", Done, TempoIdle},
		{"result: draft ready\nnext: wait for CI", "result-then-next", Working, TempoIdle},
		{"I tried everything.\nfailed: the repository has no such module", "failed-marker", Failed, TempoIdle},
		{"blocked: need the staging password", "blocked-marker", Blocked, TempoBlocked},
		{"needs input - which region should I deploy to", "blocked-marker", Blocked, TempoBlocked},
		{"The fix is ready. Which approach do you prefer?", "trailing-q", Blocked, TempoBlocked},
		{"Pushed the branch. Waiting on CI for #4821.", "wait-external", Working, TempoIdle},
		{"The PR is green. Awaiting your approval to merge.", "awaiting-user", Blocked, TempoBlocked},
		{"The token was rejected. Please run /login and retry.", "ask-verb", Blocked, TempoBlocked},
		{"The request came back with 401 Unauthorized from the registry.", "auth-prose", Blocked, TempoBlocked},
		{"Found it. Now let me patch the handler.", "working-verb", Working, TempoActive},
		{"Done with the first half. 3 agents still running", "agents-status", Working, TempoIdle},
		{"Deploy started. I'll check back in 10 minutes", "will-check-back", Working, TempoIdle},
		{"The credentials are missing. I can't proceed without them", "cant-proceed", Blocked, TempoBlocked},
		{"There is no such API. Giving up.", "giving-up", Failed, TempoIdle},
		{"Rebased cleanly. Opened PR #12", "pushed-committed", Done, TempoIdle},
		{"All green. Ready for review", "ready-for", Done, TempoIdle},
		{"Checked all cases. VERDICT: PASS", "verdict-marker", Done, TempoIdle},
		{"The server is down. Please start the database first", "please-do-x", Blocked, TempoBlocked},
		{"That is all I can do safely. Stopping here until the schema is agreed", "stopping-here", Blocked, TempoBlocked},
	} {
		v := Preclassify(c.text)
		if v == nil || v.Branch != c.branch || v.State != c.state || v.Tempo != c.tempo {
			t.Errorf("%q: got %+v, want %s %s %s", c.text, v, c.branch, c.state, c.tempo)
		}
	}
	// Left to the model: plain statements, offers, markers inside a
	// code fence, negated or self-polling waits.
	for _, text := range []string{
		"",
		"The cause is a stale cache entry in the resolver.",
		"Fixed it. Want me to also clean up the old helper?",
		"Example output:\n```\nresult: 42\n```\nThat is the format.",
		"Nothing is pending your approval.",
		"Let me know if you want the docs updated too.",
		"I'll wait for the review",
	} {
		if v := Preclassify(text); v != nil {
			t.Errorf("%q: got %+v, want no verdict", text, v)
		}
	}
	if got := Clip(strings.Repeat("x", 900), TextMax); len([]rune(got)) != TextMax || !strings.HasSuffix(got, "…") {
		t.Errorf("Clip = %d characters", len([]rune(got)))
	}
}

// The prompt, the answer and the merge are Claude Code's gwd, _wd and uQr.
func TestClassifyWithTheModel(t *testing.T) {
	in := PromptInput{Tail: "The cause is a stale cache entry.", Prev: Working, LatestAsk: "why is it slow", ToolSummary: ToolSummary([]string{"Read", "Bash", "Bash"}), MinsInState: 3}
	want := "Current state: working (for 3m)\nTool calls so far: Bash×2, Read\nUser's most recent ask: \"why is it slow\"\n\nAssistant message tail (last 33 chars):\nThe cause is a stale cache entry."
	if got := UserPrompt(in); got != want {
		t.Fatalf("prompt:\n%q\nwant\n%q", got, want)
	}
	if got := UserPrompt(PromptInput{Tail: strings.Repeat("a", 3000)}); !strings.Contains(got, "Tool calls so far: none\n\nAssistant message tail (last 2000 chars):\n") {
		t.Fatalf("defaults and tail limit: %q", got[:120])
	}
	sys := SystemPrompt(false)
	if len(sys) != 2 || !strings.HasPrefix(sys[0], "A user kicked off a Claude Code agent to do a coding task and walked away.") ||
		!strings.HasPrefix(sys[1], "HANDED OVER FOR THE USER'S OWN MERGE OR REVIEW") || len(SystemPrompt(true)) != 1 {
		t.Fatal("system prompt blocks")
	}

	var prompts []string
	answers := []string{"not json", "```json\n{\"state\":\"done\",\"detail\":\"found stale cache entry\",\"tempo\":\"active\",\"output\":{\"result\":\"The resolver cache was stale\",\"other\":\"x\"}}\n```"}
	v := Classify(in, func(p string) (string, error) {
		prompts = append(prompts, p)
		return answers[len(prompts)-1], nil
	})
	if v.Source != "llm" || v.State != Done || v.Tempo != TempoIdle || v.Detail != "found stale cache entry" || v.Result != "The resolver cache was stale" || v.Needs != "" {
		t.Fatalf("verdict = %+v", v)
	}
	if len(prompts) != 2 || prompts[1] != want+RetrySuffix {
		t.Fatalf("retry prompt = %q", prompts)
	}
	// No model, or a model that fails: the heuristic keeps the state
	// and shows the last line.
	for _, ask := range []func(string) (string, error){nil, func(string) (string, error) { return "", errors.New("down") }} {
		v := Classify(PromptInput{Tail: "one\n\nthe last line\n", Prev: Done}, ask)
		if v.Source != "heuristic" || v.State != Working || v.Tempo != TempoIdle || v.Detail != "the last line" {
			t.Fatalf("heuristic verdict = %+v", v)
		}
	}
	// A marker needs no model.
	v = Classify(PromptInput{Tail: "blocked: need the key"}, func(string) (string, error) { t.Fatal("asked"); return "", nil })
	if v.Source != "preclassify" || v.State != Blocked || v.Needs != "need the key" {
		t.Fatalf("preclassified verdict = %+v", v)
	}
	// An unknown state keeps the previous one; a blocked tempo keeps needs.
	a, ok := Parse(`{"state":"paused","tempo":"blocked","needs":"reply go"}`)
	if m := Merge(a, Working, nil); !ok || m.State != Working || m.Tempo != TempoBlocked || m.Needs != "reply go" {
		t.Fatalf("merge = %+v", m)
	}
	if got := LatestAsk("<system-reminder>x</system-reminder>\n  do " + strings.Repeat("y", 400)); len([]rune(got)) != AskMax || !strings.HasPrefix(got, "do y") {
		t.Fatalf("latest ask = %q", got)
	}
	if s, n := APIErrorNeeds("invalid_request", "prompt is too long"); s != Blocked || n != "request too large — /compact or trim" {
		t.Fatalf("api error = %s %s", s, n)
	}
	if s, n := APIErrorNeeds("unknown", ""); s != Failed || n != "API error" {
		t.Fatalf("api error = %s %s", s, n)
	}
}
