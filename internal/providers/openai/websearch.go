package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/sxh-io/sxh/internal/providers"
)

// WebSearch implements providers.WebSearcher with chat completions'
// web_search_options (OpenAI's search models, and gateways that map it
// to their search tool). The answer's url_citation annotations, or the
// links of its text when it has none, are the hits. Domain filters are
// not part of the request: the caller filters the hits.
func (a *Adapter) WebSearch(ctx context.Context, req providers.WebSearchRequest) (providers.WebSearchResponse, error) {
	model := req.Model
	if model == "" {
		model = a.model
	}
	msgs := []map[string]string{}
	if req.System != "" {
		msgs = append(msgs, map[string]string{"role": "system", "content": providers.WithoutDynamicBoundary(req.System)})
	}
	msgs = append(msgs, map[string]string{"role": "user", "content": req.Prompt})
	body := map[string]any{
		"model": model, "messages": msgs, "stream": false,
		"web_search_options": map[string]any{},
	}
	if req.MaxTokens > 0 {
		body["max_tokens"] = req.MaxTokens
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return providers.WebSearchResponse{}, fmt.Errorf("openai: encode request: %w", err)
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
	return parseWebSearch(raw, req.Query)
}

var mdLink = regexp.MustCompile(`\[([^\]\n]+)\]\((https?://[^\s)]+)\)`)

func parseWebSearch(raw []byte, query string) (providers.WebSearchResponse, error) {
	var r struct {
		Choices []struct {
			Message struct {
				Content     string `json:"content"`
				Annotations []struct {
					Type        string `json:"type"`
					URLCitation struct {
						URL   string `json:"url"`
						Title string `json:"title"`
					} `json:"url_citation"`
				} `json:"annotations"`
			} `json:"message"`
		} `json:"choices"`
		Usage *struct {
			PromptTokens     int64 `json:"prompt_tokens"`
			CompletionTokens int64 `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return providers.WebSearchResponse{}, fmt.Errorf("openai: decode web search response: %w", err)
	}
	if len(r.Choices) == 0 {
		return providers.WebSearchResponse{}, fmt.Errorf("openai: web search response has no choices")
	}
	m := r.Choices[0].Message
	seen := map[string]bool{}
	hits := []providers.WebSearchHit{}
	add := func(title, url string) {
		if url == "" || seen[url] {
			return
		}
		seen[url] = true
		if title == "" {
			title = url
		}
		hits = append(hits, providers.WebSearchHit{Title: title, URL: url})
	}
	for _, an := range m.Annotations {
		if an.Type == "url_citation" {
			add(an.URLCitation.Title, an.URLCitation.URL)
		}
	}
	if len(hits) == 0 {
		for _, l := range mdLink.FindAllStringSubmatch(m.Content, -1) {
			add(l[1], l[2])
		}
	}
	out := providers.WebSearchResponse{Blocks: []providers.WebSearchBlock{
		{Type: providers.BlockServerToolUse, ToolUseID: "srvtoolu_openai_1", Query: query},
		{Type: providers.BlockWebSearchResult, ToolUseID: "srvtoolu_openai_1", Hits: hits},
	}}
	if strings.TrimSpace(m.Content) != "" {
		out.Blocks = append(out.Blocks, providers.WebSearchBlock{Type: providers.BlockText, Text: m.Content})
	}
	if r.Usage != nil {
		out.Usage = &providers.Usage{InputTokens: r.Usage.PromptTokens, OutputTokens: r.Usage.CompletionTokens}
	}
	return out, nil
}
