package dialogs

import (
	"regexp"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// paneMarkdown renders the Markdown subset a plan uses inside a pane:
// headings (bold, without the #), paragraphs, bullet and numbered lists
// with a hanging indent, block quotes, fenced code kept verbatim, and
// inline emphasis/code markers removed (inline code keeps its colour).
// The transcript has the full renderer; panes only need a readable plan.
// Every line starts with a margin-column indent and is at most w cells.
func paneMarkdown(th *theme.Theme, text string, w, margin int) []string {
	pad := strings.Repeat(" ", margin)
	avail := max1(w - margin)
	var out []string
	blank := true // collapse runs of blank lines, no leading blank
	inFence := false
	for _, raw := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line := strings.TrimRight(term.Sanitize(raw, term.Prose), " \t")
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence {
			for _, l := range term.Wrap(strings.ReplaceAll(line, "\t", "    "), max1(avail-2)) {
				out = append(out, pad+"  "+th.Render(theme.Subtle, l))
			}
			blank = false
			continue
		}
		if trimmed == "" {
			if !blank {
				out = append(out, "")
			}
			blank = true
			continue
		}
		blank = false
		switch {
		case headingRE.MatchString(trimmed):
			m := headingRE.FindStringSubmatch(trimmed)
			tok := theme.Heading
			if len(m[1]) == 1 {
				tok = theme.Heading1
			}
			for _, l := range term.Wrap(inlinePlain(th, m[2], tok), avail) {
				out = append(out, pad+th.RenderMerged(l, tok, theme.TextStrong))
			}
		case strings.HasPrefix(trimmed, ">"):
			body := strings.TrimSpace(strings.TrimPrefix(trimmed, ">"))
			for _, l := range term.Wrap(inlinePlain(th, body, theme.Quote), max1(avail-2)) {
				out = append(out, pad+th.Render(theme.Quote, "▎ "+l))
			}
		case listRE.MatchString(line):
			m := listRE.FindStringSubmatch(line)
			indent := len(strings.ReplaceAll(m[1], "\t", "  "))
			marker := m[2]
			if marker == "*" || marker == "+" {
				marker = "-"
			}
			first := strings.Repeat(" ", indent) + marker + " "
			cont := strings.Repeat(" ", term.Width(first))
			for _, l := range term.WrapIndent(inlinePlain(th, m[3], theme.Text), avail, first, cont) {
				out = append(out, pad+l)
			}
		case hrRE.MatchString(trimmed):
			out = append(out, pad+th.Render(theme.Subtle, strings.Repeat("─", min(avail, 40))))
		default:
			for _, l := range term.Wrap(inlinePlain(th, trimmed, theme.Text), avail) {
				out = append(out, pad+l)
			}
		}
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

var (
	headingRE = regexp.MustCompile(`^(#{1,6})\s+(.*?)\s*#*$`)
	listRE    = regexp.MustCompile(`^(\s*)([-*+]|\d+[.)])\s+(.*)$`)
	hrRE      = regexp.MustCompile(`^(\*\s*){3,}$|^(-\s*){3,}$|^(_\s*){3,}$`)
	codeRE    = regexp.MustCompile("`([^`]+)`")
	strongRE  = regexp.MustCompile(`\*\*([^*]+)\*\*|__([^_]+)__`)
)

// inlinePlain drops emphasis markers and colours inline code. The base
// token is re-applied after a code span so the rest of the line keeps it.
func inlinePlain(th *theme.Theme, s string, base theme.Token) string {
	s = strongRE.ReplaceAllStringFunc(s, func(m string) string { return m[2 : len(m)-2] })
	return codeRE.ReplaceAllStringFunc(s, func(m string) string {
		inner := m[1 : len(m)-1]
		if base == theme.Text {
			return th.Render(theme.Suggestion, inner)
		}
		return inner
	})
}
