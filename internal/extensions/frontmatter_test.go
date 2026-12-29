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
