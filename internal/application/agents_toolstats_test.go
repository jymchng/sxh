package application

import (
	"encoding/json"
	"testing"
)

// Knowledge 06:146: Claude Code's toolStats of a subagent's run.
// TodoWrite, ToolSearch and TaskCreate count as other tools (2.1.358,
// live, parity run oddagent/fg and probe oddcount of round 7);
// Agent does not.
func TestAgentToolStats(t *testing.T) {
	var s agentToolStats
	for _, c := range []struct{ name, args string }{
		{"Read", `{}`}, {"Read", `{}`}, {"Glob", `{}`}, {"Grep", `{}`}, {"Bash", `{}`},
		{"Edit", `{"old_string":"a\nb\nc","new_string":"a\nB\nB2\nc"}`},
		{"Write", `{"content":"one\ntwo\n"}`},
		{"WebFetch", `{}`}, {"TodoWrite", `{}`}, {"ToolSearch", `{}`}, {"TaskCreate", `{}`}, {"Agent", `{}`},
	} {
		s.count(c.name, json.RawMessage(c.args))
	}
	want := agentToolStats{ReadCount: 2, SearchCount: 2, BashCount: 1, EditFileCount: 2, LinesAdded: 4, LinesRemoved: 1, OtherToolCount: 4}
	if s != want {
		t.Fatalf("stats = %+v, want %+v", s, want)
	}
	raw, _ := json.Marshal(s)
	if string(raw) != `{"readCount":2,"searchCount":2,"bashCount":1,"editFileCount":2,"linesAdded":4,"linesRemoved":1,"otherToolCount":4}` {
		t.Fatalf("json = %s", raw)
	}
}

// D353-103 (Claude Code 2.1.353): the Fetch row of the web-fetch agent
// counts the agent's WebFetch calls and those that did not fetch their
// page: an error, or an HTTP error page (a 404 counts).
func TestCountWebFetchPages(t *testing.T) {
	items := [][2]string{
		{"tool_call", `{"call_id":"a","name":"WebFetch","arguments":{}}`},
		{"tool_call", `{"call_id":"b","name":"WebFetch","arguments":{}}`},
		{"tool_call", `{"call_id":"c","name":"WebFetch","arguments":{}}`},
		{"tool_call", `{"call_id":"d","name":"Read","arguments":{}}`},
		{"tool_result", `{"call_id":"a","output":"ok","is_error":false,"web":{"code":200}}`},
		{"tool_result", `{"call_id":"b","output":"Request failed with status code 404","is_error":false,"web":{"code":404}}`},
		{"tool_result", `{"call_id":"c","output":"refused","is_error":true}`},
		{"tool_result", `{"call_id":"d","output":"no","is_error":true}`},
	}
	if pages, failed := countWebFetchPages(items); pages != 3 || failed != 2 {
		t.Fatalf("pages %d, failed %d", pages, failed)
	}
}
