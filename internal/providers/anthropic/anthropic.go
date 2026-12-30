package anthropic

import (
	"bytes"
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/sxh-io/sxh/internal/claudemodel"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf16"

	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/providers"
)

// Options configures one adapter instance.
type Options struct {
	Name    string
	BaseURL string // e.g. https://api.anthropic.com
	APIKey  string
	// Key, when set, supplies the key instead of APIKey (a provider's
	// apiKeyHelper).
	Key     providers.KeyFunc
	Version string // anthropic-version header (defaults to 2023-06-01)
	Model   string
	// Timeout bounds the wait for the response headers of one attempt
	// (Claude Code's API_TIMEOUT_MS); 0 = no limit. IdleTimeout aborts a
	// response stream silent for that long; 0 = never.
	Timeout     time.Duration
	IdleTimeout time.Duration
	// Client sends the requests (netx.Client(0), the shared outbound
	// transport, when nil).
	Client *http.Client
	// Header holds custom request headers. An x-api-key or Authorization
	// header replaces the x-api-key built from APIKey.
	Header http.Header
	// FromEnv re-resolves the base URL, key, headers and timeouts for
	// a request whose context carries a session environment
	// (providers.HTTPOptions.FromEnv; nil = never).
	FromEnv func(netx.Lookup) (providers.EnvConfig, error)
	// HeaderHelper supplies headers added to every request (a provider's
	// customHeadersHelper; providers.HTTPOptions.HeaderHelper).
	HeaderHelper func(ctx context.Context, refresh bool) (http.Header, error)
	// BearerHelper is the provider's apiKeyHelper
	// (providers.HTTPOptions.BearerHelper).
	BearerHelper func(ctx context.Context, refresh bool) (string, error)
}

// Adapter is the Anthropic provider.
type Adapter struct {
	name    string
	baseURL string
	apiKey  string
	key     providers.KeyFunc
	version string
	model   string
	http    providers.HTTPOptions
	think   *thinkingCache
	header  http.Header
	// scopeRefused: the API refused the global cache scope; the
	// first-party layout goes without it from then on (Claude Code's
	// scopeRefused). betaRefused: it refused the prompt-caching-scope
	// beta itself, which is no longer sent.
	scopeRefused atomic.Bool
	betaRefused  atomic.Bool
	// contextRefused: the API refused context_management ("Extra
	// inputs are not permitted"); it is no longer sent (Claude Code
	// drops it the same way).
	contextRefused atomic.Bool
	// deferRefused: the API refused deferred tool loading (defer.go);
	// loaded tools are sent inline from then on.
	deferRefused atomic.Bool
	// refused: betas the endpoint refused (betas.go); displayRefused:
	// it refused thinking.display.
	refused        refusedBetas
	displayRefused atomic.Bool
	// safeguardsRefused: the endpoint refused the safeguards field; it
	// is no longer sent.
	safeguardsRefused atomic.Bool
	// thinkAccepted: the conversations and models (key "<conversation
	// key>\x00<model>") this endpoint answered while earlier thinking was
	// sent back (Claude Code's per-session replayedThinkingAcceptedBy):
	// an unexplained refusal is no longer blamed on that thinking
	// (thinkingProbe).
	thinkAccepted sync.Map
	// healed: the conversations (Request.Cache.Key, a new one after
	// /clear) whose unexplained 400 a blind heal answered, and how far
	// it went (healOptional, healFinal): their later requests go out
	// healed (Claude Code 2.1.347: "Claude Code retries once, then turns
	// off optional API features until /clear").
	healed sync.Map
}

// Levels of a conversation's blind heal (Adapter.healed).
const (
	// healOptional: without context_management, the
	// thinking-token-count beta and the thinking display.
	healOptional = 1
	// healFinal: the last heal's shape (finalHealRequest: experimental
	// betas off, the deferred tools inline, the notices in the user
	// message).
	healFinal = 2
)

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
	hc := providers.HTTPOptions{Client: opts.Client, HeaderTimeout: opts.Timeout, IdleTimeout: opts.IdleTimeout, FromEnv: opts.FromEnv, HeaderHelper: opts.HeaderHelper, BearerHelper: opts.BearerHelper}
	return &Adapter{name: name, baseURL: base, apiKey: opts.APIKey, key: opts.Key, version: version, model: opts.Model, http: hc, think: newThinkingCache(4096), header: opts.Header.Clone()}
}

// Name implements providers.Provider.
func (a *Adapter) Name() string { return a.name }

// Models implements providers.Provider.
func (a *Adapter) Models() []string { return []string{a.model} }

type block struct {
	Type string `json:"type"`

	// apart: a note after a system message's text that is sent with
	// this request only; the cache breakpoint goes before it.
	apart bool

	// text block
	Text string `json:"text,omitempty"`

	// tool_use block
	ID    string          `json:"id,omitempty"`
	Name  string          `json:"name,omitempty"`
	Input json.RawMessage `json:"input,omitempty"`

	// tool_result block: Content is its text, or Blocks its content
	// blocks (text, image, document) when the result has media.
	ToolUseID string  `json:"tool_use_id,omitempty"`
	Content   string  `json:"-"`
	Blocks    []block `json:"-"`
	IsError   bool    `json:"is_error,omitempty"`
	// ErrorSet writes is_error even when false (Claude Code's Bash
	// results carry "is_error": false).
	ErrorSet bool `json:"-"`

	// tool_reference block (a ToolSearch result, defer.go)
	ToolName string `json:"tool_name,omitempty"`

	// image and document blocks
	Source *mediaSource `json:"source,omitempty"`

	// CacheControl is the prompt cache breakpoint ending with this block
	// (cache.go).
	CacheControl *cacheControl `json:"cache_control,omitempty"`

	// raw, when set, is sent verbatim instead of the fields above
	// (replayed thinking blocks).
	raw json.RawMessage
}

// mediaSource is the base64 source of an image or document block.
type mediaSource struct {
	Type      string `json:"type"` // base64
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
}

// MarshalJSON sends replayed blocks verbatim, and a tool_result's
// content as a string or as content blocks.
func (b block) MarshalJSON() ([]byte, error) {
	if b.raw != nil {
		return b.raw, nil
	}
	type plain block
	if b.Type != "tool_result" {
		return json.Marshal(plain(b))
	}
	// Only these fields of a tool_result are sent.
	var content any
	switch {
	case len(b.Blocks) > 0:
		content = b.Blocks
	case b.Content != "":
		content = b.Content
	}
	// Claude Code 2.1.341's key order (live, parity capture
	// tool-result-keys.txt): a failed call's result is built as
	// {type, content, is_error, tool_use_id}, a tool's own result as
	// {tool_use_id, type, content[, is_error]}; the cache breakpoint is
	// added last.
	if b.IsError {
		return json.Marshal(struct {
			Type         string        `json:"type"`
			Content      any           `json:"content,omitempty"`
			IsError      bool          `json:"is_error"`
			ToolUseID    string        `json:"tool_use_id"`
			CacheControl *cacheControl `json:"cache_control,omitempty"`
		}{b.Type, content, true, b.ToolUseID, b.CacheControl})
	}
	var isError *bool
	if b.ErrorSet {
		isError = &b.IsError
	}
	return json.Marshal(struct {
		ToolUseID    string        `json:"tool_use_id"`
		Type         string        `json:"type"`
		Content      any           `json:"content,omitempty"`
		IsError      *bool         `json:"is_error,omitempty"`
		CacheControl *cacheControl `json:"cache_control,omitempty"`
	}{b.ToolUseID, b.Type, content, isError, b.CacheControl})
}

// resultShapes is how Claude Code 2.1.339 writes the tool_result of some
// tools (parity harness, 2026-12-09): Bash always states is_error; the
// Agent tool's result is a list of text blocks, not a string.
var resultShapes = map[string]struct{ errorSet, textBlocks bool }{
	"Bash":     {errorSet: true},
	"Workflow": {errorSet: true}, // 2.1.358, live, parity run oddend/wf
	"Agent":    {textBlocks: true},
	"Task":     {textBlocks: true},
	// 2.1.354 (live, zextra).
	"SendMessage": {textBlocks: true},
}

// toolInputDefaults are the input fields Claude Code's replayed tool_use
// carries with their defaults filled in (its schema parse): Edit's
// replace_all false.
var toolInputDefaults = map[string][2]string{
	"Edit": {"replace_all", "false"},
}

// EnvReplayAsSent keeps a replayed tool_use input as the model sent it,
// without the defaults of toolInputDefaults (Claude Code 2.1.358 with the
// server flag tengu_humble_hammock, which a third-party provider never
// gets: the Edit call in the history has no added "replace_all": false;
// docs/cc-parity/diff-2.1.355-2.1.358.md). Off by default (OWN-033,
// OWN-122).
const EnvReplayAsSent = "SXH_REPLAY_INPUT_AS_SENT"

// replayInput is a tool_use input as Claude Code replays it: the
// defaults of toolInputDefaults added when absent.
func replayInput(name string, input json.RawMessage) json.RawMessage {
	raw, unparsed := providers.Unparsed(input)
	if !unparsed && !bytes.HasPrefix(bytes.TrimSpace(input), []byte("{")) {
		raw, unparsed = string(input), true
	}
	if unparsed {
		// An input that is no object is replayed as Claude Code 2.1.354
		// keeps it (live, zstrict); the API takes objects only.
		type kept struct {
			Raw string `json:"raw"`
			Len int    `json:"len"`
		}
		out, err := json.Marshal(map[string]kept{"__unparsedToolInput": {raw, len(utf16.Encode([]rune(raw)))}})
		if err != nil {
			return json.RawMessage("{}")
		}
		return out
	}
	def, ok := toolInputDefaults[name]
	if !ok || envx.Truthy(EnvReplayAsSent) {
		return input
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(input, &m) != nil || m == nil {
		return input
	}
	if _, has := m[def[0]]; has {
		return input
	}
	// Claude Code 2.1.354 (live, zextra) leaves an input that failed its
	// check as it came.
	known := 0
	for _, k := range []string{"file_path", "old_string", "new_string"} {
		if _, has := m[k]; has {
			known++
		}
	}
	if known != 3 || len(m) != 3 {
		return input
	}
	m[def[0]] = json.RawMessage(def[1])
	out, err := json.Marshal(m)
	if err != nil {
		return input
	}
	return out
}

// resultBlocks maps a tool result's parts onto content blocks.
func resultBlocks(parts []providers.ResultPart) []block {
	out := make([]block, 0, len(parts))
	for _, p := range parts {
		switch p.Type {
		case "image", "document":
			out = append(out, block{Type: p.Type, Source: &mediaSource{Type: "base64", MediaType: p.MediaType, Data: p.Data}})
		default:
			// The API rejects a text block without text.
			if strings.TrimSpace(p.Text) != "" {
				out = append(out, block{Type: "text", Text: p.Text})
			}
		}
	}
	return out
}

type anthropicMessage struct {
	Role    string  `json:"role"`
	Content []block `json:"content"`
	// OutputConfig is the per-turn effort statement of a mid-conversation
	// system message (Claude Code 2.1.339's per-turn-control: the effort
	// rides inside the conversation, so changing it keeps the cache).
	OutputConfig *outputConfig `json:"output_config,omitempty"`
	// blocks: the content is an array even for one plain text (a helper
	// request's prompt, Request.Helper).
	blocks bool
}

// MarshalJSON writes a user or mid-conversation system message that is
// one text without a breakpoint with string content, as Claude Code
// sends a prompt (captures c8/req-008, c9); every other message has an
// array of blocks.
func (m anthropicMessage) MarshalJSON() ([]byte, error) {
	if !m.blocks && (m.Role == "system" || m.Role == "user") && len(m.Content) == 1 && m.Content[0].Type == "text" && m.Content[0].CacheControl == nil {
		return json.Marshal(struct {
			Role         string        `json:"role"`
			Content      string        `json:"content"`
			OutputConfig *outputConfig `json:"output_config,omitempty"`
		}{m.Role, m.Content[0].Text, m.OutputConfig})
	}
	type plain anthropicMessage
	return json.Marshal(plain(m))
}

// UnmarshalJSON reads both forms MarshalJSON writes.
func (m *anthropicMessage) UnmarshalJSON(data []byte) error {
	var raw struct {
		Role         string          `json:"role"`
		Content      json.RawMessage `json:"content"`
		OutputConfig *outputConfig   `json:"output_config"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	m.Role, m.Content, m.OutputConfig = raw.Role, nil, raw.OutputConfig
	var text string
	if json.Unmarshal(raw.Content, &text) == nil {
		m.Content = []block{{Type: "text", Text: text}}
		return nil
	}
	return json.Unmarshal(raw.Content, &m.Content)
}

type thinkingParam struct {
	Type         string `json:"type"` // adaptive|enabled
	BudgetTokens int    `json:"budget_tokens,omitempty"`
	Display      string `json:"display,omitempty"`
}

type outputConfig struct {
	Effort string        `json:"effort,omitempty"`
	Format *outputFormat `json:"format,omitempty"`
}

// outputFormat is a structured output (Request.OutputSchema).
type outputFormat struct {
	Type   string          `json:"type"`
	Schema json.RawMessage `json:"schema"`
}

type anthropicTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"input_schema"`
	// DeferLoading: a deferred tool the API expands where a
	// tool_reference names it (defer.go).
	DeferLoading bool `json:"defer_loading,omitempty"`
}

// anthropicRequest is the request body, its keys in Claude Code's order
// (model, messages, system, tools, ..., stream).
type anthropicRequest struct {
	Model       string             `json:"model"`
	Messages    []anthropicMessage `json:"messages"`
	System      []systemBlock      `json:"system,omitempty"`
	Tools       []anthropicTool    `json:"tools,omitzero"`
	MaxTokens   int                `json:"max_tokens"`
	Thinking    *thinkingParam     `json:"thinking,omitempty"`
	Temperature float64            `json:"temperature,omitempty"`
	// ContextManagement is Claude Code's API context management.
	ContextManagement *contextManagement `json:"context_management,omitempty"`
	// Safeguards is the auto-mode classifier context (betas.go).
	Safeguards   []safeguard   `json:"safeguards,omitempty"`
	OutputConfig *outputConfig `json:"output_config,omitempty"`
	Speed        string        `json:"speed,omitempty"`
	Stream       bool          `json:"stream"`
}

// authToken is ANTHROPIC_AUTH_TOKEN for a request whose key is the
// environment's (ANTHROPIC_API_KEY), a helper's, a stored one or
// absent: a provider whose key comes from another variable (apiKeyEnv)
// never gets the token.
func authToken(lookup func(string) (string, bool), apiKey string, src providers.KeySource) string {
	if lookup == nil {
		return ""
	}
	tok, _ := lookup(envAuthToken)
	if tok = strings.TrimSpace(tok); tok == "" {
		return ""
	}
	if envKey, _ := lookup(envAPIKey); src == providers.KeyFromEnv && apiKey != "" && apiKey != strings.TrimSpace(envKey) {
		return ""
	}
	return tok
}

// setAuth writes a request's credentials as Claude Code 2.1.353 does
// (probes of 2026-12-21, capture cc-2.1.353/auth-headers):
//
//	ANTHROPIC_AUTH_TOKEN                  Authorization: Bearer <token>
//	  with ANTHROPIC_API_KEY              and x-api-key: <key>
//	  with an apiKeyHelper                and x-api-key: <helper's key>
//	  with a stored key                   and no x-api-key (2.1.351 sent the stored key)
//	apiKeyHelper alone                    x-api-key and Authorization: Bearer, both the helper's key
//	ANTHROPIC_API_KEY or a stored key     x-api-key
//
// A custom x-api-key or Authorization header replaces the built one.
func setAuth(req *http.Request, custom http.Header, lookup func(string) (string, bool), apiKey string, src providers.KeySource) {
	tok := authToken(lookup, apiKey, src)
	if apiKey != "" && (tok == "" || src != providers.KeyStored) {
		req.Header.Set("x-api-key", apiKey)
	}
	providers.ApplyHeaders(req, custom, "x-api-key", "x-api-key", "Authorization")
	if req.Header.Get("Authorization") != "" {
		return
	}
	switch {
	case tok != "":
		req.Header.Set("Authorization", "Bearer "+tok)
	case src == providers.KeyFromHelper && apiKey != "" && req.Header.Get("x-api-key") == apiKey:
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
}

// safeguard is one entry of the safeguards field.
type safeguard struct {
	Type              string          `json:"type"` // dangerous_tool_use
	ClassifierContext json.RawMessage `json:"classifier_context"`
}

// CreateResponse implements providers.Provider.
func (a *Adapter) CreateResponse(ctx context.Context, req providers.Request) (providers.Stream, error) {
	ctx = providers.RequestContext(ctx, req) // the session id headers (sessionid.go)
	healLevel := 0
	if req.Cache.Key != "" {
		if v, ok := a.healed.Load(req.Cache.Key); ok {
			healLevel = v.(int)
		}
	}
	if healLevel == healFinal && ctx.Value(finalHealKey{}) == nil {
		// The conversation stays in the last heal's shape until /clear.
		return a.CreateResponse(context.WithValue(ctx, finalHealKey{}, true), finalHealRequest(req, a.deferWire(req)))
	}
	model := req.Model
	if model == "" {
		model = a.model
	}
	// A [1m] tag asks for the 1M context window: the id goes out
	// without it, with the context-1m beta unless the model's window is
	// 1M already (Claude Code 2.1.351: sonnet[1m] sends claude-sonnet-5-5
	// alone, claude-opus-4-6[1m] claude-opus-4-6 and the beta).
	model, long1m := claudemodel.StripLong(model)
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		// The model's default output limit (Claude Code's table), never
		// a fixed 4096 that cuts every long answer.
		maxTokens = providers.ModelOutputLimit(model, 0).Default
	}
	body := anthropicRequest{
		Model: model, MaxTokens: maxTokens,
		Temperature: req.Temperature, Stream: !req.NonStreaming,
	}
	if req.NonStreaming {
		// Claude Code's non-streaming fallback (providers.Error.
		// NonStreamingFallback): the same request in one response, its
		// max_tokens cut to 64000.
		body.MaxTokens = min(body.MaxTokens, providers.NonStreamingMaxTokens)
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
	lookup := netx.LookupFor(ctx)
	firstParty := globalScope(baseURL, lookup)
	// nonStreamOK: a failed stream may be sent again without streaming
	// (Claude Code 2.1.353; not with
	// CLAUDE_CODE_DISABLE_NONSTREAMING_FALLBACK).
	nonStreamOK := !providers.EnvTruthy(lookup, providers.EnvDisableNonStreamingFallback)
	// retried404: a 404 to the stream was sent again without streaming.
	retried404 := false
	msgs := req.Messages
	// final: the last attempt of a blind heal (finalHealRequest), sent
	// with experimental betas off.
	final := ctx.Value(finalHealKey{}) != nil
	if final || !providers.AcceptsMidConversationSystem(model, lookup) {
		msgs = providers.LegacyReminders(msgs)
		if final {
			msgs = endInlinedNote(msgs)
		}
	} else {
		if providers.ReminderSystemMessages(model) {
			msgs = providers.WrapSystemMessages(msgs)
		}
		msgs = providers.PlaceSystemMessages(msgs)
	}
	budgetMode := req.Thinking == providers.ThinkingBudget && (req.Effort != "" || req.ThinkingBudget > 0 || req.ThinkingAlways)
	// Thinking is on for this request (adaptive or budgeted).
	replayThinking := budgetMode || req.Thinking != providers.ThinkingDisabled && req.Thinking != providers.ThinkingBudget && (req.Effort != "" || req.ThinkingAlways)
	var marked [][2]int // the caller's own cache breakpoints (cache.go)
	// replayed: the keys (thinkKey) of the messages sent with their
	// thinking, forgotten if the endpoint refuses it.
	var replayed []string
	toolNames := providers.ToolNames(msgs)
	apart := map[int]bool{} // the wire messages nothing joins
	for _, m := range msgs {
		am := anthropicMessage{Role: string(m.Role)}
		if replayThinking && m.Role == providers.RoleAssistant {
			// The thinking blocks of a response go back with it:
			// budgeted thinking requires those of a tool-calling
			// response, and Claude Code replays them in adaptive mode
			// too (capture prompts/112; 2.1.346 keeps them when a
			// session is resumed behind a gateway, D346-21).
			key, raws := a.replayBlocks(m, model)
			for _, raw := range raws {
				am.Content = append(am.Content, block{Type: "thinking", raw: raw})
			}
			if len(raws) > 0 {
				replayed = append(replayed, key)
			}
		}
		if am.Role == "system" {
			// A mid-conversation system message (Claude Code's
			// api_system): its text in one block.
			// A note sent with this request only (TextBlock.Apart) is a
			// block of its own after it.
			kept, apart := m, []string(nil)
			kept.Blocks = nil
			for _, b := range m.Blocks {
				if tb, ok := b.(providers.TextBlock); ok && tb.Apart {
					if strings.TrimSpace(tb.Text) != "" {
						apart = append(apart, tb.Text)
					}
					continue
				}
				kept.Blocks = append(kept.Blocks, b)
			}
			if text := kept.Text(); strings.TrimSpace(text) != "" {
				am.Content = []block{{Type: "text", Text: text}}
			}
			for _, t := range apart {
				am.Content = append(am.Content, block{Type: "text", Text: t, apart: len(am.Content) > 0})
			}
			if len(am.Content) > 0 {
				body.Messages = append(body.Messages, am)
			}
			continue
		}
		for _, b := range m.Blocks {
			switch tb := b.(type) {
			case providers.TextBlock:
				if tb.CacheBreakpoint {
					marked = append(marked, [2]int{len(body.Messages), len(am.Content)})
				}
				am.Content = append(am.Content, block{Type: "text", Text: tb.Text})
			case providers.ImageBlock:
				am.Content = append(am.Content, block{Type: "image", Source: &mediaSource{Type: "base64", MediaType: tb.MediaType, Data: tb.Data}})
			case providers.ToolUseBlock:
				input := tb.Input
				if input == nil {
					input = json.RawMessage("{}")
				}
				am.Content = append(am.Content, block{Type: "tool_use", ID: tb.CallID, Name: tb.Name, Input: deepInput(replayInput(tb.Name, input))})
			case providers.ToolResultBlock:
				am.Role = "user" // tool results travel in user turns for Anthropic
				// Never an empty result: the API rejects an empty error
				// result, and the stored history would repeat it in
				// every later request (providers.ToolResultBlock.ModelText).
				rb := block{Type: "tool_result", ToolUseID: tb.CallID, Content: tb.ModelText(toolNames[tb.CallID]), IsError: tb.IsError}
				shape := resultShapes[toolNames[tb.CallID]]
				rb.ErrorSet = shape.errorSet
				switch {
				case tb.SendParts(),
					// An MCP tool's result that worked is its text blocks
					// (Claude Code 2.1.358, live, capture
					// cc-2.1.358/extensions-runtime, case mc1).
					len(tb.Parts) > 0 && !tb.IsError && strings.HasPrefix(toolNames[tb.CallID], "mcp__") && tb.PartsText() == rb.Content:
					rb.Blocks = resultBlocks(tb.Parts)
					if tb.IsError && tb.HasMedia() && strings.HasPrefix(toolNames[tb.CallID], "mcp__") {
						// An MCP tool's failure with pictures (Claude Code
						// 2.1.358, live, probe md of round 7): the result
						// is not marked as an error, which could hold no
						// picture, and says so in a block of its own.
						rb.IsError, rb.ErrorSet = false, true
						rb.Blocks = append([]block{{Type: "text", Text: "This tool call failed.\n"}}, rb.Blocks...)
					}
				case toolNames[tb.CallID] == "Read" && !tb.IsError && strings.HasPrefix(rb.Content, "<cell id="),
					// A notebook (2.1.354, live, yfiles/read).
					shape.textBlocks && !tb.IsError && strings.TrimSpace(rb.Content) != "":
					rb.Blocks = []block{{Type: "text", Text: rb.Content}}
					if said, ok := strings.CutSuffix(rb.Content, "\n\n"+strings.Join(tb.Notes, "\n\n")); ok && len(tb.Notes) > 0 {
						// A model without mid-conversation system messages
						// (2.1.354, live, claude-opus-4-6): the reminders
						// are blocks after the result's text.
						rb.Blocks[0].Text = said + "\n"
						for _, n := range tb.Notes {
							rb.Blocks = append(rb.Blocks, block{Type: "text", Text: n})
						}
					}
				}
				am.Content = append(am.Content, rb)
			}
		}
		if len(am.Content) == 0 {
			continue
		}
		if n := len(body.Messages); am.Role == "user" && n > 0 && !apart[n-1] && (holdsToolResult(body.Messages[n-1]) || body.Messages[n-1].Role == "user") {
			// Input taken at a tool round (a prompt or a command sent
			// mid-turn, a hook's context) joins the user message of
			// the tool results, as Claude Code sends it.
			// A user message after another one (the prompt of a turn
			// that failed before any answer, then the next prompt)
			// joins it too: Claude Code 2.1.353 never sends two user
			// messages in a row. At the seam of two texts the earlier
			// one ends in a newline ([{"parity sdk bad: two\n"},
			// {"parity sdk bad: three"}], harness runs step5/ok-then-403),
			// not before a <system-reminder> block (the last repair
			// request: ["parity sdk bad: two", "<system-reminder>\n…",
			// "parity sdk bad: three"], step5/ok-then-400).
			prev := &body.Messages[n-1]
			if k := len(prev.Content) - 1; !holdsToolResult(*prev) && k >= 0 && len(am.Content) > 0 {
				last, first := &prev.Content[k], am.Content[0]
				if last.Type == "text" && last.raw == nil && first.Type == "text" && !strings.HasSuffix(last.Text, "\n") &&
					!strings.HasPrefix(first.Text, "\n") && !strings.HasPrefix(first.Text, "<system-reminder>") {
					last.Text += "\n"
				}
			}
			for i := range marked {
				if marked[i][0] == n {
					marked[i] = [2]int{n - 1, marked[i][1] + len(prev.Content)}
				}
			}
			prev.Content = append(prev.Content, am.Content...)
			continue
		}
		if m.Apart && am.Role == "user" {
			// The first reminder of a prompt's mentions stays a message
			// of its own (providers.Message.Apart).
			apart[len(body.Messages)] = true
		}
		body.Messages = append(body.Messages, am)
	}
	if req.Helper {
		for i := range body.Messages {
			body.Messages[i].blocks = true
		}
	}
	for _, t := range req.Tools {
		schema := t.InputSchema
		if schema == nil {
			schema = json.RawMessage(`{"type":"object"}`)
		}
		body.Tools = append(body.Tools, anthropicTool{Name: t.Name, Description: t.Description, InputSchema: schema})
	}

	experimental := !final && !providers.EnvTruthy(lookup, envDisableExperimentalBetas)
	facts := wireFacts{
		model: model, long1m: long1m, experimental: experimental, firstParty: firstParty, anthropicHost: anthropicHost(baseURL),
		interleaved:       interleavedThinking(model) && !providers.EnvTruthy(lookup, envDisableInterleaved),
		contextManagement: !strings.HasPrefix(strings.ToLower(model), "claude-3-"),
		midConversation:   !final && providers.AcceptsMidConversationSystem(model, lookup) && !providers.ReminderSystemMessages(model),
		inlineTools:       providers.EnvTruthy(lookup, envInlineTools),
	}
	if lookup != nil {
		if v, ok := lookup(envBetas); ok {
			facts.envBetas = splitBetas(v)
		}
	}
	var meta *providers.Metadata
	if !facts.anthropicHost {
		meta = req.Metadata
	}
	display, updates := a.resolveDisplay(req, facts, lookup)
	a.applyEffort(&body, req, budgetMode, display)
	// Structured outputs (Claude Code 2.1.337 `sfr`, `sUi`): not with
	// CLAUDE_CODE_DISABLE_STRUCTURED_OUTPUTS or
	// CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS; the request then goes out
	// without output_config.format and without the beta, and the answer
	// is read as the text the prompt asks for.
	if len(req.OutputSchema) > 0 && experimental && !envSet(lookup, envDisableStructuredOutputs) {
		if body.OutputConfig == nil {
			body.OutputConfig = &outputConfig{}
		}
		body.OutputConfig.Format = &outputFormat{Type: "json_schema", Schema: req.OutputSchema}
		req.Betas = append(append([]string(nil), req.Betas...), providers.BetaStructuredOutputs)
	}
	// Not for a model Claude Code does not know (2.1.351 sends an
	// ANTHROPIC_DEFAULT_OPUS_MODEL=x-opus call without per-turn-control,
	// its effort in the body's output_config).
	// Nor for the models Claude Code leaves it out for
	// (providers.PerTurnControl).
	perTurn := experimental && facts.midConversation && !a.refused.has(betaPerTurnControl) &&
		providers.PerTurnControl(model, lookup)
	if perTurn {
		setPerTurnEffort(&body, len(req.Tools) > 0 && !req.Helper)
	}
	if req.Speed != "" {
		// Fast mode (Claude Code: speed after output_config, with the
		// fast-mode beta).
		body.Speed = req.Speed
		if own := providers.ExtraBodySpeed(lookup); own != "" {
			// A speed of the gateway's own in CLAUDE_CODE_EXTRA_BODY
			// replaces "fast" (Claude Code 2.1.337 `vrt`).
			body.Speed = own
		}
		req.Betas = append(append([]string(nil), req.Betas...), providers.BetaFastMode)
	}
	if !final {
		a.applyContextManagement(&body, model, lookup)
	}
	layoutTools := req.Tools
	var undoDefer *deferUndo
	if a.deferWire(req) || a.stubWire(req, facts.midConversation && experimental) {
		layoutTools, undoDefer = applyDeferWire(&body, req, toolNames, marked)
	}
	layout := a.systemLayout(firstParty, layoutTools)
	applyPromptCache(&body, req, marked, layout)

	noTokenCount := false // a blind heal took thinking-token-count out
	var heal blindHeal
	if healLevel == healOptional && !final {
		// The optional features stay off until /clear.
		heal.preset(&body)
		noTokenCount = true
	}
	// CLAUDE_CODE_RETRY_GROUP_HEADER: one id for this request and its
	// retries (the caller's, when it retries: providers.WithRetryGroup).
	retryGroup := ""
	if providers.EnvTruthy(lookup, providers.EnvRetryGroupHeader) {
		retryGroup = providers.RetryGroup(ctx)
	}
	send := func() (*http.Response, error) {
		f := facts
		f.safeguards = a.sendsSafeguards(req, experimental)
		if f.safeguards {
			body.Safeguards = []safeguard{{Type: "dangerous_tool_use", ClassifierContext: req.Safeguards}}
		} else {
			body.Safeguards = nil
		}
		if len(body.Tools) == 0 {
			// A request with no tool still has "tools": [] (Claude Code
			// 2.1.358, live, parity run oddcli/tools-bogus: --tools with
			// an unknown name; none of its 2000 requests of the full run
			// is without the key). A side query has it at the end, below.
			body.Tools = []anthropicTool{}
			if req.Helper {
				body.Tools = nil
			}
		}
		payload, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("anthropic: encode request: %w", err)
		}
		if req.Helper && len(body.Tools) == 0 {
			// Claude Code's side query sends an empty tools list.
			payload = append(bytes.TrimSuffix(payload, []byte("}")), []byte(`,"tools":[]}`)...)
		}
		payload = providers.WithMetadata(payload, meta, lookup)
		if req.ExtraGeoOnly {
			payload = providers.WithInferenceGeo(payload, lookup)
		} else {
			payload = providers.WithClaudeExtraBody(payload, lookup)
		}
		f.scopeBeta = !a.betaRefused.Load()
		f.contextManagement = facts.contextManagement && !a.contextRefused.Load() && !heal.noContext
		// The beta goes with the ToolSearch tool itself: a tool list
		// without it (--tools Bash,Read) still marks the placeholder as
		// deferred, without the beta (Claude Code 2.1.358, live, parity
		// run oddcli/tools-list).
		f.toolSearch = undoDefer != nil && offersToolSearch(body.Tools)
		f.effort = body.OutputConfig != nil && body.OutputConfig.Effort != ""
		f.thinkingDisplayed = body.Thinking != nil && body.Thinking.Display != ""
		f.updates = body.Thinking != nil && body.Thinking.Display == "updates"
		f.perTurn = perTurn && !a.refused.has(betaPerTurnControl)
		head, tail := requestBetas(req, f)
		if noTokenCount {
			head = slices.DeleteFunc(head, func(b string) bool { return b == betaThinkingTokenCount })
		}
		names := append(head, cacheBetas(req.Cache, f)...)
		names = append(append(append(names, req.Betas...), tail...), lastBetas(f)...)
		kctx, keySrc := providers.WithKeySource(ctx)
		resp, err := providers.SendWithKey(kctx, hopts, a.key, apiKey, func(apiKey string) (*http.Request, error) {
			httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+messagesPath, bytes.NewReader(payload))
			if err != nil {
				return nil, err
			}
			httpReq.Header.Set("Content-Type", "application/json")
			httpReq.Header.Set("anthropic-version", a.version)
			setAuth(httpReq, header, lookup, apiKey, *keySrc)
			a.setBetas(httpReq.Header, names)
			if retryGroup != "" {
				httpReq.Header.Set(providers.RetryGroupHeader, retryGroup)
			}
			return httpReq, nil
		})
		if err != nil {
			return nil, providers.Classify(a.name, 0, err)
		}
		return resp, nil
	}
	resp, err := send()
	if err != nil {
		return nil, err
	}
	// The probe and its record follow Claude Code's first-party test
	// (`ra`: no base URL, or Anthropic's API host).
	ownAPI := anthropicHost(baseURL)
	// Claude Code keeps the accepted models per session: the
	// conversation's key (Request.Cache.Key) and the model.
	acceptKey := req.Cache.Key + "\x00" + model
	probe := thinkingProbe{eligible: a.probesThinking(ownAPI, budgetMode, acceptKey, lookup)}
	for resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		resp.Body.Close()
		resendRefused := false
		if probe.at == probeOut {
			// The request sent without its earlier thinking failed too:
			// the thinking is back in the request and no strip is
			// recorded (Claude Code: "the request sent without its
			// earlier thinking was refused too, or another recovery took
			// over. That thinking is back in the request, and no strip
			// is recorded.").
			body.Messages = probe.saved
			probe.at, resendRefused = probeRefused, true
		}
		probed := false
		switch {
		case undoDefer != nil && refusesDeferWire(resp.StatusCode, b):
			// One retry in sxh's own shape.
			a.refuseDeferWire(a.name)
			undoDefer.restore(&body)
			undoDefer = nil
			if l := a.systemLayout(firstParty, req.Tools); l != layout {
				layout = l
				body.System = systemBlocks(req, layout)
			}
		case body.ContextManagement != nil && refusesContextManagement(resp.StatusCode, b):
			// One retry without context_management.
			a.contextRefused.Store(true)
			body.ContextManagement = nil
		case firstParty && a.refuseScope(resp.StatusCode, b, layout):
			// One retry of the refused request without the scope.
			layout = a.systemLayout(firstParty, req.Tools)
			body.System = systemBlocks(req, layout)
		case perTurn && !a.refused.has(betaPerTurnControl) && refusesPerTurn(resp.StatusCode, b):
			// One retry without the per-turn statements (Claude Code:
			// "[per-turn-control] server rejected the per-turn
			// statements — resending without them").
			a.refused.add(betaPerTurnControl)
			for i := range body.Messages {
				body.Messages[i].OutputConfig = nil
			}
		case len(body.Safeguards) > 0 && refusesSafeguards(resp.StatusCode, b):
			// One retry without the auto-mode safeguards field (and
			// its afk-mode beta): the endpoint does not take it.
			a.safeguardsRefused.Store(true)
		case a.refuseBetas(resp.StatusCode, b):
			// One retry without the refused betas (betas.go).
			if updates && a.refused.has(betaThinkingDisplayUpdates) && body.Thinking != nil {
				body.Thinking.Display, _ = a.resolveDisplay(req, facts, lookup)
			}
		case body.Thinking != nil && body.Thinking.Display != "" && refusesThinkingDisplay(resp.StatusCode, b):
			// One retry without a thinking display.
			a.displayRefused.Store(true)
			body.Thinking.Display = ""
		case !budgetMode && refusesThinkingBlock(resp.StatusCode, b) && stripReplayedThinking(&body):
			// The server refused a thinking block sent back: one retry
			// without it, and the blocks are forgotten (Claude Code:
			// "server rejected a thinking block; stripping all thinking
			// blocks and retrying", retry:thinking-signature-strip).
			// Blocks the history stores for those messages are not sent
			// again by this adapter either.
			a.think.clear()
			a.think.refuse(replayed)
		case probe.eligible && probe.at == probeIdle && unexplainedRefusal(resp.StatusCode, b) && hasReplayedThinking(&body):
			// An unexplained 400 or 422 on a request that sent earlier
			// thinking back, from an endpoint that is not Anthropic's
			// API: the same request once more (Claude Code's probe:
			// "sending the same request once more",
			// retry:replayed-thinking-probe-repeat).
			probe.first = providers.ClassifyResponse(a.name, resp, b)
			probe.at, probed = probeRepeating, true
		case probe.at == probeRepeating && unexplainedRefusal(resp.StatusCode, b) && hasReplayedThinking(&body):
			// Refused again: once more without the earlier thinking
			// ("stripping all thinking blocks and retrying",
			// retry:replayed-thinking-probe); the strip is recorded when
			// that request is answered.
			probe.saved = slices.Clone(body.Messages)
			for i := range probe.saved {
				probe.saved[i].Content = slices.Clone(probe.saved[i].Content)
			}
			stripReplayedThinking(&body)
			probe.at, probed = probeOut, true
		case !final && unrecognized400(resp.StatusCode, b) && (body.Stream || heal.step == 0) && heal.next(&body):
			// A 400 that names nothing: Claude Code's blind heals
			// (blindHeal). A request sent without streaming is only
			// sent once more as it is, and its second refusal is the
			// error (Claude Code 2.1.353, probe ms/both-fail: two
			// non-streaming requests, then "API Error: 400 …", no step
			// down).
		case !final && body.Stream && unrecognized400(resp.StatusCode, b):
			// The last heal: the request again with experimental betas
			// off (blindHeal); its answer, or its error, is the call's.
			return a.CreateResponse(context.WithValue(ctx, finalHealKey{}, true), finalHealRequest(req, undoDefer != nil))
		case body.Stream && nonStreamOK && resp.StatusCode == http.StatusNotFound && !providers.SwitchesAt(ctx, providers.ClassifyResponse(a.name, resp, b)):
			// Claude Code 2.1.353: "Streaming endpoint returned 404,
			// falling back to non-streaming mode": the same request once
			// without streaming, unless a fallback takes over at once (a
			// 404 that names the model, with a model to switch to;
			// capture cc-2.1.353/model-step-down, probe ms2/ns404).
			body.Stream = false
			body.MaxTokens = min(body.MaxTokens, providers.NonStreamingMaxTokens)
			retried404 = true
		default:
			var err error = providers.ClassifyResponse(a.name, resp, b)
			if pe, ok := providers.AsError(err); ok && retried404 && resp.StatusCode == http.StatusNotFound {
				// Refused without streaming too: an error no retry of
				// this model mends (Claude Code: "Switched to Opus 5
				// because Opus 5.5 returned an error that could not be
				// retried (404 Not Found)", trigger last_resort).
				pe.LastResort = true
			}
			if pe, ok := providers.AsError(err); ok && final && unrecognized400(resp.StatusCode, b) {
				// The blind heals did not mend it: a fallback model, if
				// any, takes over (Claude Code's "last_resort").
				pe.LastResort = true
			}
			if probe.at == probeRepeating || resendRefused {
				// Claude Code shows the first refusal, not the repeat's
				// or the resend's.
				err = probe.first
			}
			if !req.Subagent && unexplainedRefusal(resp.StatusCode, b) && (probe.at == probeRefused || probe.eligible && hasReplayedThinking(&body)) {
				hint := "If other sessions work and this one keeps failing, start a new session"
				if req.Interactive {
					hint += " (/clear)"
				}
				err = providers.WithErrorHint(err, hint+".")
			}
			return nil, err
		}
		if !probed && probe.at == probeRepeating {
			probe.at = probeSuperseded // another recovery took over
		}
		noTokenCount = heal.noTokenCount
		if resp, err = send(); err != nil {
			return nil, err
		}
	}
	if key := req.Cache.Key; key != "" {
		// A healed request was answered: the conversation keeps the heal.
		switch {
		case final:
			a.healed.Store(key, healFinal)
		case heal.noContext:
			a.healed.Store(key, healOptional)
		}
	}
	if probe.at == probeOut {
		// Answered without the earlier thinking: the strip is recorded.
		a.think.clear()
		a.think.refuse(replayed)
	}
	if !ownAPI && (probe.at == probeOut || hasReplayedThinking(&body)) {
		a.thinkAccepted.Store(acceptKey, true)
	}
	providers.ObserveRateLimits(a.name, resp.Header)
	if !body.Stream {
		// One JSON message: read as the stream it would have been.
		raw, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return nil, providers.Classify(a.name, 0, err)
		}
		events, err := messageEvents(raw)
		if err != nil {
			return nil, providers.Classify(a.name, 0, err)
		}
		resp.Body = io.NopCloser(bytes.NewReader(events))
	}
	st := newResponseStream(a.name, resp.Body)
	st.nonStreamFallback = body.Stream && nonStreamOK
	st.requestID = providers.RequestID(resp.Header)
	if resp.Request != nil && resp.Request.URL != nil {
		st.host = resp.Request.URL.Host
	}
	st.think, st.model = a.think, model
	return st, nil
}

// setPerTurnEffort states the request's effort on the first
// mid-conversation system message (the environment message), as Claude
// Code 2.1.339 does with per-turn-control: {"role":"system",
// "content":…, "output_config":{"effort":…}}. Nothing is stated without
// a top-level effort or a system message; a conversation without one
// (bare: simple mode) gets an empty message for it after its first user
// message (2.1.354, live, zsi).
func setPerTurnEffort(body *anthropicRequest, conversation bool) {
	if body.OutputConfig == nil || body.OutputConfig.Effort == "" {
		return
	}
	for i := range body.Messages {
		if body.Messages[i].Role == "system" {
			body.Messages[i].OutputConfig = &outputConfig{Effort: body.OutputConfig.Effort}
			return
		}
	}
	if conversation && len(body.Messages) > 0 && body.Messages[0].Role == "user" {
		empty := anthropicMessage{Role: "system", Content: []block{}, OutputConfig: &outputConfig{Effort: body.OutputConfig.Effort}}
		body.Messages = slices.Insert(body.Messages, 1, empty)
	}
}

// blindHeal is Claude Code 2.1.351's answer to an HTTP 400 that names
// nothing it recognises (parity harness errors/invalid, 2026-12-17: a
// persistent "messages: text content blocks must be non-empty" is sent
// four times): the same request once more, then without
// context_management (field and beta), the thinking-token-count beta and
// the thinking display, then once with experimental betas off
// (finalHealRequest: the notices as <system-reminder> blocks in the user
// message, no per-turn effort, the deferred tools declared in full).
// When a healed request is answered, the conversation's later requests
// go out healed until /clear (Adapter.healed; measured on 2.1.351: the
// next turn has no context_management, thinking-token-count or display,
// or stays in the last heal's shape); when every attempt fails nothing
// is remembered and the error of the last attempt is returned. (2.1.339 sent six attempts: without
// thinking-token-count, without the display, with the tools inline,
// then without each again.)
type blindHeal struct {
	step         int
	noTokenCount bool
	noContext    bool
}

// finalHealKey marks the context of a blind heal's last attempt.
type finalHealKey struct{}

// InlinedToolsNote tells the model, on a blind heal, that the deferred
// tools are declared in full (Claude Code 2.1.339's text).
const InlinedToolsNote = "ToolSearch is no longer available. Tools listed earlier as deferred that are still available are declared in full: call them directly."

// endInlinedNote ends the inlined-tools note's reminder block with a new
// line, as Claude Code writes it (2.1.351 and 2.1.353, parity runs
// errors/invalid and sdk353/failed: the other reminders of the request
// end at their closing tag). msgs is not modified.
func endInlinedNote(msgs []providers.Message) []providers.Message {
	note := providers.SystemReminder(InlinedToolsNote)
	for i := len(msgs) - 1; i >= 0; i-- {
		for j, b := range msgs[i].Blocks {
			if tb, ok := b.(providers.TextBlock); ok && tb.Text == note {
				out := slices.Clone(msgs)
				m := out[i]
				m.Blocks = slices.Clone(m.Blocks)
				tb.Text += "\n"
				m.Blocks[j] = tb
				out[i] = m
				return out
			}
		}
	}
	return msgs
}

// next applies the next heal of the request in place and reports whether
// there was one; false: the last heal (finalHealRequest) is next.
func (h *blindHeal) next(body *anthropicRequest) bool {
	h.step++
	switch h.step {
	case 1:
		return true // the same request once more
	case 2:
		if h.noTokenCount && h.noContext {
			return false // already without them (preset): the last heal
		}
		h.preset(body)
		return true
	}
	return false
}

// preset takes the optional features out of the request: the second
// heal, or a conversation whose earlier request needed it.
func (h *blindHeal) preset(body *anthropicRequest) {
	h.noTokenCount, h.noContext = true, true
	body.ContextManagement = nil
	if body.Thinking != nil {
		body.Thinking.Display = ""
	}
}

// finalHealRequest is the request of a blind heal's last attempt: when
// the deferred tools went out deferred (inlined), ToolSearch and the
// placeholder go, every deferred tool is declared in full
// (Request.DeferredTools), the built-in tools sorted by name and the MCP
// tools after them, and InlinedToolsNote is the last notice of the last
// mid-conversation system message, so it becomes the last
// <system-reminder> before the prompt (Claude Code 2.1.351, parity
// harness errors/invalid).
func finalHealRequest(req providers.Request, inlined bool) providers.Request {
	if !inlined {
		return req
	}
	var builtins, mcp []providers.ToolDef
	seen := map[string]bool{}
	add := func(t providers.ToolDef) {
		if seen[t.Name] || t.Name == toolSearchName || t.Name == placeholderName {
			return
		}
		seen[t.Name] = true
		if strings.HasPrefix(t.Name, providers.MCPToolPrefix) {
			mcp = append(mcp, t)
		} else {
			builtins = append(builtins, t)
		}
	}
	for _, t := range req.Tools {
		add(t)
	}
	for _, t := range req.DeferredTools {
		add(t)
	}
	byName := func(a, b providers.ToolDef) int { return strings.Compare(a.Name, b.Name) }
	slices.SortStableFunc(builtins, byName)
	slices.SortStableFunc(mcp, byName)
	out := req
	out.Tools, out.DeferredTools = append(builtins, mcp...), nil
	out.Messages = slices.Clone(req.Messages)
	// The note is the last notice of the last user message: sxh keeps a
	// message's notices in the system message after it, and the last
	// attempt writes them before its text. So the note joins that system
	// message, or is one of its own (Claude Code 2.1.353, parity run
	// sdk353/failed: in a second turn the note is the block before that
	// turn's prompt, not a part of the first message's reminders).
	last := -1
	for i := len(out.Messages) - 1; i >= 0; i-- {
		if out.Messages[i].Role == providers.RoleUser {
			last = i
			break
		}
	}
	note := providers.TextBlock{Text: InlinedToolsNote}
	switch {
	case last >= 0 && last+1 < len(out.Messages) && out.Messages[last+1].Role == providers.RoleSystem:
		m := out.Messages[last+1]
		m.Blocks = append(slices.Clone(m.Blocks), note)
		out.Messages[last+1] = m
	case last >= 0:
		out.Messages = slices.Insert(out.Messages, last+1, providers.Message{Role: providers.RoleSystem, Blocks: []providers.ContentBlock{note}})
	}
	return out
}

// unrecognized400 reports an HTTP 400 invalid request that no other
// recovery handles: not the credit balance, not a prompt or output over
// the model's limits, not a field a targeted recovery names.
func unrecognized400(status int, body []byte) bool {
	if status != http.StatusBadRequest {
		return false
	}
	if providers.RefusesMedia(body) {
		// A picture or document the agent loop leaves out: Claude Code
		// sends that request next, not this one again (2.1.354, captures
		// image-refusing-model and damaged-images).
		return false
	}
	t := strings.ToLower(string(body))
	if !strings.Contains(t, "invalid_request_error") {
		return false
	}
	for _, s := range []string{"credit balance", "prompt is too long", "too long", "exceed", "max_tokens", "context window", "context limit",
		// Named by the targeted recoveries above (each tried once).
		"cache_control", "anthropic-beta", "defer_loading", "tool_reference", "context_management", "output_config", "display"} {
		if strings.Contains(t, s) {
			return false
		}
	}
	return true
}

// refusesPerTurn reports whether an HTTP 400 refuses a per-turn
// statement (an output_config inside messages).
//
// Claude Code 2.1.347's matcher: "messages.<n>.output_config: Extra
// inputs" (a gateway that drops per-turn effort) or "requires a model
// that supports per-turn effort" (a gateway such as LiteLLM that fell
// back to an older model).
func refusesPerTurn(status int, body []byte) bool {
	return status == http.StatusBadRequest && perTurnRefusalRE.Match(body)
}

var perTurnRefusalRE = regexp.MustCompile(`messages\.\d+\.output_config: Extra inputs|requires a model that supports per-turn effort`)

// messagesPath is the Messages endpoint as Claude Code calls it.
const messagesPath = "/v1/messages?beta=true"

// thinkingBudget is Claude Code's budget of a budgeted thinking request:
// the asked budget (MAX_THINKING_TOKENS), else everything under
// max_tokens, whatever the effort (2.1.354, live: 31999 for
// claude-haiku-4-5, claude-sonnet-4-5 and claude-opus-4-5 at low, high
// and max); clamped to max(1024, min(max_tokens - 1, budget)).
// max_tokens is never raised.
func thinkingBudget(req providers.Request, maxTokens int) int {
	budget := req.ThinkingBudget
	if budget <= 0 {
		budget = maxTokens - 1
	}
	return max(1024, min(maxTokens-1, budget))
}

// budgetEffort is the effort a model with budgeted thinking is sent
// beside its budget: claude-opus-4-5 takes one, at most "high" and
// "high" by default (Claude Code 2.1.354, live: low, max and no
// choice); "" for the other models.
func budgetEffort(model, effort string) string {
	if providers.CanonicalClaude(model) != "claude-opus-4-5" {
		return ""
	}
	if effort == "" || providers.EffortRank(effort) > providers.EffortRank(providers.EffortHigh) {
		return providers.EffortHigh
	}
	return effort
}

// disabledEffortCap is the highest effort a model that caps effort
// without thinking accepts (Claude Code's pzn).
const disabledEffortCap = providers.EffortHigh

// capsEffortWhenDisabled is Claude Code's thinking_disabled_effort_cap
// capability (yvi): claude-opus-5 rejects an effort above "high" when
// thinking is disabled.
func capsEffortWhenDisabled(model string) bool {
	return providers.CanonicalClaude(model) == "claude-opus-5"
}

// applyEffort maps Request.Effort onto the Messages API.
//
// Adaptive mode (the default; every current model): thinking is
// {type:"adaptive", display} and depth is steered with
// output_config.effort. The thinking blocks of earlier responses are
// replayed with their messages when the adapter still has them
// (thinkingCache), as Claude Code sends them; a history without them
// is valid too.
//
// Budget mode (models that predate adaptive thinking): thinking is
// {type:"enabled", budget_tokens, display} with thinkingBudget. Those
// models require a tool-calling response to be replayed with its
// thinking blocks; the adapter keeps them in memory. When the blocks of
// the response being continued are not available (daemon restart,
// another adapter instance), thinking is left off for that request
// instead of failing it.
//
// With thinking turned off the effort is still sent, clamped to "high"
// on a model that rejects a higher effort without thinking (Claude
// Code: "output_config.effort ... clamped").
//
// Sampling parameters are incompatible with thinking and are dropped.
func (a *Adapter) applyEffort(body *anthropicRequest, req providers.Request, budgetMode bool, display string) {
	if req.Thinking == providers.ThinkingDisabled {
		if req.Effort != "" {
			effort := req.Effort
			if capsEffortWhenDisabled(body.Model) && providers.EffortRank(effort) > providers.EffortRank(disabledEffortCap) {
				effort = disabledEffortCap
			}
			body.OutputConfig = &outputConfig{Effort: effort}
		}
		return // alwaysThinkingEnabled: false
	}
	if req.Effort == "" && !budgetMode {
		if req.ThinkingAlways && req.Thinking != providers.ThinkingBudget {
			// No effort chosen ("auto"): Claude Code sends the model's
			// default effort.
			body.Thinking = &thinkingParam{Type: "adaptive", Display: display}
			body.OutputConfig = &outputConfig{Effort: providers.DefaultEffortFor(body.Model)}
			body.Temperature = 0
		}
		return
	}
	if !budgetMode {
		body.Thinking = &thinkingParam{Type: "adaptive", Display: display}
		body.OutputConfig = &outputConfig{Effort: req.Effort}
		body.Temperature = 0
		return
	}
	if e := budgetEffort(body.Model, req.Effort); e != "" {
		body.OutputConfig = &outputConfig{Effort: e}
	}
	if !continuationHasThinking(body.Messages) {
		return
	}
	body.Thinking = &thinkingParam{Type: "enabled", BudgetTokens: thinkingBudget(req, body.MaxTokens), Display: display}
	body.Temperature = 0
}

// continuationHasThinking reports whether budgeted thinking can be
// enabled: when the request continues a tool loop (it ends with tool
// results), the assistant message that issued those calls must start
// with a replayed thinking block.
func continuationHasThinking(msgs []anthropicMessage) bool {
	if len(msgs) < 2 {
		return true
	}
	last := msgs[len(msgs)-1]
	isResults := false
	for _, b := range last.Content {
		if b.Type == "tool_result" {
			isResults = true
		}
	}
	if !isResults {
		return true
	}
	prev := msgs[len(msgs)-2]
	if prev.Role != "assistant" || len(prev.Content) == 0 {
		return true
	}
	return prev.Content[0].raw != nil
}

// replayBlocks returns the thinking blocks to send back with an
// assistant message for model, and the message's key (thinkKey): those
// the message carries (providers.Message.Thinking, stored with the
// session history, so a session loaded after a daemon restart keeps
// them), else those this adapter remembers. Blocks another model wrote
// are never replayed, nor those of a message whose thinking the
// endpoint refused.
func (a *Adapter) replayBlocks(m providers.Message, model string) (string, []json.RawMessage) {
	key := thinkKey(m.Blocks)
	if a.think.refused(key) {
		return key, nil
	}
	if t := m.Thinking; t != nil && len(t.Blocks) > 0 {
		if t.Model != model {
			return key, nil
		}
		return key, t.Blocks
	}
	return key, a.think.get(key, model)
}

// thinkingCache remembers the thinking blocks of responses so they can
// be sent back with the assistant message they came with, as Claude
// Code replays them (they carry the signature the API checks). The
// session history stores them too (providers.Message.Thinking); the
// cache serves callers that pass messages without them. A response is keyed by its first
// tool_use id, or by its text when it called no tool (thinkKey), and
// tagged with the model that wrote it: another model's blocks are never
// replayed. Bounded, least recently used first out, so the blocks of a
// conversation in use stay; safe for concurrent use.
type thinkingCache struct {
	mu    sync.Mutex
	max   int
	order *list.List // of string keys, least recently used first
	items map[string]*thinkingEntry
	// refusedKeys: messages whose replayed thinking the endpoint
	// refused (refuse); their blocks are not sent again.
	refusedKeys map[string]struct{}
}

type thinkingEntry struct {
	model  string
	blocks []json.RawMessage
	at     *list.Element
}

func newThinkingCache(max int) *thinkingCache {
	return &thinkingCache{max: max, order: list.New(), items: map[string]*thinkingEntry{}}
}

func (c *thinkingCache) put(key, model string, blocks []json.RawMessage) {
	if c == nil || key == "" || len(blocks) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.items[key]; ok {
		e.model, e.blocks = model, blocks
		c.order.MoveToBack(e.at)
		return
	}
	c.items[key] = &thinkingEntry{model: model, blocks: blocks, at: c.order.PushBack(key)}
	for c.order.Len() > c.max {
		old := c.order.Front()
		delete(c.items, old.Value.(string))
		c.order.Remove(old)
	}
}

// get returns the blocks stored under key when model wrote them.
func (c *thinkingCache) get(key, model string) []json.RawMessage {
	if c == nil || key == "" {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.items[key]
	if !ok || e.model != model {
		return nil
	}
	c.order.MoveToBack(e.at)
	return e.blocks
}

// refuse records messages whose replayed thinking the endpoint refused.
// The set is bounded like the cache: past max keys it starts over.
func (c *thinkingCache) refuse(keys []string) {
	if c == nil || len(keys) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.refusedKeys == nil || len(c.refusedKeys)+len(keys) > c.max {
		c.refusedKeys = map[string]struct{}{}
	}
	for _, k := range keys {
		if k != "" {
			c.refusedKeys[k] = struct{}{}
		}
	}
}

// refused reports whether the thinking of the message keyed key was
// refused.
func (c *thinkingCache) refused(key string) bool {
	if c == nil || key == "" {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.refusedKeys[key]
	return ok
}

func (c *thinkingCache) clear() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.order.Init()
	c.items = map[string]*thinkingEntry{}
}

// refusesThinkingBlock is Claude Code's test for an API refusal of a
// thinking block of the history (2.1.337 `CRa`).
func refusesThinkingBlock(status int, body []byte) bool {
	if status != http.StatusBadRequest && status != http.StatusUnprocessableEntity {
		return false
	}
	o := strings.ReplaceAll(strings.ToLower(string(body)), "`", "")
	switch {
	case strings.Contains(o, "signature in thinking block"),
		strings.Contains(o, "invalid data in redacted_thinking block"),
		strings.Contains(o, "thinking.signature") && strings.Contains(o, "field required"):
		return true
	}
	return (strings.Contains(o, "thinking block") || strings.Contains(o, "redacted_thinking")) &&
		(strings.Contains(o, "cannot be modified") || strings.Contains(o, "invalid signature"))
}

// envDisableThinkingProbe turns Claude Code's replayed-thinking probe
// off.
const envDisableThinkingProbe = "CLAUDE_CODE_DISABLE_REPLAYED_THINKING_PROBE"

// Replayed-thinking probe states (thinkingProbe.at).
const (
	probeIdle = iota
	probeRepeating
	probeOut
	probeRefused
	probeSuperseded
)

// thinkingProbe is Claude Code 2.1.337's replayed-thinking probe (`zqt`)
// for one request. An endpoint other than Anthropic's API that answers
// a request sending earlier thinking back with an unexplained 400 or 422
// gets the same request once more, then once without the thinking; when
// that is answered, the strip is recorded. When the request without the
// thinking fails too, the thinking goes back in and the first refusal is
// shown. Anthropic's own API never gets the probe: there only a
// recognised refusal of a thinking block strips it (refusesThinkingBlock).
type thinkingProbe struct {
	eligible bool
	at       int
	first    error              // the first refusal
	saved    []anthropicMessage // the messages before the strip
}

// probesThinking reports whether a request may get the probe (Claude
// Code's `#t`: not CLAUDE_CODE_DISABLE_REPLAYED_THINKING_PROBE, not the
// first-party API (`$Gn`, `Ugt`), and a model the endpoint has not yet
// answered with thinking sent back in this conversation; acceptKey is
// the conversation's key and the model).
func (a *Adapter) probesThinking(ownAPI, budgetMode bool, acceptKey string, lookup netx.Lookup) bool {
	if ownAPI || budgetMode || providers.EnvTruthy(lookup, envDisableThinkingProbe) {
		return false
	}
	_, accepted := a.thinkAccepted.Load(acceptKey)
	return !accepted
}

// unexplainedRefusal is an HTTP 400 or 422 invalid-request refusal that
// names nothing the targeted recoveries know (unrecognized400).
func unexplainedRefusal(status int, body []byte) bool {
	if status == http.StatusUnprocessableEntity {
		status = http.StatusBadRequest
	}
	return unrecognized400(status, body)
}

// hasReplayedThinking reports whether the request sends earlier
// thinking back.
func hasReplayedThinking(body *anthropicRequest) bool {
	for _, m := range body.Messages {
		for _, b := range m.Content {
			if b.Type == "thinking" && b.raw != nil {
				return true
			}
		}
	}
	return false
}

// stripReplayedThinking removes the replayed thinking blocks from the
// request and reports whether there were any.
func stripReplayedThinking(body *anthropicRequest) bool {
	found := false
	for i := range body.Messages {
		m := &body.Messages[i]
		if m.Role != "assistant" {
			continue
		}
		kept := m.Content[:0:0]
		for _, b := range m.Content {
			if b.Type == "thinking" && b.raw != nil {
				found = true
				continue
			}
			kept = append(kept, b)
		}
		m.Content = kept
	}
	return found
}

// thinkKey is the cache key of an assistant message: its first tool_use
// id, else a digest of its text.
func thinkKey(blocks []providers.ContentBlock) string {
	var text strings.Builder
	for _, b := range blocks {
		switch tb := b.(type) {
		case providers.ToolUseBlock:
			return tb.CallID
		case providers.TextBlock:
			text.WriteString(tb.Text)
		}
	}
	if text.Len() == 0 {
		return ""
	}
	sum := sha256.Sum256([]byte(text.String()))
	return "text:" + hex.EncodeToString(sum[:])
}

// thinkingBlock accumulates one streamed thinking/redacted_thinking
// block for replay.
type thinkingBlock struct {
	typ       string
	thinking  strings.Builder
	signature strings.Builder
	data      string
}

func (t *thinkingBlock) raw() json.RawMessage {
	var v any
	if t.typ == "redacted_thinking" {
		v = map[string]any{"type": t.typ, "data": t.data}
	} else {
		v = map[string]any{"type": "thinking", "thinking": t.thinking.String(), "signature": t.signature.String()}
	}
	b, _ := json.Marshal(v)
	return b
}

type streamState struct {
	text   strings.Builder
	inputs map[int]*strings.Builder
	// textBreak: a thinking block followed the answer's text so far, so
	// the next text starts a new paragraph.
	textBreak bool
	// startInputs: the inputs content_block_start carried whole
	// (wholeInput), used for a call no input_json_delta followed.
	startInputs map[int]json.RawMessage
	toolMeta    map[int]struct {
		id   string
		name string
	}
	usage      providers.Usage
	usageSeen  bool // any usage object was reported
	stopReason string
	// stopDetails is the message_delta's stop_details (a refusal).
	stopDetails json.RawMessage
	blocks      []providers.ContentBlock
	thinking    map[int]*thinkingBlock
	done        bool
}

// wireUsage is Anthropic's usage object (message_start carries the
// initial figures; message_delta carries cumulative updates, at least
// output_tokens).
type wireUsage struct {
	InputTokens              int64 `json:"input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	// CacheCreation splits the cache writes by lifetime.
	CacheCreation *struct {
		Ephemeral5m int64 `json:"ephemeral_5m_input_tokens"`
		Ephemeral1h int64 `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation"`
	// ServerToolUse counts the server tools the request ran.
	ServerToolUse *struct {
		WebSearchRequests int64 `json:"web_search_requests"`
	} `json:"server_tool_use"`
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
	if c := u.CacheCreation; c != nil {
		if c.Ephemeral1h > 0 {
			s.usage.CacheWrite1hTokens = c.Ephemeral1h
		}
		// A gateway may report the split without the total.
		if sum := c.Ephemeral5m + c.Ephemeral1h; sum > s.usage.CacheWriteTokens {
			s.usage.CacheWriteTokens = sum
		}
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
		ID    string     `json:"id"`
		Usage *wireUsage `json:"usage"`
	} `json:"message"`
	// content_block_start
	ContentBlock *struct {
		Type string `json:"type"`
		ID   string `json:"id"`
		Name string `json:"name"`
		Data string `json:"data"` // redacted_thinking
		// Input of a tool_use block: {} from Anthropic, whose input
		// follows in input_json_delta pieces; a gateway may send the
		// whole input here and no piece.
		Input json.RawMessage `json:"input"`
	} `json:"content_block"`
	// content_block_delta (text_delta, input_json_delta, thinking_delta,
	// signature_delta) and message_delta (stop_reason)
	Delta struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		PartialJSON string `json:"partial_json"`
		Thinking    string `json:"thinking"`
		Signature   string `json:"signature"`
		StopReason  string `json:"stop_reason"`
		// StopDetails: why a response stopped with "refusal".
		StopDetails json.RawMessage `json:"stop_details"`
	} `json:"delta"`
	// message_delta
	UsageOut *wireUsage `json:"usage"`
}

// responseStream consumes Anthropic SSE.
type responseStream struct {
	name   string
	host   string // the endpoint's host, for the stream's errors
	sse    *providers.SSE
	closer io.Closer
	st     streamState
	think  *thinkingCache
	model  string // the request's model (thinking replay)

	pending []providers.StreamEvent
	err     error
	// messageID is message_start's message.id; requestID the response's
	// request id header.
	messageID, requestID string
	// startUsage is message_start's usage (providers.Message.StartUsage).
	startUsage *providers.Usage
	// nonStreamFallback marks the stream's failures for Claude Code's
	// non-streaming fallback (providers.Error.NonStreamingFallback).
	nonStreamFallback bool
}

func newResponseStream(name string, body io.ReadCloser) *responseStream {
	return &responseStream{
		name:   name,
		sse:    providers.NewSSE(body),
		closer: body,
		st: streamState{
			inputs:   map[int]*strings.Builder{},
			thinking: map[int]*thinkingBlock{},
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
			pe := providers.Classify(s.name, 0, err)
			pe.Host, pe.Anthropic = s.host, true
			pe.NonStreamingFallback = s.nonStreamFallback && ctx.Err() == nil
			s.err = pe
			continue
		}
		if ev.Event == "error" {
			pe := streamError(s.name, ev.Data)
			pe.Host = s.host
			pe.NonStreamingFallback = s.nonStreamFallback
			s.err = pe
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
			if d.Message.ID != "" {
				s.messageID = d.Message.ID
			}
			if u := d.Message.Usage; u != nil {
				s.startUsage = &providers.Usage{InputTokens: u.InputTokens, OutputTokens: u.OutputTokens,
					CacheReadTokens: u.CacheReadInputTokens, CacheWriteTokens: u.CacheCreationInputTokens}
			}
			s.pending = append(s.pending, providers.StreamEvent{Kind: providers.EventMessageStart,
				Message: &providers.Message{Role: providers.RoleAssistant, ID: d.Message.ID}, Usage: s.startUsage})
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
				// A gateway that sends the call's whole input at once
				// puts it here (Claude Code 2.1.352: "Tool calls failed
				// with a missing parameter behind gateways that send a
				// call's whole input at once instead of in pieces"); it
				// is the input unless pieces follow.
				delete(s.st.startInputs, idx)
				if in := wholeInput(d.ContentBlock.Input); in != nil {
					if s.st.startInputs == nil {
						s.st.startInputs = map[int]json.RawMessage{}
					}
					s.st.startInputs[idx] = in
				}
				s.pending = append(s.pending, providers.StreamEvent{
					Kind: providers.EventToolUseStart, CallID: d.ContentBlock.ID, ToolName: d.ContentBlock.Name,
				})
			}
			if d.ContentBlock != nil && d.Index != nil &&
				(d.ContentBlock.Type == "thinking" || d.ContentBlock.Type == "redacted_thinking") {
				s.st.thinking[*d.Index] = &thinkingBlock{typ: d.ContentBlock.Type, data: d.ContentBlock.Data}
				// Text after this block is a new paragraph of the
				// answer (below).
				s.st.textBreak = s.st.text.Len() > 0
			}
		case "content_block_delta":
			switch d.Delta.Type {
			case "text_delta":
				if d.Delta.Text != "" {
					text := d.Delta.Text
					if s.st.textBreak {
						// Two text blocks with thinking between them
						// are two paragraphs: Claude Code 2.1.353's -p
						// result of text, thinking, text is
						// "Before.\n\nAfter." (two text blocks in a
						// row are joined as they are; probe of
						// 2026-12-20).
						s.st.textBreak = false
						text = "\n\n" + text
					}
					s.st.text.WriteString(text)
					s.pending = append(s.pending, providers.StreamEvent{Kind: providers.EventDelta, Delta: text})
				}
			case "input_json_delta":
				if d.Index != nil {
					if b, ok := s.st.inputs[*d.Index]; ok {
						b.WriteString(d.Delta.PartialJSON)
					}
				}
			case "thinking_delta":
				if d.Delta.Thinking != "" {
					if d.Index != nil {
						if tb := s.st.thinking[*d.Index]; tb != nil {
							tb.thinking.WriteString(d.Delta.Thinking)
						}
					}
					s.pending = append(s.pending, providers.StreamEvent{Kind: providers.EventReasoningDelta, Delta: d.Delta.Thinking})
				}
			case "signature_delta":
				// Kept for replay (see applyEffort).
				if d.Index != nil {
					if tb := s.st.thinking[*d.Index]; tb != nil {
						tb.signature.WriteString(d.Delta.Signature)
					}
				}
			}
		case "message_delta":
			if d.Delta.StopReason != "" {
				s.st.stopReason = d.Delta.StopReason
			}
			if len(d.Delta.StopDetails) > 0 && string(d.Delta.StopDetails) != "null" {
				s.st.stopDetails = d.Delta.StopDetails
			}
			s.st.merge(d.UsageOut)
		case "message_stop":
			s.finish()
		}
	}
}

// wholeInput is the input a tool_use block's content_block_start
// carried when it is a JSON object with at least one key, or a JSON
// string holding one (some gateways encode it); nil otherwise
// (Anthropic's {}, null, nothing).
func wholeInput(in json.RawMessage) json.RawMessage {
	t := bytes.TrimSpace(in)
	if len(t) > 0 && t[0] == '"' {
		var str string
		if json.Unmarshal(t, &str) != nil {
			return nil
		}
		t = bytes.TrimSpace([]byte(str))
	}
	if len(t) < 2 || t[0] != '{' {
		return nil
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(t, &obj) != nil || len(obj) == 0 {
		return nil
	}
	return json.RawMessage(append([]byte(nil), t...))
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
		raw := json.RawMessage("{}")
		if in := s.st.startInputs[i]; in != nil {
			raw = in
		}
		if b := s.st.inputs[i]; b != nil && b.Len() > 0 {
			raw = json.RawMessage(b.String())
			if !json.Valid(raw) {
				// Not run: Claude Code's InputValidationError.
				raw = providers.UnparsedInput(b.String())
			}
		}
		s.st.blocks = append(s.st.blocks, providers.ToolUseBlock{CallID: meta.id, Name: meta.name, Input: raw})
	}
	thinking := s.rememberThinking()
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
			ID:         s.messageID, RequestID: s.requestID,
			StopDetails: s.st.stopDetails,
			StartUsage:  s.startUsage,
			Thinking:    thinking,
		},
		Usage: usage,
	})
}

// Close implements providers.Stream.
func (s *responseStream) Close() error { return s.closer.Close() }

// rememberThinking stores the response's signed thinking blocks under
// the key of its message (thinkKey) and returns them for the message
// (providers.Message.Thinking; nil when there are none or one was cut
// before its signature).
func (s *responseStream) rememberThinking() *providers.ThinkingReplay {
	if len(s.st.thinking) == 0 {
		return nil
	}
	maxIdx := -1
	for i := range s.st.thinking {
		if i > maxIdx {
			maxIdx = i
		}
	}
	var raws []json.RawMessage
	for i := 0; i <= maxIdx; i++ {
		tb, ok := s.st.thinking[i]
		if !ok {
			continue
		}
		if tb.typ != "redacted_thinking" && tb.signature.Len() == 0 {
			// Cut before its signature: the API would refuse it.
			return nil
		}
		raws = append(raws, tb.raw())
	}
	if len(raws) == 0 {
		return nil
	}
	s.think.put(thinkKey(s.st.blocks), s.model, raws)
	return &providers.ThinkingReplay{Model: s.model, Blocks: raws}
}

// streamError classifies an SSE `error` event
// ({"type":"error","error":{"type":"overloaded_error","message":...}}).
func streamError(name, data string) *providers.Error {
	var e struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal([]byte(data), &e)
	pe := &providers.Error{Provider: name, Msg: "stream error: " + providers.Sanitize(data, 512),
		Stream: true, Body: strings.TrimSpace(data), Anthropic: true}
	switch e.Error.Type {
	case "overloaded_error":
		pe.Kind, pe.Retryable, pe.StatusCode = providers.ErrOverloaded, true, 529
	case "rate_limit_error":
		pe.Kind, pe.Retryable, pe.StatusCode = providers.ErrRateLimit, true, 429
	case "api_error", "timeout_error":
		pe.Kind, pe.Retryable = providers.ErrServer, true
	case "authentication_error", "permission_error":
		pe.Kind = providers.ErrAuth
	case "invalid_request_error", "not_found_error", "request_too_large":
		pe.Kind = providers.ErrBadRequest
	default:
		pe.Kind, pe.Retryable = providers.ErrNetwork, true
	}
	return pe
}

// SystemTurns implements providers.SystemTurner.
func (a *Adapter) SystemTurns(ctx context.Context, model string) bool {
	if model == "" {
		model = a.model
	}
	return providers.AcceptsMidConversationSystem(model, netx.LookupFor(ctx))
}

// betaContextManagement is the beta of context_management.
const betaContextManagement = "context-management-2025-06-27"

// contextManagement is the context_management body field.
type contextManagement struct {
	Edits []contextEdit `json:"edits"`
}

type contextEdit struct {
	Type string `json:"type"`
	Keep string `json:"keep,omitempty"`
}

// applyContextManagement adds Claude Code's API context management
// (bundle wBo): with thinking on, the clear_thinking_20251015 edit
// keeping every thinking block ("all": nothing is cleared, so the
// cached prefix stays the same), under the context-management beta.
// Claude Code sends it on every model but claude-3-*, through a gateway
// too, unless experimental betas are off; once the API refused it, it
// is no longer sent. The beta goes on every request of such a model
// (betas.go).
func (a *Adapter) applyContextManagement(body *anthropicRequest, model string, lookup func(string) (string, bool)) {
	if body.Thinking == nil || a.contextRefused.Load() || strings.HasPrefix(strings.ToLower(model), "claude-3-") ||
		providers.EnvTruthy(lookup, envDisableExperimentalBetas) {
		return
	}
	body.ContextManagement = &contextManagement{Edits: []contextEdit{{Type: "clear_thinking_20251015", Keep: "all"}}}
}

// refusesContextManagement reports whether an API error refuses
// context_management ("context_management: Extra inputs are not
// permitted", or its beta).
func refusesContextManagement(status int, body []byte) bool {
	if status != http.StatusBadRequest {
		return false
	}
	t := string(body)
	return strings.Contains(t, "context_management") && strings.Contains(t, "Extra inputs are not permitted") ||
		strings.Contains(t, betaContextManagement)
}

// holdsToolResult reports a user message carrying tool results.
func holdsToolResult(m anthropicMessage) bool {
	if m.Role != "user" {
		return false
	}
	for _, b := range m.Content {
		if b.Type == "tool_result" {
			return true
		}
	}
	return false
}
