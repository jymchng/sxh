package web

import (
	"container/list"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sxh-io/sxh/internal/tools"
)

// Claude Code 2.1.336's WebFetch limits.
const (
	// MaxURLLength is the longest URL accepted (characters).
	MaxURLLength = 2000
	// MaxContentBytes caps a response body (axios maxContentLength).
	MaxContentBytes = 10 << 20
	// RequestTimeout bounds one HTTP request, redirects excluded.
	RequestTimeout = 60 * time.Second
	// DefaultDeadline bounds a whole fetch, redirects included
	// (CLAUDE_CODE_WEBFETCH_DEADLINE_MS overrides it).
	DefaultDeadline = 5 * time.Minute
	// MaxRedirects is the number of same-host redirects followed.
	MaxRedirects = 10
	// DefaultCacheTTL is how long a fetched page is reused
	// (CLAUDE_CODE_WEBFETCH_CACHE_TTL_MS overrides it).
	DefaultCacheTTL = 15 * time.Minute
	// CacheMaxBytes bounds the cache (content characters).
	CacheMaxBytes = 50 << 20
)

// Page is a fetched page.
type Page struct {
	// Bytes is the size of the response body as received.
	Bytes       int
	Code        int
	CodeText    string
	ContentType string
	// Content is the body as text: Markdown for an HTML page.
	Content string
	// PersistedPath is where a binary body was saved (Fetcher.SaveBinary),
	// PersistedSize its size.
	PersistedPath string
	PersistedSize int
}

// Redirect is a redirect the fetch did not follow (another host, scheme
// or port).
type Redirect struct {
	OriginalURL string
	RedirectURL string
	StatusCode  int
}

// HTTPError is a response that was neither a success nor a redirect.
type HTTPError struct {
	StatusCode int
	RetryAfter string
}

// Outcome is the result of Fetch: exactly one field is set.
type Outcome struct {
	Page      *Page
	Redirect  *Redirect
	HTTPError *HTTPError
}

// Error is a fetch failure with its model-facing text.
type Error struct {
	Msg  string
	Code string
	// refused443: the site itself refused the connection on https's
	// port (not a proxy on the way).
	refused443 bool
}

// UpgradedNote ends the error of an http address that was fetched as
// https and whose site refused the connection (Claude Code 2.1.353).
const UpgradedNote = ". The URL was upgraded to HTTPS. The site may be down or blocked, or may serve only plain HTTP, which this tool does not fetch."

// hostWithoutPort is the URL's host with no port (an IPv6 literal keeps
// its brackets).
func hostWithoutPort(u *url.URL) string {
	h := u.Hostname()
	if strings.Contains(h, ":") {
		return "[" + h + "]"
	}
	return h
}

func (e *Error) Error() string { return e.Msg }

// Fetcher fetches pages for WebFetch.
type Fetcher struct {
	// Client returns the HTTP client of the call (the session's network:
	// proxy, CA, mTLS). It must not follow redirects itself; Fetch sets
	// CheckRedirect on a copy.
	Client func(ctx context.Context) *http.Client
	// UserAgent is sent with every request.
	UserAgent string
	// Deadline bounds a whole fetch (0 = DefaultDeadline; negative = none).
	Deadline time.Duration
	// RequestTimeout bounds one request (0 = RequestTimeout).
	RequestTimeout time.Duration
	// Cache holds fetched pages (nil = no cache).
	Cache *Cache
	// DotlessHint ends the refusal of a host without a dot.
	DotlessHint string
	// SaveBinary keeps a binary body (IsBinaryContentType) in a file the
	// model can read and returns its path (nil = not kept).
	SaveBinary func(body []byte, contentType string) (string, error)
	// Preflight is the domain safety check run before a page is fetched
	// (nil = skipped, as Claude Code with skipWebFetchPreflight).
	Preflight *DomainCheck
}

// IsBinaryContentType reports whether a body of this type is kept in a
// file (Claude Code's szo): anything but text/*, JSON, XML, JavaScript
// and form data.
func IsBinaryContentType(ct string) bool {
	if ct == "" {
		return false
	}
	t, _, _ := strings.Cut(ct, ";")
	t = strings.ToLower(strings.TrimSpace(t))
	switch {
	case strings.HasPrefix(t, "text/"),
		strings.HasSuffix(t, "+json"), t == "application/json",
		strings.HasSuffix(t, "+xml"), t == "application/xml",
		strings.HasPrefix(t, "application/javascript"),
		t == "application/x-www-form-urlencoded":
		return false
	}
	return true
}

// ValidURL applies Claude Code's checks before anything is fetched: at
// most 2000 characters, parseable, no credentials, a host name with a
// dot.
func ValidURL(raw string) error {
	if len(raw) > MaxURLLength {
		return &Error{Msg: "Invalid URL", Code: "invalid_url"}
	}
	u, err := url.Parse(tools.CleanURL(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return &Error{Msg: "Invalid URL", Code: "invalid_url"}
	}
	if u.User != nil {
		return &Error{Msg: "Invalid URL", Code: "invalid_url"}
	}
	if !strings.Contains(u.Hostname(), ".") {
		return &Error{Msg: "", Code: "dotless_host"}
	}
	return nil
}

// Fetch gets a URL as Claude Code's WebFetch does: http is upgraded to
// https, redirects to the same host (give or take "www.") are followed
// up to MaxRedirects, others are returned unfollowed; non-2xx responses
// are returned as HTTPError without their body; an HTML page is
// converted to Markdown. key names the cache entry (the session and the
// URL as given).
func (f *Fetcher) Fetch(ctx context.Context, key, raw string) (Outcome, error) {
	if err := ValidURL(raw); err != nil {
		var fe *Error
		if errors.As(err, &fe) && fe.Code == "dotless_host" {
			fe.Msg = "WebFetch cannot fetch localhost or other hostnames without a dot." + f.DotlessHint
		}
		return Outcome{}, err
	}
	if f.Cache != nil {
		if p, ok := f.Cache.Get(key); ok {
			return Outcome{Page: p}, nil
		}
	}
	raw = tools.CleanURL(raw)
	target := raw
	// upgraded: an http address with no port of its own (or http's
	// default, which the URL drops) is fetched on https's port.
	upgraded := false
	if u, err := url.Parse(raw); err == nil && u.Scheme == "http" {
		u.Scheme = "https"
		if p := u.Port(); p == "" || p == "80" {
			u.Host = hostWithoutPort(u)
			upgraded = true
		}
		target = u.String()
	}
	if f.Preflight != nil {
		if u, err := url.Parse(target); err == nil {
			if err := f.Preflight.Check(ctx, f.client(ctx), f.UserAgent, u.Hostname()); err != nil {
				return Outcome{}, err
			}
		}
	}
	deadline := f.Deadline
	if deadline == 0 {
		deadline = DefaultDeadline
	}
	if deadline > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, deadline)
		defer cancel()
	}
	out, err := f.get(ctx, target, 0)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() != nil && deadline > 0 {
			return Outcome{}, &Error{Msg: fmt.Sprintf("Fetch did not complete within the %ds deadline", int(deadline/time.Second)), Code: "EDEADLINE"}
		}
		var fe *Error
		if upgraded && errors.As(err, &fe) && fe.refused443 {
			return Outcome{}, &Error{Msg: fe.Msg + UpgradedNote, Code: fe.Code}
		}
		return Outcome{}, err
	}
	if out.Page != nil && f.Cache != nil {
		f.Cache.Put(key, out.Page)
	}
	return out, nil
}

// client is the call's HTTP client (http.DefaultClient without one).
func (f *Fetcher) client(ctx context.Context) *http.Client {
	if f.Client != nil {
		if c := f.Client(ctx); c != nil {
			return c
		}
	}
	return http.DefaultClient
}

var redirectCodes = map[int]bool{301: true, 302: true, 303: true, 307: true, 308: true}

func (f *Fetcher) get(ctx context.Context, target string, depth int) (Outcome, error) {
	if depth > MaxRedirects {
		return Outcome{}, &Error{Msg: fmt.Sprintf("Too many redirects (exceeded %d)", MaxRedirects), Code: "too_many_redirects"}
	}
	client := *f.client(ctx)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	client.Timeout = f.RequestTimeout
	if client.Timeout == 0 {
		client.Timeout = RequestTimeout
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return Outcome{}, &Error{Msg: "Invalid URL", Code: "invalid_url"}
	}
	req.Header.Set("Accept", "text/markdown, text/html, */*")
	if f.UserAgent != "" {
		req.Header.Set("User-Agent", f.UserAgent)
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return Outcome{}, ctx.Err()
		}
		return Outcome{}, &Error{Msg: transportMessage(err), Code: "transport", refused443: refusedOn(err, "443")}
	}
	defer resp.Body.Close()
	code := resp.StatusCode
	switch {
	case code >= 200 && code < 300:
	case redirectCodes[code]:
		loc := strings.TrimSpace(resp.Header.Get("Location"))
		if loc == "" {
			return Outcome{HTTPError: &HTTPError{StatusCode: code}}, nil
		}
		next, err := resp.Request.URL.Parse(loc)
		if err != nil {
			return Outcome{HTTPError: &HTTPError{StatusCode: code}}, nil
		}
		if PermittedRedirect(target, next.String()) {
			return f.get(ctx, next.String(), depth+1)
		}
		return Outcome{Redirect: &Redirect{OriginalURL: target, RedirectURL: next.String(), StatusCode: code}}, nil
	default:
		he := &HTTPError{StatusCode: code}
		if ra := resp.Header.Get("Retry-After"); retryAfterOK(ra) {
			he.RetryAfter = ra
		}
		return Outcome{HTTPError: he}, nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxContentBytes+1))
	if err != nil {
		if ctx.Err() != nil {
			return Outcome{}, ctx.Err()
		}
		return Outcome{}, &Error{Msg: transportMessage(err), Code: "transport"}
	}
	if len(body) > MaxContentBytes {
		return Outcome{}, &Error{Msg: fmt.Sprintf("maxContentLength size of %d exceeded", MaxContentBytes), Code: "too_large"}
	}
	ct := resp.Header.Get("Content-Type")
	text := string(body)
	if strings.Contains(strings.ToLower(ct), "text/html") {
		text = HTMLToMarkdown(text)
	}
	page := &Page{Bytes: len(body), Code: code, CodeText: codeText(resp), ContentType: ct, Content: text}
	if f.SaveBinary != nil && IsBinaryContentType(ct) {
		if path, err := f.SaveBinary(body, ct); err == nil && path != "" {
			page.PersistedPath, page.PersistedSize = path, len(body)
		}
	}
	return Outcome{Page: page}, nil
}

func retryAfterOK(v string) bool {
	if v == "" || len(v) > 6 {
		return false
	}
	for _, r := range v {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// codeText is the response's reason phrase ("OK"), else the standard
// text of its status code, else "Unknown Status".
func codeText(resp *http.Response) string {
	if _, phrase, ok := strings.Cut(resp.Status, " "); ok && phrase != "" {
		return phrase
	}
	return StatusText(resp.StatusCode)
}

// StatusText is the standard text of a status code ("Unknown Status").
func StatusText(code int) string {
	if t := http.StatusText(code); t != "" {
		return t
	}
	return "Unknown Status"
}

// refusedOn reports whether err is a connection refused by the address
// with that port.
func refusedOn(err error, port string) bool {
	var oe *net.OpError
	if !errors.As(err, &oe) || oe.Op != "dial" || oe.Addr == nil || !errors.Is(err, syscall.ECONNREFUSED) {
		return false
	}
	_, p, perr := net.SplitHostPort(oe.Addr.String())
	return perr == nil && p == port
}

// transportMessage turns a client error into the message the model sees:
// Claude Code's (Node's) words for a refused connection (`connect
// ECONNREFUSED <ip>:<port>`) and a name that does not resolve
// (`getaddrinfo ENOTFOUND <host>`), else the cause without Go's
// "Get \"url\": " prefix.
func transportMessage(err error) string {
	var oe *net.OpError
	if errors.As(err, &oe) && oe.Op == "dial" && oe.Addr != nil && errors.Is(err, syscall.ECONNREFUSED) {
		return "connect ECONNREFUSED " + oe.Addr.String()
	}
	var de *net.DNSError
	if errors.As(err, &de) && de.IsNotFound && de.Name != "" {
		return "getaddrinfo ENOTFOUND " + de.Name
	}
	var ue *url.Error
	if errors.As(err, &ue) && ue.Err != nil {
		err = ue.Err
	}
	msg := err.Error()
	if msg == "" {
		return "Connection failed"
	}
	return msg
}

// Cache keeps fetched pages for a while, bounded by the size of their
// content (least recently used first out).
type Cache struct {
	mu       sync.Mutex
	ttl      func() time.Duration
	maxBytes int
	size     int
	ll       *list.List
	items    map[string]*list.Element
	now      func() time.Time
}

type cacheEntry struct {
	key     string
	page    *Page
	expires time.Time
	size    int
}

// NewCache returns a cache whose entries expire after ttl() (read at
// every insertion).
func NewCache(ttl func() time.Duration, maxBytes int) *Cache {
	if maxBytes <= 0 {
		maxBytes = CacheMaxBytes
	}
	return &Cache{ttl: ttl, maxBytes: maxBytes, ll: list.New(), items: map[string]*list.Element{}, now: time.Now}
}

// Get returns a live entry.
func (c *Cache) Get(key string) (*Page, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[key]
	if !ok {
		return nil, false
	}
	e := el.Value.(*cacheEntry)
	if !c.now().Before(e.expires) {
		c.remove(el)
		return nil, false
	}
	c.ll.MoveToFront(el)
	return e.page, true
}

// Put stores a page.
func (c *Cache) Put(key string, p *Page) {
	ttl := DefaultCacheTTL
	if c.ttl != nil {
		ttl = c.ttl()
	}
	if ttl <= 0 {
		return
	}
	size := max(1, len(p.Content))
	if size > c.maxBytes {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		c.remove(el)
	}
	c.items[key] = c.ll.PushFront(&cacheEntry{key: key, page: p, expires: c.now().Add(ttl), size: size})
	c.size += size
	for c.size > c.maxBytes {
		if back := c.ll.Back(); back != nil {
			c.remove(back)
		}
	}
}

// Clear empties the cache.
func (c *Cache) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ll.Init()
	c.items = map[string]*list.Element{}
	c.size = 0
}

func (c *Cache) remove(el *list.Element) {
	e := el.Value.(*cacheEntry)
	c.ll.Remove(el)
	delete(c.items, e.key)
	c.size -= e.size
}
