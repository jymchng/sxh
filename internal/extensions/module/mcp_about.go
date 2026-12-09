package extmodule

import (
	"strings"

	"github.com/sxh-io/sxh/internal/tools"
)

// maxAboutDescription bounds the description a prompt shows.
const maxAboutDescription = 2048

// PromptAbout implements tools.Abouter: the permission prompt names an
// MCP tool "<server> — <title>" and shows the server's description of
// it, as Claude Code does ("About the demo — Echo Text Tool:").
func (t *mcpTool) PromptAbout() tools.About {
	title := t.tool.Title
	if title == "" && t.tool.Annotations != nil {
		title = t.tool.Annotations.Title
	}
	if title == "" {
		// Without a title Claude Code 2.1.339 shows the name with a
		// capital (captured: tool "slowrw" reads "probe — Slowrw Tool:").
		title = t.tool.Name
		if r := []rune(title); len(r) > 0 {
			title = strings.ToUpper(string(r[:1])) + string(r[1:])
		}
	}
	return tools.About{Name: t.server + " — " + title,
		Description: clipText(strings.TrimSpace(t.tool.Description), maxAboutDescription)}
}
