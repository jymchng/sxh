package application

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/envx"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/anthropic"
	"github.com/sxh-io/sxh/internal/providers/openai"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/web"
	"github.com/sxh-io/sxh/internal/workspace"
)

// Web tools (docs/cc-parity/web-tools.md): WebFetch and WebSearch,
// Claude Code's WebFetch and WebSearch. The module builds them for every
// session registry: WebFetch reads a page through the session's network
// and has a small model answer the call's prompt about it; WebSearch
// runs on the session's provider (Anthropic's server-side search) or a
// configured search API, and is left out when there is none, as Claude
// Code leaves WebSearch out where its provider cannot search.

// WebModuleName names the web tools module.
const WebModuleName = "web"

func init() { RegisterModule(WebModuleName, func() Module { return &WebModule{} }) }

// WebModule provides WebFetch and WebSearch.
type WebModule struct {
	s      *Services
	cache  *web.Cache
	budget *web.Budget
	// domains is the domain safety check shared by every session.
	domains *web.DomainCheck
}

// Name implements Module.
func (m *WebModule) Name() string { return WebModuleName }

// Init implements Module.
func (m *WebModule) Init(s *Services) error {
	m.s = s
	m.cache = web.NewCache(func() time.Duration { return m.cacheTTL(netx.Aliased(os.LookupEnv)) }, 0)
	m.domains = &web.DomainCheck{URL: s.cfg.Web.Fetch.PreflightURL}
	m.budget = web.NewBudget(func() int { return m.searchLimit(netx.Aliased(os.LookupEnv)) })
	m.budget.Refills = m.refillRate
	// SXH_SUBPROCESS_ENV_SCRUB strips the search API's key variables
	// from the environment of shell commands, hooks and MCP servers, as
	// it strips the providers' keys.
	for _, v := range s.cfg.KeyEnvNames() {
		if v.Role == config.KeyRoleWebSearch {
			envx.AddScrubbed(v.Name)
		}
	}
	permissions.RegisterPreapproved(web.ToolFetch, web.PreapprovedURL)
	s.RegisterToolProvider(m.toolProvider)
	return nil
}

// Recover implements Module.
func (m *WebModule) Recover(context.Context) error { return nil }

// Close implements Module.
func (m *WebModule) Close(context.Context) error {
	m.cache.Clear()
	m.domains.Clear()
	return nil
}

func (m *WebModule) cacheTTL(lookup netx.Lookup) time.Duration {
	if d, ok := netx.Millis(lookup, "SXH_WEBFETCH_CACHE_TTL_MS"); ok {
		return d
	}
	if d := m.s.cfg.Web.Fetch.CacheTTL.D(); d > 0 {
		return d
	}
	return web.DefaultCacheTTL
}

// refillRate is a session's WebSearch refill rate per hour (Claude Code
// 2.1.290+): SXH_WEB_SEARCH_REFILLS_PER_HOUR
// (CLAUDE_CODE_WEB_SEARCH_REFILLS_PER_HOUR), else
// web.search.refills_per_hour, else 100 in an interactive session and 0
// in another (-p, SDK, subagents follow their main session).
func (m *WebModule) refillRate(sessionID string) int {
	lookup := m.sessionLookup(sessionID)
	if v, ok := lookup("SXH_WEB_SEARCH_REFILLS_PER_HOUR"); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n >= 0 {
			return n
		}
	}
	if r := m.s.cfg.Web.Search.RefillsPerHour; r != nil {
		return *r
	}
	if m.interactive(sessionID) {
		return web.DefaultRefillsPerHour
	}
	return 0
}

// interactive reports whether a session, or the main session above a
// subagent, is an interactive one.
func (m *WebModule) interactive(sessionID string) bool {
	ctx := context.Background()
	id := sessionID
	for depth := 0; id != "" && depth < 16; depth++ {
		sess, err := m.s.SessionGet(ctx, id)
		if err != nil {
			return false
		}
		if sess.ParentSessionID == "" {
			return sess.Metadata[MetaInteractive] == "true"
		}
		id = sess.ParentSessionID
	}
	return false
}

// sessionLookup is the environment of a session's requests (the
// daemon's, then the session's settings env), aliased.
func (m *WebModule) sessionLookup(sessionID string) netx.Lookup {
	lookup := netx.Aliased(os.LookupEnv)
	if sessionID == "" {
		return lookup
	}
	ctx := context.Background()
	if sess, err := m.s.SessionGet(ctx, sessionID); err == nil {
		if env := m.s.SessionNetEnv(ctx, sess); env != nil && env.Lookup() != nil {
			lookup = netx.Aliased(env.Lookup())
		}
	}
	return lookup
}

func (m *WebModule) searchLimit(lookup netx.Lookup) int {
	if v, ok := netx.Aliased(lookup)("SXH_MAX_WEB_SEARCHES_PER_SESSION"); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n >= 0 {
			return n
		}
	}
	if n := m.s.cfg.Web.Search.MaxPerSession; n > 0 {
		return n
	}
	return web.DefaultSearchBudget
}

func truthyEnv(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// toolProvider builds the session's web tools. Without a session
// (tools.list) both are described.
func (m *WebModule) toolProvider(_ *workspace.Workspace, info builtin.SessionInfo) ([]tools.Tool, error) {
	lookup := netx.Aliased(os.LookupEnv)
	ctx := context.Background()
	var sess *session.Session
	if info.SessionID != "" {
		if got, err := m.s.SessionGet(ctx, info.SessionID); err == nil {
			sess = got
			if env := m.s.SessionNetEnv(ctx, sess); env != nil && env.Lookup() != nil {
				lookup = netx.Aliased(env.Lookup())
			}
		}
	}
	var out []tools.Tool
	if v, _ := lookup("SXH_DISABLE_WEB_FETCH"); !truthyEnv(v) && !m.s.cfg.Web.Fetch.Disabled {
		out = append(out, &web.FetchTool{
			Fetcher:   m.fetcher(lookup, info.SessionID),
			Summarize: m.summarizer(info.SessionID),
			SessionID: info.SessionID,
			TTL:       m.cacheTTL(lookup),
			// The built-in web-fetch agent reads the page text itself.
			Raw: sess != nil && sess.Kind == session.KindSubagent && sess.Metadata["subagent_type"] == agents.WebFetch,
		})
	}
	if sess == nil {
		if info.SessionID == "" && m.s.cfg.Web.Search.Backend != "off" {
			out = append(out, &web.SearchTool{Budget: m.budget})
		}
		return out, nil
	}
	if searcher := m.searcher(sess, lookup); searcher != nil {
		out = append(out, &web.SearchTool{Searcher: searcher, Budget: m.budget, SessionID: info.SessionID,
			Searched: m.recordSearch(sess, info.TurnID)})
	}
	return out, nil
}

// UsagePurposeWebSearch marks the usage.recorded event of a WebSearch
// side request (payload "purpose").
const UsagePurposeWebSearch = "web_search"

// recordSearch records the usage of a search a model request ran: its
// tokens and the number of searches (Claude Code's
// modelUsage.webSearchRequests, fact 15:7).
func (m *WebModule) recordSearch(sess *session.Session, turnID string) func(context.Context, web.SearchOutcome) {
	return func(ctx context.Context, o web.SearchOutcome) {
		u := o.Usage
		if u == nil || (u.IsZero() && u.WebSearchRequests == 0) {
			return
		}
		c := m.s.cfg.Web.Search
		_, provName, model, err := m.webModel(sess.ID, c.Provider, c.Model)
		if err != nil {
			return
		}
		if o.Model != "" {
			model = o.Model
		}
		_ = m.s.Events().Durable(context.WithoutCancel(ctx), sess.ID, event.UsageRecorded, map[string]any{
			"turn_id": turnID, "iteration": 0, "provider": provName, "model": model,
			"input_tokens": u.InputTokens, "output_tokens": u.OutputTokens,
			"cache_read_tokens": u.CacheReadTokens, "cache_write_tokens": u.CacheWriteTokens, "cache_write_1h_tokens": u.CacheWrite1hTokens,
			"web_search_requests": u.WebSearchRequests,
			"duration_ms":         int64(o.DurationSeconds * 1000), "stop_reason": "", "purpose": UsagePurposeWebSearch,
		})
	}
}

func (m *WebModule) fetcher(lookup netx.Lookup, sessionID string) *web.Fetcher {
	f := &web.Fetcher{
		Client:      func(ctx context.Context) *http.Client { return netx.ClientFor(ctx, 0) },
		UserAgent:   "sxh-User (" + netx.UserAgent() + "; +https://github.com/sxh-io/sxh)",
		Cache:       m.cache,
		DotlessHint: " To reach a local server, use Bash with curl instead.",
	}
	if sm := m.s.shellMod(); sm != nil && sessionID != "" {
		// A binary body (a PDF, an image) is kept where the session's
		// saved outputs are, which the model may read (sessionFile).
		dir := sm.outputDir(sessionID)
		f.SaveBinary = func(body []byte, contentType string) (string, error) {
			return saveWebBinary(dir, body, contentType)
		}
	}
	if v, _ := lookup("SXH_SKIP_WEBFETCH_PREFLIGHT"); !truthyEnv(v) && !m.s.cfg.Web.Fetch.SkipPreflight && !m.skipPreflight(sessionID) {
		f.Preflight = m.domains
	}
	if d, ok := netx.Millis(lookup, "SXH_WEBFETCH_DEADLINE_MS"); ok {
		f.Deadline = min(d, web.DefaultDeadline)
		if d == 0 {
			f.Deadline = -1
		}
	}
	return f
}

// saveWebBinary writes a fetched binary body to dir as
// webfetch-<ms>-<random><ext> (Claude Code's name).
func saveWebBinary(dir string, body []byte, contentType string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	ext := ".bin"
	if t, _, err := mime.ParseMediaType(contentType); err == nil {
		switch t {
		case "application/pdf":
			ext = ".pdf"
		default:
			if exts, _ := mime.ExtensionsByType(t); len(exts) > 0 {
				ext = exts[0]
			}
		}
	}
	var rnd [3]byte
	_, _ = rand.Read(rnd[:])
	path := filepath.Join(dir, fmt.Sprintf("webfetch-%d-%x%s", time.Now().UnixMilli(), rnd, ext))
	if err := os.WriteFile(path, body, 0o600); err != nil {
		return "", err
	}
	return path, nil
}

// providerKind names an adapter's wire format: anthropic, openai or "".
func providerKind(p providers.Provider) string {
	for p != nil {
		switch x := p.(type) {
		case *anthropic.Adapter:
			return "anthropic"
		case *openai.Adapter:
			return "openai"
		case *providers.WithFallback:
			p = x.Primary
		default:
			return ""
		}
	}
	return ""
}

// webModel resolves a provider and model for a web side request:
// provider/model from the configuration, else the session's.
func (m *WebModule) webModel(sessionID, provName, model string) (providers.Provider, string, string, error) {
	sess, err := m.s.SessionGet(context.Background(), sessionID)
	if err != nil {
		return nil, "", "", err
	}
	ms, err := m.s.modelSettings(sess)
	if err != nil {
		return nil, "", "", err
	}
	prov, name, mod := ms.Provider, ms.ProviderName, ms.Model
	if provName != "" {
		p, err := m.s.provReg.Get(provName)
		if err != nil {
			return nil, "", "", fmt.Errorf("web: provider %s: %w", provName, err)
		}
		prov, name, mod = p, provName, m.s.providerModel(provName)
	}
	if model != "" {
		mod = model
	}
	if use := m.s.helperModel(sess, mod, ms.Model); use != mod {
		return ms.Provider, ms.ProviderName, use, nil
	}
	return prov, name, mod, nil
}

// summarizer is the small, fast model call of WebFetch: tool-less, no
// system prompt, one user message.
func (m *WebModule) summarizer(sessionID string) web.Summarizer {
	return func(ctx context.Context, user string) (string, error) {
		if sessionID == "" {
			return "", errors.New("WebFetch needs a session")
		}
		c := m.s.cfg.Web.Fetch
		prov, provName, model, err := m.webModel(sessionID, c.Provider, c.Model)
		if err != nil {
			return "", err
		}
		if c.Model == "" {
			if sess, err := m.s.SessionGet(ctx, sessionID); err == nil {
				model = m.s.smallFastModel(ctx, sess, prov, provName, model)
			}
		}
		return completeText(ctx, prov, providers.Request{
			Model:    model, // max_tokens: the model's default output limit (Claude Code: no override)
			Messages: []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: user}}}},
			// The summary of a terminal session is an interactive
			// helper request (redact-thinking beta, fact 01:14).
			Interactive: m.s.sessionInteractive(ctx, sessionID),
			Metadata:    m.s.sessionMetadata(ctx, sessionID),
		})
	}
}

// completeText runs one request and returns the answer's text.
func completeText(ctx context.Context, prov providers.Provider, req providers.Request) (string, error) {
	stream, err := prov.CreateResponse(ctx, req)
	if err != nil {
		return "", err
	}
	defer stream.Close()
	var text strings.Builder
	for {
		ev, err := stream.Next(ctx)
		if errors.Is(err, providers.ErrStreamClosed) || errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}
		switch ev.Kind {
		case providers.EventDelta:
			text.WriteString(ev.Delta)
		case providers.EventMessageComplete:
			if ev.Message != nil {
				return ev.Message.Text(), nil
			}
			return text.String(), nil
		case providers.EventError:
			return "", ev.Err
		}
	}
	return text.String(), nil
}

// searcher resolves the session's search backend (nil = no WebSearch).
func (m *WebModule) searcher(sess *session.Session, lookup netx.Lookup) web.Searcher {
	c := m.s.cfg.Web.Search
	switch c.Backend {
	case "off":
		return nil
	case "brave", "tavily", "searxng":
		return m.apiSearcher(c.Backend, lookup)
	case "http":
		return m.httpSearcher(lookup)
	case "command":
		return m.commandSearcher()
	case "mcp":
		return m.mcpSearcher(sess)
	case "provider":
		return m.providerSearcher(sess)
	}
	// auto: the session's provider when it searches like Claude Code's
	// (Anthropic), else a search API set up in the environment.
	if s := m.providerSearcher(sess); s != nil && s.Name() == "anthropic" {
		return s
	}
	for _, b := range []struct{ name, env string }{{"brave", "BRAVE_API_KEY"}, {"tavily", "TAVILY_API_KEY"}, {"searxng", "SXH_SEARXNG_URL"}} {
		if v, ok := lookup(b.env); ok && strings.TrimSpace(v) != "" {
			return m.apiSearcher(b.name, lookup)
		}
	}
	return nil
}

func (m *WebModule) searchTimeout() time.Duration {
	if d := m.s.cfg.Web.Search.Timeout.D(); d > 0 {
		return d
	}
	return web.DefaultSearchTimeout
}

// httpSearcher is the "http" backend: a search API described by
// web.search.http.
func (m *WebModule) httpSearcher(lookup netx.Lookup) web.Searcher {
	c := m.s.cfg.Web.Search
	key := ""
	if c.APIKeyEnv != "" {
		key, _ = lookup(c.APIKeyEnv)
	}
	return &web.HTTPSearcher{
		Backend: "http", Spec: web.SpecFromConfig(web.HTTPSpec{Method: http.MethodGet}, c.HTTP),
		BaseURL: strings.TrimSpace(c.URL), APIKey: strings.TrimSpace(key), Count: c.Count,
		Lookup: lookup, Timeout: m.searchTimeout(),
		Client: func(ctx context.Context) *http.Client { return netx.ClientFor(ctx, 0) },
	}
}

// commandSearcher is the "command" backend. web.search sits in the
// daemon's settings, which only the user, managed and flag settings may
// set, so a project's files cannot name the program.
func (m *WebModule) commandSearcher() web.Searcher {
	c := m.s.cfg.Web.Search
	return &web.CommandSearcher{Command: c.Command, Count: c.Count, Timeout: m.searchTimeout(), Env: envx.Environ}
}

// ExtensionsModuleName is the extensions module's name
// (internal/extensions/module.ModuleName, which imports this package).
const ExtensionsModuleName = "extensions"

// MCPToolCaller is implemented by the extensions module: it calls a tool
// of an MCP server a session sees.
type MCPToolCaller interface {
	CallSessionMCPTool(ctx context.Context, sessionID, server, tool string, args json.RawMessage) (texts []string, structured json.RawMessage, isError bool, err error)
}

// mcpSearcher is the "mcp" backend: an MCP server's search tool.
func (m *WebModule) mcpSearcher(sess *session.Session) web.Searcher {
	c := m.s.cfg.Web.Search
	mc := c.MCP
	if mc == nil {
		return nil
	}
	s := &web.MCPSearcher{Server: mc.Server, Tool: mc.Tool, Arguments: mc.Arguments, Results: mc.Results,
		Count: c.Count, Timeout: m.searchTimeout()}
	if f := mc.Fields; f != nil {
		s.Title, s.URLField, s.Snippet = f.Title, f.URL, f.Snippet
	}
	if caller, ok := m.s.Module(ExtensionsModuleName).(MCPToolCaller); ok {
		id := sess.ID
		s.Call = func(ctx context.Context, server, tool string, args json.RawMessage) ([]string, json.RawMessage, bool, error) {
			return caller.CallSessionMCPTool(ctx, id, server, tool, args)
		}
	}
	return s
}

func (m *WebModule) providerSearcher(sess *session.Session) web.Searcher {
	c := m.s.cfg.Web.Search
	searchModel := c.Model
	if searchModel == "" {
		searchModel = m.envSearchModel(sess)
	}
	prov, _, model, err := m.webModel(sess.ID, c.Provider, searchModel)
	if err != nil {
		return nil
	}
	ws, ok := providers.WebSearcherOf(prov)
	if !ok {
		return nil
	}
	kind := providerKind(prov)
	if kind == "" {
		kind = "provider"
	}
	return &web.ProviderSearcher{Backend: kind, S: ws, Model: model}
}

func (m *WebModule) apiSearcher(backend string, lookup netx.Lookup) web.Searcher {
	c := m.s.cfg.Web.Search
	keyEnv := c.APIKeyEnv
	if keyEnv == "" {
		keyEnv = web.Presets[backend].KeyEnv
	}
	key, _ := lookup(keyEnv)
	u := c.URL
	if u == "" && backend == "searxng" {
		u, _ = lookup("SXH_SEARXNG_URL")
	}
	return &web.APISearcher{
		Backend: backend, URL: strings.TrimSpace(u), APIKey: strings.TrimSpace(key), Count: c.Count,
		HTTP: c.HTTP, Lookup: lookup, Timeout: m.searchTimeout(),
		Client: func(ctx context.Context) *http.Client { return netx.ClientFor(ctx, 0) },
	}
}

// skipPreflight reports skipWebFetchPreflight of the session's settings
// (Claude Code reads the merged value: true in the winning source;
// since 2.1.353 false in the user settings is not undone by true in the
// project's settings file, while the local file, the flag settings and
// the managed settings still win over the user file).
func (m *WebModule) skipPreflight(sessionID string) bool {
	if sessionID == "" {
		return false
	}
	snap, err := m.s.SettingsForSession(context.Background(), sessionID)
	if err != nil {
		return false
	}
	return skipPreflightSetting(snap)
}

// skipPreflightSetting is skipWebFetchPreflight as Claude Code 2.1.353
// reads it (see skipPreflight).
func skipPreflightSetting(snap *settings.Snapshot) bool {
	e := snap.Entry(settings.KeySkipPreflight)
	if e == nil || !e.Set {
		return false
	}
	if u, ok := e.ByScope[settings.ScopeUser].(bool); ok && !u && e.Scope == settings.ScopeProject {
		return false
	}
	v, _ := e.Value.(bool)
	return v
}

// sessionMetadata returns the metadata.user_id members of a session's
// requests (requestmeta.go).
func (s *Services) sessionMetadata(ctx context.Context, sessionID string) *providers.Metadata {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return nil
	}
	return s.RequestMetadata(sess)
}

// sessionInteractive reports whether a session is driven from the
// terminal UI (not Claude Code's -p entrypoint).
func (s *Services) sessionInteractive(ctx context.Context, sessionID string) bool {
	sess, err := s.SessionGet(ctx, sessionID)
	return err == nil && sess.Config[ConfigEntrypoint] != EntrypointHeadless
}

// EnvWebSearchModel chooses the model that runs web searches (Claude
// Code 2.1.349, D349-04); the daemon's web.search.model wins.
const EnvWebSearchModel = "CLAUDE_CODE_WEB_SEARCH_MODEL"

// envSearchModel is CLAUDE_CODE_WEB_SEARCH_MODEL for a session, "" when
// unset or not allowed (Claude Code's "Ignoring
// CLAUDE_CODE_WEB_SEARCH_MODEL because …" warning is logged).
func (m *WebModule) envSearchModel(sess *session.Session) string {
	v := strings.TrimSpace(envx.Get(EnvWebSearchModel))
	if v == "" {
		return ""
	}
	provName, _ := m.s.ModelSelection(sess)
	id := m.s.canonicalModel(context.Background(), provName, v)
	if !m.s.settingsModelAllowed(sess, id) {
		m.s.log.Warn("Ignoring " + EnvWebSearchModel + " because " + v + " isn't allowed by your organization's model settings")
		return ""
	}
	return id
}
