package config

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Web configures WebFetch and WebSearch (docs/configuration.md, "web";
// docs/cc-parity/web-tools.md).
type Web struct {
	Fetch  WebFetch  `json:"fetch"`
	Search WebSearch `json:"search"`
}

// WebFetch configures WebFetch.
type WebFetch struct {
	// Disabled removes the tool (as SXH_DISABLE_WEB_FETCH does).
	Disabled bool `json:"disabled,omitempty"`
	// Provider and Model select the small, fast model that reads the
	// page; empty means the session's provider, and the model named by
	// SXH_ANTHROPIC_DEFAULT_HAIKU_MODEL / ANTHROPIC_DEFAULT_HAIKU_MODEL
	// (then ANTHROPIC_SMALL_FAST_MODEL) for an anthropic provider, else
	// the session's model.
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
	// CacheTTL is how long a fetched page is reused (default 15m;
	// SXH_WEBFETCH_CACHE_TTL_MS overrides it).
	CacheTTL Duration `json:"cache_ttl,omitempty"`
	// SkipPreflight turns off the domain safety check run before each
	// fetch (Claude Code's skipWebFetchPreflight; SXH_SKIP_WEBFETCH_PREFLIGHT
	// also turns it off).
	SkipPreflight bool `json:"skip_preflight,omitempty"`
	// PreflightURL is the domain service, the query up to the host
	// (default https://api.anthropic.com/api/web/domain_info?domain=).
	PreflightURL string `json:"preflight_url,omitempty"`
}

// WebSearch configures WebSearch.
type WebSearch struct {
	// Backend selects how searches run:
	//   ""/"auto"  the session's provider when it is an anthropic one
	//              (the server-side WebSearch tool, as Claude Code),
	//              else a search API whose key or URL is set in the
	//              environment (BRAVE_API_KEY, TAVILY_API_KEY,
	//              SXH_SEARXNG_URL), else no WebSearch tool;
	//   "provider" the provider's own search: anthropic (server tool) or
	//              openai-compatible (web_search_options);
	//   "brave", "tavily", "searxng"  presets of "http" for that API;
	//   "http"     any JSON search API, described by HTTP;
	//   "command"  a helper program (Command), JSON in and out;
	//   "mcp"      an MCP server's search tool (MCP);
	//   "off"      no WebSearch tool.
	// Every backend other than anthropic is an sxh addition (owner
	// decision 2026-12-19, docs/differences-from-cc.md).
	Backend string `json:"backend,omitempty"`
	// Provider and Model select the model of a provider search (default:
	// the session's provider and model).
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
	// URL is the search API endpoint (the instance URL for searxng).
	URL string `json:"url,omitempty"`
	// APIKeyEnv names the variable holding the search API key (default
	// BRAVE_API_KEY, TAVILY_API_KEY or SXH_SEARXNG_API_KEY); "{api_key}"
	// in an HTTP template is its value.
	APIKeyEnv string `json:"api_key_env,omitempty"`
	// Count is the number of results asked for and kept (default 10).
	Count int `json:"count,omitempty"`
	// MaxPerSession caps the searches of a session (default 200;
	// SXH_MAX_WEB_SEARCHES_PER_SESSION overrides it).
	MaxPerSession int `json:"max_per_session,omitempty"`
	// RefillsPerHour is how many searches of the budget come back each
	// hour (Claude Code 2.1.290+: 100 in an interactive session, 0
	// otherwise; SXH_WEB_SEARCH_REFILLS_PER_HOUR overrides it). Nil
	// means that default; 0 turns refilling off.
	RefillsPerHour *int `json:"refills_per_hour,omitempty"`
	// HTTP describes the "http" backend, and overrides fields of a
	// preset (brave, tavily, searxng).
	HTTP *WebSearchHTTP `json:"http,omitempty"`
	// Command is the "command" backend's program, run by the shell as
	// apiKeyHelper is: it reads {"query","allowed_domains",
	// "blocked_domains","count"} on stdin and prints
	// {"results":[{"title","url","snippet"}]} or {"error":"..."}.
	Command string `json:"command,omitempty"`
	// Timeout bounds one search of the http, command and mcp backends
	// (default 30s).
	Timeout Duration `json:"timeout,omitempty"`
	// MCP describes the "mcp" backend.
	MCP *WebSearchMCP `json:"mcp,omitempty"`
}

// WebSearchHTTP is a search API described in settings.
type WebSearchHTTP struct {
	// Method is GET (default) or POST.
	Method string `json:"method,omitempty"`
	// URL is the request URL template: {query} (URL-encoded), {count},
	// {url} (web.search.url, without a trailing slash).
	URL string `json:"url,omitempty"`
	// Headers are sent with every request. Values may hold ${NAME},
	// expanded from the session's environment (never write a key here),
	// and {api_key} (the value of api_key_env). A header whose
	// {api_key} is empty is left out.
	Headers map[string]string `json:"headers,omitempty"`
	// Body is the POST body: a JSON object whose string leaves are
	// templates ("{query}", "{count}" becomes a number,
	// "{allowed_domains}"/"{blocked_domains}" become arrays and their key
	// is left out when empty), or a JSON string sent as text.
	Body json.RawMessage `json:"body,omitempty"`
	// Results is the dotted path of the array of hits ("results",
	// "web.results", "data.items[0].hits").
	Results string `json:"results,omitempty"`
	// Fields are the paths, inside a hit, of its title, url and snippet.
	Fields *WebSearchFields `json:"fields,omitempty"`
	// SiteFilter, when set, adds allowed_domains to the query, each as
	// this template ("site:{domain}"), joined with " OR ". The hits are
	// filtered afterwards in every case.
	SiteFilter string `json:"site_filter,omitempty"`
}

// WebSearchFields are the paths of a hit's fields.
type WebSearchFields struct {
	Title   string `json:"title,omitempty"`
	URL     string `json:"url,omitempty"`
	Snippet string `json:"snippet,omitempty"`
}

// WebSearchMCP is an MCP server's search tool used as WebSearch.
type WebSearchMCP struct {
	// Server and Tool name the server (as configured) and its tool.
	Server string `json:"server,omitempty"`
	Tool   string `json:"tool,omitempty"`
	// Arguments is the tool's input, templated as WebSearchHTTP.Body
	// (default {"query":"{query}"}).
	Arguments json.RawMessage `json:"arguments,omitempty"`
	// Results and Fields read the tool's structured content, or its text
	// when that is JSON; without a match the links in its text are
	// taken.
	Results string           `json:"results,omitempty"`
	Fields  *WebSearchFields `json:"fields,omitempty"`
}

// WebSearchBackends lists the values of web.search.backend.
var WebSearchBackends = []string{"auto", "provider", "brave", "tavily", "searxng", "http", "command", "mcp", "off"}

func init() { RegisterValidator("web", validateWeb) }

func validateWeb(c *Config) error {
	w := c.Web.Search
	known := w.Backend == ""
	for _, b := range WebSearchBackends {
		known = known || w.Backend == b
	}
	if !known {
		return fmt.Errorf("web.search.backend must be one of %s, got %q", strings.Join(WebSearchBackends, ", "), w.Backend)
	}
	if w.MaxPerSession < 0 {
		return fmt.Errorf("web.search.max_per_session must not be negative")
	}
	if w.Count < 0 || w.Count > 100 {
		return fmt.Errorf("web.search.count must be between 1 and 100 (0 means 10), got %d", w.Count)
	}
	if r := w.RefillsPerHour; r != nil && (*r < 0 || *r > 3600) {
		return fmt.Errorf("web.search.refills_per_hour must be between 0 and 3600, got %d", *r)
	}
	if w.Timeout.D() < 0 {
		return fmt.Errorf("web.search.timeout must not be negative")
	}
	if err := validateSearchHTTP(w); err != nil {
		return err
	}
	switch w.Backend {
	case "command":
		if strings.TrimSpace(w.Command) == "" {
			return fmt.Errorf("web.search.command is required when web.search.backend is \"command\"")
		}
	case "mcp":
		if w.MCP == nil || strings.TrimSpace(w.MCP.Server) == "" || strings.TrimSpace(w.MCP.Tool) == "" {
			return fmt.Errorf("web.search.mcp.server and web.search.mcp.tool are required when web.search.backend is \"mcp\"")
		}
		if err := validateTemplateBody("web.search.mcp.arguments", w.MCP.Arguments, true); err != nil {
			return err
		}
	}
	if c.Web.Fetch.CacheTTL.D() < 0 {
		return fmt.Errorf("web.fetch.cache_ttl must not be negative")
	}
	if u := c.Web.Fetch.PreflightURL; u != "" && !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
		return fmt.Errorf("web.fetch.preflight_url must be an http or https URL, got %q", u)
	}
	for _, p := range []string{c.Web.Fetch.Provider, c.Web.Search.Provider} {
		if p == "" {
			continue
		}
		if _, ok := c.Providers.Registry[p]; !ok {
			return fmt.Errorf("web: unknown provider %q", p)
		}
	}
	return nil
}

// validateSearchHTTP checks web.search.http (required for "http").
func validateSearchHTTP(w WebSearch) error {
	h := w.HTTP
	if h == nil {
		if w.Backend == "http" {
			return fmt.Errorf("web.search.http is required when web.search.backend is \"http\" (at least url and results)")
		}
		return nil
	}
	if w.Backend == "http" {
		if strings.TrimSpace(h.URL) == "" {
			return fmt.Errorf("web.search.http.url is required when web.search.backend is \"http\"")
		}
		if strings.TrimSpace(h.Results) == "" {
			return fmt.Errorf("web.search.http.results is required when web.search.backend is \"http\" (the path of the array of hits, for example \"results\")")
		}
	}
	switch strings.ToUpper(h.Method) {
	case "", "GET", "POST":
	default:
		return fmt.Errorf("web.search.http.method must be GET or POST, got %q", h.Method)
	}
	if u := h.URL; u != "" && !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "{url}") {
		return fmt.Errorf("web.search.http.url must be an http or https URL template, got %q", u)
	}
	if err := validateTemplateBody("web.search.http.body", h.Body, false); err != nil {
		return err
	}
	for name, v := range h.Headers {
		if err := checkEnvRefs(v); err != nil {
			return fmt.Errorf("web.search.http.headers.%s: %v", name, err)
		}
	}
	for _, p := range []struct{ key, path string }{{"results", h.Results}, {"fields.title", fieldOf(h.Fields, 0)}, {"fields.url", fieldOf(h.Fields, 1)}, {"fields.snippet", fieldOf(h.Fields, 2)}} {
		if err := CheckJSONPath(p.path); err != nil {
			return fmt.Errorf("web.search.http.%s: %v", p.key, err)
		}
	}
	return nil
}

func fieldOf(f *WebSearchFields, i int) string {
	if f == nil {
		return ""
	}
	return [3]string{f.Title, f.URL, f.Snippet}[i]
}

// validateTemplateBody checks a body or arguments template: a JSON
// object, or (bodies only) a JSON string.
func validateTemplateBody(key string, raw json.RawMessage, objectOnly bool) error {
	t := strings.TrimSpace(string(raw))
	if t == "" || t == "null" {
		return nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return fmt.Errorf("%s: %v", key, err)
	}
	switch v.(type) {
	case map[string]any:
		return nil
	case string:
		if !objectOnly {
			return nil
		}
	}
	if objectOnly {
		return fmt.Errorf("%s must be a JSON object", key)
	}
	return fmt.Errorf("%s must be a JSON object or a string", key)
}

// checkEnvRefs checks the ${NAME} references of a header value.
func checkEnvRefs(v string) error {
	for i := 0; i < len(v); i++ {
		if v[i] != '$' || i+1 >= len(v) || v[i+1] != '{' {
			continue
		}
		end := strings.IndexByte(v[i:], '}')
		if end < 0 {
			return fmt.Errorf("unclosed ${ in %q", v)
		}
		name := v[i+2 : i+end]
		if !envName(name) {
			return fmt.Errorf("${%s} is not a variable name", name)
		}
		i += end
	}
	return nil
}

func envName(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if r == '_' || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (i > 0 && r >= '0' && r <= '9') {
			continue
		}
		return false
	}
	return true
}

// EnvRefs lists the variables a header value names as ${NAME}.
func EnvRefs(v string) []string {
	var out []string
	for i := 0; i < len(v); i++ {
		if v[i] != '$' || i+1 >= len(v) || v[i+1] != '{' {
			continue
		}
		end := strings.IndexByte(v[i:], '}')
		if end < 0 {
			break
		}
		if name := v[i+2 : i+end]; envName(name) {
			out = append(out, name)
		}
		i += end
	}
	return out
}

// CheckJSONPath checks a dotted path ("a.b[0].c"); empty is valid.
func CheckJSONPath(p string) error {
	_, err := ParseJSONPath(p)
	return err
}

// PathStep is one step of a JSON path: a key, or an index (Key "").
type PathStep struct {
	Key   string
	Index int
}

// ParseJSONPath splits "data.items[0].title" into steps.
func ParseJSONPath(p string) ([]PathStep, error) {
	var out []PathStep
	if p == "" {
		return nil, nil
	}
	for _, part := range strings.Split(p, ".") {
		if part == "" {
			return nil, fmt.Errorf("bad path %q: empty step", p)
		}
		key := part
		rest := ""
		if i := strings.IndexByte(part, '['); i >= 0 {
			key, rest = part[:i], part[i:]
		}
		if key != "" {
			out = append(out, PathStep{Key: key})
		}
		for rest != "" {
			end := strings.IndexByte(rest, ']')
			if rest[0] != '[' || end < 0 {
				return nil, fmt.Errorf("bad path %q: unclosed [", p)
			}
			n, err := strconv.Atoi(rest[1:end])
			if err != nil || n < 0 {
				return nil, fmt.Errorf("bad path %q: index %q is not a number", p, rest[1:end])
			}
			out = append(out, PathStep{Index: n})
			rest = rest[end+1:]
		}
	}
	return out, nil
}
