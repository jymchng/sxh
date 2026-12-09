package tui

import (
	"regexp"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// fromClient is the mark above a prompt another client sent:
// "› from <client id>".
var fromClient = regexp.MustCompile(`› from \S+`)

// SESS-02: two TUIs on one session. A prompt the first sends shows on
// the second with the mark of the client that sent it; the sender shows
// its own prompt without a mark.
func TestOtherClientPromptMarked(t *testing.T) {
	harness.Require(t)
	f := newFixture(t)
	first := f.openLabelled("first", normal)
	f.ready(first)
	id := f.sessionID()
	second := f.openLabelled("second", normal, resumeArgs(id)...)
	f.ready(second)

	submit(first, "e2e hello")
	for _, term := range []*harness.Term{first, second} {
		term.WaitFlat("Hello from the scripted fake provider.")
		waitIdle(term)
	}
	s := second.WaitFor(fromClient)
	second.Checkpoint("from-another-client")
	// The mark is the row right above the prompt.
	lines := strings.Split(s.String(), "\n")
	found := false
	for i, l := range lines {
		if fromClient.MatchString(l) && i+1 < len(lines) && strings.Contains(lines[i+1], "e2e hello") {
			found = true
		}
	}
	if !found {
		t.Fatalf("the mark is not above the prompt:\n%s", s.Framed())
	}
	if own := first.Screen(); fromClient.MatchString(own.String()) {
		t.Fatalf("the sender marks its own prompt:\n%s", own.Framed())
	}
	first.Checkpoint("own-prompt")

	// The other way round.
	submit(second, "e2e hello again")
	first.WaitFor(func(s harness.Screen) bool {
		lines := strings.Split(s.String(), "\n")
		for i, l := range lines {
			if fromClient.MatchString(l) && i+1 < len(lines) && strings.Contains(lines[i+1], "e2e hello again") {
				return true
			}
		}
		return false
	})
	for _, term := range []*harness.Term{first, second} {
		waitIdle(term)
	}
}
