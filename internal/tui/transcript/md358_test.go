package transcript

import (
	"encoding/json"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// md358Differs are the snippets sxh draws differently on purpose or
// because the terminal cannot show the same thing twice.
var md358Differs = map[string]string{
	"x_7":       "invisible characters: sxh drops every zero-width character outside emoji (term.Sanitize)",
	"t_q":       "a table wider than its quote: sxh drops the spaces at a break",
	"wrapem":    "wide emoji clusters: the capture's terminal cuts the row",
	"wrapemoji": "flags: the capture's terminal draws them wider than two cells",
}

// TestMarkdownRows358: the rows of an answer are those Claude Code 2.1.358
// draws, for every snippet of testdata/md358.json (recorded live at 100
// columns by scripts/parity/gen-oddmd.py).
func TestMarkdownRows358(t *testing.T) {
	b, err := os.ReadFile("testdata/md358.json")
	if err != nil {
		t.Fatal(err)
	}
	var snippets map[string]struct {
		Src   string
		Rows  []string
		Links bool
	}
	if err := json.Unmarshal(b, &snippets); err != nil {
		t.Fatal(err)
	}
	var names []string
	for n := range snippets {
		names = append(names, n)
	}
	sort.Strings(names)
	bad := 0
	for _, n := range names {
		s := snippets[n]
		if md358Differs[n] != "" {
			continue
		}
		var got []string
		for i, l := range strip(renderLines(renderMarkdown(term.Sanitize(s.Src, term.Markdown), 98, theme.Default(), term.Unicode, mdOpts{links: s.Links}), theme.Spec{})) {
			if i == 0 {
				l = "● " + l
			} else {
				l = "  " + l
			}
			got = append(got, strings.TrimRight(l, " "))
		}
		if g, w := strings.Join(got, "\n"), strings.Join(s.Rows, "\n"); g != w {
			bad++
			t.Errorf("%s: %q\n--- Claude Code\n%s\n--- sxh\n%s", n, s.Src, w, g)
		}
	}
	if bad > 0 {
		t.Logf("%d of %d differ", bad, len(names))
	}
}
