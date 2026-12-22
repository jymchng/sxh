package app

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// D354-33: what Up takes back, once and again (Claude Code 2.1.354, live,
// capture cc-2.1.354/queue-take-back). "|" separates the queued entries;
// want is what comes into the composer.
func TestTakeable(t *testing.T) {
	for _, tc := range []struct{ queue, first, second string }{
		{"m1|m2", "m1|m2", ""},
		{"/clear", "/clear", ""},
		{"/clear|after", "after", ""},
		{"/clear|m1|m2", "m1|m2", ""},
		{"b|/clear", "b|/clear", ""},
		{"b|/clear|after", "after", "b|/clear"},
		{"/clear|/compact", "/clear|/compact", ""},
		{"b|/clear|/compact", "b|/clear|/compact", ""},
		{"/clear|/compact|x", "x", ""},
		{"/clear|m|/compact", "m|/compact", ""},
		{"b|/clear|mid|/compact|after", "after", "mid|/compact"},
		{"!ls", "", ""},
		{"!ls|after", "after", ""},
		{"b|!ls", "b", ""},
		{"m|!ls|n", "m|n", ""},
		{"/clear|!ls|after", "after", ""},
	} {
		var refs []queuedRef
		for _, s := range strings.Split(tc.queue, "|") {
			refs = append(refs, queuedRef{text: s, shell: s[0] == '!', command: s[0] == '/'})
		}
		take := func(draft bool) string {
			got := takeable(refs, draft)
			var texts []string
			keep := refs[:0:0]
			for _, r := range refs {
				in := false
				for _, g := range got {
					in = in || g == r
				}
				if !in {
					keep = append(keep, r)
				}
			}
			for _, g := range got {
				texts = append(texts, g.text)
			}
			refs = keep
			return strings.Join(texts, "|")
		}
		if got := take(false); got != tc.first {
			t.Errorf("%s: Up takes %q, want %q", tc.queue, got, tc.first)
		}
		if got := take(true); got != tc.second {
			t.Errorf("%s: Up again takes %q, want %q", tc.queue, got, tc.second)
		}
	}
}

// D354-33: the message typed after a slash command comes back alone and
// the command stays queued; the queue shows them in the order typed.
func TestUpKeepsCommandBeforeMessage(t *testing.T) {
	f, link := midTurnFixture(t)
	f.typeText("/clear")
	f.key("enter")
	f.turnQueued("t2", "after")
	scr := f.screen()
	if c, a := strings.Index(scr, "/clear"), strings.Index(scr, "after"); c < 0 || a < c {
		t.Errorf("not in the order typed:\n%s", scr)
	}
	f.key("up")
	if got := f.m.comp.Value(); got != "after" {
		t.Errorf("composer %q, want the message only", got)
	}
	if len(f.m.queue) != 1 || f.m.queue[0].text != "/clear" {
		t.Errorf("queue %+v, want /clear", f.m.queue)
	}
	if n := len(link.callsTo("turn.queue.remove")); n != 1 {
		t.Errorf("%d turn.queue.remove calls", n)
	}
}

// D354-95: a prompt waiting in the client's own queue goes with the
// editor selection shown when it was typed, and a later one stays for
// the next prompt.
func TestIDESelectionOfLocalQueue(t *testing.T) {
	link := newScriptLink("ide_selection") // no turn queue in the daemon
	var sent []string
	link.SubmitFn = func(sid, input string, o daemonlink.SubmitOptions) (state.Turn, error) {
		p := ""
		if o.IDESelection != nil {
			p = o.IDESelection.FilePath
		}
		sent = append(sent, input+"="+p)
		return state.Turn{ID: "t-" + input, SessionID: sid, Status: state.TurnPending, Input: input}, nil
	}
	f := newFixtureWith(t, fixtureOpts{link: link})
	sel := func(path string) {
		f.emit(f.eph("ide.selection_changed", map[string]any{"file_path": path, "text": "x\ny\n", "line_start": 2, "line_count": 2}))
	}
	f.turnStarted("t1", "work")
	f.typeText("none")
	f.key("enter")
	sel("/w/a.txt")
	f.typeText("with")
	f.key("enter")
	sel("/w/b.txt")
	endTurn(f, "t1")
	f.turnStarted("t-none", "none")
	endTurn(f, "t-none")
	if got := strings.Join(sent, " "); got != "none= with=/w/a.txt" {
		t.Errorf("sent %q", got)
	}
	if s := f.m.ideShown(); s == nil || s.FilePath != "/w/b.txt" {
		t.Errorf("the next prompt's selection is gone: %+v", s)
	}
}
