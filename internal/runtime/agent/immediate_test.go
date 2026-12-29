package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// OWN-122 (a-stream-sequence-oddcli2): where the result of a call that
// is answered at once is recorded among the calls of its response, as
// Claude Code 2.1.358 writes them (live, parity scenario oddorder). C1
// is the first call's item, R1 its result; the same order goes to the
// next request. The cases use calls that run alone (a path outside the
// workspace is refused without a prompt here, so nothing depends on
// which of two calls ends first).
func TestImmediateResultsComeBeforeTheNextCall(t *testing.T) {
	unknown := func(id string) fake.ToolCall {
		return fake.ToolCall{ID: id, Name: "NoSuchTool", Args: json.RawMessage(`{"a":1}`)}
	}
	invalid := func(id string) fake.ToolCall { return fake.ToolCall{ID: id, Name: "Read", Args: json.RawMessage(`{}`)} }
	write := func(id string) fake.ToolCall {
		return fake.ToolCall{ID: id, Name: "Write", Args: json.RawMessage(`{"file_path":"` + id + `.txt","content":"x"}`)}
	}
	read := func(id string) fake.ToolCall {
		return fake.ToolCall{ID: id, Name: "Read", Args: json.RawMessage(`{"file_path":"nothing-` + id + `.txt"}`)}
	}
	for _, tc := range []struct {
		name  string
		calls []fake.ToolCall
		want  string
	}{
		{"unknown then a call", []fake.ToolCall{unknown("1"), write("2")}, "C1 R1 C2 R2"},
		{"two unknown", []fake.ToolCall{unknown("1"), unknown("2")}, "C1 R1 C2 R2"},
		{"invalid input first", []fake.ToolCall{invalid("1"), write("2")}, "C1 R1 C2 R2"},
		{"unknown after a call that runs beside others", []fake.ToolCall{read("1"), unknown("2"), write("3")}, "C1 C2 R2 C3 R1 R3"},
		{"unknown after a call that runs alone", []fake.ToolCall{write("1"), unknown("2"), write("3")}, "C1 C2 C3 R1 R2 R3"},
		{"invalid input after a call", []fake.ToolCall{read("1"), invalid("2"), write("3")}, "C1 C2 C3 R1 R2 R3"},
		{"calls that take time", []fake.ToolCall{write("1"), write("2")}, "C1 C2 R1 R2"},
		{"one call", []fake.ToolCall{unknown("1")}, "C1 R1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			loop, st, f, ws := newLoopEnv(t, fake.MultiToolCallStep{Calls: tc.calls}, fake.TextStep{Chunks: []string{"done"}})
			if _, err := loop.Run(context.Background(), TurnRequest{SessionID: "ses_i", TurnID: "trn_i", WorkspacePath: ws.Root()}); err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, it := range st.items["ses_i"] {
				var c struct {
					CallID string `json:"call_id"`
				}
				_ = json.Unmarshal(it.Content, &c)
				switch it.Type {
				case conversation.ToolCall:
					got = append(got, "C"+c.CallID)
				case conversation.ToolResult:
					got = append(got, "R"+c.CallID)
				}
			}
			if s := strings.Join(got, " "); s != tc.want {
				t.Errorf("items: %s, want %s", s, tc.want)
			}
			// The next request has the results in the order they were recorded.
			var wantResults, results []string
			for _, w := range strings.Fields(tc.want) {
				if strings.HasPrefix(w, "R") {
					wantResults = append(wantResults, w[1:])
				}
			}
			reqs := f.Requests()
			for _, m := range reqs[len(reqs)-1].Messages {
				for _, b := range m.Blocks {
					if r, ok := b.(providers.ToolResultBlock); ok {
						results = append(results, r.CallID)
					}
				}
			}
			if fmt.Sprint(results) != fmt.Sprint(wantResults) {
				t.Errorf("results in the next request: %v, want %v", results, wantResults)
			}
		})
	}
}
