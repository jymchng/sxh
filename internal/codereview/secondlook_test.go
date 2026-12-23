package codereview

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const cc351Dir = "../../docs/cc-parity/captures/cc-2.1.351/code-review"

func capture351(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(cc351Dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func opus55(terminal bool) Env {
	return Env{Model: "claude-opus-5-5", SessionEffort: "medium", Agent: true, Terminal: terminal}
}

// D349-34 (live 2.1.351), D352-01 (live 2.1.353): a terminal session
// names mistyped flags, with --stack in the list of valid ones; -p
// does not. The prompts themselves are in TestPromptsCC353.
func TestMistypedFlagNotice(t *testing.T) {
	e := opus55(true)
	if got := Notice("--fixx", e); got != `Unrecognized flag "--fixx"; valid: --fix, --comment, --stack, --include-nits, --include-pre-existing, --max-findings <n>|all. Reading it as part of the review target.` {
		t.Errorf("notice %q", got)
	}
	if got := Notice("high --nope main --fixx", e); got != `Unrecognized flags "--nope", "--fixx"; valid: --fix, --comment, --stack, --include-nits, --include-pre-existing, --max-findings <n>|all. Reading them as part of the review target.` {
		t.Errorf("notice %q", got)
	}
	if got := Notice("--fixx", opus55(false)); got != "" {
		t.Errorf("-p notice %q", got)
	}
	if got := Notice("--stack", e); got != "" {
		t.Errorf("--stack is a flag: %q", got)
	}
}

func TestSecondLookCC351(t *testing.T) {
	r, ok := ReviewOf("medium", opus55(true))
	if !ok || r.SecondLook != capture351(t, "second-look-json-25.txt") {
		t.Fatalf("medium second look %v %q", ok, r.SecondLook)
	}
	e := opus55(true)
	e.LastMaxFindings = "all"
	if r, ok := ReviewOf("low", e); !ok || r.SecondLook != capture351(t, "second-look-lines-same-limit.txt") {
		t.Fatalf("low second look %v %q", ok, r.SecondLook)
	}
	if r, ok := ReviewOf("xhigh", opus55(true)); !ok || !contains(r.SecondLook, "The limit for this list is 25 findings in place of 15.") {
		t.Fatalf("xhigh second look %q", r.SecondLook)
	}
	// D352-54 (live 2.1.353): the second look and the filter under -p
	// too; the low recipe's limit of 4 becomes 10.
	if r, ok := ReviewOf("medium", opus55(false)); !ok || r.SecondLook != capture351(t, "second-look-json-25.txt") {
		t.Fatalf("-p medium second look %v %q", ok, r.SecondLook)
	}
	for _, terminal := range []bool{true, false} {
		if r, ok := ReviewOf("low --stack", opus55(terminal)); !ok || r.SecondLook != capture353(t, "second-look-low-10.txt") {
			t.Fatalf("low second look (terminal %v) %v %q", terminal, ok, r.SecondLook)
		}
	}
	for _, c := range []struct {
		args string
		env  Env
	}{
		{"max", opus55(true)},
		{"max", opus55(false)},
		{"medium", Env{Model: "claude-opus-5-5", Agent: true, Mode: ModeSpawn}},
		{"medium", Env{Model: "claude-sonnet-5", Agent: true, Terminal: true}},
		{"medium", Env{Model: "claude-opus-5", Agent: true, Terminal: true}},
	} {
		if _, ok := ReviewOf(c.args, c.env); ok {
			t.Errorf("%s %+v: a second look", c.args, c.env)
		}
	}
	for m, want := range map[string]bool{"claude-fable-5-2": true, "claude-opus-5-5-20261001": true, "claude-opus-6": true, "claude-opus-5": false, "claude-opus-5-20261101": false, "claude-sonnet-5": false} {
		if FiltersModel(m) != want {
			t.Errorf("FiltersModel(%s) != %v", m, want)
		}
	}
}

func contains(s, sub string) bool { return indexOf(s, sub) >= 0 }

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

func TestReviewResultCC351(t *testing.T) {
	first, second := capture351(t, "stub-first-list.txt"), capture351(t, "stub-second-list.txt")
	r, _ := ReviewOf("medium", opus55(true))
	if got, want := first1(r.Result(first, "Okay.")), capture351(t, "result-medium-second-look-unfinished.txt"); got != want {
		t.Errorf("unfinished:\n got %q\nwant %q", got, want)
	}
	r, _ = ReviewOf("medium --include-nits", opus55(true))
	if got, want := first1(r.Result(first, second)), capture351(t, "result-include-nits-second-look.txt"); got != want {
		t.Errorf("include-nits:\n got %q\nwant %q", got, want)
	}
	e := opus55(true)
	e.LastMaxFindings = "all"
	r, _ = ReviewOf("low", e)
	if got, want := first1(r.Result(capture351(t, "stub-first-lines.txt"), "Okay.")), capture351(t, "result-low-second-look-unfinished.txt"); got != want {
		t.Errorf("low:\n got %q\nwant %q", got, want)
	}
	if r.HasList("Okay.") || !r.HasList("(none)") {
		t.Error("HasList")
	}
}

func first1(s string, _ bool) string { return s }

// D347-63 (live 2.1.351): the formatted list has no "Important" label
// and no emoji; a category comes before the severity; findings are
// counted by category, else by severity; a list the filter emptied
// says "No important findings.".
func TestFormatFindingsCC351(t *testing.T) {
	in := "```json\n[" +
		`{"file":"a.go","line":3,"summary":"Bug one.","failure_scenario":"s","severity":"important"},` +
		`{"file":"b.go","line":4,"summary":"Old bug.","failure_scenario":"s","severity":"pre_existing"},` +
		`{"file":"c.go","line":5,"summary":"Small nit.","severity":"nit"},` +
		`{"file":"d.go","line":6,"summary":"Sec nit.","failure_scenario":"s","severity":"nit","category":"security"},` +
		`{"file":"e.go","line":7,"summary":"Rule old.","failure_scenario":"s","severity":"pre_existing","category":"review-md"},` +
		`{"file":"g.go","line":8,"summary":"Sec imp.","failure_scenario":"s","severity":"important","category":"security"}` +
		"]\n```\n"
	want := "6 findings (2 security, 1 REVIEW.md, 1 pre-existing, 1 nit):\n\n1. `a.go:3`: Bug one.\n\n   Failure scenario: s\n\n2. Security `g.go:8`: Sec imp.\n\n   Failure scenario: s\n\n3. Pre-existing `b.go:4`: Old bug.\n\n   Failure scenario: s\n\n4. REVIEW.md · Pre-existing `e.go:7`: Rule old.\n\n   Failure scenario: s\n\n5. Nit `c.go:5`: Small nit.\n\n6. Security · Nit `d.go:6`: Sec nit.\n\n   Failure scenario: s\n"
	if got := FormatForkResult(in, ""); got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
	if got := FormatReviewResult("x\n\n```json\n[]\n```", true); got != "x\n\nNo important findings." {
		t.Errorf("all hidden: %q", got)
	}
	r, _ := ReviewOf("medium", opus55(true))
	if out, all := r.Result("```json\n[{\"file\":\"b.go\",\"line\":4,\"summary\":\"B.\",\"severity\":\"nit\"}]\n```", "Okay."); !all ||
		FormatReviewResult(out, all) != SecondLookNotFinished+"\n\nNo important findings." {
		t.Errorf("all hidden result %q %v", out, all)
	}
}

// S352-04 (live 2.1.353): the listing carries the filter sentence in a
// terminal session and under -p alike (2.1.351: terminal only), and
// ends with the --stack sentence, after the note on the max level.
func TestListingDescriptionCC353(t *testing.T) {
	const want = "Review the current diff, or a PR number/branch/path target, for correctness bugs (plus, from medium up on most models, broken CLAUDE.md rules; for cleanups, see /simplify) at the effort level given first, before any target (low|medium|high|xhigh|max: from few high-confidence findings to many, some uncertain); with no level given, it reuses the level you typed last. Pass --comment to post findings as inline PR comments, or --fix to apply them to the working tree after the review. Pass --max-findings <n> to report up to n findings, or --max-findings all for every finding. The choice stays until you pass --max-findings default. On Fable and on Opus 5.5 or later, at every level but max, nits and bugs that predate the change are left out unless you pass --include-nits or --include-pre-existing. - Use the max level only when the user, or instructions such as CLAUDE.md or a skill, explicitly ask for it, never on your own judgment: it is the costliest level and starts many reviewer subagents. Pass --stack when asked to review a whole stack of branches."
	for _, terminal := range []bool{true, false} {
		if got := ListingDescription(terminal) + " - " + WhenToUse; got != want {
			t.Errorf("listing (terminal %v): %q", terminal, got)
		}
	}
	if ArgumentHint != "[low|medium|high|xhigh|max] [--fix] [--comment] [<pr#>|<branch>|<path>] [--include-nits] [--include-pre-existing] [--stack] [--max-findings <n>|all]" {
		t.Errorf("argument hint %q", ArgumentHint)
	}
}

// D352-54, D352-01 (live 2.1.353): under -p the final list is filtered
// as in a terminal session; findings keep their `branch`; with both
// include flags the reply stays as written; the formatted list is
// shown by branch.
func TestReviewResultCC353(t *testing.T) {
	first, second := capture353(t, "stub-stack-first.txt"), capture353(t, "stub-stack-second.txt")
	trim := strings.TrimSpace
	for _, terminal := range []bool{true, false} {
		r, ok := ReviewOf("--stack", opus55(terminal))
		if !ok {
			t.Fatalf("terminal %v: no review", terminal)
		}
		got, _ := r.Result(first, second)
		if got != trim(capture353(t, "result-stack-print-text.txt")) {
			t.Errorf("terminal %v: filtered list\n got %q", terminal, got)
		}
		if f := FormatForkResult(got, ""); trim(f) != trim(capture353(t, "result-stack-formatted.txt")) {
			t.Errorf("terminal %v: formatted list\n got %q", terminal, f)
		}
		r, _ = ReviewOf("--stack --include-nits --include-pre-existing", opus55(terminal))
		if got, _ := r.Result(first, second); got != trim(capture353(t, "result-stack-both-flags.txt")) {
			t.Errorf("terminal %v: both flags\n got %q", terminal, got)
		}
	}
	for _, n := range []string{"order", "names"} {
		if got, want := FormatForkResult(capture353(t, "stub-branches-"+n+".txt"), ""), capture353(t, "result-branches-"+n+".txt"); got != want {
			t.Errorf("branches %s:\n got %q\nwant %q", n, got, want)
		}
	}
}

// Live 2.1.353 (captures composer-flags-*.txt): the flags the composer
// suggests, without those already typed; --comment's words with --stack.
func TestFlagHintsCC353(t *testing.T) {
	list := func(args string) string {
		var out []string
		for _, h := range FlagHints(args) {
			out = append(out, h.Flag+"="+h.Description)
		}
		return strings.Join(out, "|")
	}
	if got := list(""); got != "--include-nits=Also show nits|--include-pre-existing=Also show bugs already there|--stack=Review each branch of the stack|--max-findings=Set a limit: a number or all|--fix=Apply the fixes|--comment=Post findings on the PR" {
		t.Errorf("all flags: %s", got)
	}
	if got := list("high --fix"); got != "--include-nits=Also show nits|--include-pre-existing=Also show bugs already there|--stack=Review each branch of the stack|--max-findings=Set a limit: a number or all|--comment=Post findings on the PR" {
		t.Errorf("after --fix: %s", got)
	}
	if got := list("--stack"); got != "--include-nits=Also show nits|--include-pre-existing=Also show bugs already there|--max-findings=Set a limit: a number or all|--fix=Apply the fixes|--comment=Post each finding on its branch's PR" {
		t.Errorf("after --stack: %s", got)
	}
	if got := list("--stack --comment --fix --include-nits --include-pre-existing --max-findings 3"); got != "" {
		t.Errorf("every flag typed: %s", got)
	}
	if ComposerHint != "[low|medium|high|xhigh|max] [<pr#>|<branch>|<path>]" {
		t.Error(ComposerHint)
	}
}

// A review that fixes or posts its findings gets the second look after
// any first reply, with a paragraph on doing both, and its last reply is
// its result with or without a list (live 2.1.354, captures
// cc-2.1.354/told/review-fix).
func TestSecondLookOfAFixingReview(t *testing.T) {
	for _, args := range []string{"--fix", "low --fix", "--comment", "--fix --include-nits --include-pre-existing"} {
		r, ok := ReviewOf(args, opus55(false))
		if !ok || !strings.HasSuffix(r.SecondLook, "Start no subagent for this."+secondLookActs) {
			t.Fatalf("%s: second look %v %q", args, ok, r.SecondLook)
		}
		if !r.WantsLook("ok done") {
			t.Errorf("%s: no second look without a list", args)
		}
		if out, _ := r.Result("```json\n[]\n```", "second reply"); out != "second reply" {
			t.Errorf("%s: result %q", args, out)
		}
	}
	if r, _ := ReviewOf("medium", opus55(false)); r.WantsLook("ok done") || strings.Contains(r.SecondLook, "post or fix") {
		t.Error("a review that only reports")
	}
	if _, ok := ReviewOf("max --fix", opus55(false)); ok {
		t.Error("max --fix has a second look")
	}
}
