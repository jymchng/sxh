package providers

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/netx"
)

// ErrorKind classifies provider failures. Classification drives the
// agent loop's retry decisions and observability.
type ErrorKind string

const (
	ErrAuth       ErrorKind = "auth"
	ErrRateLimit  ErrorKind = "rate_limit"
	ErrTimeout    ErrorKind = "timeout"
	ErrCancelled  ErrorKind = "cancelled"
	ErrBadRequest ErrorKind = "bad_request"
	ErrServer     ErrorKind = "server"
	// ErrOverloaded marks a provider that is temporarily overloaded or
	// unavailable (HTTP 503/529, Anthropic overloaded_error). It is
	// retryable and triggers the configured fallback model.
	ErrOverloaded ErrorKind = "overloaded"
	ErrNetwork    ErrorKind = "network"
	ErrUnknown    ErrorKind = "unknown"
)

// Error is the normalised provider failure. Retryable reports whether the
// caller may retry the same request after a backoff.
type Error struct {
	Provider   string
	Kind       ErrorKind
	StatusCode int
	Retryable  bool
	Msg        string
	// RequestID is the server's request id (request-id or x-request-id
	// header), quoted in the message so a failure can be traced.
	RequestID string
	// ClientRequestID is the X-Client-Request-Id sxh sent, quoted when
	// the server returned no request id of its own.
	ClientRequestID string
	// RetryAfter is the wait the server asked for (retry-after-ms or
	// Retry-After); 0 when it gave none.
	RetryAfter time.Duration

	// What DescribeAPIError reads to word the failure as Claude Code
	// does (apierror.go).

	// HeaderValue is a request header refused before the request was
	// sent (netx.HeaderValueError).
	HeaderValue *netx.HeaderValueError
	// Body is the response body of an HTTP refusal (as read, at most
	// 8 KiB) or the data of a stream's error event.
	Body string
	// Stream marks an error event of the response stream (no HTTP
	// status of its own; StatusCode is the one sxh derived from it).
	Stream bool
	// Host is the API endpoint's host ("" when unknown).
	Host string
	// Anthropic marks a request to Anthropic's Messages API (sent with
	// an anthropic-version header), at api.anthropic.com or a gateway.
	Anthropic bool
	// UsageLimit is the plan's usage limit a 429 of the Anthropic API
	// refused the request for (its unified headers), nil for any other
	// refusal.
	UsageLimit *RateLimit
	// Edge marks a 403 that a network edge (Cloudflare) answered: no
	// request id, a cf-ray or Cloudflare server header.
	Edge bool
	// Model is the model of the failed request (set by the agent loop).
	Model string
	// NetCode names a transport failure as Node does (ECONNREFUSED,
	// ENOTFOUND, ...), "" for none.
	NetCode string
	// Timeout is the client-side timeout that ended the request, if one
	// did.
	Timeout *TimeoutError
	// NoKey marks a request that had no API key (NoKeyError); Msg says
	// how to provide one.
	NoKey bool
	// LastResort marks a refusal no retry of the same model mends: an
	// unexplained 400 that the adapter's blind heals did not mend. A
	// fallback model takes over at once (FallbackLastResort).
	LastResort bool
	// NonStreamingFallback marks a failure of a response stream after
	// the request was accepted (an error event, a broken connection):
	// Claude Code 2.1.353 sends the request again without streaming
	// (Request.NonStreaming), at once, or after the third overloaded
	// error in a row (probes of 2026-12-21,
	// docs/cc-parity/captures/cc-2.1.353/nonstreaming-fallback). Not set
	// with CLAUDE_CODE_DISABLE_NONSTREAMING_FALLBACK.
	NonStreamingFallback bool
	// Refusal marks a response the model's safety classifiers stopped
	// (refusal.go).
	Refusal *RefusalInfo
}

// NonStreamingMaxTokens is the largest max_tokens of a request sent
// without streaming (Claude Code 2.1.353's non-streaming fallback sends
// 64000 where the stream asked 128000).
const NonStreamingMaxTokens = 64000

// EnvDisableNonStreamingFallback turns Claude Code's non-streaming
// fallback off: a failed stream is retried as a stream.
const EnvDisableNonStreamingFallback = "CLAUDE_CODE_DISABLE_NONSTREAMING_FALLBACK"

func (e *Error) Error() string {
	msg := fmt.Sprintf("provider %s: %s: %s", e.Provider, e.Kind, e.Msg)
	switch {
	case e.RequestID != "" && !strings.Contains(e.Msg, e.RequestID):
		msg += " (request id: " + e.RequestID + ")"
	case e.RequestID == "" && e.ClientRequestID != "":
		msg += " (client request id: " + e.ClientRequestID + ")"
	}
	return msg
}

// AsError extracts a *Error from an error chain.
func AsError(err error) (*Error, bool) {
	var pe *Error
	if errors.As(err, &pe) {
		return pe, true
	}
	return nil, false
}

// Classify maps an HTTP status or transport error onto a normalised
// *Error for the named provider.
func Classify(provider string, statusCode int, err error) *Error {
	pe := &Error{Provider: provider, StatusCode: statusCode}
	switch {
	case func() bool { _, ok := AsNoKey(err); return ok }():
		// No key anywhere: retrying cannot help, the message says what
		// to do.
		nk, _ := AsNoKey(err)
		pe.Kind, pe.Retryable, pe.Msg, pe.NoKey = ErrAuth, false, nk.Error(), true
		pe.StatusCode = nk.Status
		return pe
	case func() bool { var hv *netx.HeaderValueError; return errors.As(err, &hv) }():
		// A header the HTTP runtime refuses, found before the request
		// left (Claude Code's InvalidRequestHeaderValueError): sending
		// it again cannot help.
		var hv *netx.HeaderValueError
		errors.As(err, &hv)
		pe.Kind, pe.Retryable, pe.Msg, pe.HeaderValue = ErrBadRequest, false, hv.Text(), hv
		return pe
	case errors.Is(err, context.Canceled):
		pe.Kind, pe.Retryable, pe.Msg = ErrCancelled, false, "request cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		pe.Kind, pe.Retryable, pe.Msg = ErrTimeout, true, "request timed out"
		var te *TimeoutError
		if errors.As(err, &te) {
			pe.Msg, pe.Timeout = te.Msg, te
		}
		pe.noteRequest(err)
	case err != nil && netx.IsCertificateError(err):
		// Claude Code reports a certificate failure on the first
		// attempt: retrying cannot fix the trust setup.
		pe.Kind, pe.Retryable, pe.Msg = ErrNetwork, false, "TLS certificate verification failed: "+err.Error()+"; "+netx.CertificateHint
		pe.noteRequest(err)
		return pe
	case err != nil:
		pe.NetCode = netCode(err)
		pe.noteRequest(err)
		var ne net.Error
		if errors.As(err, &ne) {
			pe.Kind, pe.Retryable, pe.Msg = ErrNetwork, true, ne.Error()
			return pe
		}
		pe.Kind, pe.Retryable, pe.Msg = ErrNetwork, true, err.Error()
		return pe
	}
	if err == nil && statusCode != 0 {
		pe.Msg = fmt.Sprintf("http %d", statusCode)
		switch {
		case statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden:
			pe.Kind, pe.Retryable = ErrAuth, false
		case statusCode == http.StatusTooManyRequests:
			pe.Kind, pe.Retryable = ErrRateLimit, true
		case statusCode == http.StatusRequestTimeout:
			pe.Kind, pe.Retryable = ErrTimeout, true
		case statusCode == http.StatusConflict:
			// Retried like the Anthropic SDK does (lock timeouts).
			pe.Kind, pe.Retryable = ErrServer, true
		case statusCode >= 400 && statusCode < 500:
			pe.Kind, pe.Retryable = ErrBadRequest, false
		case statusCode == http.StatusServiceUnavailable || statusCode == 529:
			pe.Kind, pe.Retryable = ErrOverloaded, true
		case statusCode >= 500:
			pe.Kind, pe.Retryable = ErrServer, true
		default:
			pe.Kind, pe.Retryable = ErrUnknown, false
		}
	}
	if pe.Kind == "" {
		pe.Kind, pe.Msg = ErrUnknown, "unknown provider error"
	}
	return pe
}

// ClassifyResponse classifies a non-2xx response: the status as in
// Classify, then the server's x-should-retry header (true or false)
// overrides the retry decision, as in Claude Code. The request id and
// the Retry-After wait are kept, and body (truncated) is the message.
func ClassifyResponse(provider string, resp *http.Response, body []byte) *Error {
	ObserveRateLimits(provider, resp.Header)
	pe := Classify(provider, resp.StatusCode, nil)
	switch strings.ToLower(strings.TrimSpace(resp.Header.Get("x-should-retry"))) {
	case "true":
		pe.Retryable = true
	case "false":
		pe.Retryable = false
	}
	if pe.UsageLimit = rejectedUsageLimit(resp); pe.UsageLimit != nil {
		pe.Retryable = false // no retry helps before it resets
	}
	pe.RequestID = RequestID(resp.Header)
	if resp.Request != nil {
		pe.ClientRequestID = resp.Request.Header.Get("X-Client-Request-Id")
	}
	pe.RetryAfter = ParseRetryAfter(resp.Header, time.Now())
	if msg := Sanitize(string(body), 512); msg != "" {
		pe.Msg = msg
	}
	pe.Body = strings.TrimSpace(string(body))
	if req := resp.Request; req != nil {
		if req.URL != nil {
			pe.Host = req.URL.Host
		}
		pe.Anthropic = req.Header.Get("anthropic-version") != ""
	}
	if resp.StatusCode == http.StatusForbidden && pe.RequestID == "" {
		server := strings.ToLower(resp.Header.Get("Server"))
		pe.Edge = resp.Header.Get("cf-ray") != "" || strings.Contains(server, "cloudflare")
	}
	return pe
}

// noteRequest takes the endpoint of a transport failure from the
// *url.Error in its chain.
func (pe *Error) noteRequest(err error) {
	var ue *url.Error
	if !errors.As(err, &ue) {
		return
	}
	if u, perr := url.Parse(ue.URL); perr == nil {
		pe.Host = u.Host
		pe.Anthropic = strings.HasSuffix(strings.TrimRight(u.Path, "/"), "/messages")
	}
}

// RequestID returns the server's request id header, if any.
func RequestID(h http.Header) string {
	for _, n := range []string{"request-id", "x-request-id"} {
		if v := strings.TrimSpace(h.Get(n)); v != "" {
			return Sanitize(v, 128)
		}
	}
	return ""
}

// IsOverloaded reports whether err is a provider failure meaning the
// model is overloaded or temporarily unavailable.
func IsOverloaded(err error) bool {
	pe, ok := AsError(err)
	return ok && pe.Kind == ErrOverloaded
}

// Sanitize truncates provider error bodies so prompt content never leaks
// into logs at full length.
func Sanitize(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

// TooLong describes a provider's refusal of a request whose prompt does
// not fit the model's context window: the request's size and the limit,
// in tokens, when the message gives them (0 otherwise).
type TooLong struct {
	Actual, Limit int64
}

// Gap is how many tokens the request is over the limit (0 = unknown).
func (t TooLong) Gap() int64 {
	if t.Actual > t.Limit && t.Limit > 0 {
		return t.Actual - t.Limit
	}
	return 0
}

var (
	// Anthropic: "prompt is too long: 215000 tokens > 200000 maximum".
	tooLongAnthropic = regexp.MustCompile(`(?i)prompt is too long:\s*(\d+)\s*tokens?\s*>\s*(\d+)`)
	// Anthropic, input and max_tokens: "input length and `max_tokens`
	// exceed context limit: 190000 + 32000 > 200000".
	tooLongInputMax = regexp.MustCompile(`(?i)exceed context limit:\s*(\d+)\s*\+\s*(\d+)\s*>\s*(\d+)`)
	// OpenAI: "This model's maximum context length is 128000 tokens.
	// However, your messages resulted in 130000 tokens".
	tooLongOpenAI = regexp.MustCompile(`(?i)maximum context length is\s*(\d+)\s*tokens?.{0,40}?(?:resulted in|requested|you have)\s*(\d+)\s*tokens?`)
	// Other wordings of the same refusal (no sizes).
	tooLongWords = regexp.MustCompile(`(?i)prompt is too long|context_length_exceeded|maximum context length|exceeds? the (?:model'?s? )?(?:maximum )?context (?:window|length)|request_too_large|input is too long|too many (?:total |input )?tokens`)
)

// PromptTooLong reports whether err is a provider's refusal of a request
// that is too long for the model (Anthropic's "prompt is too long",
// OpenAI-compatible "context_length_exceeded"), with the sizes it gives.
// Claude Code compacts the conversation on that refusal and sends the
// request again (reactive compaction).
func PromptTooLong(err error) (TooLong, bool) {
	if err == nil {
		return TooLong{}, false
	}
	pe, ok := AsError(err)
	if !ok || (pe.Kind != ErrBadRequest && pe.Kind != ErrUnknown) {
		return TooLong{}, false
	}
	msg := pe.Msg
	num := func(s string) int64 { n, _ := strconv.ParseInt(s, 10, 64); return n }
	if m := tooLongAnthropic.FindStringSubmatch(msg); m != nil {
		return TooLong{Actual: num(m[1]), Limit: num(m[2])}, true
	}
	if m := tooLongInputMax.FindStringSubmatch(msg); m != nil {
		return TooLong{Actual: num(m[1]) + num(m[2]), Limit: num(m[3])}, true
	}
	if m := tooLongOpenAI.FindStringSubmatch(msg); m != nil {
		return TooLong{Actual: num(m[2]), Limit: num(m[1])}, true
	}
	if tooLongWords.MatchString(msg) || pe.StatusCode == http.StatusRequestEntityTooLarge {
		return TooLong{}, true
	}
	return TooLong{}, false
}
