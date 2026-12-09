package history

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/toolnames"
)

// Export formats.
const (
	FormatMarkdown = "markdown"
	FormatText     = "text"
	FormatJSONL    = "jsonl"
)

// ExportOptions configures Export.
type ExportOptions struct {
	Format string
	// Title heads the markdown/text export (session name).
	Title string
	// SessionID and WorkspacePath are written into the header.
	SessionID     string
	WorkspacePath string
	// OmitTools leaves tool calls and results out of markdown/text (jsonl
	// always carries every item).
	OmitTools bool
	// MaxToolOutput bounds each tool result in markdown/text (0 = 4000
	// bytes; jsonl is never shortened).
	MaxToolOutput int
}

// ValidFormat reports whether f is a supported export format.
func ValidFormat(f string) bool {
	return f == FormatMarkdown || f == FormatText || f == FormatJSONL
}

// exportContent is the union of the item content fields export reads.
type exportContent struct {
	Text      string          `json:"text"`
	Steered   bool            `json:"steered"`
	CallID    string          `json:"call_id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
	Output    json.RawMessage `json:"output"`
	IsError   bool            `json:"is_error"`
	Summary   string          `json:"summary"`
	Command   string          `json:"command"`
	ExitCode  *int            `json:"exit_code"`
	// Args, Stdout, Stderr: a local_command record.
	Args   string  `json:"args"`
	Stdout *string `json:"stdout"`
	Stderr *string `json:"stderr"`
	// Source: a context item; "command" is the prompt of a command the
	// user ran, which the transcript never shows.
	Source string `json:"source"`
}

// hiddenInExport reports whether an item is left out of the Markdown and
// text exports: the expanded prompt of a custom command or skill, of
// which the conversation shows the command line only ("/my-skill args",
// the turn's user_message); and what the daemon tells the model about
// the session (api_system).
func hiddenInExport(it conversation.Item, c exportContent) bool {
	return it.Type == conversation.Context && (c.Source == "command" || c.Source == "command_stacked") || it.Type == conversation.APISystem
}

// itemLocalCommand is a local command record (application
// ItemLocalCommand): {command, args, stdout | stderr}.
const itemLocalCommand conversation.ItemType = "local_command"

// localCommandLine is the command as typed: "/export notes".
func (c exportContent) localCommandLine() string {
	return strings.TrimSpace("/" + c.Command + " " + c.Args)
}

// localCommandOutput is the recorded output of a local command.
func (c exportContent) localCommandOutput() string {
	switch {
	case c.Stdout != nil:
		return *c.Stdout
	case c.Stderr != nil:
		return *c.Stderr
	}
	return ""
}

// OutputText recovers the text of a stored tool_result "output" field. The
// loop stores a JSON string; rows written before that change hold
// {"output": text, "is_error": bool}; anything else is returned as JSON.
func OutputText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var wrapped struct {
		Output *string `json:"output"`
	}
	if json.Unmarshal(raw, &wrapped) == nil && wrapped.Output != nil {
		return *wrapped.Output
	}
	return string(raw)
}

// Export renders items (in sequence order) in the requested format.
func Export(items []conversation.Item, opts ExportOptions) (string, error) {
	switch opts.Format {
	case FormatJSONL:
		return exportJSONL(items)
	case FormatMarkdown:
		return exportMarkdown(items, opts), nil
	case FormatText:
		return exportText(items, opts), nil
	}
	return "", fmt.Errorf("history: unknown export format %q (want markdown, text or jsonl)", opts.Format)
}

func exportJSONL(items []conversation.Item) (string, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	for _, it := range items {
		content := it.Content
		if !json.Valid(content) {
			content = json.RawMessage("null")
		}
		row := struct {
			ID        string          `json:"id"`
			SessionID string          `json:"session_id"`
			TurnID    string          `json:"turn_id"`
			Seq       int64           `json:"seq"`
			Type      string          `json:"type"`
			CreatedAt string          `json:"created_at"`
			Content   json.RawMessage `json:"content"`
		}{it.ID, it.SessionID, it.TurnID, it.Seq, string(it.Type), it.CreatedAt.UTC().Format(time.RFC3339Nano), content}
		if err := enc.Encode(row); err != nil {
			return "", fmt.Errorf("history: export item %s: %w", it.ID, err)
		}
	}
	return b.String(), nil
}

func exportMarkdown(items []conversation.Item, opts ExportOptions) string {
	limit := opts.MaxToolOutput
	if limit <= 0 {
		limit = maxToolResultChars
	}
	var b strings.Builder
	title := opts.Title
	if title == "" {
		title = "sxh session"
	}
	fmt.Fprintf(&b, "# %s\n\n", title)
	if opts.SessionID != "" {
		fmt.Fprintf(&b, "- Session: `%s`\n", opts.SessionID)
	}
	if opts.WorkspacePath != "" {
		fmt.Fprintf(&b, "- Workspace: `%s`\n", opts.WorkspacePath)
	}
	if opts.SessionID != "" || opts.WorkspacePath != "" {
		b.WriteString("\n")
	}
	for _, it := range items {
		var c exportContent
		_ = json.Unmarshal(it.Content, &c)
		if hiddenInExport(it, c) {
			continue
		}
		switch it.Type {
		case conversation.UserMessage:
			head := "## User"
			if c.Steered {
				head = "## User (sent while the agent was working)"
			}
			fmt.Fprintf(&b, "%s\n\n%s\n\n", head, c.Text)
		case conversation.AssistantMessage:
			fmt.Fprintf(&b, "## Assistant\n\n%s\n\n", c.Text)
		case conversation.ToolCall:
			if opts.OmitTools {
				continue
			}
			fmt.Fprintf(&b, "### Tool call: %s\n\n%s\n\n", toolnames.Current(c.Name), fence("json", compactJSON(c.Arguments)))
		case conversation.ToolResult:
			if opts.OmitTools {
				continue
			}
			head := "### Tool result"
			if c.IsError {
				head = "### Tool error"
			}
			fmt.Fprintf(&b, "%s\n\n%s\n\n", head, fence("", clip(OutputText(c.Output), limit)))
		case ItemCompaction:
			fmt.Fprintf(&b, "## Conversation compacted\n\n%s\n\n", c.Summary)
		case itemLocalCommand:
			fmt.Fprintf(&b, "## Command\n\n%s\n\n", fence("", c.localCommandLine()))
			if out := c.localCommandOutput(); out != "" {
				fmt.Fprintf(&b, "%s\n\n", fence("", out))
			}
		default:
			if c.Command != "" {
				fmt.Fprintf(&b, "## Shell command\n\n%s\n\n", fence("sh", c.Command))
				if out := OutputText(c.Output); out != "" {
					fmt.Fprintf(&b, "%s\n\n", fence("", clip(out, limit)))
				}
			} else if c.Text != "" {
				fmt.Fprintf(&b, "## %s\n\n%s\n\n", it.Type, c.Text)
			}
		}
	}
	return b.String()
}

func exportText(items []conversation.Item, opts ExportOptions) string {
	limit := opts.MaxToolOutput
	if limit <= 0 {
		limit = maxToolResultChars
	}
	var b strings.Builder
	if opts.Title != "" {
		fmt.Fprintf(&b, "%s\n%s\n\n", opts.Title, strings.Repeat("=", len([]rune(opts.Title))))
	}
	for _, it := range items {
		var c exportContent
		_ = json.Unmarshal(it.Content, &c)
		if hiddenInExport(it, c) {
			continue
		}
		switch it.Type {
		case conversation.UserMessage:
			fmt.Fprintf(&b, "> %s\n\n", indentAfterFirst(c.Text, "  "))
		case conversation.AssistantMessage:
			fmt.Fprintf(&b, "%s\n\n", c.Text)
		case conversation.ToolCall:
			if opts.OmitTools {
				continue
			}
			fmt.Fprintf(&b, "* %s(%s)\n", toolnames.Current(c.Name), clip(compactJSON(c.Arguments), 400))
		case conversation.ToolResult:
			if opts.OmitTools {
				continue
			}
			mark := "  | "
			if c.IsError {
				mark = "  ! "
			}
			out := strings.TrimRight(clip(OutputText(c.Output), limit), "\n")
			if out == "" {
				out = "(no output)"
			}
			fmt.Fprintf(&b, "%s%s\n\n", mark, strings.ReplaceAll(out, "\n", "\n"+mark))
		case ItemCompaction:
			fmt.Fprintf(&b, "--- conversation compacted ---\n%s\n\n", c.Summary)
		case itemLocalCommand:
			// As the transcript shows it: "> /export notes", then the
			// output under "⎿".
			fmt.Fprintf(&b, "> %s\n", c.localCommandLine())
			if out := strings.TrimRight(c.localCommandOutput(), "\n"); out != "" {
				fmt.Fprintf(&b, "  ⎿  %s\n", strings.ReplaceAll(out, "\n", "\n     "))
			}
			b.WriteString("\n")
		default:
			if c.Command != "" {
				fmt.Fprintf(&b, "! %s\n", c.Command)
				if out := strings.TrimRight(clip(OutputText(c.Output), limit), "\n"); out != "" {
					fmt.Fprintf(&b, "  | %s\n", strings.ReplaceAll(out, "\n", "\n  | "))
				}
				b.WriteString("\n")
			} else if c.Text != "" {
				fmt.Fprintf(&b, "[%s] %s\n\n", it.Type, c.Text)
			}
		}
	}
	return b.String()
}

// fence wraps s in a code fence longer than any backtick run inside it.
func fence(lang, s string) string {
	run, longest := 0, 0
	for _, r := range s {
		if r == '`' {
			run++
			if run > longest {
				longest = run
			}
		} else {
			run = 0
		}
	}
	n := 3
	if longest >= n {
		n = longest + 1
	}
	f := strings.Repeat("`", n)
	return f + lang + "\n" + strings.TrimRight(s, "\n") + "\n" + f
}

func compactJSON(raw json.RawMessage) string {
	if len(raw) == 0 {
		return "{}"
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return string(raw)
	}
	return buf.String()
}

func indentAfterFirst(s, indent string) string {
	return strings.ReplaceAll(s, "\n", "\n"+indent)
}

// Preview shortens s to one line of at most max runes for pickers.
func Preview(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if max <= 0 {
		return s
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max == 1 {
		return "…"
	}
	return string(r[:max-1]) + "…"
}
