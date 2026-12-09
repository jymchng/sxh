package plugineval

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// ToolCall is one tool call of a run.
type ToolCall struct {
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

// Trace is what a run did, read from the print-mode child's stream-json
// output.
type Trace struct {
	Calls       []ToolCall
	LastMessage string
	// Text is the transcript as text: assistant text, tool calls and
	// tool results, one per line.
	Text    string
	CostUSD float64
	Turns   int
	IsError bool
	Error   string
	// Result: the child printed its result message.
	Result bool
}

// ParseTrace reads stream-json lines (Claude Code's print-mode format:
// system, assistant, user and result messages).
func ParseTrace(b []byte) Trace {
	var t Trace
	var text strings.Builder
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	for sc.Scan() {
		var m struct {
			Type    string `json:"type"`
			Subtype string `json:"subtype"`
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
			Result   string   `json:"result"`
			Cost     float64  `json:"total_cost_usd"`
			Turns    int      `json:"num_turns"`
			IsError  bool     `json:"is_error"`
			Errors   []string `json:"errors"`
			ToolName string   `json:"tool_name"`
		}
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		switch m.Type {
		case "assistant", "user":
			var blocks []struct {
				Type    string          `json:"type"`
				Text    string          `json:"text"`
				Name    string          `json:"name"`
				Input   json.RawMessage `json:"input"`
				Content json.RawMessage `json:"content"`
				IsError bool            `json:"is_error"`
			}
			if json.Unmarshal(m.Message.Content, &blocks) != nil {
				var s string
				if json.Unmarshal(m.Message.Content, &s) == nil && m.Type == "assistant" {
					t.LastMessage = s
					fmt.Fprintf(&text, "assistant: %s\n", s)
				}
				continue
			}
			for _, bl := range blocks {
				switch bl.Type {
				case "text":
					if m.Type == "assistant" {
						t.LastMessage = bl.Text
						fmt.Fprintf(&text, "assistant: %s\n", bl.Text)
					}
				case "tool_use":
					in := bl.Input
					if len(in) == 0 {
						in = json.RawMessage("{}")
					}
					t.Calls = append(t.Calls, ToolCall{Name: bl.Name, Input: compact(in)})
					fmt.Fprintf(&text, "tool_use %s %s\n", bl.Name, compact(in))
				case "tool_result":
					fmt.Fprintf(&text, "tool_result%s %s\n", map[bool]string{true: " (error)"}[bl.IsError], resultText(bl.Content))
				}
			}
		case "result":
			t.Result = true
			t.CostUSD, t.Turns, t.IsError = m.Cost, m.Turns, m.IsError
			if m.Result != "" {
				t.LastMessage = m.Result
			}
			if m.IsError {
				t.Error = m.Result
				if len(m.Errors) > 0 {
					t.Error = strings.Join(m.Errors, "; ")
				}
				if t.Error == "" {
					t.Error = m.Subtype
				}
			}
		}
	}
	t.Text = text.String()
	return t
}

func compact(b json.RawMessage) json.RawMessage {
	var buf bytes.Buffer
	if json.Compact(&buf, b) != nil {
		return b
	}
	return buf.Bytes()
}

// resultText flattens a tool_result's content.
func resultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) == nil {
		var out []string
		for _, p := range parts {
			if p.Text != "" {
				out = append(out, p.Text)
			}
		}
		return strings.Join(out, "\n")
	}
	return string(raw)
}
