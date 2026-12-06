package config

import "fmt"

// AskUserQuestion configures ask_user_question (Claude Code's
// AskUserQuestion) for the host the questions are shown in.
type AskUserQuestion struct {
	// Extended advertises Claude Code's extended questions, which a host
	// that renders them offers: "text" and "number" questions, a title,
	// per-question descriptions and skipping a question. The sxh TUI
	// renders them; off by default, as in Claude Code's terminal.
	Extended bool `json:"extended,omitempty"`
	// PreviewFormat is how option previews are written: "markdown"
	// (default, a monospace box) or "html" (a self-contained fragment, for
	// a client that renders HTML).
	PreviewFormat string `json:"preview_format,omitempty"`
}

func init() {
	RegisterValidator("ask_user_question", func(c *Config) error {
		switch c.Tools.AskUserQuestion.PreviewFormat {
		case "", "markdown", "html":
			return nil
		}
		return fmt.Errorf("config: tools.ask_user_question.preview_format %q: want \"markdown\" or \"html\"", c.Tools.AskUserQuestion.PreviewFormat)
	})
}
