package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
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
	// CacheControl decides which models get Claude Code's cache_control
	// breakpoints (providers.<name>.cacheControl; the zero value is
	// "auto": the Claude models).
	CacheControl providers.CacheControlPolicy
	// PromptCacheKey is providers.<name>.promptCacheKey: nil for "auto"
	// (the endpoints providers.AcceptsPromptCacheKey knows), else forced.
	// PromptCacheRetention is sent with the key when set.
	PromptCacheKey       *bool
	PromptCacheRetention string
	// MaxTokensField is the request field of the output limit:
	// "max_tokens", "max_completion_tokens" or "" / "auto"
	// (maxTokensField: max_completion_tokens for OpenAI's reasoning
	// models on api.openai.com and Azure, max_tokens elsewhere).
	MaxTokensField string
	// HeaderHelper supplies headers added to every request (a provider's
	// customHeadersHelper; providers.HTTPOptions.HeaderHelper).
	HeaderHelper func(ctx context.Context, refresh bool) (http.Header, error)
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

	cacheControl   providers.CacheControlPolicy
	promptCacheKey *bool
	retention      string

	// tokensField is Options.MaxTokensField; fieldFor remembers, per
	// model, the field the endpoint accepted after it refused the other.
	tokensField string
	fieldFor    sync.Map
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
	hc := providers.HTTPOptions{Client: opts.Client, HeaderTimeout: opts.Timeout, IdleTimeout: opts.IdleTimeout, FromEnv: opts.FromEnv, HeaderHelper: opts.HeaderHelper}
	return &Adapter{name: name, baseURL: base, apiKey: opts.APIKey, key: opts.Key, model: opts.Model, http: hc, effort: opts.EffortMap, header: opts.Header.Clone(),
		cacheControl: opts.CacheControl, promptCacheKey: opts.PromptCacheKey, retention: opts.PromptCacheRetention,
		tokensField: opts.MaxTokensField}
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
	// CacheControl is a breakpoint on the tool call (LiteLLM puts it on
	// the Anthropic tool_use block; cache.go).
	CacheControl *cacheControl `json:"cache_control,omitempty"`
}

type chatRequest struct {
	Model         string        `json:"model"`
	Messages      []chatMessage `json:"messages"`
	Tools         []openTool    `json:"tools,omitempty"`
	Stream        bool          `json:"stream"`
	StreamOptions *struct {
		IncludeUsage bool `json:"include_usage"`
	} `json:"stream_options,omitempty"`
	MaxTokens int `json:"max_tokens,omitempty"`
	// MaxCompletionTokens replaces MaxTokens where the endpoint wants it
	// (Options.MaxTokensField).
	MaxCompletionTokens int     `json:"max_completion_tokens,omitempty"`
	Temperature         float64 `json:"temperature,omitempty"`
	// ReasoningEffort is sent only when the session sets an effort.
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
	// PromptCacheKey and PromptCacheRetention: OpenAI's prompt cache
	// routing (cache.go).
	PromptCacheKey       string `json:"prompt_cache_key,omitempty"`
	PromptCacheRetention string `json:"prompt_cache_retention,omitempty"`
	// ResponseFormat is a structured output (Request.OutputSchema).
	ResponseFormat *responseFormat `json:"response_format,omitempty"`
	// ServiceTier is "priority" in fast mode (Request.Speed).
	ServiceTier string `json:"service_tier,omitempty"`
}

type responseFormat struct {
	Type       string `json:"type"`
	JSONSchema struct {
		Name   string          `json:"name"`
		Schema json.RawMessage `json:"schema"`
		Strict bool            `json:"strict"`
	} `json:"json_schema"`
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
	ctx = providers.RequestContext(ctx, req) // the session id headers (sessionid.go)
	model := req.Model
	if model == "" {
		model = a.model
	}
	body := chatRequest{
		Model:           model,
		Stream:          true,
		Temperature:     req.Temperature,
		ReasoningEffort: a.reasoningEffort(req.Effort),
	}
	if req.Thinking == providers.ThinkingDisabled {
		body.ReasoningEffort = "" // alwaysThinkingEnabled: false
	}
	if req.Speed == providers.SpeedFast {
		body.ServiceTier = providers.OpenAIFastTier
	}
	if len(req.OutputSchema) > 0 {
		body.ResponseFormat = &responseFormat{Type: "json_schema"}
		body.ResponseFormat.JSONSchema.Name, body.ResponseFormat.JSONSchema.Schema, body.ResponseFormat.JSONSchema.Strict = "output", req.OutputSchema, true
	}
	body.StreamOptions = &struct {
		IncludeUsage bool `json:"include_usage"`
	}{IncludeUsage: true}
	markers := req.Cache.On && a.cacheControl.For(model)
	body.Messages = chatMessages(req, markers)
	for _, t := range req.Tools {
		var ot openTool
		ot.Type = "function"
		ot.Function.Name = t.Name
		ot.Function.Description = t.Description
		ot.Function.Parameters = t.InputSchema
		body.Tools = append(body.Tools, ot)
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
	if req.Cache.Key != "" && a.sendsPromptCacheKey(baseURL) {
		body.PromptCacheKey = req.Cache.Key
		body.PromptCacheRetention = a.retention
	}
	if req.MaxTokens <= 0 {
		// Every request states its output limit: the model's default
		// (providers.ModelOutputLimit), never the endpoint's own, which
		// gateways of Claude models set to 4096.
		req.MaxTokens = providers.ModelOutputLimit(model, 0).Default
	}
	if lw := providers.LoweredMaxTokens(model); lw > 0 && req.MaxTokens > lw {
		req.MaxTokens = lw
	}
	field := a.maxTokensField(baseURL, model)
	var resp *http.Response
	fieldTried, lowered := false, false
	for {
		var err error
		if resp, err = a.send(ctx, &body, req, field, baseURL, apiKey, header, markers, hopts); err != nil {
			return nil, err
		}
		if resp.StatusCode != http.StatusBadRequest {
			break
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		resp.Body.Close()
		perr := providers.ClassifyResponse(a.name, resp, b)
		if other, ok := refusedField(string(b), field); ok && !fieldTried {
			// The endpoint refused the field: the request is sent again
			// once with the other, which this model then keeps.
			fieldTried, field = true, other
			a.fieldFor.Store(model, other)
			continue
		}
		if limit, ok := providers.RefusedMaxTokens(perr); ok && !lowered && limit >= 1024 && limit < req.MaxTokens {
			// The endpoint refused the limit and stated its own (Claude
			// Code's api_max_tokens_refusal): sent again once with it,
			// which later requests for the model keep.
			lowered, req.MaxTokens = true, limit
			providers.RememberMaxTokens(model, limit)
			continue
		}
		return nil, perr
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return nil, providers.ClassifyResponse(a.name, resp, b)
	}
	providers.ObserveRateLimits(a.name, resp.Header)
	st := newResponseStream(a.name, resp.Body)
	st.requestID = providers.RequestID(resp.Header)
	return st, nil
}

// send posts body with the output limit in field.
func (a *Adapter) send(ctx context.Context, body *chatRequest, req providers.Request, field, baseURL, apiKey string, header http.Header, markers bool, hopts providers.HTTPOptions) (*http.Response, error) {
	body.MaxTokens, body.MaxCompletionTokens = 0, 0
	if field == fieldMaxCompletionTokens {
		body.MaxCompletionTokens = req.MaxTokens
	} else {
		body.MaxTokens = req.MaxTokens
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("openai: encode request: %w", err)
	}
	payload = providers.WithExtraBody(payload, netx.LookupFor(ctx))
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
		if markers {
			cacheBeta(httpReq.Header, req.Cache)
		}
		return httpReq, nil
	})
	if err != nil {
		return nil, providers.Classify(a.name, 0, err)
	}
	return resp, nil
}

// Request fields of the output limit.
const (
	fieldMaxTokens           = "max_tokens"
	fieldMaxCompletionTokens = "max_completion_tokens"
)

// maxTokensField is the field of the output limit for model at baseURL:
// the configured one, else the one the endpoint accepted after refusing
// the other, else max_completion_tokens for OpenAI's reasoning models
// (o-series, gpt-5 and later) on api.openai.com and Azure OpenAI, which
// refuse max_tokens, and max_tokens everywhere else.
func (a *Adapter) maxTokensField(baseURL, model string) string {
	switch a.tokensField {
	case fieldMaxTokens, fieldMaxCompletionTokens:
		return a.tokensField
	}
	if v, ok := a.fieldFor.Load(model); ok {
		return v.(string)
	}
	if openAIHost(baseURL) && reasoningModel(model) {
		return fieldMaxCompletionTokens
	}
	return fieldMaxTokens
}

// openAIHost reports OpenAI's own API and Azure OpenAI.
func openAIHost(baseURL string) bool {
	u, err := url.Parse(baseURL)
	if err != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "api.openai.com" || strings.HasSuffix(h, ".openai.azure.com") || strings.HasSuffix(h, ".cognitiveservices.azure.com")
}

// reasoningModel reports OpenAI's reasoning models: o1, o3, o4-mini, …
// and gpt-5 and later.
func reasoningModel(model string) bool {
	m := strings.ToLower(model)
	if i := strings.LastIndex(m, "/"); i >= 0 {
		m = m[i+1:]
	}
	if len(m) >= 2 && m[0] == 'o' && m[1] >= '1' && m[1] <= '9' {
		return true
	}
	if rest, ok := strings.CutPrefix(m, "gpt-"); ok {
		n := 0
		for n < len(rest) && rest[n] >= '0' && rest[n] <= '9' {
			n++
		}
		if v, err := strconv.Atoi(rest[:n]); err == nil && v >= 5 {
			return true
		}
	}
	return false
}

// refusedField reports a 400 that refuses the field sent and names the
// other one (OpenAI: "Unsupported parameter: 'max_tokens' is not
// supported with this model. Use 'max_completion_tokens' instead."),
// and returns the other field.
func refusedField(body, sent string) (string, bool) {
	other := fieldMaxCompletionTokens
	if sent == fieldMaxCompletionTokens {
		other = fieldMaxTokens
	}
	l := strings.ToLower(body)
	if !strings.Contains(l, sent) {
		return "", false
	}
	if strings.Contains(l, other) || strings.Contains(l, "unsupported parameter") || strings.Contains(l, "unrecognized request argument") || strings.Contains(l, "extra inputs are not permitted") {
		return other, true
	}
	return "", false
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
	// messageID is the chunks' id; requestID the response's request id
	// header.
	messageID, requestID string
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
	ID      string `json:"id"`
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

// chunkUsage is the usage of an OpenAI-compatible response, with the
// cache fields of the endpoints that report them:
//
//   - OpenAI: prompt_tokens_details.cached_tokens (reads) and, for
//     explicit caching, prompt_tokens_details.cache_write_tokens;
//   - OpenRouter: prompt_tokens_details.cached_tokens and cache_write_tokens;
//   - LiteLLM (Anthropic, Bedrock, Vertex Claude): the same two, plus
//     cache_creation_tokens and cache_creation_token_details
//     {ephemeral_5m_input_tokens, ephemeral_1h_input_tokens} in
//     prompt_tokens_details, and Anthropic's cache_read_input_tokens and
//     cache_creation_input_tokens at the top level;
//   - DeepSeek: prompt_cache_hit_tokens.
//
// Every one of them counts the cached tokens in prompt_tokens.
type chunkUsage struct {
	PromptTokens        int64 `json:"prompt_tokens"`
	CompletionTokens    int64 `json:"completion_tokens"`
	PromptTokensDetails *struct {
		CachedTokens             *int64 `json:"cached_tokens"`
		CacheWriteTokens         *int64 `json:"cache_write_tokens"`
		CacheCreationTokens      *int64 `json:"cache_creation_tokens"`
		CacheCreationTokenDetail *struct {
			Ephemeral1h int64 `json:"ephemeral_1h_input_tokens"`
		} `json:"cache_creation_token_details"`
	} `json:"prompt_tokens_details"`
	// Anthropic's names, passed through by LiteLLM.
	CacheReadInputTokens     *int64 `json:"cache_read_input_tokens"`
	CacheCreationInputTokens *int64 `json:"cache_creation_input_tokens"`
	CacheCreation            *struct {
		Ephemeral1h int64 `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation"`
	// DeepSeek-style cache accounting.
	PromptCacheHitTokens int64 `json:"prompt_cache_hit_tokens"`
}

// first returns the first value that is set.
func first(vals ...*int64) int64 {
	for _, v := range vals {
		if v != nil {
			return *v
		}
	}
	return 0
}

// neutral converts wire usage to the neutral form: prompt_tokens includes
// the tokens read from and written to the cache on the wire; InputTokens
// excludes them.
func (u *chunkUsage) neutral() *providers.Usage {
	var read, write, write1h *int64
	if d := u.PromptTokensDetails; d != nil {
		read, write = d.CachedTokens, d.CacheWriteTokens
		if write == nil {
			write = d.CacheCreationTokens
		}
		if d.CacheCreationTokenDetail != nil {
			write1h = &d.CacheCreationTokenDetail.Ephemeral1h
		}
	}
	if u.CacheCreation != nil && write1h == nil {
		write1h = &u.CacheCreation.Ephemeral1h
	}
	hit := u.PromptCacheHitTokens
	cached := first(read, u.CacheReadInputTokens, &hit)
	written := first(write, u.CacheCreationInputTokens)
	w1h := first(write1h)
	clamp := func(v, max int64) int64 {
		if v < 0 {
			return 0
		}
		if v > max {
			return max
		}
		return v
	}
	cached = clamp(cached, u.PromptTokens)
	written = clamp(written, u.PromptTokens-cached)
	return &providers.Usage{
		InputTokens:        u.PromptTokens - cached - written,
		OutputTokens:       u.CompletionTokens,
		CacheReadTokens:    cached,
		CacheWriteTokens:   written,
		CacheWrite1hTokens: clamp(w1h, written),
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
			pe := providers.Classify(s.name, 0, fmt.Errorf("stream error: %s", providers.Sanitize(ev.Data, 512)))
			pe.Stream, pe.Body, pe.NetCode = true, strings.TrimSpace(ev.Data), ""
			s.err = pe
			continue
		}
		var c chunk
		if err := json.Unmarshal([]byte(ev.Data), &c); err != nil {
			s.err = providers.Classify(s.name, 0, fmt.Errorf("bad chunk: %w", err))
			continue
		}
		if c.ID != "" && s.messageID == "" {
			s.messageID = c.ID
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
	msg := &providers.Message{Role: providers.RoleAssistant, StopReason: stopReason(s.finishReason), ID: s.messageID, RequestID: s.requestID}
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
		input := json.RawMessage(args)
		switch {
		case strings.TrimSpace(args) == "":
			input = json.RawMessage("{}")
		case !json.Valid([]byte(args)):
			// Arguments that are no JSON value are recorded as they
			// came and the call is not run (Claude Code's
			// InputValidationError).
			input = providers.UnparsedInput(args)
		}
		msg.Blocks = append(msg.Blocks, providers.ToolUseBlock{
			CallID: tc.ID, Name: tc.Function.Name, Input: input,
		})
	}
	s.pending = append(s.pending, providers.StreamEvent{Kind: providers.EventMessageComplete, Message: msg, Usage: s.usage})
}

// Close implements providers.Stream.
func (s *responseStream) Close() error {
	return s.closer.Close()
}
