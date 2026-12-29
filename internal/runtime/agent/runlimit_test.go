package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// OWN-122 (a-max-turns-next-request): the loop itself ends a turn at
// print mode's --max-turns. The calls of the last allowed response run
// and their results are recorded, no further request is made (Claude
// Code 2.1.358, parity runs oddcli/max-turns-1 and max-turns-float), and
// nothing says the turn was interrupted (oddcli/max-turns-continue).
func TestLoopRunLimit(t *testing.T) {
	for _, tc := range []struct {
		limit    float64
		requests int
	}{{1, 1}, {1.5, 1}, {2, 2}, {2.5, 2}, {-1, 1}, {0, 4}, {9, 4}} {
		t.Run(fmt.Sprint(tc.limit), func(t *testing.T) {
			var steps []fake.Step
			for i := 0; i < 3; i++ {
				steps = append(steps, fake.ToolCallStep{CallID: fmt.Sprintf("c%d", i), Tool: "Read", Args: json.RawMessage(`{"file_path":"."}`)})
			}
			steps = append(steps, fake.TextStep{Chunks: []string{"done"}})
			loop, st, f, ws := newLoopEnv(t, steps...)
			_, err := loop.Run(context.Background(), TurnRequest{SessionID: "ses_l", TurnID: "trn_l", WorkspacePath: ws.Root(), RunLimit: tc.limit})
			stopped := tc.requests < 4
			if stopped != errors.Is(err, ErrRunLimit) || (!stopped && err != nil) {
				t.Fatalf("err = %v, stopped = %v", err, stopped)
			}
			if got := len(f.Requests()); got != tc.requests {
				t.Fatalf("model requests = %d, want %d", got, tc.requests)
			}
			calls, results := 0, 0
			for _, it := range st.items["ses_l"] {
				switch it.Type {
				case conversation.ToolCall:
					calls++
				case conversation.ToolResult:
					results++
				case conversation.Context:
					t.Fatalf("a context item was recorded (an interruption?): %s", it.Content)
				}
			}
			if want := min(tc.requests, 3); calls != want || results != want {
				t.Fatalf("calls %d, results %d, want %d each: the last response's calls run", calls, results, want)
			}
			for _, e := range st.durable {
				if stopped && (e.typ == event.AgentFailed || e.typ == event.AgentCompleted) {
					t.Fatalf("a turn ended at its limit neither failed nor completed: %+v", st.durable)
				}
			}
		})
	}
}
