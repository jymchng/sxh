package permissions

import (
	"context"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/tools"
)

// D352-48 (Claude Code 2.1.353, live): the warning line of the prompt
// that confirms a critical removal.
func TestRemovalWarning(t *testing.T) {
	const root, cwd, home = "/work/proj", "/work/proj/sub", "/home/u"
	for cmd, want := range map[string]string{
		"rm -rf ~/":                            "Dangerous rm operation on critical path: /home/u/",
		"rm -rf ~":                             "Dangerous rm operation on critical path: /home/u",
		"rm -rf $HOME/*":                       "Dangerous rm operation on critical path: /home/u/*",
		"rmdir /":                              "Dangerous rmdir operation on critical path: /",
		"rmdir ~/":                             "Dangerous rmdir operation on critical path: /home/u/",
		"rm -rf /nonexistent":                  "Dangerous rm operation on critical path: /nonexistent",
		"sudo rm -rf /etc/":                    "Dangerous rm operation on critical path: /etc/",
		"rm -rf .":                             "Dangerous rm operation on working directory or its ancestor: /work/proj/sub",
		"rm -rf ..":                            "Dangerous rm operation on working directory or its ancestor: /work/proj",
		"rm -rf *":                             "Dangerous rm operation on working directory or its ancestor: /work/proj/sub/*",
		"rm -rf ./*":                           "Dangerous rm operation on working directory or its ancestor: /work/proj/sub/*",
		"rm -rf /work/proj":                    "Dangerous rm operation on working directory or its ancestor: /work/proj",
		"rm -rf /work/proj/":                   "Dangerous rm operation on working directory or its ancestor: /work/proj/",
		"rm -rf ../x/*":                        "Dangerous rm operation on statically-unresolvable target: /work/proj/x/*",
		"cd a && rm -rf ..":                    "Dangerous rm operation on '..': sxh can't follow the directory changes in this command, so it can't tell what that would remove",
		"rm -rf build":                         "",
		"rm -rf /home/u/notes":                 "",
		"echo rm -rf /":                        "",
		"rm -rf /work/proj/s/x":                "",
		"rm -rf ../../zz":                      "",
		"rm -rf ../../proj":                    "Dangerous rm operation on working directory or its ancestor: /work/proj",
		"cd /work/proj/a && rm -rf ../../proj": "Dangerous rm operation on working directory or its ancestor: /work/proj",
	} {
		if got := RemovalWarning(cmd, root, cwd, home); got != want {
			t.Errorf("%q:\n got %q\nwant %q", cmd, got, want)
		}
	}
	// The home folder is a critical path also above the project (live,
	// 2.1.351 and 2.1.352: a project at ~/proj).
	if got := RemovalWarning("rm -rf ~/", "/home/u/proj", "", home); got != "Dangerous rm operation on critical path: /home/u/" {
		t.Errorf("home above the project: %q", got)
	}
}

// D352-48: "No" at a prompt that carried a warning tells the model the
// warning, after the user's words, on the models that get the note.
func TestRefusalCarriesThePromptWarning(t *testing.T) {
	svc, db, _ := newTestService(t, time.Minute, nil, nil)
	noted := true
	svc.SetWarningNote(func(context.Context, string) bool { return noted })
	const warning = "Dangerous rm operation on critical path: /usr"
	const note = "\n\nNote: The permission prompt had this warning, which the user may refer to:\n" + warning +
		"\n\nWhatever they asked for earlier, they may not want this action in any form now, and a changed version could run without asking them. So run one only if they now explicitly ask for the suggestion, a safer version or the action itself. If they just tell you to go on, in whatever words, they may mean without this step, so ask first."
	refuse := func(cmd, said string) string {
		t.Helper()
		sid := "ses_" + hexStr()
		done := make(chan string, 1)
		go func() {
			ok, reason, err := svc.Check(context.Background(), tools.CheckRequest{
				SessionID: sid, TurnID: "trn_x", Tool: "Bash", CallID: "call_1",
				Resource: cmd, Effects: []tools.Effect{tools.EffectShell},
			})
			if ok || err != nil {
				reason = "unexpected: approved or failed"
			}
			done <- reason
		}()
		p := waitPending(t, svc, sid)
		if cmd == "rm -rf /usr" {
			d, err := (sqlite.ApprovalDetailRepo{}).GetTx(context.Background(), db.SQL(), p.ID)
			if err != nil || d.Reason != warning {
				t.Fatalf("prompt reason = %+v, %v; want the warning line", d, err)
			}
		}
		if _, err := svc.Decide(context.Background(), p.ID, "user", false, said); err != nil {
			t.Fatal(err)
		}
		return <-done
	}
	if got := refuse("rm -rf /usr", ""); got != UserRejected+note {
		t.Errorf("refusal:\n%q", got)
	}
	if got := refuse("rm -rf /usr", "not that one"); got != UserRejectedSaid+"not that one"+note {
		t.Errorf("refusal with words:\n%q", got)
	}
	if got := WithoutWarningNote(UserRejectedSaid + "not that one" + note); got != UserRejectedSaid+"not that one" {
		t.Errorf("WithoutWarningNote: %q", got)
	}
	// Models before Opus 5.5 get the plain refusal.
	noted = false
	if got := refuse("rm -rf /usr", ""); got != UserRejected {
		t.Errorf("refusal without the note:\n%q", got)
	}
}

// A prompt without a warning adds nothing to the refusal.
func TestRefusalWithoutWarningHasNoNote(t *testing.T) {
	svc, _, _ := newTestService(t, time.Minute, nil, nil)
	svc.SetWarningNote(func(context.Context, string) bool { return true })
	if w := promptWarning(Query{Tool: "Bash", Resource: "touch x", Effects: []string{EffectClassShell}}, Verdict{Effect: Ask}); w != "" {
		t.Errorf("warning of a plain prompt: %q", w)
	}
	v := Verdict{Effect: Ask, Source: SourceClassifier, Reason: AutoConfirmPrefix + "command.\n3 consecutive actions were blocked. Please review the transcript before continuing.\n\nLatest blocked action: why"}
	if w := promptWarning(Query{Tool: "Bash", Resource: "touch x", Effects: []string{EffectClassShell}}, v); w != v.Reason {
		t.Errorf("warning of the prompt after repeated blocks: %q", w)
	}
}
