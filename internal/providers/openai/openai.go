package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/providers"
)

// Options configures one adapter instance.
type Options struct {
	Name    string // registry name (defaults to "openai")
	BaseURL string // e.g. https://api.openai.com/v1
	APIKey  string // bearer token
	// Key, when set, supplies the bearer token instead of APIKey (a
	// provider's apiKeyHelper).
	Key   providers.KeyFunc
	Model string // default model when Request.Model is empty
	// Timeout bounds the wait for the response headers of one attempt
	// (Claude Code's API_TIMEOUT_MS); 0 = no limit. IdleTimeout aborts a
	// response stream silent for that long; 0 = never.
	Timeout     time.Duration
	IdleTimeout time.Duration
	// Client sends the requests (netx.Client(0), the shared outbound
	// transport, when nil).
	Client *http.Client
	// Header holds custom request headers (config headers, header_env,
	// custom_headers_env). An Authorization header replaces the bearer key.
	Header http.Header
	// EffortMap overrides the reasoning_effort value sent for an effort
	// level (e.g. {"xhigh": "high"} for endpoints that reject xhigh). A
	// level mapped to "" sends no reasoning_effort.
	EffortMap map[string]string
	// FromEnv re-resolves the base URL, key, headers and timeouts for
	// a request whose context carries a session environment
	// (providers.HTTPOptions.FromEnv; nil = never).
	FromEnv func(netx.Lookup) (providers.EnvConfig, error)
}

// Adapter is the OpenAI-compatible provider.
type Adapter struct {
	name    string
	baseURL string
	apiKey  string
	key     providers.KeyFunc
	model   string
	http    providers.HTTPOptions
	effort  map[string]string
	header  http.Header
}

// New builds an adapter.
func New(opts Options) *Adapter {
	name := opts.Name
	if name == "" {
		name = "openai"
	}
	base := strings.TrimSuffix(opts.BaseURL, "/")
	if base == "" {
		base = "https://api.openai.com/v1"
	}
	hc := providers.HTTPOptions{Client: opts.Client, HeaderTimeout: opts.Timeout, IdleTimeout: opts.IdleTimeout, FromEnv: opts.FromEnv}
	return &Adapter{name: name, baseURL: base, apiKey: opts.APIKey, key: opts.Key, model: opts.Model, http: hc, effort: opts.EffortMap, header: opts.Header.Clone()}
}

// Name implements providers.Provider.
func (a *Adapter) Name() string { return a.name }

// Models implements providers.Provider.
func (a *Adapter) Models() []string { return []string{a.model} }

type chatMessage struct {
	Role       string         `json:"role"`
	Content    any            `json:"content,omitempty"`
	ToolCalls  []openToolCall `json:"tool_calls,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
}

// mediaParts maps the images and documents of a tool result onto chat
// content parts (image_url and file data URLs), introduced by a text part
// naming the call.
func mediaParts(tr providers.ToolResultBlock) []any {
	out := []any{map[string]any{"type": "text", "text": "Content of the tool result " + tr.CallID + ":"}}
	n := 0
	for _, p := range tr.Parts {
		url := "data:" + p.MediaType + ";base64," + p.Data
		switch p.Type {
		case "image":
			out = append(out, map[string]any{"type": "image_url", "image_url": map[string]any{"url": url}})
		case "document":
			n++
			out = append(out, map[string]any{"type": "file", "file": map[string]any{
				"filename": fmt.Sprintf("document-%d.pdf", n), "file_data": url,
			}})
		}
	}
	return out
}

type openToolCall struct {
	Index    int    `json:"index,omitempty"`
	ID       string `json:"id,omitempty"`
	Type     string `json:"type,omitempty"`
	Function struct {
		Name      string `json:"name,omitempty"`
		Arguments string `json:"arguments,omitempty"`
	} `json:"function"`
}

type chatRequest struct {
	Model         string        `json:"model"`
	Messages      []chatMessage `json:"messages"`
	Tools         []openTool    `json:"tools,omitempty"`
	Stream        bool          `json:"stream"`
	StreamOptions *struct {
		IncludeUsage bool `json:"include_usage"`
	} `json:"stream_options,omitempty"`
	MaxTokens   int     `json:"max_tokens,omitempty"`
	Temperature float64 `json:"temperature,omitempty"`
	// ReasoningEffort is sent only when the session sets an effort.
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
}

// reasoningEffort maps the neutral effort onto OpenAI's reasoning_effort:
// low, medium, high and xhigh pass through and "max" (no OpenAI
// equivalent) becomes "xhigh". Options.EffortMap overrides per level.
// Validation happens upstream; unknown values pass through.
func (a *Adapter) reasoningEffort(effort string) string {
	e := strings.ToLower(strings.TrimSpace(effort))
	if e == "" {
		return ""
	}
	if v, ok := a.effort[e]; ok {
		return v
	}
	if e == providers.EffortMax {
		return providers.EffortXHigh
	}
	return e
}

// stopReason maps an OpenAI finish_reason onto the neutral Stop*
// constants; unknown values pass through unchanged, empty stays empty.
func stopReason(finish string) string {
	switch finish {
	case "stop":
		return providers.StopEndTurn
	case "tool_calls", "function_call":
		return providers.StopToolUse
	case "length":
		return providers.StopMaxTokens
	case "content_filter":
		return providers.StopRefusal
	default:
		return finish
	}
}

type openTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Parameters  json.RawMessage `json:"parameters"`
	} `json:"function"`
}

// CreateResponse implements providers.Provider.
func (a *Adapter) CreateResponse(ctx context.Context, req providers.Request) (providers.Stream, error) {
	model := req.Model
	if model == "" {
		model = a.model
	}
	body := chatRequest{
		Model:           model,
		Stream:          true,
		MaxTokens:       req.MaxTokens,
		Temperature:     req.Temperature,
		ReasoningEffort: a.reasoningEffort(req.Effort),
	}
	if req.Thinking == providers.ThinkingDisabled {
		body.ReasoningEffort = "" // alwaysThinkingEnabled: false
	}
	body.StreamOptions = &struct {
		IncludeUsage bool `json:"include_usage"`
	}{IncludeUsage: true}
	if req.System != "" {
		body.Messages = append(body.Messages, chatMessage{Role: "system", Content: req.System})
	}
	toolNames := providers.ToolNames(req.Messages)
	// Mid-conversation system messages go as system reminders in the
	// user messages, as Claude Code gives them to a model that does not
	// take system messages inside the conversation: OpenAI-compatible
	// servers differ (many chat templates refuse a system message after
	// the first), and the reminder keeps the request prefix stable.
	for _, m := range providers.SystemAsReminders(req.Messages) {
		switch m.Role {
		case providers.RoleUser, providers.RoleSystem:
			body.Messages = append(body.Messages, chatMessage{Role: string(m.Role), Content: m.Text()})
		case providers.RoleAssistant:
			cm := chatMessage{Role: "assistant"}
			if txt := m.Text(); txt != "" {
				cm.Content = txt
			}
			for _, tu := range m.ToolUses() {
				cm.ToolCalls = append(cm.ToolCalls, openToolCall{ID: tu.CallID, Type: "function",
					Function: struct {
						Name      string `json:"name,omitempty"`
						Arguments string `json:"arguments,omitempty"`
					}{Name: tu.Name, Arguments: string(tu.Input)},
				})
			}
			body.Messages = append(body.Messages, cm)
		case providers.RoleTool:
			var media []any
			for _, b := range m.Blocks {
				tr, ok := b.(providers.ToolResultBlock)
				if !ok {
					continue
				}
				// Never an empty result (a tool message has no error
				// flag: the text alone says that the call failed).
				body.Messages = append(body.Messages, chatMessage{
					Role: "tool", ToolCallID: tr.CallID, Content: tr.ModelText(toolNames[tr.CallID]),
				})
				if tr.HasMedia() {
					media = append(media, mediaParts(tr)...)
				}
			}
			if len(media) > 0 {
				// A tool message holds text only: the images and
				// documents of the results follow in one user message,
				// after every result of the response.
				body.Messages = append(body.Messages, chatMessage{Role: "user", Content: media})
			}
		}
	}
	for _, t := range req.Tools {
		var ot openTool
		ot.Type = "function"
		ot.Function.Name = t.Name
		ot.Function.Description = t.Description
		ot.Function.Parameters = t.InputSchema
		body.Tools = append(body.Tools, ot)
	}

	payload, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("openai: encode request: %w", err)
	}
	hopts, envCfg, err := a.http.ForContext(ctx)
	if err != nil {
		return nil, providers.Classify(a.name, 0, err)
	}
	baseURL, apiKey, header := a.baseURL, a.apiKey, a.header
	if envCfg != nil {
		if envCfg.BaseURL != "" {
			baseURL = strings.TrimSuffix(envCfg.BaseURL, "/")
		}
		apiKey, header = envCfg.APIKey, envCfg.Header
	}
	resp, err := providers.SendWithKey(ctx, hopts, a.key, apiKey, func(apiKey string) (*http.Request, error) {
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/chat/completions", bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		if apiKey != "" {
			httpReq.Header.Set("Authorization", "Bearer "+apiKey)
		}
		providers.ApplyHeaders(httpReq, header, "Authorization", "Authorization")
		return httpReq, nil
	})
	if err != nil {
		return nil, providers.Classify(a.name, 0, err)
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return nil, providers.ClassifyResponse(a.name, resp, b)
	}
	return newResponseStream(a.name, resp.Body), nil
}

// responseStream consumes the SSE wire format.
type responseStream struct {
	name   string
	sse    *providers.SSE
	closer io.Closer

	text         strings.Builder
	calls        map[int]*openToolCall
	started      map[int]bool // EventToolUseStart emitted per call index
	usage        *providers.Usage
	finishReason string // last non-empty finish_reason (raw)
	done         bool
	pending      []providers.StreamEvent
	err          error
}

func newResponseStream(name string, body io.ReadCloser) *responseStream {
	return &responseStream{
		name:    name,
		sse:     providers.NewSSE(body),
		closer:  body,
		calls:   map[int]*openToolCall{},
		started: map[int]bool{},
	}
}

type chunk struct {
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
			// ReasoningContent is DeepSeek/vLLM-style reasoning text;
			// Reasoning is the OpenRouter-style field. Servers send one.
			ReasoningContent string         `json:"reasoning_content"`
			Reasoning        string         `json:"reasoning"`
			ToolCalls        []openToolCall `json:"tool_calls"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *chunkUsage `json:"usage"`
}

type chunkUsage struct {
	PromptTokens        int64 `json:"prompt_tokens"`
	CompletionTokens    int64 `json:"completion_tokens"`
	PromptTokensDetails *struct {
		CachedTokens int64 `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
	// DeepSeek-style cache accounting (used when prompt_tokens_details
	// is absent).
	PromptCacheHitTokens int64 `json:"prompt_cache_hit_tokens"`
}

// neutral converts wire usage to the neutral form: prompt_tokens includes
// cached tokens on the wire, InputTokens excludes them.
func (u *chunkUsage) neutral() *providers.Usage {
	cached := u.PromptCacheHitTokens
	if u.PromptTokensDetails != nil {
		cached = u.PromptTokensDetails.CachedTokens
	}
	if cached < 0 {
		cached = 0
	}
	if cached > u.PromptTokens {
		cached = u.PromptTokens
	}
	return &providers.Usage{
		InputTokens:     u.PromptTokens - cached,
		OutputTokens:    u.CompletionTokens,
		CacheReadTokens: cached,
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
		if s.done {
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
		if strings.TrimSpace(ev.Data) == "[DONE]" {
			s.finish()
			continue
		}
		if ev.Event == "error" {
			s.err = providers.Classify(s.name, 0, fmt.Errorf("stream error: %s", providers.Sanitize(ev.Data, 512)))
			continue
		}
		var c chunk
		if err := json.Unmarshal([]byte(ev.Data), &c); err != nil {
			s.err = providers.Classify(s.name, 0, fmt.Errorf("bad chunk: %w", err))
			continue
		}
		if c.Usage != nil {
			s.usage = c.Usage.neutral()
		}
		for _, ch := range c.Choices {
			if ch.FinishReason != "" {
				s.finishReason = ch.FinishReason
			}
			reasoning := ch.Delta.ReasoningContent
			if reasoning == "" {
				reasoning = ch.Delta.Reasoning
			}
			if reasoning != "" {
				s.pending = append(s.pending, providers.StreamEvent{Kind: providers.EventReasoningDelta, Delta: reasoning})
			}
			if ch.Delta.Content != "" {
				s.text.WriteString(ch.Delta.Content)
				s.pending = append(s.pending, providers.StreamEvent{Kind: providers.EventDelta, Delta: ch.Delta.Content})
			}
			for _, tc := range ch.Delta.ToolCalls {
				slot := s.calls[tc.Index]
				if slot == nil {
					slot = &openToolCall{Index: tc.Index}
					s.calls[tc.Index] = slot
				}
				if tc.ID != "" {
					slot.ID = tc.ID
				}
				if tc.Function.Name != "" {
					slot.Function.Name = tc.Function.Name
				}
				if !s.started[tc.Index] && slot.ID != "" && slot.Function.Name != "" {
					s.started[tc.Index] = true
					s.pending = append(s.pending, providers.StreamEvent{
						Kind: providers.EventToolUseStart, CallID: slot.ID, ToolName: slot.Function.Name,
					})
				}
				slot.Function.Arguments += tc.Function.Arguments
			}
			// finish_reason does not end consumption: usage may arrive in a
			// later chunk; the stream terminates on [DONE] or EOF.

		}
	}
}

// finish assembles and queues the final message-complete event.
func (s *responseStream) finish() {
	if s.done {
		return
	}
	s.done = true
	msg := &providers.Message{Role: providers.RoleAssistant, StopReason: stopReason(s.finishReason)}
	if txt := s.text.String(); txt != "" {
		msg.Blocks = append(msg.Blocks, providers.TextBlock{Text: txt})
	}
	// Order tool calls by their wire index (indices need not start at 0
	// or be contiguous).
	idxs := make([]int, 0, len(s.calls))
	for i := range s.calls {
		idxs = append(idxs, i)
	}
	sort.Ints(idxs)
	for _, i := range idxs {
		tc := s.calls[i]
		args := tc.Function.Arguments
		if !json.Valid([]byte(args)) || args == "" {
			args = "{}"
		}
		msg.Blocks = append(msg.Blocks, providers.ToolUseBlock{
			CallID: tc.ID, Name: tc.Function.Name, Input: json.RawMessage(args),
		})
	}
	s.pending = append(s.pending, providers.StreamEvent{Kind: providers.EventMessageComplete, Message: msg, Usage: s.usage})
}

// Close implements providers.Stream.
func (s *responseStream) Close() error {
	return s.closer.Close()
}
