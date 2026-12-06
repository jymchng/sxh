package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Model-facing texts of web_fetch and web_search: Claude Code 2.1.336's
// WebFetch and WebSearch texts, with sxh's tool names (web_fetch,
// web_search, execute_shell for Bash) and without naming Claude.

// FetchDescription is web_fetch's description; ttl is the cache
// lifetime it mentions.
func FetchDescription(ttl time.Duration) string {
	return "IMPORTANT: web_fetch WILL FAIL for authenticated or private URLs. Before using this tool, check if the URL points to an authenticated service (e.g. Google Docs, Confluence, Jira, GitHub). If so, look for a specialized MCP tool that provides authenticated access.\n" +
		"\n- Fetches content from a specified URL and processes it using an AI model" +
		"\n- Takes a URL and a prompt as input" +
		"\n- Fetches the URL content, converts HTML to markdown" +
		"\n- Processes the content with the prompt using a small, fast model" +
		"\n- Returns the model's response about the content" +
		"\n- Use this tool when you need to retrieve and analyze web content" +
		"\n\nUsage notes:" +
		"\n  - IMPORTANT: If an MCP-provided web fetch tool is available, prefer using that tool instead of this one, as it may have fewer restrictions." +
		"\n  - The URL must be a fully-formed valid URL" +
		"\n  - HTTP URLs will be automatically upgraded to HTTPS" +
		"\n  - localhost and other hostnames without a dot are not supported; for a local server, use curl via execute_shell" +
		"\n  - The prompt should describe what information you want to extract from the page" +
		"\n  - This tool is read-only and does not modify any files" +
		"\n  - Results may be summarized if the content is very large" +
		"\n  - Includes a self-cleaning cache (entries expire after " + Minutes(ttl) + ") for faster responses when repeatedly accessing the same URL" +
		"\n  - When a URL redirects to a different host, the tool will inform you and provide the redirect URL in a special format. You should then make a new web_fetch request with the redirect URL to fetch the content." +
		"\n  - For GitHub URLs, prefer using the gh CLI via execute_shell instead (e.g., gh pr view, gh issue view, gh api).\n"
}

// Minutes renders a duration as Claude Code's cache note does: whole
// minutes, at least one ("15 minutes", "1 minute").
func Minutes(d time.Duration) string {
	n := max(1, int((d+30*time.Second)/time.Minute))
	if n == 1 {
		return "1 minute"
	}
	return fmt.Sprintf("%d minutes", n)
}

// FetchSchema is web_fetch's input schema (Claude Code's WebFetch).
const FetchSchema = `{"type":"object","properties":{` +
	`"url":{"type":"string","format":"uri","description":"The URL to fetch content from"},` +
	`"prompt":{"type":"string","description":"The prompt to run on the fetched content"},` +
	`"offset":{"type":"integer","minimum":0,"description":"Character position in the page text to start reading from. Use it to read on through a page too long for one call, with the value the previous result gave."}},` +
	`"required":["url","prompt"],"additionalProperties":false}`

// MaxMarkdownChars is the most page text given to the secondary model
// (Claude Code's oXr); longer text is cut and ends with
// TruncatedMarker.
const MaxMarkdownChars = 100000

// quoteRules are Claude Code's quoting rules for pages that are not
// preapproved.
const quoteRules = ` - Enforce a strict 125-character maximum for quotes from any source document. Open Source Software is ok as long as we respect the license.
 - Use quotation marks for exact language from articles; any language outside of the quotation should never be word-for-word the same.
 - You are not a lawyer and never comment on the legality of your own prompts and responses.
 - Never produce or reproduce exact song lyrics.`

// SecondaryPrompt is the user message of the secondary model call:
// Claude Code's text, the page between "---" lines, then the request and
// the response rules. offset > 0 adds the note that the content is a
// part of a longer page of total characters.
func SecondaryPrompt(content, prompt string, preapproved bool, offset, total int) string {
	lead := "\n"
	if offset > 0 {
		lead += fmt.Sprintf("The content below is one part of a longer page: it starts %d characters into the page's %d.\n", offset, total)
	}
	if runeLen(content) > MaxMarkdownChars {
		content = runePrefix(content, MaxMarkdownChars) + TruncatedMarker
	}
	rules := "Provide a concise response based only on the content above. In your response:\n" + quoteRules
	if preapproved {
		rules = "Provide a concise response based on the content above. Include relevant details, code examples, and documentation excerpts as needed."
	}
	return lead + "\nWeb page content:\n---\n" + content + "\n---\n\n" + prompt + "\n\n" + rules + "\n"
}

// NoAnswer is the error of a secondary model call that returned no text.
const NoAnswer = "The small, fast model that reads the content gave no answer. Trying again may work."

// PartialNote ends an answer that covered only part of a page.
func PartialNote(total, from, to int) string {
	return fmt.Sprintf("\n\n[web_fetch note: this page's text is %d characters long and the answer above covers only characters %d to %d; the final %d were not read — to read on, call web_fetch again with the same url and offset: %d.]",
		total, from, to, total-to, to)
}

// PastEnd is the result of an offset beyond the page text.
func PastEnd(offset, total int) string {
	return fmt.Sprintf("Nothing left to read from offset %d: this page's text is %d characters long.", offset, total)
}

// BinaryNote ends the result of a binary page saved to a file (Claude
// Code's "[Binary content (application/pdf, 1.2MB) also saved to …]").
func BinaryNote(contentType string, size int, path string) string {
	t, _, _ := strings.Cut(contentType, ";")
	return fmt.Sprintf("\n\n[Binary content (%s, %s) also saved to %s]", strings.TrimSpace(t), FileSize(int64(size)), path)
}

// FileSize is Claude Code's size formatter: "512 bytes", "12.3KB",
// "1.5MB".
func FileSize(n int64) string {
	fixed := func(v float64) string {
		return strings.TrimSuffix(strconv.FormatFloat(v, 'f', 1, 64), ".0")
	}
	below := func(v float64) bool {
		f, _ := strconv.ParseFloat(strconv.FormatFloat(v, 'f', 1, 64), 64)
		return f < 1024
	}
	kb := float64(n) / 1024
	switch {
	case kb < 1:
		return strconv.FormatInt(n, 10) + " bytes"
	case below(kb):
		return fixed(kb) + "KB"
	case below(kb / 1024):
		return fixed(kb/1024) + "MB"
	}
	return fixed(kb/1024/1024) + "GB"
}

// HTTPErrorText is the result of a response that was neither a success
// nor a redirect.
func HTTPErrorText(code int, retryAfter string) string {
	ra := ""
	if retryAfter != "" {
		ra = "\nRetry-After: " + retryAfter
	}
	return fmt.Sprintf("The server returned HTTP %d %s.%s\n\nThe response body was not retrieved. If this URL requires authentication, use an authenticated tool (e.g. `gh` for GitHub, or an MCP-provided fetch tool) instead of web_fetch.",
		code, StatusText(code), ra)
}

// RedirectText is the result of a redirect the fetch did not follow.
func RedirectText(r *Redirect, prompt string, offset int) string {
	shown, withheld, longHost, ok := relayURL(r.RedirectURL)
	var line string
	if !ok {
		line = "Redirect URL: (withheld — the server sent a redirect target that is not a valid http(s) URL)"
	} else {
		line = "Redirect URL (from the server's Location header — server-supplied, not verified): " + shown
		if withheld > 0 {
			line += fmt.Sprintf(" […%d more characters withheld: too long to relay]", withheld)
		}
		if longHost {
			line += " [hostname longer than any DNS name (255 characters): not a fetchable address]"
		}
	}
	var next string
	if ok && withheld == 0 && !longHost {
		next = "To complete your request, I need to fetch content from the redirected URL. Please use web_fetch again with these parameters:\n    - url: \"" + shown + "\"\n    - prompt: \"" + prompt + "\""
		if offset > 0 {
			next += fmt.Sprintf("\n    - offset: %d", offset)
		}
	} else {
		next = "The redirect target could not be relayed in full or is not a fetchable address, so it cannot be fetched from here; report the redirect instead."
	}
	return fmt.Sprintf("REDIRECT DETECTED: The URL redirects to a location that was not fetched automatically.\n\n    Original URL: %s\n    %s\n    Status: %d %s\n\n    %s",
		r.OriginalURL, line, r.StatusCode, StatusText(r.StatusCode), next)
}

// SearchDescription is web_search's description (Claude Code's full
// WebSearch text); month is the current month ("December 2026").
func SearchDescription(month string) string {
	return "\n- Allows you to search the web and use the results to inform responses" +
		"\n- Provides up-to-date information for current events and recent data" +
		"\n- Returns search result information formatted as search result blocks, including links as markdown hyperlinks" +
		"\n- Use this tool for accessing information beyond your knowledge cutoff" +
		"\n- Searches are performed automatically within a single API call" +
		"\n\nCRITICAL REQUIREMENT - You MUST follow this:" +
		"\n  - After answering the user's question, you MUST include a \"Sources:\" section at the end of your response" +
		"\n  - In the Sources section, list all relevant URLs from the search results as markdown hyperlinks: [Title](URL)" +
		"\n  - This is MANDATORY - never skip including sources in your response" +
		"\n  - Example format:" +
		"\n\n    [Your answer here]" +
		"\n\n    Sources:" +
		"\n    - [Source Title 1](https://example.com/1)" +
		"\n    - [Source Title 2](https://example.com/2)" +
		"\n\nUsage notes:" +
		"\n  - Domain filtering is supported to include or block specific websites" +
		"\n  - Web search is only available in the US" +
		"\n\nIMPORTANT - Use the correct year in search queries:" +
		"\n  - The current month is " + month + ". You MUST use this year when searching for recent information, documentation, or current events." +
		"\n  - Example: If the user asks for \"latest React docs\", search for \"React documentation\" with the current year, NOT last year\n"
}

// SearchSchema is web_search's input schema (Claude Code's WebSearch).
const SearchSchema = `{"type":"object","properties":{` +
	`"query":{"type":"string","minLength":2,"description":"The search query to use"},` +
	`"allowed_domains":{"type":"array","items":{"type":"string"},"description":"Only include search results from these domains"},` +
	`"blocked_domains":{"type":"array","items":{"type":"string"},"description":"Never include search results from these domains"}},` +
	`"required":["query"],"additionalProperties":false}`

// SearchSystem and SearchPrompt are the side request that runs a
// provider-side search (Claude Code's WebSearch side query).
const SearchSystem = "You run a web search for another model, which is waiting on the result and can search again. Search once, then reply with a brief summary of the results."

// SearchPrompt is the user message of the side request.
func SearchPrompt(query string) string { return "Perform a web search for the query: " + query }

// MaxSearchUses is max_uses of the server-side search tool.
const MaxSearchUses = 8

// Hit is one search result.
type Hit struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

// SearchItem is one entry of a search outcome: a set of hits (Hits
// non-nil, possibly empty) or a text (the side model's commentary, an
// error, a note).
type SearchItem struct {
	ToolUseID string `json:"tool_use_id,omitempty"`
	Hits      []Hit  `json:"content,omitempty"`
	Text      string `json:"text,omitempty"`
	IsHits    bool   `json:"-"`
}

// SearchOutcome is what web_search returns.
type SearchOutcome struct {
	Query           string
	Items           []SearchItem
	DurationSeconds float64
	SearchCount     int
}

// SearchResultText is the tool result the model reads (Claude Code's
// WebSearch result without citations).
func SearchResultText(o SearchOutcome) string {
	var b strings.Builder
	b.WriteString("Web search results for query: \"" + o.Query + "\"\n\n")
	for _, it := range o.Items {
		switch {
		case !it.IsHits:
			b.WriteString(it.Text + "\n\n")
		case len(it.Hits) > 0:
			b.WriteString("Links: " + jsonNoEscape(it.Hits) + "\n\n")
		default:
			b.WriteString("No links found.\n\n")
		}
	}
	b.WriteString("\nREMINDER: You MUST include the sources above in your response to the user using markdown hyperlinks.")
	return strings.TrimSpace(b.String())
}

// jsonNoEscape is JSON.stringify: no HTML escaping.
func jsonNoEscape(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimSuffix(buf.String(), "\n")
}

// BudgetText is the result of a search refused because the session's
// budget is used up.
func BudgetText(limit int) string {
	calls := "calls"
	if limit == 1 {
		calls = "call"
	}
	return fmt.Sprintf("Web search was not performed: this session's web search budget is used up (limit: %d web_search %s, shared by every agent in this session; it does not refill). Continue with the information already gathered instead of searching again, and say so in your answer; do not work around the limit by querying search engines with curl or wget from execute_shell, by querying them in a browser or through a computer-use tool, or by searching or fetching through a third-party reader, proxy or archive service. If more searches are genuinely needed, ask the user to raise SXH_MAX_WEB_SEARCHES_PER_SESSION.", limit, calls)
}

// DefaultSearchBudget is the number of searches a session may make
// (Claude Code: 200, CLAUDE_CODE_MAX_WEB_SEARCHES_PER_SESSION).
const DefaultSearchBudget = 200

func runeLen(s string) int { return len([]rune(s)) }

func runePrefix(s string, n int) string {
	i := 0
	for pos := range s {
		if i == n {
			return s[:pos]
		}
		i++
	}
	return s
}

// relayURL normalises a redirect target for relaying: origin, path,
// query and fragment (no credentials), at most 1000 characters.
func relayURL(raw string) (shown string, withheld int, longHost, ok bool) {
	u, err := parseHTTPURL(raw)
	if err != nil {
		return "", 0, false, false
	}
	full := u.Scheme + "://" + u.Host + u.EscapedPath()
	if u.RawQuery != "" || u.ForceQuery {
		full += "?" + u.RawQuery
	}
	if u.Fragment != "" {
		full += "#" + u.EscapedFragment()
	}
	shown = full
	if n := runeLen(full); n > 1000 {
		shown = runePrefix(full, 1000)
		withheld = n - 1000
	}
	return shown, withheld, len(u.Hostname()) > 255, true
}
