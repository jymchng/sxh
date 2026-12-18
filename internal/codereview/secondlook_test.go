package codereview

import (
	"os"
	"path/filepath"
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

// D349-34, D348-58, D347-63 (live 2.1.351): a terminal session's
// prompt names mistyped flags and asks for the security / review-md
// category; -p has neither.
func TestPromptTerminalCC351(t *testing.T) {
	for _, c := range []struct {
		name, args string
		env        Env
	}{
		{"terminal-medium-fixx.prompt.txt", "--fixx", opus55(true)},
		{"terminal-high-reused-include-nits.prompt.txt", "--include-nits", func() Env { e := opus55(true); e.LastLevel = "high"; return e }()},
		{"terminal-low-all.prompt.txt", "low", func() Env { e := opus55(true); e.LastLevel = "high"; e.LastMaxFindings = "all"; return e }()},
		{"print-high-reused.prompt.txt", "", func() Env { e := opus55(false); e.LastLevel = "high"; return e }()},
	} {
		if got, want := Prompt(c.args, c.env), capture351(t, c.name); got != want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, want)
		}
	}
	e := opus55(true)
	if got := Notice("--fixx", e); got != `Unrecognized flag "--fixx"; valid: --fix, --comment, --include-nits, --include-pre-existing, --max-findings <n>|all. Reading it as part of the review target.` {
		t.Errorf("notice %q", got)
	}
	if got := Notice("high --nope main --fixx", e); got != `Unrecognized flags "--nope", "--fixx"; valid: --fix, --comment, --include-nits, --include-pre-existing, --max-findings <n>|all. Reading them as part of the review target.` {
		t.Errorf("notice %q", got)
	}
	if got := Notice("--fixx", opus55(false)); got != "" {
		t.Errorf("-p notice %q", got)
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
	for _, c := range []struct {
		args string
		env  Env
	}{
		{"max", opus55(true)},
		{"medium", opus55(false)},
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

// W-10 (live 2.1.351, 2026-12-18): the listing of a terminal session
// carries the filter sentence on every model (it names the models the
// filter applies to); a -p session's listing has none.
func TestListingDescriptionTerminalOnly(t *testing.T) {
	if got := ListingDescription(true); got != Description+FilterDescription {
		t.Errorf("terminal listing: %q", got)
	}
	if got := ListingDescription(false); got != Description {
		t.Errorf("-p listing: %q", got)
	}
}
