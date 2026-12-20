package permissions

import (
	"context"
	"testing"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/tools"
)

// D352-55 (Claude Code 2.1.352): Evaluate marks a recursive delete that
// an ask rule covers in auto mode, and nothing else.
func TestAskRuleRecursiveDeleteIsClassifiedFirst(t *testing.T) {
	rs := defaultRules()
	rs.Settings = settingsRules(t, nil, []string{"Bash(rm *)", "Bash(git push *)"}, nil)
	for _, c := range []struct {
		mode Mode
		cmd  string
		want bool
	}{
		{ModeAuto, "rm -rf build", true},
		{ModeAuto, "cd x && rm -R old", true},
		{ModeAuto, "rm --recursive build", true},
		{ModeAuto, "rm build.log", false},
		{ModeAuto, "git push origin main", false},
		{ModeDefault, "rm -rf build", false},
		{ModeAcceptEdits, "rm -rf build", false},
	} {
		v := Evaluate(q(c.mode, "Bash", shellFx, c.cmd), rs)
		if v.Effect != Ask || !v.UserAsk || v.Classify || v.ClassifyFirst != c.want {
			t.Errorf("%s %q: %+v", c.mode, c.cmd, v)
		}
	}
}

// The classifier's block stands where the after-turn card can allow a
// retry; the rule's prompt opens when the classifier allows the command,
// for the retry the user allowed, and when there is no verdict.
func TestCheckAskRuleRecursiveDelete(t *testing.T) {
	svc, _, sk, req := autoService(t)
	ctx := context.Background()
	view := SettingsView{Rules: settingsRules(t, nil, []string{"Bash(rm *)"}, nil)}
	svc.SetSettingsSource(func(context.Context, string, string) SettingsView { return view })
	req.Resource = "rm -rf build"
	var res ClassifyResult
	var cerr error
	calls := 0
	svc.SetClassifier(func(context.Context, ClassifyRequest) (ClassifyResult, error) {
		calls++
		return res, cerr
	})
	blocked := func() int { return sk.durableTypes()[event.PermissionBlocked] }
	prompt := func(what string) {
		t.Helper()
		id, done := askFor(t, svc, req)
		d, err := svc.Detail(ctx, id)
		if err != nil || d.Reason != "Rule Bash(rm *) from user settings overrides auto mode.\n"+AskRuleAutoHint {
			t.Fatalf("%s: prompt reason %q (%v)", what, d.Reason, err)
		}
		if _, err := svc.Decide(ctx, id, "alice", true, ""); err != nil {
			t.Fatal(err)
		}
		if ok := <-done; !ok {
			t.Fatalf("%s: the approved call did not run", what)
		}
	}

	// Blocked: no prompt, the usual blocked call with its card.
	res = ClassifyResult{Block: true, Reason: "[Irreversible Local Destruction] deletes a tree"}
	ok, reason, err := svc.Check(ctx, req)
	if err != nil || ok || calls != 1 || blocked() != 1 || reason != tools.AutoDenialCardMessage("[Irreversible Local Destruction] deletes a tree") {
		t.Fatalf("block: ok=%v calls=%d blocked=%d err=%v reason=%q", ok, calls, blocked(), err, reason)
	}
	if list, _ := svc.List(ctx, req.SessionID, "PENDING"); len(list) != 0 {
		t.Fatal("a blocked recursive delete also asked")
	}
	// The retry the user allowed on the card: the rule's prompt, with no
	// second check.
	svc.MarkCardAnswered(req.SessionID, req.Resource)
	prompt("retry")
	if calls != 1 || blocked() != 1 {
		t.Fatalf("retry: calls=%d blocked=%d", calls, blocked())
	}
	// Another recursive delete the classifier allows: the rule's prompt.
	req.Resource = "rm -rf dist"
	res = ClassifyResult{}
	prompt("allowed")
	if calls != 2 || blocked() != 1 {
		t.Fatalf("allowed: calls=%d blocked=%d", calls, blocked())
	}
	// No verdict: nothing is blocked unchecked, the rule asks.
	req.Resource = "rm -rf out"
	cerr = context.DeadlineExceeded
	prompt("no verdict")
	if blocked() != 1 {
		t.Fatalf("no verdict: blocked=%d", blocked())
	}
	// A delete that is not recursive never reaches the classifier.
	req.Resource = "rm notes.txt"
	n := calls
	prompt("plain rm")
	if calls != n {
		t.Fatal("a plain rm under an ask rule was classified")
	}
}
