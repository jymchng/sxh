package application

import (
	"encoding/json"
	"testing"
)

// Knowledge 06:146: Claude Code's toolStats of a subagent's run.
func TestAgentToolStats(t *testing.T) {
	var s agentToolStats
	if !s.zero() {
		t.Fatal("empty stats are not zero")
	}
	for _, c := range []struct{ name, args string }{
		{"Read", `{}`}, {"Read", `{}`}, {"Glob", `{}`}, {"Grep", `{}`}, {"Bash", `{}`},
		{"Edit", `{"old_string":"a\nb\nc","new_string":"a\nB\nB2\nc"}`},
		{"Write", `{"content":"one\ntwo\n"}`},
		{"WebFetch", `{}`}, {"TodoWrite", `{}`}, {"Agent", `{}`},
	} {
		s.count(c.name, json.RawMessage(c.args))
	}
	want := agentToolStats{ReadCount: 2, SearchCount: 2, BashCount: 1, EditFileCount: 2, LinesAdded: 4, LinesRemoved: 1, OtherToolCount: 1}
	if s != want {
		t.Fatalf("stats = %+v, want %+v", s, want)
	}
	raw, _ := json.Marshal(s)
	if string(raw) != `{"readCount":2,"searchCount":2,"bashCount":1,"editFileCount":2,"linesAdded":4,"linesRemoved":1,"otherToolCount":1}` {
		t.Fatalf("json = %s", raw)
	}
}
