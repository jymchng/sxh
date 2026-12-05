package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/netx"
)

// DiscoveredModel is one entry of a provider's model listing endpoint.
// Zero numeric fields mean the endpoint did not report the figure.
type DiscoveredModel struct {
	ID            string
	Display       string
	ContextWindow int
	MaxOutput     int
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

	mu        sync.Mutex
	models    []DiscoveredModel
	ok        bool      // models holds a successful listing
	fetchedAt time.Time // last successful fetch
	failedAt  time.Time // last failed fetch
	lastErr   error
	inflight  chan struct{}
	now       func() time.Time // tests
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
	now := d.clock()
	if d.ok {
		stale := now.Sub(d.fetchedAt) >= ttl
		backoff := !d.failedAt.IsZero() && now.Sub(d.failedAt) < errTTL
		if stale && !backoff && d.inflight == nil {
			ch := make(chan struct{})
			d.inflight = ch
			go d.refresh(context.Background(), ch)
		}
		out := append([]DiscoveredModel(nil), d.models...)
		d.mu.Unlock()
		return out, true, nil
	}
	if !d.failedAt.IsZero() && now.Sub(d.failedAt) < errTTL {
		err := d.lastErr
		d.mu.Unlock()
		return nil, false, err
	}
	ch := d.inflight
	if ch == nil {
		ch = make(chan struct{})
		d.inflight = ch
		go d.refresh(context.WithoutCancel(ctx), ch)
	}
	d.mu.Unlock()

	select {
	case <-ch:
	case <-ctx.Done():
		return nil, false, ctx.Err()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.ok {
		return append([]DiscoveredModel(nil), d.models...), true, nil
	}
	return nil, false, d.lastErr
}

// Invalidate drops the freshness marks so the next Models call refetches.
func (d *Discoverer) Invalidate() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.fetchedAt, d.failedAt = time.Time{}, time.Time{}
}

func (d *Discoverer) refresh(ctx context.Context, done chan struct{}) {
	timeout, _, _ := d.durations()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	models, err := d.fetch(ctx)
	cancel()
	d.mu.Lock()
	if err != nil {
		d.failedAt, d.lastErr = d.clock(), err
	} else {
		d.models, d.ok, d.fetchedAt = models, true, d.clock()
		d.failedAt, d.lastErr = time.Time{}, nil
	}
	d.inflight = nil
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

func (d *Discoverer) fetch(ctx context.Context) ([]DiscoveredModel, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.URL, nil)
	if err != nil {
		return nil, fmt.Errorf("providers: model discovery: %w", err)
	}
	for k, vs := range d.Header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	client := d.Client
	if client == nil {
		client = netx.Client(0)
	}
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
		return nil, fmt.Errorf("providers: model discovery: http %d: %s", resp.StatusCode, Sanitize(string(body), 200))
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
