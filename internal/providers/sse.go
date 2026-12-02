package providers

import (
	"bufio"
	"fmt"
	"io"
	"strings"
)

// SSEEvent is one server-sent event.
type SSEEvent struct {
	Event string // event name ("" when absent)
	Data  string // data payload (all data lines joined with \n)
}

// SSE scans a server-sent-event stream line by line per the SSE wire
// format: fields of the form "name: value", blank line terminates an
// event. It is shared by the OpenAI and Anthropic adapters.
type SSE struct {
	scanner *bufio.Scanner
	pending SSEEvent
	hasData bool
}

// NewSSE wraps r.
func NewSSE(r io.Reader) *SSE {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	return &SSE{scanner: sc}
}

// Next returns the next complete event or io.EOF at stream end.
func (s *SSE) Next() (SSEEvent, error) {
	for s.scanner.Scan() {
		line := s.scanner.Text()
		switch {
		case line == "":
			if s.hasData || s.pending.Event != "" {
				ev := s.pending
				s.pending = SSEEvent{}
				s.hasData = false
				return ev, nil
			}
		case strings.HasPrefix(line, ":"):
			// comment/heartbeat
		case strings.HasPrefix(line, "event:"):
			s.pending.Event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			data := strings.TrimPrefix(line, "data:")
			data = strings.TrimPrefix(data, " ")
			if s.hasData {
				s.pending.Data += "\n" + data
			} else {
				s.pending.Data = data
				s.hasData = true
			}
		default:
			// Unknown fields are ignored per the SSE spec.
		}
	}
	if err := s.scanner.Err(); err != nil {
		return SSEEvent{}, fmt.Errorf("providers: sse read: %w", err)
	}
	if s.hasData || s.pending.Event != "" {
		ev := s.pending
		s.pending = SSEEvent{}
		s.hasData = false
		return ev, nil
	}
	return SSEEvent{}, io.EOF
}
