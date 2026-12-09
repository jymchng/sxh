package autofixpr

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestTrackerEvents(t *testing.T) {
	tr := NewTracker("me")
	s := State{State: "OPEN", HeadOID: "abc1234567", Mergeable: "MERGEABLE",
		Checks:   []Check{{Name: "test", Status: "IN_PROGRESS"}},
		Comments: []Remark{{ID: "c1", Author: "bob", Body: "old"}}}
	if lines, done := tr.Events(s); len(lines) != 0 || done {
		t.Fatalf("first poll: %q", lines)
	}
	s.Checks = []Check{{Name: "test", Status: "COMPLETED", Conclusion: "FAILURE"}, {Name: "lint", Status: "COMPLETED", Conclusion: "SUCCESS"}}
	s.Comments = append(s.Comments, Remark{ID: "c2", Author: "bob", Body: "please\nrename"}, Remark{ID: "c3", Author: "me", Body: "mine"})
	s.Reviews = []Remark{{ID: "r1", Author: "ann", State: "CHANGES_REQUESTED"}}
	s.ReviewNote = []Remark{{ID: "9", Author: "ann", Body: "typo", Path: "a.go", Line: 3}}
	s.Mergeable = "CONFLICTING"
	lines, _ := tr.Events(s)
	want := []string{
		"CI failed on abc1234: test.",
		"The PR has merge conflicts with its base branch: update the branch and push.",
		"Review from @ann (changes requested)",
		"Comment from @bob: please rename",
		"Review comment from @ann on a.go:3: typo",
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("lines:\n%s", strings.Join(lines, "\n"))
	}
	if lines, _ := tr.Events(s); len(lines) != 0 {
		t.Fatalf("repeated: %q", lines)
	}
	s.HeadOID = "def7654321"
	s.Checks = []Check{{Name: "ci", Conclusion: "SUCCESS"}}
	if lines, _ := tr.Events(s); len(lines) != 2 || lines[0] != "CI is green on def7654: the push passed, nothing to fix." {
		t.Fatalf("green: %q", lines)
	}
	s.State = "MERGED"
	if lines, done := tr.Events(s); !done || lines[0] != "The PR is merged; autofix stops watching it." {
		t.Fatalf("merged: %q %v", lines, done)
	}
}

func TestWatchStopsWhenMerged(t *testing.T) {
	polls := 0
	gh := func(_ context.Context, args ...string) ([]byte, error) {
		switch {
		case args[0] == "api" && args[1] == "user":
			return []byte("me\n"), nil
		case args[0] == "api":
			return []byte("[]"), nil
		}
		polls++
		state := "OPEN"
		if polls > 1 {
			state = "MERGED"
		}
		return []byte(fmt.Sprintf(`{"state":%q,"headRefOid":"a","mergeable":"MERGEABLE","statusCheckRollup":[],"reviews":[],"comments":[]}`, state)), nil
	}
	var b strings.Builder
	if err := Watch(context.Background(), gh, "o/r", 7, 0, &b); err != nil {
		t.Fatal(err)
	}
	if b.String() != "The PR is merged; autofix stops watching it.\n" {
		t.Fatalf("out %q", b.String())
	}
}
