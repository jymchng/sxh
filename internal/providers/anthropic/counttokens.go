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

	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/providers"
)

// countTokensPath is the token-counting endpoint as Claude Code calls it.
const countTokensPath = "/v1/messages/count_tokens?beta=true"

// betaTokenCounting is the beta Claude Code lists on a count_tokens call.
const betaTokenCounting = "token-counting-2024-11-01"

// countTokensTimeout bounds a count (Claude Code 2.1.341 sends it with
// x-stainless-timeout: 25).
const countTokensTimeout = 25 * time.Second

// countTokensRequest is Claude Code 2.1.341's body (parity capture
// read-state/count-tokens): the text as the one user message, no tools.
type countTokensRequest struct {
	Model    string               `json:"model"`
	Messages []countTokensMessage `json:"messages"`
	Tools    []json.RawMessage    `json:"tools"`
}

type countTokensMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// CountTokens implements providers.TokenCounter: the tokens of text as
// model reads it in a user message (POST /v1/messages/count_tokens).
// Claude Code's Read uses it to size a large file; any failure (an
// endpoint without the route, an error status, a timeout) leaves the
// caller to its estimate.
func (a *Adapter) CountTokens(ctx context.Context, model, text string) (int, error) {
	return a.CountRequestTokens(ctx, model, text, nil)
}

// CountRequestTokens implements providers.RequestTokenCounter: the
// tokens of text as the one user message with tools declared (name,
// description and input schema, as a request declares them). Claude
// Code 2.1.351's /context counts so each part of the context (captured,
// parity run slash/context-json).
func (a *Adapter) CountRequestTokens(ctx context.Context, model, text string, defs []providers.ToolDef) (int, error) {
	if model == "" {
		model = a.model
	}
	ctx, cancel := context.WithTimeout(ctx, countTokensTimeout)
	defer cancel()
	hopts, envCfg, err := a.http.ForContext(ctx)
	if err != nil {
		return 0, err
	}
	baseURL, apiKey, header := a.baseURL, a.apiKey, a.header
	if envCfg != nil {
		if envCfg.BaseURL != "" {
			baseURL = strings.TrimSuffix(envCfg.BaseURL, "/")
		}
		apiKey, header = envCfg.APIKey, envCfg.Header
	}
	// JSON.stringify's bytes: no HTML escaping, no final newline.
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	tools := []json.RawMessage{}
	for _, t := range defs {
		schema := t.InputSchema
		if schema == nil {
			schema = json.RawMessage(`{"type":"object"}`)
		}
		var tb bytes.Buffer
		te := json.NewEncoder(&tb)
		te.SetEscapeHTML(false)
		if err := te.Encode(anthropicTool{Name: t.Name, Description: t.Description, InputSchema: schema}); err != nil {
			return 0, err
		}
		tools = append(tools, json.RawMessage(bytes.TrimSuffix(tb.Bytes(), []byte("\n"))))
	}
	if err := enc.Encode(countTokensRequest{Model: model,
		Messages: []countTokensMessage{{Role: "user", Content: text}}, Tools: tools}); err != nil {
		return 0, err
	}
	payload := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	lookup := netx.LookupFor(ctx)
	experimental := !providers.EnvTruthy(lookup, envDisableExperimentalBetas)
	// Claude Code 2.1.341's betas on the call: the model's (claude-code,
	// interleaved thinking, context management), then token counting.
	var names []string
	if !anthropicHost(baseURL) {
		names = append(names, betaClaudeCode)
	}
	if interleavedThinking(model) && !providers.EnvTruthy(lookup, envDisableInterleaved) {
		names = append(names, betaInterleavedThinking)
	}
	if experimental && !strings.HasPrefix(strings.ToLower(model), "claude-3-") && !a.contextRefused.Load() {
		names = append(names, betaContextManagement)
	}
	names = append(names, betaTokenCounting)
	resp, err := providers.SendWithKey(ctx, hopts, a.key, apiKey, func(apiKey string) (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+countTokensPath, bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("anthropic-version", a.version)
		if apiKey != "" {
			req.Header.Set("x-api-key", apiKey)
		}
		providers.ApplyHeaders(req, header, "x-api-key", "x-api-key", "Authorization")
		a.setBetas(req.Header, names)
		return req, nil
	})
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode != http.StatusOK {
		return 0, providers.ClassifyResponse(a.name, resp, b)
	}
	var out struct {
		InputTokens *int `json:"input_tokens"`
	}
	if err := json.Unmarshal(b, &out); err != nil || out.InputTokens == nil {
		return 0, fmt.Errorf("anthropic: count_tokens: no input_tokens in the answer")
	}
	return *out.InputTokens, nil
}
