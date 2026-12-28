package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/tools"
)

// Tool names.
const (
	ToolFetch  = "WebFetch"
	ToolSearch = "WebSearch"
)

// ResultKey is the tool result data key the clients read ({"web":
// {...}}, copied into the tool_result item).
const ResultKey = "web"

// Summarizer runs the secondary model on one user message and returns
// its text.
type Summarizer func(ctx context.Context, user string) (string, error)

// FetchTool is WebFetch.
type FetchTool struct {
	Fetcher *Fetcher
	// Summarize is the small, fast model call.
	Summarize Summarizer
	// SessionID keys the session's cache entries.
	SessionID string
	// TTL is the cache lifetime the description mentions.
	TTL time.Duration
	Now func() time.Time
	// Raw returns the page's own text in <fetched-web-content> tags
	// under a "Fetched" line instead of the small model's answer: the
	// WebFetch of Claude Code's built-in web-fetch agent (raw.go).
	Raw bool
}

type fetchInput struct {
	URL    string `json:"url"`
	Prompt string `json:"prompt"`
	Offset *int   `json:"offset"`
}

// Definition implements tools.Tool.
func (t *FetchTool) Definition() tools.Definition {
	ttl := t.TTL
	if ttl <= 0 {
		ttl = DefaultCacheTTL
	}
	return tools.Definition{
		Name:        ToolFetch,
		Description: FetchDescription(ttl),
		InputSchema: FetchSchema(),
		Effects:     []tools.Effect{tools.EffectRead, tools.EffectNetwork},
		ResourceKey: "url",
	}
}

func decodeStrict(input json.RawMessage, dst any) error {
	dec := json.NewDecoder(strings.NewReader(string(input)))
	dec.DisallowUnknownFields()
	return dec.Decode(dst)
}

// Validate implements tools.Validator (Claude Code's validateInput).
func (t *FetchTool) Validate(_ context.Context, input json.RawMessage) string {
	var in fetchInput
	if err := decodeStrict(input, &in); err != nil {
		return "Error: invalid input: " + err.Error()
	}
	if len(in.URL) > MaxURLLength {
		return fmt.Sprintf("url: URL is longer than %d characters", MaxURLLength)
	}
	// A file: URL without a host parses (JavaScript's URL takes it): it
	// passes this check and fails the fetch's own as plain "Invalid
	// URL" (Claude Code 2.1.358, live, parity scenario oddtools step 30).
	if u, err := url.Parse(in.URL); err != nil || u.Scheme == "" || (u.Host == "" && u.Scheme != "file") {
		return fmt.Sprintf("Error: Invalid URL %q. The URL provided could not be parsed.", in.URL)
	}
	if in.Offset != nil && *in.Offset < 0 {
		return "offset: Number must be greater than or equal to 0"
	}
	return ""
}

// Summary implements tools.Summarizer: the URL.
func (t *FetchTool) Summary(input json.RawMessage) string {
	var in fetchInput
	_ = json.Unmarshal(input, &in)
	return in.URL
}

func (t *FetchTool) now() time.Time {
	if t.Now != nil {
		return t.Now()
	}
	return time.Now()
}

// Execute implements tools.Tool.
func (t *FetchTool) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var in fetchInput
	if err := decodeStrict(input, &in); err != nil {
		return tools.Result{Output: "Error: invalid input: " + err.Error(), IsError: true}, nil
	}
	if msg := t.Validate(ctx, input); msg != "" {
		return tools.Result{Output: msg, IsError: true}, nil
	}
	offset := 0
	if in.Offset != nil {
		offset = *in.Offset
	}
	start := t.now()
	data := map[string]any{"url": in.URL}
	result := func(text string, bytes, code int, codeText string) tools.Result {
		data["bytes"], data["code"], data["code_text"] = bytes, code, codeText
		data["duration_ms"] = t.now().Sub(start).Milliseconds()
		data["kind"] = "fetch"
		return tools.Result{Output: text, Data: map[string]any{ResultKey: data}}
	}
	out, err := t.Fetcher.Fetch(ctx, t.SessionID+"\x00"+in.URL, in.URL)
	if err != nil {
		if ctx.Err() != nil {
			return tools.Result{}, ctx.Err()
		}
		var fe *Error
		if errors.As(err, &fe) {
			return tools.Result{Output: fe.Msg, IsError: true}, nil
		}
		return tools.Result{Output: err.Error(), IsError: true}, nil
	}
	switch {
	case out.HTTPError != nil:
		code := out.HTTPError.StatusCode
		return result(HTTPErrorText(code, out.HTTPError.RetryAfter), 0, code, StatusText(code)), nil
	case out.Redirect != nil:
		text := RedirectText(out.Redirect, in.Prompt, offset)
		return result(text, len(text), out.Redirect.StatusCode, StatusText(out.Redirect.StatusCode)), nil
	}
	p := out.Page
	if p.PersistedPath != "" {
		inner := result
		note := BinaryNote(p.ContentType, p.PersistedSize, p.PersistedPath)
		result = func(text string, bytes, code int, codeText string) tools.Result {
			return inner(text+note, bytes, code, codeText)
		}
	}
	page := []rune(p.Content)
	total := len(page)
	if offset > 0 && offset >= total {
		return result(PastEnd(offset, total), p.Bytes, p.Code, p.CodeText), nil
	}
	rest := string(page[offset:])
	restLen := total - offset
	preapproved := PreapprovedURL(in.URL)
	if t.Raw {
		text, err := t.rawResult(ctx, in, p, offset, preapproved)
		if err != nil {
			return tools.Result{}, err
		}
		return result(text, p.Bytes, p.Code, p.CodeText), nil
	}
	if preapproved && strings.Contains(strings.ToLower(p.ContentType), "text/markdown") && restLen < MaxMarkdownChars {
		return result(rest, p.Bytes, p.Code, p.CodeText), nil
	}
	if t.Summarize == nil {
		return tools.Result{Output: "WebFetch has no model to read the page with", IsError: true}, nil
	}
	answer, err := t.Summarize(ctx, SecondaryPrompt(rest, in.Prompt, preapproved, offset, total))
	if err != nil {
		if ctx.Err() != nil {
			return tools.Result{}, ctx.Err()
		}
		return tools.Result{Output: err.Error(), IsError: true}, nil
	}
	if strings.TrimSpace(answer) == "" {
		return tools.Result{Output: NoAnswer, IsError: true}, nil
	}
	if covered := offset + min(restLen, MaxMarkdownChars); covered < total {
		answer += PartialNote(total, offset, covered)
	}
	return result(answer, p.Bytes, p.Code, p.CodeText), nil
}

// Budget counts a session's searches as Claude Code's budget does
// (2.1.337 `v({refillsByDefault})`): at most Limit() searches in use; when
// Refills gives a rate, one comes back every hour/rate, so searching
// becomes possible again later in the session. The rate used is the
// smaller of the current and the previous one.
type Budget struct {
	mu    sync.Mutex
	state map[string]*budgetState
	Limit func() int
	// Refills is a session's refill rate per hour (nil = never).
	Refills func(session string) int
	// Now is the clock (nil = time.Now).
	Now func() time.Time
}

type budgetState struct {
	used int
	acc  float64 // accrued milliseconds x rate
	last time.Time
	rate int
	init bool
}

// NewBudget returns a budget of limit() searches per session.
func NewBudget(limit func() int) *Budget {
	return &Budget{state: map[string]*budgetState{}, Limit: limit}
}

const hourMS = 3600000.0

func (b *Budget) limit() int {
	if b.Limit != nil {
		return b.Limit()
	}
	return DefaultSearchBudget
}

// refresh gives back the searches refilled since the last look; rate
// is the session's refill rate now.
func (b *Budget) refresh(session string, rate int) *budgetState {
	now := time.Now()
	if b.Now != nil {
		now = b.Now()
	}
	st := b.state[session]
	if st == nil {
		st = &budgetState{}
		b.state[session] = st
	}
	if !st.init {
		st.init, st.last, st.rate = true, now, rate
		return st
	}
	use := min(rate, st.rate)
	st.rate = rate
	elapsed := max(0, float64(now.Sub(st.last).Milliseconds()))
	st.last = now
	if st.used == 0 {
		st.acc = 0
		return st
	}
	st.acc += elapsed * float64(use)
	back := int(st.acc / hourMS)
	if back >= st.used {
		st.used, st.acc = 0, 0
		return st
	}
	st.used -= back
	st.acc -= float64(back) * hourMS
	return st
}

// TryConsume takes one search of the session's budget. It reports the
// limit and the refill rate for the refusal text.
func (b *Budget) TryConsume(session string) (ok bool, limit, refillsPerHour int) {
	limit = b.limit()
	rate := 0
	if b.Refills != nil {
		rate = max(0, b.Refills(session)) // outside the lock: it may read the session
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state == nil {
		b.state = map[string]*budgetState{}
	}
	st := b.refresh(session, rate)
	if st.used >= limit {
		return false, limit, st.rate
	}
	st.used++
	return true, limit, st.rate
}

// Forget drops a session's count.
func (b *Budget) Forget(session string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.state, session)
}

// SearchTool is WebSearch.
type SearchTool struct {
	Searcher  Searcher
	Budget    *Budget
	SessionID string
	Now       func() time.Time
	// Searched, when set, is told of every search a model request ran
	// (o.Usage is set): the caller records its usage.
	Searched func(ctx context.Context, o SearchOutcome)
}

type searchInput struct {
	Query          string   `json:"query"`
	AllowedDomains []string `json:"allowed_domains"`
	BlockedDomains []string `json:"blocked_domains"`
}

// Definition implements tools.Tool.
func (t *SearchTool) Definition() tools.Definition {
	return tools.Definition{
		Name:        ToolSearch,
		Description: t.description(),
		InputSchema: SearchSchema(),
		Effects:     []tools.Effect{tools.EffectRead, tools.EffectNetwork},
		ResourceKey: "query",
	}
}

// description is Claude Code's WebSearch description; "US-only." (a
// limit of Anthropic's server search) is left out when another backend
// searches.
func (t *SearchTool) description() string {
	d := SearchDescription()
	if t.Searcher != nil && t.Searcher.Name() != "anthropic" {
		d = strings.Replace(d, " US-only.", "", 1)
	}
	return d
}

// Summary implements tools.Summarizer (Claude Code's permission text).
func (t *SearchTool) Summary(input json.RawMessage) string {
	var in searchInput
	_ = json.Unmarshal(input, &in)
	return "search the web for: " + in.Query
}

// Validate implements tools.Validator.
func (t *SearchTool) Validate(_ context.Context, input json.RawMessage) string {
	var in searchInput
	if err := decodeStrict(input, &in); err != nil {
		return "Error: invalid input: " + err.Error()
	}
	if in.Query == "" {
		return "Error: Missing query"
	}
	if len(in.AllowedDomains) > 0 && len(in.BlockedDomains) > 0 {
		return "Error: Cannot specify both allowed_domains and blocked_domains in the same request"
	}
	return ""
}

// Execute implements tools.Tool.
func (t *SearchTool) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	if msg := t.Validate(ctx, input); msg != "" {
		return tools.Result{Output: msg, IsError: true}, nil
	}
	var in searchInput
	_ = json.Unmarshal(input, &in)
	// Claude Code 2.1.353: an entry written as a URL or with a leading
	// `*.` is sent on as a bare host (and path); repeats go after that.
	in.AllowedDomains, in.BlockedDomains = normalizeDomains(in.AllowedDomains), normalizeDomains(in.BlockedDomains)
	now := time.Now
	if t.Now != nil {
		now = t.Now
	}
	start := now()
	if t.Budget != nil {
		if ok, limit, refills := t.Budget.TryConsume(t.SessionID); !ok {
			o := SearchOutcome{Query: in.Query, Items: []SearchItem{{Text: BudgetText(limit, refills)}}}
			return t.result(o), nil
		}
	}
	if t.Searcher == nil {
		return tools.Result{Output: "WebSearch is not available: no search backend is configured", IsError: true}, nil
	}
	o, err := t.Searcher.Search(ctx, SearchRequest{Query: in.Query, AllowedDomains: in.AllowedDomains, BlockedDomains: in.BlockedDomains})
	if err != nil {
		if ctx.Err() != nil {
			return tools.Result{}, ctx.Err()
		}
		return tools.Result{Output: err.Error(), IsError: true}, nil
	}
	o.Query = in.Query
	o.DurationSeconds = now().Sub(start).Seconds()
	if t.Searched != nil && o.Usage != nil {
		t.Searched(ctx, o)
	}
	return t.result(o), nil
}

func (t *SearchTool) result(o SearchOutcome) tools.Result {
	results := make([]any, 0, len(o.Items))
	for _, it := range o.Items {
		if it.IsHits {
			hits := it.Hits
			if hits == nil {
				hits = []Hit{}
			}
			results = append(results, map[string]any{"tool_use_id": it.ToolUseID, "content": hits})
		} else {
			results = append(results, it.Text)
		}
	}
	data := map[string]any{
		"kind": "search", "query": o.Query, "results": results,
		"duration_seconds": o.DurationSeconds, "search_count": o.SearchCount,
	}
	if t.Searcher != nil {
		data["backend"] = t.Searcher.Name()
	}
	return tools.Result{Output: SearchResultText(o), Data: map[string]any{ResultKey: data}}
}

func dedupe(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
