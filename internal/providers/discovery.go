package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/netx"
)

// DiscoveredModel is one entry of a provider's model listing endpoint.
// Zero numeric fields mean the endpoint did not report the figure.
type DiscoveredModel struct {
	ID            string `json:"id"`
	Display       string `json:"display,omitempty"`
	ContextWindow int    `json:"context_window,omitempty"`
	MaxOutput     int    `json:"max_output,omitempty"`
}

// Discoverer lists models from an OpenAI-compatible `GET /v1/models`
// endpoint (Anthropic's `/v1/models` has the same envelope). Results are
// cached; every fetch is bounded by Timeout so a slow or absent endpoint
// never stalls a model call or a model.list request for long.
//
// Freshness: a successful listing is served for TTL; after that the stale
// listing keeps being served while one background refresh runs. A failed
// fetch is not retried before ErrorTTL has passed. Only the very first
// fetch (nothing cached yet) blocks the caller.
type Discoverer struct {
	// URL is the full listing URL, e.g. http://localhost:4000/v1/models.
	URL string
	// Header is sent with every request (Authorization, x-api-key, ...).
	Header http.Header
	// Client defaults to netx.Client(0), the shared outbound transport.
	Client *http.Client
	// Timeout bounds one fetch (default 3s).
	Timeout time.Duration
	// TTL is how long a successful listing is fresh (default 10m).
	TTL time.Duration
	// ErrorTTL is the pause after a failed fetch (default 1m).
	ErrorTTL time.Duration
	// Request, when set, gives the URL and headers of a fetch in the
	// daemon's own environment in place of URL and Header (a key that
	// expires).
	Request func(ctx context.Context) (string, http.Header)
	// AddKey, when set, completes the headers of every fetch (the
	// daemon's own environment and each session's) that carry no key
	// with the provider's other key sources: its apiKeyHelper, then the
	// key stored with `sxh auth set`. It may return a *NoKeyError: the
	// fetch then fails with it (no request is sent).
	AddKey func(ctx context.Context, header http.Header) (http.Header, error)
	// CachePath, when set, keeps the last successful listing of the
	// daemon's own environment on disk: a restarted daemon serves it at
	// once (and refreshes it in the background when it is older than
	// TTL), and a listing survives an endpoint that is down.
	CachePath string
	// FromEnv, when set, re-resolves the URL and headers for a call
	// whose context carries a session environment (netx.WithEnv). Each
	// distinct environment (netx.Env.Key) keeps its own cached listing,
	// fetched through its own network.
	FromEnv func(netx.Lookup) (url string, header http.Header) `json:"-"`

	mu     sync.Mutex
	loaded bool // CachePath was read
	byEnv  map[string]*discoveryState
	envKey []string         // byEnv keys, oldest first
	now    func() time.Time // tests
	discoveryState
}

// discoveryState is the cache of one environment.
type discoveryState struct {
	url       string
	header    http.Header
	models    []DiscoveredModel
	ok        bool      // models holds a successful listing
	fetchedAt time.Time // last successful fetch
	failedAt  time.Time // last failed fetch
	lastErr   error
	inflight  chan struct{}
	persist   bool // the daemon's own environment: kept in CachePath
}

// diskListing is the content of CachePath.
type diskListing struct {
	URL       string            `json:"url"`
	FetchedAt time.Time         `json:"fetched_at"`
	Models    []DiscoveredModel `json:"models"`
}

// loadCache reads CachePath once (d.mu held). A listing of another URL
// (the provider's endpoint changed) is ignored.
func (d *Discoverer) loadCache() {
	if d.loaded || d.CachePath == "" {
		return
	}
	d.loaded = true
	raw, err := os.ReadFile(d.CachePath)
	if err != nil {
		return
	}
	var l diskListing
	if json.Unmarshal(raw, &l) != nil || l.URL != d.URL || l.FetchedAt.IsZero() || d.discoveryState.ok {
		return
	}
	d.discoveryState.models, d.discoveryState.ok, d.discoveryState.fetchedAt = l.Models, true, l.FetchedAt
}

// saveCache writes a listing to CachePath (best effort).
func (d *Discoverer) saveCache(url string, models []DiscoveredModel, at time.Time) {
	if d.CachePath == "" {
		return
	}
	raw, err := json.MarshalIndent(diskListing{URL: url, FetchedAt: at.UTC(), Models: models}, "", "  ")
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(d.CachePath), 0o700); err != nil {
		return
	}
	tmp := d.CachePath + ".tmp"
	if os.WriteFile(tmp, append(raw, '\n'), 0o600) == nil {
		_ = os.Rename(tmp, d.CachePath)
	}
}

// DiscoveryStatus describes the listing a Discoverer serves.
type DiscoveryStatus struct {
	// OK is true when a listing is held (fresh or stale).
	OK bool
	// FetchedAt is when the held listing was fetched.
	FetchedAt time.Time
	// Stale reports a listing older than the TTL.
	Stale bool
	// Err is the last fetch error ("" after a success).
	Err string
	// HTTPStatus is the status of the endpoint's refusal when the last
	// fetch failed with one (401: the key was refused).
	HTTPStatus int
	// NoKey: the last fetch had no API key to send (NoKeyError).
	NoKey bool
}

// DiscoveryHTTPError is a listing the endpoint refused.
type DiscoveryHTTPError struct {
	Status int
	Body   string
}

func (e *DiscoveryHTTPError) Error() string {
	return fmt.Sprintf("providers: model discovery: http %d: %s", e.Status, e.Body)
}

// Status reports the listing of ctx's environment without fetching.
func (d *Discoverer) Status(ctx context.Context) DiscoveryStatus {
	_, ttl, _ := d.durations()
	d.mu.Lock()
	defer d.mu.Unlock()
	st := d.state(ctx)
	out := DiscoveryStatus{OK: st.ok, FetchedAt: st.fetchedAt}
	if st.ok {
		out.Stale = d.clock().Sub(st.fetchedAt) >= ttl
	}
	if st.lastErr != nil {
		out.Err = st.lastErr.Error()
		var he *DiscoveryHTTPError
		if errors.As(st.lastErr, &he) {
			out.HTTPStatus = he.Status
		}
		_, out.NoKey = AsNoKey(st.lastErr)
	}
	return out
}

// Refresh fetches the listing of ctx's environment now, whatever its
// age, and waits for the result. The previous listing stays when the
// fetch fails; the error is returned.
func (d *Discoverer) Refresh(ctx context.Context) error {
	d.mu.Lock()
	st := d.state(ctx)
	ch := st.inflight
	if ch == nil {
		ch = make(chan struct{})
		st.inflight = ch
		go d.refresh(context.WithoutCancel(ctx), st, ch)
	}
	d.mu.Unlock()
	select {
	case <-ch:
	case <-ctx.Done():
		return ctx.Err()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return st.lastErr
}

// maxDiscoveryEnvs bounds the environments a Discoverer caches.
const maxDiscoveryEnvs = 16

// state returns the cache of ctx's environment (d.mu held).
func (d *Discoverer) state(ctx context.Context) *discoveryState {
	e := netx.EnvFrom(ctx)
	if e == nil || e.Key() == "" || d.FromEnv == nil {
		d.discoveryState.url, d.discoveryState.header = d.URL, d.Header
		d.discoveryState.persist = true
		d.loadCache()
		return &d.discoveryState
	}
	if st, ok := d.byEnv[e.Key()]; ok {
		return st
	}
	if d.byEnv == nil {
		d.byEnv = map[string]*discoveryState{}
	}
	for len(d.envKey) >= maxDiscoveryEnvs {
		delete(d.byEnv, d.envKey[0])
		d.envKey = d.envKey[1:]
	}
	st := &discoveryState{}
	st.url, st.header = d.FromEnv(e.Lookup())
	d.byEnv[e.Key()] = st
	d.envKey = append(d.envKey, e.Key())
	return st
}

func (d *Discoverer) clock() time.Time {
	if d.now != nil {
		return d.now()
	}
	return time.Now()
}

func (d *Discoverer) durations() (timeout, ttl, errTTL time.Duration) {
	timeout, ttl, errTTL = d.Timeout, d.TTL, d.ErrorTTL
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	if errTTL <= 0 {
		errTTL = time.Minute
	}
	return
}

// Models returns the cached listing, fetching it when needed. ok=false
// means no listing has ever succeeded (err says why); callers then fall
// back to configured models.
func (d *Discoverer) Models(ctx context.Context) (models []DiscoveredModel, ok bool, err error) {
	_, ttl, errTTL := d.durations()
	d.mu.Lock()
	st := d.state(ctx)
	now := d.clock()
	if st.ok {
		stale := now.Sub(st.fetchedAt) >= ttl
		backoff := !st.failedAt.IsZero() && now.Sub(st.failedAt) < errTTL
		if stale && !backoff && st.inflight == nil {
			ch := make(chan struct{})
			st.inflight = ch
			go d.refresh(context.WithoutCancel(ctx), st, ch)
		}
		out := append([]DiscoveredModel(nil), st.models...)
		d.mu.Unlock()
		return out, true, nil
	}
	if !st.failedAt.IsZero() && now.Sub(st.failedAt) < errTTL {
		err := st.lastErr
		d.mu.Unlock()
		return nil, false, err
	}
	ch := st.inflight
	if ch == nil {
		ch = make(chan struct{})
		st.inflight = ch
		go d.refresh(context.WithoutCancel(ctx), st, ch)
	}
	d.mu.Unlock()

	select {
	case <-ch:
	case <-ctx.Done():
		return nil, false, ctx.Err()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if st.ok {
		return append([]DiscoveredModel(nil), st.models...), true, nil
	}
	return nil, false, st.lastErr
}

// Invalidate drops the freshness marks so the next Models call refetches.
func (d *Discoverer) Invalidate() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.fetchedAt, d.failedAt = time.Time{}, time.Time{}
	for _, st := range d.byEnv {
		st.fetchedAt, st.failedAt = time.Time{}, time.Time{}
	}
}

func (d *Discoverer) refresh(ctx context.Context, st *discoveryState, done chan struct{}) {
	timeout, _, _ := d.durations()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	d.mu.Lock()
	url, header := st.url, st.header
	d.mu.Unlock()
	if st.persist && d.Request != nil {
		if u, h := d.Request(ctx); u != "" {
			header = h
		}
	}
	var models []DiscoveredModel
	var err error
	if d.AddKey != nil {
		header, err = d.AddKey(WithKeyTarget(ctx, url), header)
	}
	if err == nil {
		models, err = d.fetch(ctx, url, header)
	}
	cancel()
	d.mu.Lock()
	if err != nil {
		st.failedAt, st.lastErr = d.clock(), err
	} else {
		st.models, st.ok, st.fetchedAt = models, true, d.clock()
		st.failedAt, st.lastErr = time.Time{}, nil
		if st.persist {
			d.saveCache(url, models, st.fetchedAt)
		}
	}
	st.inflight = nil
	d.mu.Unlock()
	close(done)
}

// wireModel accepts the field spellings used by OpenAI-compatible
// gateways (LiteLLM: max_input_tokens/max_output_tokens; OpenRouter:
// context_length), and Anthropic (display_name, max_input_tokens,
// max_tokens).
type wireModel struct {
	ID              string `json:"id"`
	DisplayName     string `json:"display_name"`
	Name            string `json:"name"`
	ContextWindow   int    `json:"context_window"`
	ContextLength   int    `json:"context_length"`
	MaxInputTokens  int    `json:"max_input_tokens"`
	MaxOutputTokens int    `json:"max_output_tokens"`
	MaxTokens       int    `json:"max_tokens"`
}

func firstPositive(vs ...int) int {
	for _, v := range vs {
		if v > 0 {
			return v
		}
	}
	return 0
}

func (d *Discoverer) fetch(ctx context.Context, url string, header http.Header) ([]DiscoveredModel, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("providers: model discovery: %w", err)
	}
	for k, vs := range header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	// The headers may carry a key: no redirect off the origin.
	client := sameOriginClient(ctx, d.Client)
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("providers: model discovery: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("providers: model discovery: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &DiscoveryHTTPError{Status: resp.StatusCode, Body: Sanitize(string(body), 200)}
	}
	var env struct {
		Data []wireModel `json:"data"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, fmt.Errorf("providers: model discovery: decode: %w", err)
	}
	out := make([]DiscoveredModel, 0, len(env.Data))
	seen := map[string]bool{}
	for _, m := range env.Data {
		if m.ID == "" || seen[m.ID] {
			continue
		}
		seen[m.ID] = true
		out = append(out, DiscoveredModel{
			ID:            m.ID,
			Display:       firstNonEmpty(m.DisplayName, m.Name),
			ContextWindow: firstPositive(m.ContextWindow, m.ContextLength, m.MaxInputTokens),
			MaxOutput:     firstPositive(m.MaxOutputTokens, m.MaxTokens),
		})
	}
	return out, nil
}

func firstNonEmpty(vs ...string) string {
	for _, v := range vs {
		if v != "" {
			return v
		}
	}
	return ""
}
