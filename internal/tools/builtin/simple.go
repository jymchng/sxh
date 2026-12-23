package builtin

import (
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/tools"
)

// simpleTexts are the tool descriptions of Claude Code 2.1.354's simple
// mode (--bare, CLAUDE_CODE_SIMPLE; live, parity xenv/bare and
// xenv/simple).
var simpleTexts = map[string]string{
	"Bash": "execute shell commands",
	"Edit": "modify file contents in place",
	"Read": "read files, images, PDFs, notebooks",
}

// SimpleWording gives a tool its simple mode description; a tool
// without one is returned as it is. Bash's sandbox section is kept: it
// states rules the command runs under.
func SimpleWording(d tools.Definition) tools.Definition {
	text, ok := simpleTexts[d.Name]
	if !ok {
		return d
	}
	if i := strings.Index(d.Description, "\n\n# Sandbox\n"); d.Name == "Bash" && i >= 0 {
		text += d.Description[i:]
	}
	d.Description = text
	if d.Name == "Bash" {
		d.InputSchema = json.RawMessage(strings.Replace(string(d.InputSchema), " for a foreground command)", ")", 1))
	}
	return d
}

// WithoutGitText takes the "# Git" section out of Bash's text (Claude
// Code 2.1.354 with includeGitInstructions false; live, zsys).
func WithoutGitText(defs []tools.Definition) []tools.Definition {
	const head = "\n\n# Git\n"
	out := append([]tools.Definition(nil), defs...)
	for i, d := range out {
		at := strings.Index(d.Description, head)
		if d.Name != "Bash" || at < 0 {
			continue
		}
		rest := d.Description[at+len(head):]
		if next := strings.Index(rest, "\n\n# "); next >= 0 {
			rest = rest[next:]
		} else {
			rest = ""
		}
		out[i].Description = d.Description[:at] + rest
	}
	return out
}
