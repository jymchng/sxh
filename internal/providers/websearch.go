package providers

import "context"

// Provider-side web search (web_search, docs/cc-parity/web-tools.md).
//
// Claude Code's WebSearch runs a side request on the Anthropic Messages
// API with the server tool web_search_20250305 forced through
// tool_choice; the response holds server_tool_use blocks (the queries),
// web_search_tool_result blocks (the hits or an error code) and text.
// Adapters that can search implement WebSearcher and report those blocks
// in order: the Anthropic adapter with that server tool, the
// OpenAI-compatible adapter with chat completions' web_search_options.

// WebSearchRequest is one side search request.
type WebSearchRequest struct {
	Model  string
	System string
	// Prompt is the user message ("Perform a web search for the query:
	// ..."); Query the query itself (adapters without a server tool
	// report it as the server_tool_use block).
	Prompt         string
	Query          string
	AllowedDomains []string
	BlockedDomains []string
	// MaxUses bounds the searches of the request (Anthropic max_uses).
	MaxUses   int
	MaxTokens int
}

// Web search block types (WebSearchBlock.Type).
const (
	BlockServerToolUse   = "server_tool_use"
	BlockWebSearchResult = "web_search_tool_result"
	BlockText            = "text"
)

// WebSearchHit is one search result.
type WebSearchHit struct {
	Title string
	URL   string
}

// WebSearchBlock is one content block of a search response, in order.
type WebSearchBlock struct {
	Type      string
	ToolUseID string
	// Query is the query of a server_tool_use block.
	Query string
	// Hits and ErrorCode belong to a web_search_tool_result block.
	Hits      []WebSearchHit
	ErrorCode string
	// Text is the text of a text block.
	Text string
}

// WebSearchResponse is the outcome of a side search request.
type WebSearchResponse struct {
	Blocks []WebSearchBlock
	Usage  *Usage
}

// WebSearcher is implemented by adapters that can run a provider-side
// web search.
type WebSearcher interface {
	WebSearch(ctx context.Context, req WebSearchRequest) (WebSearchResponse, error)
}

// WebSearcherOf returns the searcher behind p (the primary adapter of a
// WithFallback), if it can search.
func WebSearcherOf(p Provider) (WebSearcher, bool) {
	for p != nil {
		if s, ok := p.(WebSearcher); ok {
			return s, true
		}
		w, ok := p.(*WithFallback)
		if !ok {
			return nil, false
		}
		p = w.Primary
	}
	return nil, false
}
