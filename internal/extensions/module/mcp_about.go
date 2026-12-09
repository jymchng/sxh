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
		title = t.tool.Name
	}
	return tools.About{Name: t.server + " — " + title,
		Description: clipText(strings.TrimSpace(t.tool.Description), maxAboutDescription)}
}
