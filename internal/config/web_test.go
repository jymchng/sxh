package config

import (
	"strings"
	"testing"
)

// The search backends described in settings (OWN-087) decode from the
// camelCase settings keys, header names untouched.
func TestWebSearchSettingsDecode(t *testing.T) {
	cfg := Default()
	doc := `{"daemon": {"web": {"search": {
	  "backend": "http", "count": 5, "refillsPerHour": 0, "timeout": "10s", "apiKeyEnv": "EX_KEY",
	  "http": {"method": "POST", "url": "https://search.example/api",
	           "headers": {"X-Api-Key": "${EX_KEY}"}, "body": {"q": "{query}"},
	           "results": "data.items", "fields": {"title": "name", "url": "link", "snippet": "summary"},
	           "siteFilter": "site:{domain}"},
	  "mcp": {"server": "searx", "tool": "search", "arguments": {"query": "{query}"}}
	}}}}`
	if err := applyDocument(&cfg, []byte(doc), false); err != nil {
		t.Fatal(err)
	}
	w := cfg.Web.Search
	if w.Backend != "http" || w.Count != 5 || w.RefillsPerHour == nil || *w.RefillsPerHour != 0 || w.Timeout.D().Seconds() != 10 {
		t.Fatalf("search = %+v", w)
	}
	h := w.HTTP
	if h == nil || h.Headers["X-Api-Key"] != "${EX_KEY}" || h.Results != "data.items" || h.Fields.URL != "link" || h.SiteFilter != "site:{domain}" || string(h.Body) != `{"q": "{query}"}` {
		t.Fatalf("http = %+v", h)
	}
	if w.MCP == nil || w.MCP.Server != "searx" || string(w.MCP.Arguments) != `{"query": "{query}"}` {
		t.Fatalf("mcp = %+v", w.MCP)
	}
	if err := validateWeb(&cfg); err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, v := range cfg.KeyEnvNames() {
		if v.Role == KeyRoleWebSearch {
			names[v.Name] = true
		}
	}
	if !names["EX_KEY"] {
		t.Fatalf("the header's ${EX_KEY} is a web search key variable: %v", names)
	}
}

func TestValidateWebSearch(t *testing.T) {
	refills := func(n int) *int { return &n }
	for _, c := range []struct {
		name string
		w    WebSearch
		want string
	}{
		{"unknown backend", WebSearch{Backend: "bing"}, `web.search.backend must be one of auto, provider, brave, tavily, searxng, http, command, mcp, off, got "bing"`},
		{"http without block", WebSearch{Backend: "http"}, "web.search.http is required"},
		{"http without url", WebSearch{Backend: "http", HTTP: &WebSearchHTTP{Results: "r"}}, "web.search.http.url is required"},
		{"http without results", WebSearch{Backend: "http", HTTP: &WebSearchHTTP{URL: "https://x/"}}, "web.search.http.results is required"},
		{"bad method", WebSearch{Backend: "http", HTTP: &WebSearchHTTP{URL: "https://x/", Results: "r", Method: "PUT"}}, "method must be GET or POST"},
		{"bad url", WebSearch{Backend: "http", HTTP: &WebSearchHTTP{URL: "ftp://x/", Results: "r"}}, "must be an http or https URL template"},
		{"bad path", WebSearch{Backend: "http", HTTP: &WebSearchHTTP{URL: "https://x/", Results: "a[x]"}}, `index "x" is not a number`},
		{"bad env ref", WebSearch{Backend: "http", HTTP: &WebSearchHTTP{URL: "https://x/", Results: "r", Headers: map[string]string{"A": "${1X}"}}}, "${1X} is not a variable name"},
		{"bad body", WebSearch{Backend: "http", HTTP: &WebSearchHTTP{URL: "https://x/", Results: "r", Body: []byte(`[1]`)}}, "must be a JSON object or a string"},
		{"command without program", WebSearch{Backend: "command"}, "web.search.command is required"},
		{"mcp without tool", WebSearch{Backend: "mcp", MCP: &WebSearchMCP{Server: "s"}}, "web.search.mcp.server and web.search.mcp.tool are required"},
		{"mcp string arguments", WebSearch{Backend: "mcp", MCP: &WebSearchMCP{Server: "s", Tool: "t", Arguments: []byte(`"q"`)}}, "must be a JSON object"},
		{"refills too high", WebSearch{RefillsPerHour: refills(5000)}, "refills_per_hour must be between 0 and 3600"},
		{"count too high", WebSearch{Count: 500}, "web.search.count must be between 1 and 100"},
	} {
		cfg := Default()
		cfg.Web.Search = c.w
		err := validateWeb(&cfg)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want %q", c.name, err, c.want)
		}
	}
	for _, ok := range []WebSearch{
		{},
		{Backend: "searxng", URL: "https://s.example", HTTP: &WebSearchHTTP{Results: "payload.hits"}},
		{Backend: "command", Command: "/usr/local/bin/my-search"},
		{Backend: "mcp", MCP: &WebSearchMCP{Server: "s", Tool: "t"}},
		{Backend: "http", HTTP: &WebSearchHTTP{URL: "{url}/api?q={query}", Results: "results"}, RefillsPerHour: refills(0)},
	} {
		cfg := Default()
		cfg.Web.Search = ok
		if err := validateWeb(&cfg); err != nil {
			t.Errorf("%+v: %v", ok, err)
		}
	}
}

func TestParseJSONPath(t *testing.T) {
	steps, err := ParseJSONPath("data.items[0][2].title")
	if err != nil || len(steps) != 5 || steps[0].Key != "data" || steps[2].Index != 0 || steps[3].Index != 2 || steps[4].Key != "title" {
		t.Fatalf("%+v %v", steps, err)
	}
	for _, bad := range []string{"a..b", "a[", "a[-1]"} {
		if _, err := ParseJSONPath(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
