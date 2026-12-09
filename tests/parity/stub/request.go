package stub

import (
	"encoding/json"
	"strings"
)

// Request is the part of a Messages API request the script reads.
type Request struct {
	Model    string            `json:"model"`
	Stream   bool              `json:"stream"`
	System   json.RawMessage   `json:"system"`
	Tools    []json.RawMessage `json:"tools"`
	Messages []Message         `json:"messages"`
}

// Message is one request message.
type Message struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

// Text returns the text of a message: its text blocks and the text of
// its tool results, joined by newlines.
func (m Message) Text() string {
	return contentText(m.Content)
}

func contentText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []struct {
		Type    string          `json:"type"`
		Text    string          `json:"text"`
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var parts []string
	for _, b := range blocks {
		switch b.Type {
		case "text":
			parts = append(parts, b.Text)
		case "tool_result":
			parts = append(parts, contentText(b.Content))
		}
	}
	return strings.Join(parts, "\n")
}

// SystemText returns the text of the system prompt.
func (r *Request) SystemText() string { return contentText(r.System) }

// FirstUser is the text of the first user message.
func (r *Request) FirstUser() string {
	for _, m := range r.Messages {
		if m.Role == "user" {
			return m.Text()
		}
	}
	return ""
}

// LastUser is the text of the last user message.
func (r *Request) LastUser() string {
	for i := len(r.Messages) - 1; i >= 0; i-- {
		if r.Messages[i].Role == "user" {
			return r.Messages[i].Text()
		}
	}
	return ""
}

// Step is the number of assistant messages in the request.
func (r *Request) Step() int {
	n := 0
	for _, m := range r.Messages {
		if m.Role == "assistant" {
			n++
		}
	}
	return n
}

func (m Match) accepts(r *Request) bool {
	if m.Prompt != "" && !strings.Contains(r.FirstUser(), m.Prompt) {
		return false
	}
	if m.Last != "" && !strings.Contains(r.LastUser(), m.Last) {
		return false
	}
	if m.NotLast != "" && strings.Contains(r.LastUser(), m.NotLast) {
		return false
	}
	if m.Step != nil && *m.Step >= 0 && r.Step() != *m.Step {
		return false
	}
	if m.Tools != nil && *m.Tools != (len(r.Tools) > 0) {
		return false
	}
	if m.Model != "" && !strings.Contains(r.Model, m.Model) {
		return false
	}
	if m.System != "" && !strings.Contains(r.SystemText(), m.System) {
		return false
	}
	if m.Stream != nil && *m.Stream != r.Stream {
		return false
	}
	return true
}
