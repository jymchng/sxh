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

// CONF-167: promptSuggestionEnabled: after a completed turn the
// predicted prompt is the empty composer's placeholder; Tab takes it,
// Enter sends it; the setting off asks for nothing.
func TestPromptSuggestion(t *testing.T) {
	link, asked := sideLink(t, map[string]string{"prompt_suggestion": "run the tests"})
	f := newFixtureWith(t, fixtureOpts{link: link})
	f.turnStarted("t1", "fix the bug")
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
	f2.turnStarted("t1", "x")
	f2.completeTurn("t1")
	if len(*asked2) != 0 {
		t.Fatalf("asked with the setting off: %v", *asked2)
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
