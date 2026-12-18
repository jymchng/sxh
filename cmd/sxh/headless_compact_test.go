package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/history"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/pkg/client"
)

// The continuation message of a print-mode /compact is the text the
// daemon gives the model (history.SummaryText).
func TestCompactionContentText(t *testing.T) {
	for _, c := range []history.Compaction{
		{Summary: "<analysis>Short.</analysis>\n<summary>Parity summary of the conversation.</summary>", TranscriptPath: "/x/s.jsonl"},
		{Summary: "<summary>\nA\n</summary>", ToolsUsed: []string{"Bash", "Read"}, Kept: true},
	} {
		got := compactionContent{Summary: c.Summary, ToolsUsed: c.ToolsUsed, Kept: c.Kept, TranscriptPath: c.TranscriptPath}.text()
		// The daemon's text for the model ends with the newline a
		// request puts after a text block another block follows; the
		// message Claude Code 2.1.351 writes does not (captured, the
		// compact/plain parity run).
		if want := history.SummaryText(c); !c.Kept && got+"\n" != want || c.Kept && got != want {
			t.Errorf("text:\n%q\nwant\n%q", got, want)
		}
	}
}

func TestCCRetryError(t *testing.T) {
	for kind, want := range map[string]string{"server": "server_error", "rate_limit": "rate_limit", "overloaded": "overloaded", "network": "unknown"} {
		if got := ccRetryError(kind); got != want {
			t.Errorf("%s: %s, want %s", kind, got, want)
		}
	}
}

// HEAD-04: --include-partial-messages writes Claude Code 2.1.339's
// order: status requesting, message_start, the block's start and
// deltas, its assistant message, then content_block_stop,
// message_delta and message_stop.
func TestStreamJSONPartialOrder(t *testing.T) {
	link := daemonlink.NewFake()
	s := state.New()
	var out bytes.Buffer
	r := headlessRun{sid: "ses-1", out: &out, errw: &bytes.Buffer{}, format: formatStreamJSON, cc: newCCOut("ses-1"), partial: true}
	r.cc.newTurn(func() any { return map[string]any{"type": "system", "subtype": "init", "session_id": "ses-1"} })
	created := link.Event("message.created", map[string]any{"item_id": "it-2", "turn_id": "turn-1", "type": state.ItemAssistant})
	created.Item = &state.Item{ID: "it-2", SessionID: "ses-1", TurnID: "turn-1", Type: state.ItemAssistant, Content: []byte(`{"text":"hi"}`)}
	for _, e := range []state.Event{
		link.Event("turn.started", map[string]any{"turn_id": "turn-1"}),
		link.Event("message.delta", map[string]any{"item_id": "it-2", "turn_id": "turn-1", "delta": "hi"}),
		link.Event("usage.recorded", map[string]any{"turn_id": "turn-1", "output_tokens": 3, "stop_reason": "end_turn"}),
		created,
	} {
		s.Apply(e)
		r.ccEvent(s, e, "turn-1")
	}
	var got []string
	for _, m := range ndjson(t, out.String()) {
		k := kinds([]map[string]any{m})
		if ev, ok := m["event"].(map[string]any); ok {
			k += ":" + ev["type"].(string)
		}
		got = append(got, k)
	}
	want := "system/init system/status stream_event:message_start stream_event:content_block_start stream_event:content_block_delta assistant stream_event:content_block_stop stream_event:message_delta stream_event:message_stop"
	if strings.Join(got, " ") != want {
		t.Fatalf("order:\n%s\nwant\n%s", strings.Join(got, " "), want)
	}
}

func TestCCAPIErrorCategory(t *testing.T) {
	for _, c := range []struct {
		kind   string
		status int
		text   string
		want   string
	}{
		{"", 401, "Invalid API key · Fix external API key", "authentication_failed"},
		{"", 400, "Credit balance is too low", "billing_error"},
		{"overloaded", 529, "API Error: Repeated 529 Overloaded errors", "overloaded"},
		{"", 500, "API Error: 500", "server_error"},
	} {
		if got := ccAPIErrorCategory(c.kind, c.status, c.text); got != c.want {
			t.Errorf("%v: %s, want %s", c, got, c.want)
		}
	}
}

// HEAD-04: served_by_anthropic follows the session's provider.
func TestServedByAnthropic(t *testing.T) {
	ml := func(typ, base string) client.ModelList {
		return client.ModelList{Session: &client.SessionModel{Provider: "p"}, Providers: []client.ModelProvider{{Name: "p", Type: typ, BaseURL: base}}}
	}
	for _, c := range []struct {
		l    client.ModelList
		want bool
	}{
		{ml("anthropic", ""), true},
		{ml("anthropic", "https://api.anthropic.com"), true},
		{ml("anthropic", "http://127.0.0.1:4000"), false},
		{ml("openai", "https://api.anthropic.com"), false},
	} {
		if got := servedByAnthropic(c.l); got != c.want {
			t.Errorf("%+v: %v", c.l.Providers[0], got)
		}
	}
}
