package builtin

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tasks"
	"github.com/sxh-io/sxh/internal/tools"
)

// D353-82: with agent teams on, a TaskUpdate that starts a task or gives
// it an owner while unfinished tasks block it ends with Claude Code
// 2.1.353's warning and carries `openBlockers`
// (docs/cc-parity/captures/cc-2.1.353/taskupdate-blocked/).
func TestTaskUpdateBlockedWarning(t *testing.T) {
	type step struct {
		in, want string
		open     []string
	}
	steps := []step{
		{`{"taskId":"3","addBlockedBy":["1","2"]}`, "Updated task #3 blockedBy", nil},
		{`{"taskId":"3","status":"in_progress"}`, "Updated task #3 status\n\nWarning: task #3 is still blocked by #1, #2.", []string{"1", "2"}},
		// Nothing changes: no warning.
		{`{"taskId":"3","status":"in_progress"}`, "Updated task #3 ", nil},
		{`{"taskId":"3","owner":"team-lead"}`, "Updated task #3 owner\n\nWarning: task #3 is still blocked by #1, #2.", []string{"1", "2"}},
		{`{"taskId":"3","owner":"team-lead","subject":"Third b"}`, "Updated task #3 subject", nil},
		// Taking the owner away, other fields, going back to pending.
		{`{"taskId":"3","owner":""}`, "Updated task #3 owner", nil},
		{`{"taskId":"3","subject":"Third c"}`, "Updated task #3 subject", nil},
		{`{"taskId":"3","status":"pending"}`, "Updated task #3 status", nil},
		// Blockers added by the same call do not count; the warning
		// comes after the dependency error.
		{`{"taskId":"4","status":"in_progress","addBlockedBy":["1","9"]}`, "Updated task #4 status, blockedBy\n\nNo dependency added between #4 and #9: one of the tasks is missing or could not be read", nil},
		{`{"taskId":"4","status":"pending"}`, "Updated task #4 status", nil},
		{`{"taskId":"4","status":"in_progress","addBlockedBy":["2","9"]}`, "Updated task #4 status, blockedBy\n\nNo dependency added between #4 and #9: one of the tasks is missing or could not be read\n\nWarning: task #4 is still blocked by #1.", []string{"1"}},
		{`{"taskId":"4","status":"completed"}`, "Updated task #4 status", nil},
		// A deleted or completed blocker is left out.
		{`{"taskId":"2","status":"deleted"}`, "Updated task #2 deleted", nil},
		{`{"taskId":"3","status":"in_progress","owner":"x"}`, "Updated task #3 owner, status\n\nWarning: task #3 is still blocked by #1.", []string{"1"}},
		{`{"taskId":"1","status":"completed"}`, "Updated task #1 status", nil},
		{`{"taskId":"3","owner":"y"}`, "Updated task #3 owner", nil},
	}
	for _, teams := range []bool{true, false} {
		store := tasks.New(t.TempDir())
		tt := map[string]tools.Tool{}
		for _, tl := range NewTaskTools(TaskEnv{Store: store, ListID: func(context.Context) string { return "L" }, Teams: teams}) {
			tt[tl.Definition().Name] = tl
		}
		for _, s := range []string{"First", "Second", "Third", "Fourth"} {
			runTask(t, tt["TaskCreate"], `{"subject":"`+s+`","description":"do"}`)
		}
		for i, st := range steps {
			res := runTask(t, tt["TaskUpdate"], st.in)
			want, open := st.want, st.open
			if !teams {
				// Without agent teams there is no warning at all.
				if j := strings.Index(want, "\n\nWarning: task #"); j >= 0 {
					want = want[:j]
				}
				open = nil
			}
			if res.Output != want {
				t.Errorf("teams=%v step %d %s:\n got %q\nwant %q", teams, i, st.in, res.Output, want)
			}
			got, _ := res.Data["openBlockers"].([]string)
			if !reflect.DeepEqual(got, open) {
				t.Errorf("teams=%v step %d %s: openBlockers %v, want %v", teams, i, st.in, got, open)
			}
		}
	}
	if got := TaskBlockedWarning("3", []string{"2"}); got != "Warning: task #3 is still blocked by #2." {
		t.Errorf("one blocker: %q", got)
	}
}
