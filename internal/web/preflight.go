package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"
)

// Domain safety check (Claude Code 2.1.336's WebFetch preflight): before
// a page is fetched, Anthropic's domain service is asked whether the host
// may be fetched. An allowed host is remembered for five minutes (128
// hosts); a blocked host or a failed check refuses the fetch with Claude
// Code's texts. The setting web.fetch.skip_preflight (Claude Code's
// skipWebFetchPreflight) turns the check off.

// Preflight limits, as Claude Code's.
const (
	// DefaultPreflightURL is the domain service; the host is appended,
	// query-escaped.
	DefaultPreflightURL = "https://api.anthropic.com/api/web/domain_info?domain="
	// PreflightRequestTimeout bounds the request (axios timeout).
	PreflightRequestTimeout = 10 * time.Second
	// PreflightDeadline bounds the whole check.
	PreflightDeadline = 30 * time.Second
	// PreflightCacheTTL is how long an allowed host is remembered.
	PreflightCacheTTL = 5 * time.Minute
	// PreflightCacheMax is the number of allowed hosts remembered.
	PreflightCacheMax = 128
)

// Codes of preflight errors.
const (
	CodeDomainBlocked     = "domain_blocked"
	CodePreflightFailed   = "domain_check_failed"
	CodePreflightDeadline = "EDEADLINE_PREFLIGHT"
	CodePreflightLimited  = "ERATELIMIT_PREFLIGHT"
)

// DomainBlockedText is the refusal of a blocked host.
func DomainBlockedText(host string) string {
	return "sxh is unable to fetch from " + host
}

// DomainCheckFailedText is the refusal when the check gave no verdict;
// code is CodePreflightLimited for an HTTP 429.
func DomainCheckFailedText(host, code string) string {
	if code == CodePreflightLimited {
		return fmt.Sprintf("The safety check for domain %s is rate-limited (too many domain checks from this network; the limit is shared and can stay exhausted for minutes). Do not retry %s in a loop or sleep to wait it out; continue without this page and report that its safety check was rate-limited. A single later attempt is fine; if that is rate-limited too, stop.", host, ToolFetch)
	}
	return fmt.Sprintf("Unable to verify if domain %s is safe to fetch. This may be due to network restrictions or enterprise security policies blocking claude.ai.", host)
}

// DomainCheck asks the domain service about hosts and remembers the
// allowed ones.
type DomainCheck struct {
	// URL is the service with the query up to the host
	// ("" = DefaultPreflightURL).
	URL string
	// RequestTimeout bounds the request (0 = PreflightRequestTimeout);
	// Deadline the whole check (0 = PreflightDeadline).
	RequestTimeout time.Duration
	Deadline       time.Duration

	mu      sync.Mutex
	allowed map[string]time.Time
	now     func() time.Time
}

func (d *DomainCheck) clock() time.Time {
	if d.now != nil {
		return d.now()
	}
	return time.Now()
}

func (d *DomainCheck) cached(host string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	exp, ok := d.allowed[host]
	if ok && d.clock().Before(exp) {
		return true
	}
	if ok {
		delete(d.allowed, host)
	}
	return false
}

func (d *DomainCheck) remember(host string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.allowed == nil {
		d.allowed = map[string]time.Time{}
	}
	now := d.clock()
	if len(d.allowed) >= PreflightCacheMax {
		// Drop expired hosts, then the one that expires first.
		oldest, first := "", time.Time{}
		for h, exp := range d.allowed {
			if !now.Before(exp) {
				delete(d.allowed, h)
				continue
			}
			if oldest == "" || exp.Before(first) {
				oldest, first = h, exp
			}
		}
		if len(d.allowed) >= PreflightCacheMax {
			delete(d.allowed, oldest)
		}
	}
	d.allowed[host] = now.Add(PreflightCacheTTL)
}

// Clear forgets the allowed hosts.
func (d *DomainCheck) Clear() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.allowed = nil
}

// Check returns nil when host may be fetched, else an *Error with Claude
// Code's text. client makes the request; userAgent is sent with it. A
// cancelled ctx is returned as is.
func (d *DomainCheck) Check(ctx context.Context, client *http.Client, userAgent, host string) error {
	if d.cached(host) {
		return nil
	}
	deadline := d.Deadline
	if deadline <= 0 {
		deadline = PreflightDeadline
	}
	cctx, cancel := context.WithTimeout(ctx, deadline)
	defer cancel()
	base := d.URL
	if base == "" {
		base = DefaultPreflightURL
	}
	c := http.DefaultClient
	if client != nil {
		c = client
	}
	cl := *c
	cl.Timeout = d.RequestTimeout
	if cl.Timeout <= 0 {
		cl.Timeout = PreflightRequestTimeout
	}
	failed := func(code string) error {
		return &Error{Msg: DomainCheckFailedText(host, code), Code: code}
	}
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, base+url.QueryEscape(host), nil)
	if err != nil {
		return failed(CodePreflightFailed)
	}
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	resp, err := cl.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var ne interface{ Timeout() bool }
		if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()) {
			return failed(CodePreflightDeadline)
		}
		return failed(CodePreflightFailed)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return failed(CodePreflightFailed)
	}
	if resp.StatusCode == http.StatusOK {
		var verdict map[string]any
		if json.Unmarshal(body, &verdict) == nil && verdict != nil {
			if v, ok := verdict["can_fetch"].(bool); ok && v {
				d.remember(host)
				return nil
			}
			return &Error{Msg: DomainBlockedText(host), Code: CodeDomainBlocked}
		}
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return failed(CodePreflightLimited)
	}
	return failed(CodePreflightFailed)
}
