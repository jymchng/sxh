package agent

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// Where the file notes and the user context stand after a compaction
// (Claude Code 2.1.358, live: the requests and transcripts of
// auto-compact-auto plain, noread, two and next, and of
// auto-compact-kept once, noread, later, edits and twice).
func TestAfterCompactionPlacement(t *testing.T) {
	const (
		note    = compactionNoteHead + "/ws/notes.txt\" was read or changed before this conversation was summarized.\n</system-reminder>"
		manual  = compactionSummaryHead + " The summary below covers the earlier portion of the conversation.\n\nSummary:\nS\n"
		auto    = manual + compactionResumes + " Resume directly."
		record  = "<command-name>/compact</command-name>"
		ctxText = "<system-reminder>\nCodebase and user instructions are shown below.\n</system-reminder>\n"
	)
	user := func(texts ...string) providers.Message {
		m := providers.Message{Role: providers.RoleUser}
		for _, x := range texts {
			m.Blocks = append(m.Blocks, providers.TextBlock{Text: x})
		}
		return m
	}
	said := providers.Message{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "ok done"}}}
	call := providers.Message{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{providers.ToolUseBlock{CallID: "c1", Name: "Bash"}}}
	result := providers.Message{Role: providers.RoleTool, Blocks: []providers.ContentBlock{providers.ToolResultBlock{CallID: "c1", Content: "out"}}}
	listing := providers.Message{Role: providers.RoleSystem, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "listings"}}}
	shape := func(msgs []providers.Message) string {
		var out []string
		for _, m := range msgs {
			var ks []string
			for _, b := range m.Blocks {
				switch v := b.(type) {
				case providers.TextBlock:
					switch {
					case v.Text == note:
						ks = append(ks, "NOTE")
					case v.Text == ctxText:
						ks = append(ks, "CTX")
					case strings.HasPrefix(v.Text, compactionSummaryHead):
						ks = append(ks, "SUMMARY")
					default:
						ks = append(ks, v.Text)
					}
				case providers.ToolUseBlock:
					ks = append(ks, "USE")
				case providers.ToolResultBlock:
					ks = append(ks, "RESULT")
				}
			}
			out = append(out, string(m.Role)[:1]+"["+strings.Join(ks, ",")+"]")
		}
		return strings.Join(out, " ")
	}
	for _, c := range []struct {
		name string
		in   []providers.Message
		want string
	}{
		{"in the middle of a turn", []providers.Message{user(note, auto), call, result, listing}, "u[NOTE,CTX,SUMMARY] a[USE] t[RESULT] s[listings]"},
		{"in the middle of a turn, no file read", []providers.Message{user(auto), call, result}, "u[CTX,SUMMARY] a[USE] t[RESULT]"},
		{"a turn after it", []providers.Message{user(note, auto), call, result, said, user("next")}, "u[NOTE,CTX,SUMMARY] a[USE] t[RESULT] a[ok done] u[next]"},
		{"/compact that kept the last answer", []providers.Message{user(manual, note), said, user(record, "after"), listing}, "u[SUMMARY] a[ok done] u[NOTE,CTX," + record + ",after] s[listings]"},
		{"/compact, no file read", []providers.Message{user(manual), said, user(record, "after")}, "u[SUMMARY] a[ok done] u[CTX," + record + ",after]"},
		{"/compact, a later turn", []providers.Message{user(manual, note), said, user(record, "between"), said, user("after")}, "u[SUMMARY] a[ok done] u[NOTE,CTX," + record + ",between] a[ok done] u[after]"},
		{"/compact that kept nothing", []providers.Message{user(manual, note, record, "after")}, "u[NOTE,CTX,SUMMARY," + record + ",after]"},
		{"/compact, no prompt yet", []providers.Message{user(manual, note), said}, "u[NOTE,CTX,SUMMARY] a[ok done]"},
	} {
		if got := shape(withDynamic(c.in, []string{ctxText})); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
	}
	// No summary: the user context opens the first user message, as ever.
	if got := shape(withDynamic([]providers.Message{user("go"), said, user("more")}, []string{ctxText})); got != "u[CTX,go] a[ok done] u[more]" {
		t.Errorf("no compaction: %s", got)
	}
	// No instruction file: the notes still move.
	if got := shape(withDynamic([]providers.Message{user(manual, note), said, user("after")}, nil)); got != "u[SUMMARY] a[ok done] u[NOTE,after]" {
		t.Errorf("no user context: %s", got)
	}
}
