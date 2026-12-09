package tools

// About is what a permission prompt says about a tool that is not sxh's
// own: Claude Code 2.1.339 shows, for an MCP tool,
//
//	demo — Echo Text Tool: (MCP)
//	…
//	About the demo — Echo Text Tool:
//	│ Echoes the given text back to the caller.
//
// Name is "<server> — <tool title>"; Description is the server's text
// about the tool ("" leaves the About block out).
type About struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// Abouter is implemented by tools a prompt introduces (MCP tools).
type Abouter interface {
	PromptAbout() About
}

// AboutOf returns what the prompt says about t (nil for most tools).
func AboutOf(t Tool) *About {
	a, ok := t.(Abouter)
	if !ok {
		return nil
	}
	ab := a.PromptAbout()
	if ab.Name == "" {
		return nil
	}
	return &ab
}
