package app

import (
	"strings"
	"testing"
)

// Claude Code 2.1.352 and 2.1.353, live (docs/cc-parity/captures/
// cc-2.1.353/code-review/composer-flags-*.txt, NOTES.md item 12): the
// composer suggests /code-review's flags in its arguments, and the hint
// after "/code-review " names the level and the target only.
func TestCodeReviewFlagSuggestions(t *testing.T) {
	rows := func(f *fixture) []string {
		var out []string
		for _, l := range strings.Split(f.screen(), "\n") {
			l = strings.TrimRight(strings.ReplaceAll(l, "\u00a0", " "), " ")
			if strings.HasPrefix(l, "    --") || strings.HasPrefix(l, "  ❯ --") || strings.HasPrefix(l, "❯ /") {
				out = append(out, l)
			}
		}
		return out
	}
	start := func(text string) *fixture {
		f := newFixtureWith(t, fixtureOpts{link: codeReviewLink(t, true)})
		f.typeText(text)
		return f
	}
	all := []string{
		"--include-nits           Also show nits",
		"--include-pre-existing   Also show bugs already there",
		"--stack                  Review each branch of the stack",
		"--max-findings           Set a limit: a number or all",
		"--fix                    Apply the fixes",
		"--comment                Post findings on the PR",
	}
	list := func(marked bool, skip ...string) []string {
		var out []string
	next:
		for _, r := range all {
			for _, s := range skip {
				if strings.HasPrefix(r, s+" ") {
					continue next
				}
			}
			if marked && len(out) == 0 {
				out = append(out, "  ❯ "+r)
			} else {
				out = append(out, "    "+r)
			}
		}
		return out
	}
	eq := func(name string, f *fixture, want ...string) {
		t.Helper()
		if got := rows(f); strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("%s:\n--- got\n%s\n--- want\n%s\n--- screen\n%s", name, strings.Join(got, "\n"), strings.Join(want, "\n"), f.screen())
		}
	}

	// composer-flags-after-space.txt: no row marked, the short hint.
	f := start("/code-review ")
	eq("after a space", f, append(list(false), "❯ /code-review  [low|medium|high|xhigh|max] [<pr#>|<branch>|<path>]")...)
	// Enter there runs the command as typed (no flag is taken).
	// Down marks the first row and Tab takes it.
	f.key("down")
	eq("down", f, append(list(true), "❯ /code-review  [low|medium|high|xhigh|max] [<pr#>|<branch>|<path>]")...)
	f.key("tab")
	eq("tab", f, append(list(false, "--include-nits"), "❯ /code-review --include-nits")...)

	// composer-flags-dashes.txt: "--" marks the first; Enter takes it,
	// with a space, and the list stays for the next flag.
	f = start("/code-review --")
	eq("dashes", f, append(list(true), "❯ /code-review --")...)
	f.key("enter")
	if got := f.m.comp.Value(); got != "/code-review --include-nits " {
		t.Fatalf("Enter on the marked flag wrote %q", got)
	}
	eq("after Enter", f, append(list(false, "--include-nits"), "❯ /code-review --include-nits")...)

	// A single dash, and a prefix (composer-flags-s.txt).
	eq("dash", start("/code-review -"), append(list(true), "❯ /code-review -")...)
	eq("prefix", start("/code-review --s"), "  ❯ --stack   Review each branch of the stack", "❯ /code-review --s")
	// /review is the same command.
	eq("alias", start("/review --c"), "  ❯ --comment   Post findings on the PR", "❯ /review --c")
	// A flag typed in full is still listed while the caret is on it.
	eq("exact", start("/code-review high --stack"), "  ❯ --stack   Review each branch of the stack", "❯ /code-review high --stack")

	// Typed flags are left out (composer-flags-after-fix.txt), and
	// --comment says what it does with --stack (…-after-stack.txt).
	eq("after --fix", start("/code-review high --fix --"), append(list(true, "--fix"), "❯ /code-review high --fix --")...)
	want := list(true, "--stack")
	want[len(want)-1] = "    --comment                Post each finding on its branch's PR"
	eq("after --stack", start("/code-review --stack --"), append(want, "❯ /code-review --stack --")...)
	eq("after the limit", start("/code-review --max-findings 3 "), append(list(false, "--max-findings"), "❯ /code-review --max-findings 3")...)

	// Nothing to list: every flag typed (composer-flags-all-typed.txt),
	// a word that is no flag, a flag that does not exist, other letter
	// case, and the place of --max-findings' value.
	for _, text := range []string{
		"/code-review --stack --comment --fix --include-nits --include-pre-existing --max-findings 3 --",
		"/code-review hi", "/code-review high --stack --x", "/code-review x --INC", "/code-review --max-findings ",
	} {
		// (The first text wraps at the fixture's 80 columns.)
		f := start(text)
		if got := rows(f); len(got) != 1 || !strings.HasPrefix("❯ "+text, got[0]) {
			t.Fatalf("%s lists flags:\n%s", text, f.screen())
		}
	}

	// A flag typed in full: Enter runs the command.
	link := codeReviewLink(t, true)
	ran := ""
	link.on("skills.run", func(p map[string]any) (any, error) {
		ran, _ = p["arguments"].(string)
		return map[string]any{"name": "code-review", "child_session_id": "ses_child", "child_turn_id": "t1"}, nil
	})
	link.on("session.record_local_command", func(map[string]any) (any, error) { return map[string]any{"item_id": "itm-rec"}, nil })
	f = newFixtureWith(t, fixtureOpts{link: link})
	f.typeText("/code-review --fix")
	f.key("enter")
	if ran != "--fix" || f.m.comp.Value() != "" {
		t.Fatalf("Enter on a whole flag: ran %q, draft %q", ran, f.m.comp.Value())
	}
}
