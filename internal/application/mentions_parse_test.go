package application

import (
	"strings"
	"testing"
)

// D346-13 (Claude Code 2.1.346, capture cc-2.1.346/mentions; 2.1.337
// W9o): what a typed "@" mention names. A plain mention ends at
// whitespace and is cut back to its last ASCII word boundary; "@" must
// follow the start, whitespace or one of 。、？！.
func TestParseMentionsAsClaudeCode(t *testing.T) {
	for in, want := range map[string]string{
		"see @plain.go, ok":      "plain.go",
		"see @plain.go) ok":      "plain.go",
		"see @plain.go... ok":    "plain.go",
		"see @plain.go.":         "plain.go",
		"see (@plain.go) ok":     "",
		`see "@plain.go" ok`:     "",
		"see @a,b.txt ok":        "a,b.txt",
		"see @q?.txt ok":         "q?.txt",
		"see @dir/é.md. ok":      "dir/é.md",
		"see @café.txt。 ok":      "café.txt",
		"see @plain.go。ok":       "plain.go。ok",
		"see、@plain.go ok":       "plain.go",
		"see。@plain.go ok":       "plain.go",
		"see？@plain.go！@b.go":    "plain.go！@b.go", // one token: it runs to the next whitespace
		"see @plain.go　x":        "plain.go",
		"see @café ok":           "caf",
		"see @日本語 ok":            "",
		"see @ü ok":              "",
		"see @notes(1) ok":       "notes(1",
		"see @end) ok":           "end",
		`see @"a b.txt" ok`:      "a b.txt",
		`see @"日本語" and @"café"`: "日本語|café",
		"see @a b.txt ok":        "a",
		"mail me@plain.go":       "",
	} {
		if got := strings.Join(parseMentions(in), "|"); got != want {
			t.Errorf("%q: mentions %q, want %q", in, got, want)
		}
	}
}
