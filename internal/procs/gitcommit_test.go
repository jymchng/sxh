package procs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCommitsOrPushes(t *testing.T) {
	yes := []string{
		"git commit -m x", "git push", "git add . && git commit -am wip", "cd repo; git push -u origin HEAD",
		"git -C sub commit -m x", "git -c core.hooksPath=h commit", "git --no-pager push", "(git commit -m a)",
	}
	no := []string{"git status", "git log --grep commit", "echo git", "gitcommit", "git commit-tree abc", "mygit push", "git pushx"}
	for _, c := range yes {
		if !CommitsOrPushes(c) {
			t.Errorf("CommitsOrPushes(%q) = false", c)
		}
	}
	for _, c := range no {
		if CommitsOrPushes(c) {
			t.Errorf("CommitsOrPushes(%q) = true", c)
		}
	}
}

// D348-17: an agent's message or report does not move a running git
// commit or push to the background; the user's own move still does.
func TestAgentMoveKeepsCommitInForeground(t *testing.T) {
	h := newHarness(t, nil)
	gate := filepath.Join(h.dir, "gate")
	done := make(chan ForegroundResult, 1)
	go func() {
		res, _ := h.m.RunForeground(context.Background(), ForegroundSpec{
			SessionID: "ses_1", TurnID: "trn_x", CallID: "call_1", Cwd: h.dir,
			Command: fmt.Sprintf(`while [ ! -e %s ]; do sleep 0.02; done; : git commit -m wip`, gate),
		})
		done <- res
	}()
	eventually(t, "the foreground run to be registered", func() bool {
		return len(h.m.ForegroundCalls("ses_1")) == 1
	})
	for _, via := range []string{ViaAgentMessage, ViaAgentReport} {
		if _, err := h.m.BackgroundVia(context.Background(), "ses_1", "call_1", via); !errors.Is(err, ErrKeepsForeground) {
			t.Fatalf("%s moved a commit: %v", via, err)
		}
	}
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case res := <-done:
		if res.Backgrounded != nil {
			t.Fatalf("the commit was moved: %+v", res.Backgrounded)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the command did not end")
	}
}
