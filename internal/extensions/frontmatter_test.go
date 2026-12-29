package extensions

import "testing"

// Claude Code 2.1.358 (live, cases sk1 `brokenyaml` and sk3 `onebad`,
// `colonval`): a frontmatter that is not YAML even with its odd values
// quoted is no frontmatter; one odd value alone is kept.
func TestFrontmatterThatIsNotYAML(t *testing.T) {
	fm, body := ParseFrontmatter("---\ndescription: [unclosed\n  bad: : :\n---\nFirst line\n")
	if len(fm) != 0 || body != "First line\n" {
		t.Errorf("broken YAML: fm %v, body %q", fm, body)
	}
	for doc, want := range map[string]string{
		"---\ndescription: [unclosed\n---\nB\n":                                 "[unclosed",
		"---\ndescription: has: colon inside\nargument-hint: [x] {y}\n---\nB\n": "has: colon inside",
		"---\ndescription: plain\nallowed-tools: Bash(git *), Read\n---\nB\n":   "plain",
		"---\ndescription: |\n  two\n  lines\nname: n\n---\nB\n":                "two lines",
		"---\ndescription: say \"hi\" & go\npaths: **/*.go\n---\nB\n":           "say \"hi\" & go",
		"---\ndescription: 'single'\nlist:\n  - a\n  - b\n---\nB\n":             "single",
	} {
		if fm, _ := ParseFrontmatter(doc); fm.Get("description") != want {
			t.Errorf("%q: description %q, want %q", doc, fm.Get("description"), want)
		}
	}
}

// A malformed line does not lift the restrictions written beside it;
// what grants something goes with the rest.
func TestBrokenFrontmatterKeepsRestrictions(t *testing.T) {
	const bad = "description: [unclosed\n  bad: : :\n"
	for _, order := range []string{
		bad + "disable-model-invocation: true\ndisallowed-tools: Bash(rm:*), Write\nallowed-tools: Bash\nmodel: opus\n",
		"disable-model-invocation: true\ndisallowed-tools:\n  - Bash(rm:*)\n  - Write\nallowed-tools: Bash\nmodel: opus\n" + bad,
	} {
		fm, body := ParseFrontmatter("---\n" + order + "---\nBODY\n")
		if body != "BODY\n" || !fm.Bool("disable-model-invocation", false) {
			t.Fatalf("body %q, frontmatter %v", body, fm)
		}
		if d := fm.List("disallowed-tools"); len(d) != 2 || d[0] != "Bash(rm:*)" || d[1] != "Write" {
			t.Fatalf("disallowed-tools = %q", d)
		}
		if len(fm) != 2 {
			t.Fatalf("more than the restrictions stayed: %v", fm)
		}
	}
	if fm, _ := ParseFrontmatter("---\n" + bad + "disable-model-invocation: false\n---\nBODY\n"); len(fm) != 0 {
		t.Fatalf("frontmatter %v", fm)
	}
}
