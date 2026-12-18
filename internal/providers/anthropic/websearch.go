package anthropic

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/sxh-io/sxh/internal/claudemodel"
	"io"
	"net/http"
	"strings"

	"github.com/sxh-io/sxh/internal/providers"
)

// webSearchTool is the server tool Claude Code's WebSearch sends.
type webSearchTool struct {
	Type           string   `json:"type"`
	Name           string   `json:"name"`
	AllowedDomains []string `json:"allowed_domains,omitempty"`
	BlockedDomains []string `json:"blocked_domains,omitempty"`
	MaxUses        int      `json:"max_uses,omitempty"`
}

type webSearchBody struct {
	Model      string             `json:"model"`
	System     string             `json:"system,omitempty"`
	Messages   []anthropicMessage `json:"messages"`
	Tools      []webSearchTool    `json:"tools"`
	ToolChoice map[string]string  `json:"tool_choice"`
	MaxTokens  int                `json:"max_tokens"`
	Stream     bool               `json:"stream"`
}

// WebSearch implements providers.WebSearcher: one Messages request with
// the web_search_20250305 server tool forced, thinking off.
func (a *Adapter) WebSearch(ctx context.Context, req providers.WebSearchRequest) (providers.WebSearchResponse, error) {
	model := req.Model
	if model == "" {
		model = a.model
	}
	model, _ = claudemodel.StripLong(model)
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 4096
	}
	body := webSearchBody{
		Model: model, System: providers.WithoutDynamicBoundary(req.System), MaxTokens: maxTokens,
		Messages: []anthropicMessage{{Role: "user", Content: []block{{Type: "text", Text: req.Prompt}}}},
		Tools: []webSearchTool{{
			Type: "web_search_20250305", Name: "web_search",
			AllowedDomains: req.AllowedDomains, BlockedDomains: req.BlockedDomains, MaxUses: req.MaxUses,
		}},
		ToolChoice: map[string]string{"type": "tool", "name": "web_search"},
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return providers.WebSearchResponse{}, fmt.Errorf("anthropic: encode request: %w", err)
	}
	hopts, envCfg, err := a.http.ForContext(ctx)
	if err != nil {
		return providers.WebSearchResponse{}, providers.Classify(a.name, 0, err)
	}
	baseURL, apiKey, header := a.baseURL, a.apiKey, a.header
	if envCfg != nil {
		if envCfg.BaseURL != "" {
			baseURL = strings.TrimSuffix(envCfg.BaseURL, "/")
		}
		apiKey, header = envCfg.APIKey, envCfg.Header
	}
	resp, err := providers.SendWithKey(ctx, hopts, a.key, apiKey, func(apiKey string) (*http.Request, error) {
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+messagesPath, bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("anthropic-version", a.version)
		if apiKey != "" {
			httpReq.Header.Set("x-api-key", apiKey)
		}
		providers.ApplyHeaders(httpReq, header, "x-api-key", "x-api-key", "Authorization")
		return httpReq, nil
	})
	if err != nil {
		return providers.WebSearchResponse{}, providers.Classify(a.name, 0, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return providers.WebSearchResponse{}, providers.Classify(a.name, 0, err)
	}
	if resp.StatusCode != http.StatusOK {
		return providers.WebSearchResponse{}, providers.ClassifyResponse(a.name, resp, raw)
	}
	return parseWebSearch(raw)
}

// parseWebSearch reads the content blocks of a non-streamed response.
func parseWebSearch(raw []byte) (providers.WebSearchResponse, error) {
	var msg struct {
		Content []struct {
			Type      string          `json:"type"`
			ID        string          `json:"id"`
			Text      string          `json:"text"`
			Input     json.RawMessage `json:"input"`
			ToolUseID string          `json:"tool_use_id"`
			Content   json.RawMessage `json:"content"`
		} `json:"content"`
		Usage *wireUsage `json:"usage"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil {
		return providers.WebSearchResponse{}, fmt.Errorf("anthropic: decode web search response: %w", err)
	}
	var out providers.WebSearchResponse
	for _, c := range msg.Content {
		switch c.Type {
		case providers.BlockServerToolUse:
			var in struct {
				Query string `json:"query"`
			}
			_ = json.Unmarshal(c.Input, &in)
			out.Blocks = append(out.Blocks, providers.WebSearchBlock{Type: c.Type, ToolUseID: c.ID, Query: in.Query})
		case providers.BlockWebSearchResult:
			b := providers.WebSearchBlock{Type: c.Type, ToolUseID: c.ToolUseID}
			var hits []struct {
				Title string `json:"title"`
				URL   string `json:"url"`
			}
			if json.Unmarshal(c.Content, &hits) == nil {
				b.Hits = []providers.WebSearchHit{}
				for _, h := range hits {
					b.Hits = append(b.Hits, providers.WebSearchHit{Title: h.Title, URL: h.URL})
				}
			} else {
				var e struct {
					ErrorCode string `json:"error_code"`
				}
				_ = json.Unmarshal(c.Content, &e)
				b.ErrorCode = e.ErrorCode
				if b.ErrorCode == "" {
					b.ErrorCode = "unknown"
				}
			}
			out.Blocks = append(out.Blocks, b)
		case providers.BlockText:
			out.Blocks = append(out.Blocks, providers.WebSearchBlock{Type: c.Type, Text: c.Text})
		}
	}
	if msg.Usage != nil {
		u := providers.Usage{
			InputTokens: msg.Usage.InputTokens, OutputTokens: msg.Usage.OutputTokens,
			CacheReadTokens: msg.Usage.CacheReadInputTokens, CacheWriteTokens: msg.Usage.CacheCreationInputTokens,
		}
		if msg.Usage.ServerToolUse != nil {
			u.WebSearchRequests = msg.Usage.ServerToolUse.WebSearchRequests
		}
		out.Usage = &u
	}
	return out, nil
}
