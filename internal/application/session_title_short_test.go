package application

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func newTitleState() *titleState {
	ts := &titleState{}
	ts.init()
	return ts
}

// A prompt under ten characters does not go into the session title's
// request (Claude Code 2.1.358, live, probes tt1 to tt6 of 2026-12-30);
// it still counts as a prompt. A request holds the last six prompts, all
// but the last cut to 300 characters; at a turn's end the last one has
// at most 2000, its middle left out (probes ti).
func TestSessionTitleText(t *testing.T) {
	ts := newTitleState()
	ts.add("s", "the first prompt")
	ts.add("s", "")
	if got := ts.text("s", true); got != "the first prompt" {
		t.Errorf("text %q", got)
	}
	ts.add("s", "say twoooo")
	if got := ts.text("s", true); got != "the first prompt\n\nsay twoooo" {
		t.Errorf("text %q", got)
	}
	for range 3 {
		ts.add("s", strings.Repeat("a", 354))
	}
	ts.add("s", "the seventh prompt")
	if got, want := ts.text("s", true), "say twoooo\n\n"+strings.Repeat(strings.Repeat("a", 300)+"\n\n", 3)+"the seventh prompt"; got != want {
		t.Errorf("text %q", got)
	}

	// The figures of the live requests: 2279 characters give 1999, 8479
	// give 2000.
	for n, want := range map[int]struct {
		length int
		mark   string
	}{2279: {1999, "\n[… 310 characters omitted …]\n"}, 8479: {2000, "\n[… 6510 characters omitted …]\n"}} {
		ts := newTitleState()
		ts.add("s", strings.Repeat("é", n))
		if got := ts.text("s", false); utf8.RuneCountInString(got) != n {
			t.Errorf("%d characters at the prompt: %d", n, utf8.RuneCountInString(got))
		}
		got := ts.text("s", true)
		if !strings.Contains(got, want.mark) || utf8.RuneCountInString(got) != want.length {
			t.Errorf("%d characters at the turn's end: %d", n, utf8.RuneCountInString(got))
		}
	}
}

// Claude Code 2.1.358 asks for the title of an untitled session at the
// end of the turns of its 1st, 2nd, 5th, 10th, 20th and 40th prompt, not
// at its 3rd, 15th, 30th or 50th (live, 14 sessions of up to 52 prompts,
// 2026-12-30), and once for each.
func TestSessionTitleTurns(t *testing.T) {
	var asked []int
	ts := newTitleState()
	for n := 1; n <= 52; n++ {
		ts.add("s", "a longer prompt")
		if n == 1 {
			if ts.due("s") {
				t.Error("due before the first request")
			}
			ts.tries["s"]++
		}
		for range 2 { // a turn of a notification follows
			if ts.due("s") {
				asked = append(asked, n)
				ts.sent["s"] = n
			}
		}
	}
	if want := []int{1, 2, 5, 10, 20, 40}; !slices.Equal(asked, want) {
		t.Errorf("asked after %v, want %v", asked, want)
	}
}
