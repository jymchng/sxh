package builtin

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

type stubGoals struct {
	goal    *GoalState
	approve bool
	asked   bool
	paused  string
}

func (s *stubGoals) GoalGet(context.Context) (*GoalState, error) { return s.goal, nil }
func (s *stubGoals) GoalSet(_ context.Context, c string, ask bool) (bool, bool, error) {
	s.asked = ask
	if ask && !s.approve {
		return false, true, nil
	}
	s.goal = &GoalState{Condition: c}
	return true, ask, nil
}
func (s *stubGoals) GoalPause(_ context.Context, r string) error { s.paused = r; return nil }

func TestGoalTools(t *testing.T) {
	st := &stubGoals{}
	ts := NewGoalTools(st)
	run := func(i int, in string) (string, bool) {
		res, err := ts[i].Execute(context.Background(), json.RawMessage(in))
		if err != nil {
			t.Fatal(err)
		}
		return res.Output, res.IsError
	}
	if out, _ := run(1, `{}`); out != "No goal set with /goal or SetGoal is active." {
		t.Fatal(out)
	}
	if out, isErr := run(2, `{"reason":"need a key"}`); !isErr || !strings.Contains(out, "nothing to pause") {
		t.Fatal(out)
	}
	if out, isErr := run(0, `{"condition":"  ​ "}`); !isErr || !strings.Contains(out, "empty") {
		t.Fatal(out)
	}
	if out, isErr := run(0, `{"condition":"clear"}`); !isErr || !strings.Contains(out, "cannot clear") {
		t.Fatal(out)
	}
	if out, _ := run(0, `{"condition":"tests pass"}`); !st.asked || !strings.Contains(out, "did not approve") {
		t.Fatal(out)
	}
	if out, _ := run(0, `{"condition":"tests pass","ask_user":false}`); !strings.HasPrefix(out, "The goal is set, without an approval dialog.") {
		t.Fatal(out)
	}
	if out, _ := run(1, `{}`); out != "Session goal: tests pass" {
		t.Fatal(out)
	}
	if out, isErr := run(2, `{"reason":"need a key"}`); isErr || st.paused != "need a key" || !strings.Contains(out, "The goal is paused.") {
		t.Fatal(out)
	}
}
