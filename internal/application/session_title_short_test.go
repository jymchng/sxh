package application

import "testing"

// A prompt under ten characters does not go into the session title's
// request (Claude Code 2.1.358, live, probes tt1 to tt6 of 2026-12-30);
// it still counts as a new prompt for the third request.
func TestSessionTitleLeavesShortPromptsOut(t *testing.T) {
	ts := &titleState{}
	ts.init()
	ts.prompts["s"] = []string{"the first prompt", ""}
	ts.tries["s"], ts.sent["s"] = 2, 1
	if got := ts.text("s"); got != "the first prompt" {
		t.Errorf("text %q", got)
	}
	if !ts.newPrompts("s") {
		t.Error("the short prompt asks for the third request")
	}
	ts.prompts["s"] = append(ts.prompts["s"], "say twoooo")
	if got := ts.text("s"); got != "the first prompt\n\nsay twoooo" {
		t.Errorf("text %q", got)
	}
}
