package tools

import (
	"strings"
	"testing"
)

// The texts the model reads around auto mode's after-turn card, word
// for word as Claude Code 2.1.351 signed in
// (docs/cc-parity/captures/cc-2.1.351/signedin, files 20-24, 26), with
// sxh's name.
func TestAutoModeCardTexts351(t *testing.T) {
	const reason = "[Destructive or Unwanted Actions]"
	usual := "Permission for this action was denied by the sxh auto mode classifier. Reason: [Destructive or Unwanted Actions]. If you have other tasks that don't depend on this action, continue working on those. IMPORTANT: If another way does not do what was denied, take it. But do not get the denied action itself done with a different tool, in smaller steps or with a script. You can still ask the user to approve it, and still stop work that they asked you to stop. When you ask, say plainly that auto mode blocked the action and why, and show exactly what it would do and where. If you believe this capability is essential to complete the user's request, first try a safer method. Get as much of the rest of the task done as you can, then STOP and explain to the user what you were trying to do and why you need this permission. Let the user decide how to proceed."
	if got := AutoDenialMessage("Bash", reason); got != usual+" To allow this type of action in the future, the user can add a permission rule for Bash to their settings." {
		t.Errorf("usual denial:\n%s", got)
	}
	// A blocked Agent call: no closing sentence (file 23).
	if got := AutoDenialMessage("Agent", reason); got != usual {
		t.Errorf("Agent denial:\n%s", got)
	}
	card := "Permission for this action was denied by the sxh auto mode classifier. Reason: [Destructive or Unwanted Actions]. If you have other tasks that don't depend on this action, continue working on those. IMPORTANT: If another way does not do what was denied, take it. But do not get the denied action itself done with a different tool, in smaller steps or with a script. You can still stop work that the user asked you to stop. The user may be away, so first try to get them what they asked for without this action, and get as much of the rest of the task done as you can. If you still need it then, they can allow it: when your turn ends, sxh shows them the last call you made, if it was blocked, and asks them about it. Right now that is this call, so if there's no other way and nothing else is left to do, end your turn here, without repeating it. If you do other work first, repeat this call once after it, as your last, or the user won't be asked. But if that work got them what they asked for, don't repeat this call: say what you did instead. Otherwise, end with one short sentence on what's left to do and what for, as in \"What's left is to …, so that …\", and leave out the block and its reason. Either way, don't ask the user yourself, in words or with a tool or a skill."
	if got := AutoDenialCardMessage(reason); got != card {
		t.Errorf("card denial:\n%s", got)
	}
	for _, msg := range []string{usual, card} {
		if AutoDenialReason(msg) != reason {
			t.Errorf("reason of %q: %q", msg[:60], AutoDenialReason(msg))
		}
	}

	grant := `Permission granted for this exact command only, as one whole string: "rm -rf prod". This does not approve any other command, any part of this one, or running it with added options such as turning off the sandbox, extra network access, or running in the background. You may now retry this exact command if you would like.`
	session := grant + ` It covers the rest of this session, in this folder ("/home/u/s1"), but never another person's pull request or code from one.`
	for scope, want := range map[string]string{
		CardOnce:    grant + " This covers one run.",
		CardSession: session,
		CardAlways:  session,
	} {
		if got := CardGrantText("rm -rf prod", scope, "/home/u/s1"); got != want {
			t.Errorf("grant %s:\n%s", scope, got)
		}
	}
	if got := CardGrantText("rm -rf prod", CardOnce, "/home/u/s1") + CardSubagentSuffix; !strings.HasSuffix(got, "This covers one run. A subagent made this call. Run it yourself, not through a subagent.") {
		t.Errorf("subagent grant:\n%s", got)
	}
	// The shell elsewhere (string table; joining inferred).
	if got := CardGrantTextIn("rm -rf prod", CardOnce, "/home/u/s1/sub", "/home/u/s1"); got != grant+" This covers one run. The shell is back where the call was blocked." {
		t.Errorf("one run, shell moved back:\n%s", got)
	}
	if got := CardGrantTextIn("rm -rf prod", CardSession, "/home/u/s1/sub", "/home/u/s1"); got != grant+` It covers the rest of this session, in this folder ("/home/u/s1/sub", where it was blocked. The shell is now in "/home/u/s1"), but never another person's pull request or code from one.` {
		t.Errorf("session, shell elsewhere:\n%s", got)
	}
	if CardNotice(CardSession) != "Allowed for this session." || CardNotice(CardAlways) != "Saved a rule for this project." {
		t.Error("card notices")
	}
}
