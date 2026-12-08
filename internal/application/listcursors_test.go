package application

import "testing"

// PROMPT-18: ListAgents pages as Claude Code's: a cursor names the
// sessions the pages before it listed.
func TestListCursors(t *testing.T) {
	var c listCursors
	if got := c.take("s", ""); got != nil {
		t.Fatalf("no cursor = %v", got)
	}
	cur := c.issue("s", nil, []Peer{{SessionID: "a"}, {SessionID: "b"}})
	next := c.issue("s", c.take("s", cur), []Peer{{SessionID: "c"}})
	if got := c.take("s", next); len(got) != 3 || !got["a"] || !got["c"] {
		t.Fatalf("listed = %v", got)
	}
	if got := c.take("other", cur); got != nil {
		t.Fatalf("another session's cursor = %v", got)
	}
}
