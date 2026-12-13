package web

import (
	"context"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

type fakeWebSearcher struct{ resp providers.WebSearchResponse }

func (f fakeWebSearcher) WebSearch(context.Context, providers.WebSearchRequest) (providers.WebSearchResponse, error) {
	return f.resp, nil
}

// Fact 15:7: a search a model request ran reports that request's usage
// with at least one search per search block, and the tool tells its
// caller.
func TestProviderSearchReportsUsage(t *testing.T) {
	blocks := []providers.WebSearchBlock{
		{Type: providers.BlockServerToolUse, ToolUseID: "a", Query: "q"},
		{Type: providers.BlockWebSearchResult, ToolUseID: "a", Hits: []providers.WebSearchHit{{Title: "T", URL: "https://example.com/"}}},
	}
	p := &ProviderSearcher{Backend: "anthropic", Model: "claude-x", S: fakeWebSearcher{providers.WebSearchResponse{Blocks: blocks, Usage: &providers.Usage{InputTokens: 7}}}}
	o, err := p.Search(context.Background(), SearchRequest{Query: "q"})
	if err != nil {
		t.Fatal(err)
	}
	if o.Usage == nil || o.Usage.InputTokens != 7 || o.Usage.WebSearchRequests != 1 || o.Model != "claude-x" {
		t.Fatalf("usage %+v model %q", o.Usage, o.Model)
	}
	// The server's own count wins when it is larger; no usage at all
	// still counts the searches.
	p.S = fakeWebSearcher{providers.WebSearchResponse{Blocks: blocks, Usage: &providers.Usage{WebSearchRequests: 4}}}
	if o, _ = p.Search(context.Background(), SearchRequest{Query: "q"}); o.Usage.WebSearchRequests != 4 {
		t.Fatalf("server count: %+v", o.Usage)
	}
	p.S = fakeWebSearcher{providers.WebSearchResponse{Blocks: blocks}}
	if o, _ = p.Search(context.Background(), SearchRequest{Query: "q"}); o.Usage == nil || o.Usage.WebSearchRequests != 1 {
		t.Fatalf("no usage: %+v", o.Usage)
	}
	var told []SearchOutcome
	tool := &SearchTool{Searcher: p, Searched: func(_ context.Context, o SearchOutcome) { told = append(told, o) }}
	if _, err := tool.Execute(context.Background(), []byte(`{"query":"what is new"}`)); err != nil {
		t.Fatal(err)
	}
	if len(told) != 1 || told[0].Usage.WebSearchRequests != 1 {
		t.Fatalf("told %+v", told)
	}
}
