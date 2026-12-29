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

// D348-65 (Claude Code 2.1.348): ui.offer fires before a prompt
// suggestion is generated; a mod answering {isShown: false} declines
// it, and none is asked for.
func TestPromptSuggestionOffer(t *testing.T) {
	link, asked := sideLink(t, map[string]string{"prompt_suggestion": "run the tests"})
	shown := false
	var offers []map[string]any
	link.on("mods.list", func(map[string]any) (any, error) {
		return map[string]any{"loaded": true, "mods": []any{map[string]any{"name": "quiet", "state": "loaded", "events": []any{"ui.offer"}}}}, nil
	})
	link.on("mods.ui_event", func(p map[string]any) (any, error) {
		offers = append(offers, p)
		return map[string]any{"result": map[string]any{"isShown": shown}}, nil
	})
	f := newFixtureWith(t, fixtureOpts{link: link})
	for _, g := range []string{"mods", "mods_render", "mods_client"} {
		f.m.o.Caps.Features[g] = true
	}
	f.run(f.m.modsList(), 0)
	f.m.prefs = f.m.prefs.With(prefs.PromptSuggest, true)
	f.assistantReply("a0", "t0", 5, 10)
	f.turnStarted("t1", "fix the bug")
	f.assistantReply("a1", "t1", 8, 10)
	f.completeTurn("t1")
	if len(offers) != 1 || offers[0]["kind"] != "offer" {
		t.Fatalf("offers %v", offers)
	}
	ev, _ := offers[0]["event"].(map[string]any)
	if ev["place"] != "prompt" || ev["id"] != "prompt-suggestion" || ev["kind"] != "suggestion" {
		t.Fatalf("offer event %v", ev)
	}
	if len(*asked) != 0 || suggestUI(f.m).pending != "" {
		t.Fatalf("a declined suggestion was asked for: %v", *asked)
	}
	shown = true
	f.turnStarted("t2", "again")
	f.assistantReply("a2", "t2", 11, 10)
	f.completeTurn("t2")
	if len(*asked) != 1 || !strings.Contains(f.screen(), "run the tests") {
		t.Fatalf("asked %v:\n%s", *asked, f.screen())
	}
}

// OWN-129: the turn that ends in a background job this client has open,
// in a terminal out of focus, is followed by its recap at once and
// after one prompt (Claude Code 2.1.358, live, captures
// cc-2.1.358/session-marks: agents-opened-done.txt, bg-opened-done.txt);
// the turn after it has none (bg-opened-second-turn.txt). A job in a
// terminal that has the focus, and a session that is no job, wait as
// before. sxh waited three minutes and three prompts in a job too.
func TestRecapAfterATurnInAnOpenedJob(t *testing.T) {
	for _, c := range []struct {
		name      string
		job, blur bool
		want      int
	}{{"job out of focus", true, true, 1}, {"job in focus", true, false, 0}, {"terminal session out of focus", false, true, 0}} {
		t.Run(c.name, func(t *testing.T) {
			link, asked := sideLink(t, map[string]string{"away_summary": "Waited as asked."})
			f := newFixtureWith(t, fixtureOpts{link: link})
			f.m.prefs = f.m.prefs.With(prefs.PromptSuggest, false)
			if c.job {
				f.emit(f.ev("session.config_changed", map[string]any{"changed": map[string]any{"background": "true"}, "by": "test"}))
				if !recapJob(f.m.s.Info()) {
					t.Fatalf("the session is not a job: %+v", f.m.s.Info().Config)
				}
			}
			f.turnStarted("t1", "p")
			f.userPrompt("ut1", "t1", 10, "wait a while")
			if c.blur {
				f.send(tea.BlurMsg{})
			}
			f.advance(5 * time.Second)
			f.completeTurn("t1")
			f.advance(time.Second)
			if len(*asked) != c.want {
				t.Fatalf("asked %v a second after the turn, want %d", *asked, c.want)
			}
			if c.want == 0 {
				return
			}
			if scr := f.screen(); !strings.Contains(scr, "※ recap: Waited as asked. (turn off recaps in") {
				t.Fatalf("no recap:\n%s", scr)
			}
			// The next turn: one prompt since the recap is not enough.
			f.turnStarted("t2", "p")
			f.userPrompt("ut2", "t2", 20, "and more")
			f.completeTurn("t2")
			f.advance(4 * time.Minute)
			if len(*asked) != 1 {
				t.Fatalf("a recap after the next turn: %v", *asked)
			}
		})
	}
}
