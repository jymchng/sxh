package peerframe

import "testing"

// Unframe takes off what Frame and the daemon's other peer texts put
// around the blocks, and leaves a text without the frame alone.
func TestUnframe(t *testing.T) {
	blocks := "<teammate-message teammate_id=\"a\">x</teammate-message>"
	if got := Unframe(Frame(blocks)); got != blocks {
		t.Fatalf("Frame: %q", got)
	}
	for _, tc := range []struct{ head, tail string }{
		{Head, RuleOther}, {HeadWorking, RuleOther + Reply}, {Head, RuleTree}, {HeadWorking, RuleTree + Reply},
	} {
		if got := Unframe(tc.head + "\n" + blocks + "\n\n" + tc.tail); got != blocks {
			t.Fatalf("%q … %q: %q", tc.head, tc.tail, got)
		}
	}
	if got := Unframe(blocks + "\n\nplain"); got != blocks+"\n\nplain" {
		t.Fatalf("plain: %q", got)
	}
}
