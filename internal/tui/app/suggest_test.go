package app

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
)

func sideLink(t *testing.T, answers map[string]string) (*scriptLink, *[]string) {
	t.Helper()
	link := newScriptLink("side_query", gateSidePurpose)
	var asked []string
	link.on("session.side_query", func(p map[string]any) (any, error) {
		purpose, _ := p["purpose"].(string)
		asked = append(asked, purpose)
		return map[string]any{"query_id": p["query_id"], "answer": answers[purpose]}, nil
	})
	link.on("session.side_query.cancel", ok(map[string]any{"cancelled": true}))
	return link, &asked
}

func (f *fixture) userPrompt(id, turn string, seq int64, text string) {
	ev := f.ev("message.created", map[string]any{"item_id": id, "type": state.ItemUser})
	ev.Item = item(id, turn, state.ItemUser, seq, map[string]any{"text": text})
	f.emit(ev)
}

func (f *fixture) completeTurn(id string) {
	f.emit(f.ev("turn.completed", map[string]any{"turn_id": id, "status": state.TurnCompleted}))
}

// CONF-167, COMP-24: promptSuggestionEnabled: after a completed turn
// the predicted prompt is the empty composer's placeholder; Tab takes
// it, Enter sends it; the setting off asks for nothing.
func TestPromptSuggestion(t *testing.T) {
	link, asked := sideLink(t, map[string]string{"prompt_suggestion": "run the tests"})
	f := newFixtureWith(t, fixtureOpts{link: link})
	f.m.prefs = f.m.prefs.With(prefs.PromptSuggest, true)
	f.turnStarted("t0", "start")
	f.assistantReply("a0", "t0", 5, 10)
	f.completeTurn("t0")
	if len(*asked) != 0 {
		t.Fatalf("asked with one assistant message (early_conversation): %v", *asked)
	}
	f.turnStarted("t1", "fix the bug")
	f.assistantReply("a1", "t1", 8, 10)
	f.completeTurn("t1")
	if len(*asked) != 1 || (*asked)[0] != "prompt_suggestion" {
		t.Fatalf("asked %v", *asked)
	}
	if !strings.Contains(f.screen(), "run the tests") {
		t.Fatalf("no suggestion:\n%s", f.screen())
	}
	f.key("tab")
	if f.m.comp.Value() != "run the tests" {
		t.Fatalf("tab: %q", f.m.comp.Value())
	}
	f.m.comp.SetValue("")

	f.turnStarted("t2", "x")
	if suggestUI(f.m).text != "" {
		t.Fatal("a new turn keeps the suggestion")
	}
	f.completeTurn("t2")
	f.key("enter")
	if scr := f.screen(); f.m.comp.Value() != "" || !strings.Contains(scr, f.m.g.Prompt+" run the tests") {
		t.Fatalf("enter did not send the suggestion:\n%s", scr)
	}

	link2, asked2 := sideLink(t, map[string]string{"prompt_suggestion": "x y"})
	f2 := newFixtureWith(t, fixtureOpts{link: link2})
	f2.m.prefs = f2.m.prefs.With(prefs.PromptSuggest, false)
	f2.assistantReply("a0", "t0", 5, 10)
	f2.assistantReply("a1", "t0", 6, 10)
	f2.turnStarted("t1", "x")
	f2.completeTurn("t1")
	if len(*asked2) != 0 {
		t.Fatalf("asked with the setting off: %v", *asked2)
	}
}

// COMP-24 (owner decision 2026-12-09, question 17): prompt suggestions
// are off unless the setting or CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION
// turns them on; Claude Code's skip rules: a cold cache, turns without
// the person.
func TestPromptSuggestionEnableAndSkip(t *testing.T) {
	two := func(f *fixture) {
		f.assistantReply("a0", "t0", 5, 10)
		f.assistantReply("a1", "t0", 6, 10)
	}
	link, asked := sideLink(t, map[string]string{"prompt_suggestion": "run the tests"})
	f := newFixtureWith(t, fixtureOpts{link: link})
	two(f)
	f.turnStarted("t1", "x")
	f.completeTurn("t1")
	if len(*asked) != 0 {
		t.Fatalf("asked by default: %v", *asked)
	}
	t.Setenv("CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION", "true")
	f.turnStarted("t2", "x")
	f.completeTurn("t2")
	if len(*asked) != 1 {
		t.Fatalf("not asked with the variable on: %v", *asked)
	}
	// The setting wins over the variable.
	f.m.prefs = f.m.prefs.With(prefs.PromptSuggest, false)
	f.turnStarted("t3", "x")
	f.completeTurn("t3")
	if len(*asked) != 1 {
		t.Fatalf("asked with the setting off: %v", *asked)
	}
	t.Setenv("CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION", "")

	// A cold cache: the last call read more than 10,000 uncached tokens.
	link, asked = sideLink(t, map[string]string{"prompt_suggestion": "run the tests"})
	f = newFixtureWith(t, fixtureOpts{link: link})
	f.m.prefs = f.m.prefs.With(prefs.PromptSuggest, true)
	two(f)
	f.turnStarted("t1", "x")
	f.emit(f.ev("usage.recorded", map[string]any{"turn_id": "t1", "input_tokens": 12000, "output_tokens": 10}))
	f.completeTurn("t1")
	if got := f.m.suggestSkip(); len(*asked) != 0 || got != "cache_cold" {
		t.Fatalf("cold cache: asked %v skip %q", *asked, got)
	}
	f.turnStarted("t2", "x")
	f.emit(f.ev("usage.recorded", map[string]any{"turn_id": "t2", "input_tokens": 20, "output_tokens": 10, "cache_read_tokens": 50000}))
	f.completeTurn("t2")
	if len(*asked) != 1 {
		t.Fatalf("warm cache: asked %v", *asked)
	}
	// Turns without the person: after 8, only every power of two.
	suggestUI(f.m).unattended = 8
	if got := f.m.suggestSkip(); got != "not_user_started" { // the 9th
		t.Fatalf("9th unattended turn: %q", got)
	}
	suggestUI(f.m).unattended = 15
	if got := f.m.suggestSkip(); got != "" { // the 16th
		t.Fatalf("16th unattended turn: %q", got)
	}
	f.key("x")
	if suggestUI(f.m).unattended != 0 {
		t.Fatal("a key did not reset the unattended turns")
	}
}

// COMP-24: a new session's empty prompt shows Claude Code's example
// (plugin cc-plugin-example-prompts): `Try "…"`, picked by a hash of the
// session id, naming a workspace file; the first prompt takes it away.
func TestExamplePlaceholder(t *testing.T) {
	// Claude Code's exampleOf: (e<<5)-e+charCode over the id, then
	// (abs(e)>>>8) % 8.
	for id, want := range map[string]string{
		"":    `Try "fix lint errors"`,
		"abc": exampleOf("abc", ""),
	} {
		if got := exampleOf(id, ""); got != want {
			t.Errorf("exampleOf(%q) = %q", id, got)
		}
	}
	seen := map[string]bool{}
	for _, id := range []string{"s1", "sess_0123456789", "b7f1c2d4-aaaa-bbbb-cccc-0123456789ab", "x", "another-session", "zzzzzzzz", "q1w2e3", "0f", "session-9", "abcdefgh-ijkl"} {
		ex := exampleOf(id, "main.go")
		if !strings.HasPrefix(ex, `Try "`) || !strings.HasSuffix(ex, `"`) || strings.Contains(ex, "<filepath>") {
			t.Fatalf("exampleOf(%q) = %q", id, ex)
		}
		seen[ex] = true
	}
	if len(seen) < 3 {
		t.Fatalf("the hash picks too few examples: %v", seen)
	}
	if got := exampleOf("sess_0123456789", ""); strings.Contains(got, "main.go") {
		t.Fatalf("no file: %q", got)
	}

	f := newFixtureWith(t, fixtureOpts{})
	want := exampleOf(f.m.sid(), "")
	if got := f.m.comp.Placeholder(); got != want {
		t.Fatalf("placeholder %q, want %q", got, want)
	}
	if !strings.Contains(f.screen(), `Try "`) {
		t.Fatalf("the example is not drawn:\n%s", f.screen())
	}
	f.turnStarted("t1", "hello")
	if got := f.m.comp.Placeholder(); got != "" {
		t.Fatalf("the example stays after the first prompt: %q", got)
	}
}

// CONF-168: awaySummaryEnabled: 3 minutes after the last turn, with the
// terminal unfocused, a "※ recap:" line joins the conversation.
func TestAwayRecap(t *testing.T) {
	link, asked := sideLink(t, map[string]string{"away_summary": "You were fixing the parser; next, run the tests."})
	f := newFixtureWith(t, fixtureOpts{link: link})
	f.m.prefs = f.m.prefs.With(prefs.PromptSuggest, false)
	for i, id := range []string{"t1", "t2", "t3"} {
		f.turnStarted(id, "p")
		f.userPrompt("u"+id, id, int64(10+i), "prompt "+id)
		f.completeTurn(id)
	}
	f.send(tea.BlurMsg{})
	f.advance(time.Minute)
	if len(*asked) != 0 {
		t.Fatal("recap before 3 minutes")
	}
	f.advance(2*time.Minute + time.Second)
	if len(*asked) != 1 || (*asked)[0] != "away_summary" {
		t.Fatalf("asked %v", *asked)
	}
	scr := f.screen()
	if !strings.Contains(scr, "※ recap: You were fixing the parser; next, run the tests. (turn off recaps in") {
		t.Fatalf("no recap:\n%s", scr)
	}
	f.advance(5 * time.Minute)
	if len(*asked) != 1 {
		t.Fatal("a second recap without new prompts")
	}
}
