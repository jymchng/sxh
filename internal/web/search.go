package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/sxh-io/sxh/internal/providers"
)

// SearchRequest is one WebSearch call.
type SearchRequest struct {
	Query          string
	AllowedDomains []string
	BlockedDomains []string
}

// Searcher runs searches for WebSearch.
type Searcher interface {
	// Name names the backend ("anthropic", "openai", "brave", ...).
	Name() string
	Search(ctx context.Context, req SearchRequest) (SearchOutcome, error)
}

// ProviderSearcher searches through a model provider (Claude Code's way:
// a side request whose model runs the search).
type ProviderSearcher struct {
	Backend string
	S       providers.WebSearcher
	Model   string
}

// Name implements Searcher.
func (p *ProviderSearcher) Name() string { return p.Backend }

// Search implements Searcher.
func (p *ProviderSearcher) Search(ctx context.Context, req SearchRequest) (SearchOutcome, error) {
	resp, err := p.S.WebSearch(ctx, providers.WebSearchRequest{
		Model: p.Model, System: SearchSystem, Prompt: SearchPrompt(req.Query), Query: req.Query,
		AllowedDomains: req.AllowedDomains, BlockedDomains: req.BlockedDomains, MaxUses: MaxSearchUses,
	})
	if err != nil {
		return SearchOutcome{}, err
	}
	out := FromBlocks(req.Query, resp.Blocks)
	if p.Backend != "anthropic" {
		// The provider does not filter by domain: filter its hits.
		out = filterOutcome(out, req)
	}
	u := providers.Usage{}
	if resp.Usage != nil {
		u = *resp.Usage
	}
	u.WebSearchRequests = max(u.WebSearchRequests, int64(out.SearchCount))
	out.Usage, out.Model = &u, p.Model
	return out, nil
}

// FromBlocks assembles the outcome of a provider search as Claude Code
// does: text between searches becomes a text item, each result block a
// set of hits ("Web search error: <code>" for a failed one); the count is
// the larger of the queries and the result blocks.
func FromBlocks(query string, blocks []providers.WebSearchBlock) SearchOutcome {
	out := SearchOutcome{Query: query}
	var text strings.Builder
	uses, results := 0, 0
	flush := func() {
		if t := strings.TrimSpace(text.String()); t != "" {
			out.Items = append(out.Items, SearchItem{Text: t})
		}
		text.Reset()
	}
	for _, b := range blocks {
		switch b.Type {
		case providers.BlockServerToolUse:
			uses++
			flush()
		case providers.BlockWebSearchResult:
			results++
			if b.ErrorCode != "" {
				out.Items = append(out.Items, SearchItem{Text: "Web search error: " + b.ErrorCode})
				continue
			}
			hits := make([]Hit, 0, len(b.Hits))
			for _, h := range b.Hits {
				hits = append(hits, Hit{Title: h.Title, URL: h.URL})
			}
			out.Items = append(out.Items, SearchItem{ToolUseID: b.ToolUseID, Hits: hits, IsHits: true})
		case providers.BlockText:
			text.WriteString(b.Text)
		}
	}
	flush()
	out.SearchCount = max(uses, results)
	return out
}

// DomainMatch reports whether a host is a domain or one of its
// subdomains.
func DomainMatch(host, domain string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	domain = strings.ToLower(strings.TrimSpace(domain))
	if d, err := url.Parse(domain); err == nil && d.Host != "" {
		domain = d.Hostname()
	}
	domain = strings.TrimPrefix(strings.TrimPrefix(domain, "*."), "www.")
	host = strings.TrimPrefix(host, "www.")
	return domain != "" && (host == domain || strings.HasSuffix(host, "."+domain))
}

// keep applies allowed_domains and blocked_domains to one URL.
func keep(raw string, req SearchRequest) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	h := u.Hostname()
	if len(req.AllowedDomains) > 0 {
		ok := false
		for _, d := range req.AllowedDomains {
			ok = ok || DomainMatch(h, d)
		}
		if !ok {
			return false
		}
	}
	for _, d := range req.BlockedDomains {
		if DomainMatch(h, d) {
			return false
		}
	}
	return true
}

// filterOutcome removes the hits the domain filters exclude and adds
// Claude Code's note on how many were left out.
func filterOutcome(o SearchOutcome, req SearchRequest) SearchOutcome {
	if len(req.AllowedDomains) == 0 && len(req.BlockedDomains) == 0 {
		return o
	}
	left := 0
	for i, it := range o.Items {
		if !it.IsHits {
			continue
		}
		kept := make([]Hit, 0, len(it.Hits))
		for _, h := range it.Hits {
			if keep(h.URL, req) {
				kept = append(kept, h)
			} else {
				left++
			}
		}
		o.Items[i].Hits = kept
	}
	if left > 0 {
		o.Items = append(o.Items, SearchItem{Text: LeftOutText(left)})
	}
	return o
}

// LeftOutText notes hits removed by the domain filters.
func LeftOutText(n int) string {
	if n == 1 {
		return "1 result left out by allowed_domains or blocked_domains."
	}
	return fmt.Sprintf("%d results left out by allowed_domains or blocked_domains.", n)
}

// APISearcher searches through a search API (Brave, Tavily, SearXNG).
type APISearcher struct {
	Backend string // brave | tavily | searxng
	// URL is the endpoint (defaults per backend; required for searxng:
	// the instance's base URL).
	URL    string
	APIKey string
	// Count is the number of results asked for (default 10).
	Count  int
	Client func(ctx context.Context) *http.Client
}

// Name implements Searcher.
func (a *APISearcher) Name() string { return a.Backend }

// Search implements Searcher.
func (a *APISearcher) Search(ctx context.Context, req SearchRequest) (SearchOutcome, error) {
	count := a.Count
	if count <= 0 {
		count = 10
	}
	var hits []Hit
	var err error
	switch a.Backend {
	case "brave":
		hits, err = a.brave(ctx, req.Query, count)
	case "tavily":
		hits, err = a.tavily(ctx, req, count)
	case "searxng":
		hits, err = a.searxng(ctx, req.Query, count)
	default:
		err = fmt.Errorf("unknown search backend %q", a.Backend)
	}
	if err != nil {
		return SearchOutcome{}, err
	}
	if hits == nil {
		hits = []Hit{}
	}
	out := SearchOutcome{Query: req.Query, SearchCount: 1,
		Items: []SearchItem{{ToolUseID: "search-service-1", Hits: hits, IsHits: true}}}
	return filterOutcome(out, req), nil
}

func (a *APISearcher) client(ctx context.Context) *http.Client {
	if a.Client != nil {
		if c := a.Client(ctx); c != nil {
			return c
		}
	}
	return http.DefaultClient
}

func (a *APISearcher) do(req *http.Request, dst any) error {
	resp, err := a.client(req.Context()).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		msg := strings.TrimSpace(string(body))
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return fmt.Errorf("%s search API returned HTTP %d: %s", a.Backend, resp.StatusCode, msg)
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return fmt.Errorf("%s search API: bad response: %w", a.Backend, err)
	}
	return nil
}

func (a *APISearcher) brave(ctx context.Context, q string, count int) ([]Hit, error) {
	endpoint := a.URL
	if endpoint == "" {
		endpoint = "https://api.search.brave.com/res/v1/web/search"
	}
	if a.APIKey == "" {
		return nil, errors.New("brave search needs an API key (web.search.api_key_env, default BRAVE_API_KEY)")
	}
	u := endpoint + "?" + url.Values{"q": {q}, "count": {fmt.Sprint(min(count, 20))}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Subscription-Token", a.APIKey)
	var r struct {
		Web struct {
			Results []Hit `json:"results"`
		} `json:"web"`
	}
	if err := a.do(req, &r); err != nil {
		return nil, err
	}
	return r.Web.Results, nil
}

func (a *APISearcher) tavily(ctx context.Context, sr SearchRequest, count int) ([]Hit, error) {
	endpoint := a.URL
	if endpoint == "" {
		endpoint = "https://api.tavily.com/search"
	}
	if a.APIKey == "" {
		return nil, errors.New("tavily search needs an API key (web.search.api_key_env, default TAVILY_API_KEY)")
	}
	body := map[string]any{"query": sr.Query, "max_results": count}
	if len(sr.AllowedDomains) > 0 {
		body["include_domains"] = sr.AllowedDomains
	}
	if len(sr.BlockedDomains) > 0 {
		body["exclude_domains"] = sr.BlockedDomains
	}
	payload, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+a.APIKey)
	var r struct {
		Results []Hit `json:"results"`
	}
	if err := a.do(req, &r); err != nil {
		return nil, err
	}
	return r.Results, nil
}

func (a *APISearcher) searxng(ctx context.Context, q string, count int) ([]Hit, error) {
	if a.URL == "" {
		return nil, errors.New("searxng search needs the instance URL (web.search.url or SXH_SEARXNG_URL)")
	}
	u := strings.TrimSuffix(a.URL, "/") + "/search?" + url.Values{"q": {q}, "format": {"json"}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if a.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+a.APIKey)
	}
	var r struct {
		Results []Hit `json:"results"`
	}
	if err := a.do(req, &r); err != nil {
		return nil, err
	}
	if len(r.Results) > count {
		r.Results = r.Results[:count]
	}
	return r.Results, nil
}

func parseHTTPURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("not an http(s) URL")
	}
	if u.Path == "" {
		u.Path = "/"
	}
	u.User = nil
	return u, nil
}
