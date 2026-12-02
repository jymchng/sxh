// Package anthropic adapts Anthropic Messages API endpoints to the
// provider-neutral interface: streaming SSE, tool use blocks, usage and
// normalised errors, with no Anthropic-specific types leaking outward.
package anthropic

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/providers"
)

// Options configures one adapter instance.
type Options struct {
	Name    string
	BaseURL string // e.g. https://api.anthropic.com
	APIKey  string
	Version string // anthropic-version header (defaults to 2023-06-01)
	Model   string
	Timeout time.Duration
	Client  *http.Client
}

// Adapter is the Anthropic provider.
type Adapter struct {
	name    string
	baseURL string
	apiKey  string
	version string
	model   string
	client  *http.Client
}

// New builds an adapter.
func New(opts Options) *Adapter {
	name := opts.Name
	if name == "" {
		name = "anthropic"
	}
	base := strings.TrimSuffix(opts.BaseURL, "/")
	if base == "" {
		base = "https://api.anthropic.com"
	}
	version := opts.Version
	if version == "" {
		version = "2023-06-01"
	}
	client := opts.Client
	if client == nil {
		client = &http.Client{}
	}
	if opts.Timeout > 0 {
		client = &http.Client{Timeout: opts.Timeout}
	}
	return &Adapter{name: name, baseURL: base, apiKey: opts.APIKey, version: version, model: opts.Model, client: client}
}

// Name implements providers.Provider.
func (a *Adapter) Name() string { return a.name }

// Models implements providers.Provider.
func (a *Adapter) Models() []string { return []string{a.model} }

type block struct {
	Type string `json:"type"`

	// text block
	Text string `json:"text,omitempty"`

	// tool_use block
	ID    string          `json:"id,omitempty"`
	Name  string          `json:"name,omitempty"`
	Input json.RawMessage `json:"input,omitempty"`

	// tool_result block
	ToolUseID string `json:"tool_use_id,omitempty"`
	Content   string `json:"content,omitempty"`
	IsError   bool   `json:"is_error,omitempty"`
}

type anthropicMessage struct {
	Role    string  `json:"role"`
	Content []block `json:"content"`
}

type anthropicTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"input_schema"`
}

type anthropicRequest struct {
	Model       string             `json:"model"`
	System      string             `json:"system,omitempty"`
	Messages    []anthropicMessage `json:"messages"`
	Tools       []anthropicTool    `json:"tools,omitempty"`
	MaxTokens   int                `json:"max_tokens"`
	Temperature float64            `json:"temperature,omitempty"`
	Stream      bool               `json:"stream"`
}

// CreateResponse implements providers.Provider.
func (a *Adapter) CreateResponse(ctx context.Context, req providers.Request) (providers.Stream, error) {
	model := req.Model
	if model == "" {
		model = a.model
	}
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 4096
	}
	// TODO(models workstream): map req.Effort onto extended-thinking
	// budgets (thinking:{type:"enabled",budget_tokens}) for models that
	// support it; that also requires replaying signed thinking blocks with
	// tool results. Phase 0 sends no effort knob.
	body := anthropicRequest{
		Model: model, System: req.System, MaxTokens: maxTokens,
		Temperature: req.Temperature, Stream: true,
	}
	for _, m := range req.Messages {
		am := anthropicMessage{Role: string(m.Role)}
		if am.Role == "system" {
			continue // system handled at request level
		}
		for _, b := range m.Blocks {
			switch tb := b.(type) {
			case providers.TextBlock:
				am.Content = append(am.Content, block{Type: "text", Text: tb.Text})
			case providers.ToolUseBlock:
				input := tb.Input
				if input == nil {
					input = json.RawMessage("{}")
				}
				am.Content = append(am.Content, block{Type: "tool_use", ID: tb.CallID, Name: tb.Name, Input: input})
			case providers.ToolResultBlock:
				am.Role = "user" // tool results travel in user turns for Anthropic
				am.Content = append(am.Content, block{Type: "tool_result", ToolUseID: tb.CallID, Content: tb.Content, IsError: tb.IsError})
			}
		}
		if len(am.Content) > 0 {
			body.Messages = append(body.Messages, am)
		}
	}
	for _, t := range req.Tools {
		schema := t.InputSchema
		if schema == nil {
			schema = json.RawMessage(`{"type":"object"}`)
		}
		body.Tools = append(body.Tools, anthropicTool{Name: t.Name, Description: t.Description, InputSchema: schema})
	}

	payload, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("anthropic: encode request: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, a.baseURL+"/v1/messages", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("anthropic-version", a.version)
	if a.apiKey != "" {
		httpReq.Header.Set("x-api-key", a.apiKey)
	}
	resp, err := a.client.Do(httpReq)
	if err != nil {
		return nil, providers.Classify(a.name, 0, err)
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		pe := providers.Classify(a.name, resp.StatusCode, nil)
		pe.Msg = providers.Sanitize(string(b), 512)
		return nil, pe
	}
	return newResponseStream(a.name, resp.Body), nil
}

type streamState struct {
	text     strings.Builder
	inputs   map[int]*strings.Builder
	toolMeta map[int]struct {
		id   string
		name string
	}
	usage      providers.Usage
	usageSeen  bool // any usage object was reported
	stopReason string
	blocks     []providers.ContentBlock
	done       bool
}

// wireUsage is Anthropic's usage object (message_start carries the
// initial figures; message_delta carries cumulative updates, at least
// output_tokens).
type wireUsage struct {
	InputTokens              int64 `json:"input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
}

// merge applies non-zero figures of a cumulative usage report. Anthropic
// input_tokens already excludes cache reads and writes, which matches the
// neutral semantics.
func (s *streamState) merge(u *wireUsage) {
	if u == nil {
		return
	}
	s.usageSeen = true
	if u.InputTokens > 0 {
		s.usage.InputTokens = u.InputTokens
	}
	if u.OutputTokens > 0 {
		s.usage.OutputTokens = u.OutputTokens
	}
	if u.CacheReadInputTokens > 0 {
		s.usage.CacheReadTokens = u.CacheReadInputTokens
	}
	if u.CacheCreationInputTokens > 0 {
		s.usage.CacheWriteTokens = u.CacheCreationInputTokens
	}
}

// stopReason maps Anthropic stop_reason values onto the neutral Stop*
// constants; unknown values (e.g. pause_turn) pass through unchanged.
func stopReason(r string) string {
	switch r {
	case "end_turn":
		return providers.StopEndTurn
	case "tool_use":
		return providers.StopToolUse
	case "max_tokens":
		return providers.StopMaxTokens
	case "stop_sequence":
		return providers.StopSequence
	case "refusal":
		return providers.StopRefusal
	default:
		return r
	}
}

type sseData struct {
	Type  string `json:"type"`
	Index *int   `json:"index"`
	// message_start
	Message struct {
		Usage *wireUsage `json:"usage"`
	} `json:"message"`
	// content_block_start
	ContentBlock *struct {
		Type string `json:"type"`
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"content_block"`
	// content_block_delta (text_delta, input_json_delta, thinking_delta,
	// signature_delta) and message_delta (stop_reason)
	Delta struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		PartialJSON string `json:"partial_json"`
		Thinking    string `json:"thinking"`
		StopReason  string `json:"stop_reason"`
	} `json:"delta"`
	// message_delta
	UsageOut *wireUsage `json:"usage"`
}

// responseStream consumes Anthropic SSE.
type responseStream struct {
	name   string
	sse    *providers.SSE
	closer io.Closer
	st     streamState

	pending []providers.StreamEvent
	err     error
}

func newResponseStream(name string, body io.ReadCloser) *responseStream {
	return &responseStream{
		name:   name,
		sse:    providers.NewSSE(body),
		closer: body,
		st: streamState{
			inputs: map[int]*strings.Builder{},
			toolMeta: map[int]struct {
				id   string
				name string
			}{},
		},
	}
}

// Next implements providers.Stream.
func (s *responseStream) Next(ctx context.Context) (providers.StreamEvent, error) {
	for {
		if len(s.pending) > 0 {
			ev := s.pending[0]
			s.pending = s.pending[1:]
			if ev.Kind == providers.EventError {
				return ev, ev.Err
			}
			return ev, nil
		}
		if s.err != nil {
			err := s.err
			s.err = nil
			return providers.StreamEvent{Kind: providers.EventError, Err: err}, err
		}
		if s.st.done {
			return providers.StreamEvent{}, providers.ErrStreamClosed
		}
		if err := ctx.Err(); err != nil {
			return providers.StreamEvent{}, err
		}
		ev, err := s.sse.Next()
		if err == io.EOF {
			s.finish()
			continue
		}
		if err != nil {
			s.err = providers.Classify(s.name, 0, err)
			continue
		}
		if ev.Event == "error" {
			s.err = providers.Classify(s.name, 0, fmt.Errorf("stream error: %s", providers.Sanitize(ev.Data, 512)))
			continue
		}
		var d sseData
		if err := json.Unmarshal([]byte(ev.Data), &d); err != nil {
			s.err = providers.Classify(s.name, 0, fmt.Errorf("bad event: %w", err))
			continue
		}
		switch ev.Event {
		case "message_start":
			s.st.merge(d.Message.Usage)
		case "content_block_start":
			// thinking and redacted_thinking blocks carry no answer content;
			// thinking text arrives as thinking_delta below.
			if d.ContentBlock != nil && d.ContentBlock.Type == "tool_use" && d.Index != nil {
				idx := *d.Index
				s.st.toolMeta[idx] = struct {
					id   string
					name string
				}{d.ContentBlock.ID, d.ContentBlock.Name}
				s.st.inputs[idx] = &strings.Builder{}
			}
		case "content_block_delta":
			switch d.Delta.Type {
			case "text_delta":
				if d.Delta.Text != "" {
					s.st.text.WriteString(d.Delta.Text)
					s.pending = append(s.pending, providers.StreamEvent{Kind: providers.EventDelta, Delta: d.Delta.Text})
				}
			case "input_json_delta":
				if d.Index != nil {
					if b, ok := s.st.inputs[*d.Index]; ok {
						b.WriteString(d.Delta.PartialJSON)
					}
				}
			case "thinking_delta":
				if d.Delta.Thinking != "" {
					s.pending = append(s.pending, providers.StreamEvent{Kind: providers.EventReasoningDelta, Delta: d.Delta.Thinking})
				}
			case "signature_delta":
				// Thinking signatures only matter when thinking blocks are
				// replayed to the API, which Phase 0 does not do.
			}
		case "message_delta":
			if d.Delta.StopReason != "" {
				s.st.stopReason = d.Delta.StopReason
			}
			s.st.merge(d.UsageOut)
		case "message_stop":
			s.finish()
		}
	}
}

func (s *responseStream) finish() {
	if s.st.done {
		return
	}
	s.st.done = true
	if txt := s.st.text.String(); txt != "" {
		s.st.blocks = append(s.st.blocks, providers.TextBlock{Text: txt})
	}
	maxIdx := -1
	for i := range s.st.toolMeta {
		if i > maxIdx {
			maxIdx = i
		}
	}
	for i := 0; i <= maxIdx; i++ {
		meta, ok := s.st.toolMeta[i]
		if !ok {
			continue
		}
		raw := "{}"
		if b := s.st.inputs[i]; b != nil && b.Len() > 0 {
			if json.Valid([]byte(b.String())) {
				raw = b.String()
			}
		}
		s.st.blocks = append(s.st.blocks, providers.ToolUseBlock{CallID: meta.id, Name: meta.name, Input: json.RawMessage(raw)})
	}
	var usage *providers.Usage
	if s.st.usageSeen {
		u := s.st.usage
		usage = &u
	}
	s.pending = append(s.pending, providers.StreamEvent{
		Kind: providers.EventMessageComplete,
		Message: &providers.Message{
			Role: providers.RoleAssistant, Blocks: s.st.blocks,
			StopReason: stopReason(s.st.stopReason),
		},
		Usage: usage,
	})
}

// Close implements providers.Stream.
func (s *responseStream) Close() error { return s.closer.Close() }
