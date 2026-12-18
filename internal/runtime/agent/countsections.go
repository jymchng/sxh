package agent

import (
	"strings"

	"github.com/sxh-io/sxh/internal/ccprompt"
)

// countSections are the pieces of a main conversation's system prompt
// that Claude Code 2.1.351's /context counts one by one with
// /v1/messages/count_tokens (captured, parity run slash/context-json):
// the static part (with its leading newline), then each of the
// session's sections (the "# Memory" section among them), then the
// other context sections. The identity line is not counted. nil for a
// prompt of another shape (bare, replaced, a subagent's): the caller
// then counts the attributed parts.
func countSections(spec promptSpec, sections []SystemPart) []string {
	if spec.bare || spec.replace || spec.subagent {
		return nil
	}
	if spec.appendix != "" {
		sections = append(sections[:len(sections):len(sections)], SystemPart{Kind: "system", Text: spec.appendix})
	}
	m := spec.main
	var mem []string
	var rest []string
	for _, s := range sections {
		if s.Kind == "memory" {
			mem = append(mem, strings.TrimRight(s.Text, "\n"))
		} else if t := strings.TrimRight(s.Text, "\n"); strings.TrimSpace(t) != "" {
			rest = append(rest, t)
		}
	}
	m.Memory = strings.Join(mem, "\n\n")
	out := []string{"\n" + ccprompt.Static(m)}
	out = append(out, ccprompt.Sections(m)...)
	for _, e := range spec.static {
		if t := strings.TrimRight(e, "\n"); strings.TrimSpace(t) != "" {
			out = append(out, t)
		}
	}
	if t := strings.TrimRight(spec.user, "\n"); strings.TrimSpace(t) != "" {
		out = append(out, t)
	}
	return append(out, rest...)
}
