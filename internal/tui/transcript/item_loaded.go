package transcript

import (
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// MEM-04: an on-demand instruction file activated by a file tool shows
// as Claude Code shows its nested_memory attachment:
//
//	⎿  Loaded .claude/rules/python.md
//
// ("Loaded " then the path in bold, one row per file).

func init() {
	RegisterItemRenderer(state.ItemInstructionsLoaded, renderInstructionsLoaded)
}

func renderInstructionsLoaded(it *state.Item, c RenderCtx) []string {
	var ct struct {
		Text  string `json:"text"`
		Files []struct {
			Path        string `json:"path"`
			DisplayPath string `json:"display_path"`
		} `json:"files"`
	}
	_ = json.Unmarshal(it.Content, &ct)
	var paths []string
	for _, f := range ct.Files {
		p := f.DisplayPath
		if p == "" {
			p = f.Path
		}
		if p = strings.TrimSpace(term.Sanitize(p, term.Inline)); p != "" {
			paths = append(paths, p)
		}
	}
	if len(paths) == 0 {
		return dimIndented(ct.Text, c)
	}
	var out []sline
	for _, p := range paths {
		row := sline{plainSpan("Loaded "), {text: p, sp: theme.Spec{Bold: true}}}
		out = append(out, row.prefixed(connector(c)...))
	}
	return fitLines(out, c.W)
}
