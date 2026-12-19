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
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/config"
)

// Search backends described in settings (owner decision 2026-12-19,
// docs/differences-from-cc.md, "WebSearch backends: any search engine"):
// "http" (any JSON search API), "command" (a helper program) and "mcp"
// (an MCP server's search tool). brave, tavily and searxng are presets
// of "http".

// DefaultSearchCount is the number of results a search API is asked
// for and the number kept.
const DefaultSearchCount = 10

// DefaultSearchTimeout bounds one search of the http, command and mcp
// backends.
const DefaultSearchTimeout = 30 * time.Second

// maxSearchBody caps a search API's answer and a helper's output.
const maxSearchBody = 8 << 20

// HTTPSpec describes a search API (config.WebSearchHTTP, resolved).
type HTTPSpec struct {
	Method     string
	URL        string
	Headers    map[string]string
	Body       json.RawMessage
	Results    string
	Title      string
	URLField   string
	Snippet    string
	SiteFilter string
}

// Preset is a built-in search API: its spec and its rules.
type Preset struct {
	Spec HTTPSpec
	// DefaultURL is {url} when web.search.url is empty.
	DefaultURL string
	// KeyEnv is the default variable of {api_key}.
	KeyEnv string
	// NeedKey and NeedURL are the errors when the key or the URL is
	// missing ("" = optional).
	NeedKey, NeedURL string
	// MaxCount caps {count} (0 = no cap).
	MaxCount int
}

// Presets are brave, tavily and searxng, as sxh called them before
// they became presets (same requests, same errors).
var Presets = map[string]Preset{
	"brave": {
		Spec: HTTPSpec{
			Method:  http.MethodGet,
			URL:     "{url}?q={query}&count={count}",
			Headers: map[string]string{"Accept": "application/json", "X-Subscription-Token": "{api_key}"},
			Results: "web.results", Title: "title", URLField: "url", Snippet: "description",
		},
		DefaultURL: "https://api.search.brave.com/res/v1/web/search",
		KeyEnv:     "BRAVE_API_KEY",
		NeedKey:    "brave search needs an API key (web.search.api_key_env, default BRAVE_API_KEY)",
		MaxCount:   20,
	},
	"tavily": {
		Spec: HTTPSpec{
			Method:  http.MethodPost,
			URL:     "{url}",
			Headers: map[string]string{"Content-Type": "application/json", "Authorization": "Bearer {api_key}"},
			Body:    json.RawMessage(`{"query":"{query}","max_results":"{count}","include_domains":"{allowed_domains}","exclude_domains":"{blocked_domains}"}`),
			Results: "results", Title: "title", URLField: "url", Snippet: "content",
		},
		DefaultURL: "https://api.tavily.com/search",
		KeyEnv:     "TAVILY_API_KEY",
		NeedKey:    "tavily search needs an API key (web.search.api_key_env, default TAVILY_API_KEY)",
	},
	"searxng": {
		Spec: HTTPSpec{
			Method:  http.MethodGet,
			URL:     "{url}/search?q={query}&format=json",
			Headers: map[string]string{"Accept": "application/json", "Authorization": "Bearer {api_key}"},
			Results: "results", Title: "title", URLField: "url", Snippet: "content",
		},
		KeyEnv:  "SXH_SEARXNG_API_KEY",
		NeedURL: "searxng search needs the instance URL (web.search.url or SXH_SEARXNG_URL)",
	},
}

// SpecFromConfig overlays settings on a base spec: every field set in
// c replaces the base's, headers are merged by name.
func SpecFromConfig(base HTTPSpec, c *config.WebSearchHTTP) HTTPSpec {
	if c == nil {
		return base
	}
	out := base
	if c.Method != "" {
		out.Method = strings.ToUpper(c.Method)
	}
	if c.URL != "" {
		out.URL = c.URL
	}
	if len(c.Headers) > 0 {
		h := make(map[string]string, len(base.Headers)+len(c.Headers))
		for k, v := range base.Headers {
			h[k] = v
		}
		for k, v := range c.Headers {
			h[k] = v
		}
		out.Headers = h
	}
	if t := strings.TrimSpace(string(c.Body)); t != "" && t != "null" {
		out.Body = c.Body
	}
	if c.Results != "" {
		out.Results = c.Results
	}
	if f := c.Fields; f != nil {
		if f.Title != "" {
			out.Title = f.Title
		}
		if f.URL != "" {
			out.URLField = f.URL
		}
		if f.Snippet != "" {
			out.Snippet = f.Snippet
		}
	}
	if c.SiteFilter != "" {
		out.SiteFilter = c.SiteFilter
	}
	return out
}

// HTTPSearcher runs searches against a search API described by a spec.
type HTTPSearcher struct {
	// Backend names it ("http", "brave", ...).
	Backend string
	Spec    HTTPSpec
	// BaseURL is {url}; APIKey is {api_key}.
	BaseURL string
	APIKey  string
	// NeedKey, NeedURL and MaxCount as in Preset.
	NeedKey, NeedURL string
	MaxCount         int
	// Count is the number of results asked for and kept (default 10).
	Count int
	// Lookup expands ${NAME} (the session's environment).
	Lookup  func(string) (string, bool)
	Timeout time.Duration
	Client  func(ctx context.Context) *http.Client
}

// Name implements Searcher.
func (h *HTTPSearcher) Name() string { return h.Backend }

func (h *HTTPSearcher) count() int {
	n := h.Count
	if n <= 0 {
		n = DefaultSearchCount
	}
	return n
}

// Search implements Searcher.
func (h *HTTPSearcher) Search(ctx context.Context, req SearchRequest) (SearchOutcome, error) {
	hits, err := h.hits(ctx, req)
	if err != nil {
		return SearchOutcome{}, err
	}
	return apiOutcome(req, hits), nil
}

// apiOutcome is the outcome of one search API call, filtered by the
// call's domains (Claude Code's search-service shape).
func apiOutcome(req SearchRequest, hits []Hit) SearchOutcome {
	if hits == nil {
		hits = []Hit{}
	}
	out := SearchOutcome{Query: req.Query, SearchCount: 1,
		Items: []SearchItem{{ToolUseID: "search-service-1", Hits: hits, IsHits: true}}}
	return filterOutcome(out, req)
}

func (h *HTTPSearcher) hits(ctx context.Context, sr SearchRequest) ([]Hit, error) {
	if h.NeedURL != "" && strings.TrimSpace(h.BaseURL) == "" {
		return nil, errors.New(h.NeedURL)
	}
	if h.NeedKey != "" && h.APIKey == "" {
		return nil, errors.New(h.NeedKey)
	}
	count := h.count()
	asked := count
	if h.MaxCount > 0 {
		asked = min(asked, h.MaxCount)
	}
	t := templateVars{query: siteQuery(sr, h.Spec.SiteFilter), count: asked, url: strings.TrimSuffix(strings.TrimSpace(h.BaseURL), "/"),
		apiKey: h.APIKey, allowed: sr.AllowedDomains, blocked: sr.BlockedDomains, lookup: h.Lookup}
	target, err := t.expand(h.Spec.URL, url.QueryEscape)
	if err != nil {
		return nil, fmt.Errorf("%s search: url: %w", h.Backend, err)
	}
	if _, err := parseHTTPURL(target); err != nil {
		return nil, fmt.Errorf("%s search: the URL %q is not an http(s) URL", h.Backend, redactURL(target))
	}
	method := strings.ToUpper(h.Spec.Method)
	if method == "" {
		method = http.MethodGet
	}
	var body io.Reader
	if method == http.MethodPost {
		b, err := t.body(h.Spec.Body)
		if err != nil {
			return nil, fmt.Errorf("%s search: body: %w", h.Backend, err)
		}
		body = bytes.NewReader(b)
	}
	timeout := h.Timeout
	if timeout <= 0 {
		timeout = DefaultSearchTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, err
	}
	for name, v := range h.Spec.Headers {
		if strings.Contains(v, "{api_key}") && h.APIKey == "" {
			continue // an optional key that is not set
		}
		val, err := t.expand(v, nil)
		if err != nil {
			return nil, fmt.Errorf("%s search: header %s: %w", h.Backend, name, err)
		}
		req.Header.Set(name, val)
	}
	if req.Header.Get("Accept") == "" {
		req.Header.Set("Accept", "application/json")
	}
	if method == http.MethodPost && req.Header.Get("Content-Type") == "" && looksJSON(h.Spec.Body) {
		req.Header.Set("Content-Type", "application/json")
	}
	raw, err := h.do(req)
	if err != nil {
		return nil, err
	}
	var doc any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("%s search API: bad response: %w", h.Backend, err)
	}
	hits, err := HitsAt(doc, h.Spec.Results, h.Spec.Title, h.Spec.URLField, h.Spec.Snippet)
	if err != nil {
		return nil, fmt.Errorf("%s search API: %w", h.Backend, err)
	}
	if len(hits) > count {
		hits = hits[:count]
	}
	return hits, nil
}

func (h *HTTPSearcher) do(req *http.Request) ([]byte, error) {
	client := http.DefaultClient
	if h.Client != nil {
		if c := h.Client(req.Context()); c != nil {
			client = c
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s search API: %w", h.Backend, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSearchBody+1))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		msg := strings.TrimSpace(string(body))
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return nil, fmt.Errorf("%s search API returned HTTP %d: %s", h.Backend, resp.StatusCode, msg)
	}
	if len(body) > maxSearchBody {
		return nil, fmt.Errorf("%s search API: the answer is larger than %d MB", h.Backend, maxSearchBody>>20)
	}
	return body, nil
}

func looksJSON(b json.RawMessage) bool {
	t := bytes.TrimSpace(b)
	return len(t) > 0 && t[0] == '{'
}

// redactURL removes credentials from a URL shown in an error.
func redactURL(s string) string {
	if u, err := url.Parse(s); err == nil && u.User != nil {
		return u.Redacted()
	}
	return s
}

// siteQuery adds allowed_domains to the query as filter terms.
func siteQuery(sr SearchRequest, filter string) string {
	if filter == "" || len(sr.AllowedDomains) == 0 {
		return sr.Query
	}
	terms := make([]string, 0, len(sr.AllowedDomains))
	for _, d := range sr.AllowedDomains {
		terms = append(terms, strings.ReplaceAll(filter, "{domain}", d))
	}
	return sr.Query + " " + strings.Join(terms, " OR ")
}

// templateVars fills the placeholders of a template.
type templateVars struct {
	query            string
	count            int
	url, apiKey      string
	allowed, blocked []string
	lookup           func(string) (string, bool)
}

var searchPlaceholder = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}|\{(query|count|url|api_key)\}`)

// expand replaces {query}, {count}, {url}, {api_key} and ${NAME}; esc,
// when set, escapes the values of {query}, {api_key} and ${NAME} (a
// URL's query string).
func (t templateVars) expand(s string, esc func(string) string) (string, error) {
	var missing []string
	out := searchPlaceholder.ReplaceAllStringFunc(s, func(m string) string {
		sub := searchPlaceholder.FindStringSubmatch(m)
		var v string
		escape := true
		switch {
		case sub[1] != "":
			got, ok := "", false
			if t.lookup != nil {
				got, ok = t.lookup(sub[1])
			}
			if !ok || got == "" {
				missing = append(missing, sub[1])
			}
			v = got
		case sub[2] == "query":
			v = t.query
		case sub[2] == "count":
			v, escape = strconv.Itoa(t.count), false
		case sub[2] == "url":
			v, escape = t.url, false
		case sub[2] == "api_key":
			v = t.apiKey
		}
		if esc != nil && escape {
			v = esc(v)
		}
		return v
	})
	if len(missing) > 0 {
		return "", fmt.Errorf("${%s} is not set in the environment", strings.Join(missing, "}, ${"))
	}
	return out, nil
}

// body renders a JSON template (object or string).
func (t templateVars) body(raw json.RawMessage) ([]byte, error) {
	if !looksJSON(raw) {
		var text string
		if len(bytes.TrimSpace(raw)) == 0 {
			return nil, nil
		}
		if err := json.Unmarshal(raw, &text); err != nil {
			return nil, err
		}
		s, err := t.expand(text, nil)
		return []byte(s), err
	}
	v, err := t.Value(raw)
	if err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

// Value renders a JSON object template: string leaves are templates,
// "{count}" becomes a number, "{allowed_domains}"/"{blocked_domains}"
// arrays (the key is left out when the array is empty).
func (t templateVars) Value(raw json.RawMessage) (any, error) {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	return t.fill(v)
}

func (t templateVars) fill(v any) (any, error) {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			if s, ok := e.(string); ok && (s == "{allowed_domains}" || s == "{blocked_domains}") {
				list := t.allowed
				if s == "{blocked_domains}" {
					list = t.blocked
				}
				if len(list) > 0 {
					out[k] = list
				}
				continue
			}
			f, err := t.fill(e)
			if err != nil {
				return nil, err
			}
			out[k] = f
		}
		return out, nil
	case []any:
		out := make([]any, 0, len(x))
		for _, e := range x {
			f, err := t.fill(e)
			if err != nil {
				return nil, err
			}
			out = append(out, f)
		}
		return out, nil
	case string:
		switch x {
		case "{count}":
			return t.count, nil
		case "{allowed_domains}":
			return nonNil(t.allowed), nil
		case "{blocked_domains}":
			return nonNil(t.blocked), nil
		}
		return t.expand(x, nil)
	}
	return v, nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// HitsAt reads the hits of a decoded JSON answer: the array at the
// results path, and each hit's title, URL and snippet at their paths.
// A hit without a URL is skipped.
func HitsAt(doc any, results, title, urlPath, snippet string) ([]Hit, error) {
	arr, err := lookupPath(doc, results)
	if err != nil {
		return nil, err
	}
	list, ok := arr.([]any)
	if !ok {
		if arr == nil {
			return []Hit{}, nil
		}
		return nil, fmt.Errorf("results path %q is not an array in the answer", results)
	}
	if title == "" {
		title = "title"
	}
	if urlPath == "" {
		urlPath = "url"
	}
	out := make([]Hit, 0, len(list))
	for _, item := range list {
		u := stringAt(item, urlPath)
		if u == "" {
			continue
		}
		out = append(out, Hit{Title: stringAt(item, title), URL: u, Snippet: stringAt(item, snippet)})
	}
	return out, nil
}

func lookupPath(doc any, path string) (any, error) {
	steps, err := config.ParseJSONPath(path)
	if err != nil {
		return nil, err
	}
	cur := doc
	for _, s := range steps {
		switch c := cur.(type) {
		case map[string]any:
			if s.Key == "" {
				return nil, fmt.Errorf("results path %q not found in the answer", path)
			}
			next, ok := c[s.Key]
			if !ok {
				return nil, fmt.Errorf("results path %q not found in the answer", path)
			}
			cur = next
		case []any:
			if s.Key != "" || s.Index >= len(c) {
				return nil, fmt.Errorf("results path %q not found in the answer", path)
			}
			cur = c[s.Index]
		default:
			return nil, fmt.Errorf("results path %q not found in the answer", path)
		}
	}
	return cur, nil
}

func stringAt(doc any, path string) string {
	if path == "" {
		return ""
	}
	v, err := lookupPath(doc, path)
	if err != nil || v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case float64, bool:
		return fmt.Sprint(x)
	}
	return ""
}

// CommandSearcher runs a helper program for each search: it reads
// {"query","allowed_domains","blocked_domains","count"} on stdin and
// prints {"results":[{"title","url","snippet"}]} or {"error":"..."}.
// It is set only in the daemon's settings (user, managed or flag
// settings), never by a project, as apiKeyHelper.
type CommandSearcher struct {
	Command string
	Count   int
	Timeout time.Duration
	// Env is the helper's environment (nil = the daemon's).
	Env func() []string
}

// Name implements Searcher.
func (c *CommandSearcher) Name() string { return "command" }

// Search implements Searcher.
func (c *CommandSearcher) Search(ctx context.Context, req SearchRequest) (SearchOutcome, error) {
	count := c.Count
	if count <= 0 {
		count = DefaultSearchCount
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = DefaultSearchTimeout
	}
	in, _ := json.Marshal(map[string]any{"query": req.Query, "allowed_domains": nonNil(req.AllowedDomains),
		"blocked_domains": nonNil(req.BlockedDomains), "count": count})
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, "/bin/sh", "-c", c.Command)
	if c.Env != nil {
		cmd.Env = c.Env()
	}
	cmd.Stdin = bytes.NewReader(in)
	var stdout, stderr capped
	stdout.max, stderr.max = maxSearchBody, 4096
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	if ctx.Err() != nil {
		return SearchOutcome{}, ctx.Err()
	}
	if cctx.Err() == context.DeadlineExceeded {
		return SearchOutcome{}, fmt.Errorf("search command timed out after %s", timeout)
	}
	errText := strings.TrimSpace(stderr.buf.String())
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			if errText == "" {
				errText = strings.TrimSpace(stdout.buf.String())
			}
			return SearchOutcome{}, fmt.Errorf("search command exited with status %d: %s", exit.ExitCode(), clip(errText, 300))
		}
		return SearchOutcome{}, fmt.Errorf("search command: %w", err)
	}
	if stdout.over {
		return SearchOutcome{}, fmt.Errorf("search command: output larger than %d MB", maxSearchBody>>20)
	}
	var out struct {
		Results []struct {
			Title   string `json:"title"`
			URL     string `json:"url"`
			Snippet string `json:"snippet"`
		} `json:"results"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(stdout.buf.Bytes(), &out); err != nil {
		return SearchOutcome{}, fmt.Errorf("search command: its output is not JSON {\"results\":[...]}: %v", err)
	}
	if out.Error != "" {
		return SearchOutcome{}, fmt.Errorf("search command: %s", clip(out.Error, 300))
	}
	hits := make([]Hit, 0, len(out.Results))
	for _, r := range out.Results {
		if strings.TrimSpace(r.URL) == "" {
			continue
		}
		hits = append(hits, Hit{Title: strings.TrimSpace(r.Title), URL: strings.TrimSpace(r.URL), Snippet: strings.TrimSpace(r.Snippet)})
	}
	if len(hits) > count {
		hits = hits[:count]
	}
	return apiOutcome(req, hits), nil
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// capped is a writer that keeps at most max bytes.
type capped struct {
	buf  bytes.Buffer
	max  int
	over bool
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.max - c.buf.Len(); room > 0 {
		if len(p) > room {
			c.buf.Write(p[:room])
			c.over = true
		} else {
			c.buf.Write(p)
		}
	} else if len(p) > 0 {
		c.over = true
	}
	return len(p), nil
}

// MCPCaller calls a tool of an MCP server the session sees: its text
// content, its structured content, and whether it reported an error.
type MCPCaller func(ctx context.Context, server, tool string, args json.RawMessage) (texts []string, structured json.RawMessage, isError bool, err error)

// MCPSearcher runs searches through an MCP server's tool.
type MCPSearcher struct {
	Server, Tool string
	// Arguments is the tool input template (default {"query":"{query}"}).
	Arguments json.RawMessage
	Results   string
	Title     string
	URLField  string
	Snippet   string
	Count     int
	Timeout   time.Duration
	Call      MCPCaller
}

// Name implements Searcher.
func (m *MCPSearcher) Name() string { return "mcp" }

// Search implements Searcher.
func (m *MCPSearcher) Search(ctx context.Context, req SearchRequest) (SearchOutcome, error) {
	if m.Call == nil {
		return SearchOutcome{}, errors.New("mcp search: MCP is not available in this session")
	}
	count := m.Count
	if count <= 0 {
		count = DefaultSearchCount
	}
	tmpl := m.Arguments
	if len(bytes.TrimSpace(tmpl)) == 0 || string(bytes.TrimSpace(tmpl)) == "null" {
		tmpl = json.RawMessage(`{"query":"{query}"}`)
	}
	t := templateVars{query: req.Query, count: count, allowed: req.AllowedDomains, blocked: req.BlockedDomains}
	v, err := t.Value(tmpl)
	if err != nil {
		return SearchOutcome{}, fmt.Errorf("mcp search: arguments: %w", err)
	}
	args, _ := json.Marshal(v)
	timeout := m.Timeout
	if timeout <= 0 {
		timeout = DefaultSearchTimeout
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	texts, structured, isErr, err := m.Call(cctx, m.Server, m.Tool, args)
	if err != nil {
		if ctx.Err() != nil {
			return SearchOutcome{}, ctx.Err()
		}
		return SearchOutcome{}, fmt.Errorf("mcp search (%s/%s): %w", m.Server, m.Tool, err)
	}
	joined := strings.TrimSpace(strings.Join(texts, "\n"))
	if isErr {
		return SearchOutcome{}, fmt.Errorf("mcp search (%s/%s) failed: %s", m.Server, m.Tool, clip(joined, 300))
	}
	hits := m.read(structured, joined)
	if len(hits) > count {
		hits = hits[:count]
	}
	return apiOutcome(req, hits), nil
}

// read takes the hits from structured content, else from text that is
// JSON, else from the links in the text.
func (m *MCPSearcher) read(structured json.RawMessage, text string) []Hit {
	results := m.Results
	if results == "" {
		results = "results"
	}
	for _, raw := range [][]byte{structured, []byte(text)} {
		var doc any
		if len(bytes.TrimSpace(raw)) == 0 || json.Unmarshal(raw, &doc) != nil {
			continue
		}
		snippet := m.Snippet
		if snippet == "" {
			snippet = "content"
		}
		if hits, err := HitsAt(doc, results, m.Title, m.URLField, snippet); err == nil && len(hits) > 0 {
			return hits
		}
		if hits, err := HitsAt(doc, "", m.Title, m.URLField, snippet); err == nil && len(hits) > 0 {
			return hits // the answer is the array itself
		}
	}
	return LinksIn(text)
}

var (
	mdLink  = regexp.MustCompile(`\[([^\]\n]{1,300})\]\((https?://[^)\s]+)\)`)
	bareURL = regexp.MustCompile(`https?://[^\s<>"')\]]+`)
)

// LinksIn takes the links of a text: Markdown links with their text as
// the title, then bare URLs with the rest of their line (or the line
// before) as the title. Each URL once.
func LinksIn(text string) []Hit {
	seen := map[string]bool{}
	var out []Hit
	for _, m := range mdLink.FindAllStringSubmatch(text, -1) {
		if !seen[m[2]] {
			seen[m[2]] = true
			out = append(out, Hit{Title: strings.TrimSpace(m[1]), URL: m[2]})
		}
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		for _, u := range bareURL.FindAllString(line, -1) {
			u = strings.TrimRight(u, ".,;:")
			if seen[u] {
				continue
			}
			seen[u] = true
			title := strings.TrimSpace(strings.Trim(strings.Replace(line, u, "", 1), " -:|*\t"))
			for _, p := range []string{"URL", "Url", "url", "Link", "link"} {
				title = strings.TrimSpace(strings.TrimPrefix(title, p))
			}
			title = strings.TrimSpace(strings.Trim(title, " -:|*\t"))
			if title == "" && i > 0 {
				title = strings.TrimSpace(strings.Trim(lines[i-1], " -:|*#\t"))
				title = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(title, "Title"), ":"))
			}
			out = append(out, Hit{Title: title, URL: u})
		}
	}
	return out
}
