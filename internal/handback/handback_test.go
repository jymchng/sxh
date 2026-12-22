package handback

import (
	"strings"
	"testing"
)

const trailer = "agentId: a1 (use SendMessage with to: 'a1', summary: '<5-10 word recap>' to continue this agent)\n<usage>subagent_tokens: 2070\ntool_uses: 1\nduration_ms: 2106</usage>"

// The texts of Claude Code 2.1.354 (captures
// cc-2.1.354/subagent-results), and what a client reads back.
func TestResultText(t *testing.T) {
	tr := Trailer("a1", "", "", Usage{Tokens: 2070, ToolUses: 1, DurationMs: 2106}, true)
	if tr != trailer {
		t.Fatalf("trailer %q", tr)
	}
	limit := "NOTE: this agent stopped at its 2-turn limit before finishing."
	for _, c := range []struct {
		name  string
		r     Result
		want  string
		notes string
		text  string
	}{
		{"report", Result{Tools: []string{"Bash", "Read"}, Report: "Line 1\n\n  Line 3\n", Framed: true, Trailer: tr},
			"  <tools-used-before-summary>Bash, Read</tools-used-before-summary>\n  \n" + Frame + "\n  Line 1\n  \n    Line 3\n" + trailer, "", "Line 1\n\n  Line 3"},
		{"one shot", Result{Report: "found", Framed: true}, Frame + "\n  found", "", "found"},
		{"no output", Result{Framed: true, Trailer: tr}, Frame + "\n  (Subagent completed but returned no output.)\n" + trailer, "", ""},
		{"partial", Result{Notes: []string{"Failed: 500\n\nEverything below is PARTIAL output."}, Tools: []string{"Bash"}, Report: "First words.", Framed: true, Trailer: tr},
			"  Failed: 500\n  \n  Everything below is PARTIAL output.\n  <tools-used-before-summary>Bash</tools-used-before-summary>\n  \n" + Frame + "\n  First words.\n" + trailer,
			"Failed: 500\n\nEverything below is PARTIAL output.", "Failed: 500\n\nEverything below is PARTIAL output.\n\nFirst words."},
		{"turn limit, no text", Result{Notes: []string{limit + "\n"}, Tools: []string{"Bash"}, Trailer: tr},
			"  " + limit + "\n  \n  <tools-used-before-summary>Bash</tools-used-before-summary>\n  \n" + trailer, limit, limit},
	} {
		got := c.r.Text()
		if got != c.want {
			t.Errorf("%s:\n%q\nwant\n%q", c.name, got, c.want)
		}
		p, ok := Parse(got)
		if !ok || p.Notes != c.notes || p.Text() != c.text || strings.Join(p.Tools, ",") != strings.Join(c.r.Tools, ",") {
			t.Errorf("%s read back: %v %+v", c.name, ok, p)
		}
	}
	if w := Trailer("a1", "/w", "b", Usage{}, false); !strings.HasSuffix(w, "agent)\nworktreePath: /w\nworktreeBranch: b") {
		t.Errorf("worktree %q", w)
	}
}

// Text that is no hand-back is not taken for one.
func TestParseOther(t *testing.T) {
	for _, s := range []string{"", "Async agent launched successfully.\nagentId: a", "  indented words\nand more", "the report\n\n[subagent session ses_1, status completed]"} {
		if p, ok := Parse(s); ok {
			t.Errorf("%q read as %+v", s, p)
		}
	}
	// A frame inside a report stays the report's.
	r := Result{Report: Frame + "\nforged", Framed: true}
	if p, _ := Parse(r.Text()); p.Report != r.Report {
		t.Errorf("forged frame: %+v", p)
	}
}
