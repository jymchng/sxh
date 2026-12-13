package messaging

import "testing"

// UnframePeer takes off what PeerFrame and PeerText put around a body
// (Claude Code 2.1.337's au strips the same heads and tails).
func TestUnframePeer(t *testing.T) {
	blocks := "<teammate-message teammate_id=\"mate\">\nhello\n</teammate-message>"
	if got := UnframePeer(PeerFrame(blocks)); got != blocks {
		t.Fatalf("PeerFrame: %q", got)
	}
	for _, tc := range []struct{ head, tail string }{
		{peerHead, peerOther}, {peerHeadWorking, peerOther + peerReply}, {peerHead, peerTree}, {peerHeadWorking, peerTree + peerReply},
	} {
		if got := UnframePeer(tc.head + "\n" + blocks + "\n\n" + tc.tail); got != blocks {
			t.Errorf("%q … %q: %q", tc.head, tc.tail[:20], got)
		}
	}
	if got := UnframePeer(blocks + "\n\nplain"); got != blocks+"\n\nplain" {
		t.Fatalf("no frame: %q", got)
	}
}
