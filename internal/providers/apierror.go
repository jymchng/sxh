package providers

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Claude Code's API error messages (2.1.337 bundle around offset
// 145190375, function Vjs; the same strings in 2.1.339). A failed model
// call becomes one assistant "API error message" whose text is what the
// user reads: Claude Code's TUI draws it (with a few rows of its own for
// the texts below), `claude -p` prints it, and the transcript stores it
// with the request id and, for some failures, the raw error
// (errorDetails).
const (
	// APIErrorPrefix starts the text of most API error messages
	// ("API Error: 529 Overloaded. ...").
	APIErrorPrefix = "API Error"
	// TextCreditBalance is the message of a "credit balance is too low"
	// refusal; the TUI draws it as "Credit balance too low · Add funds:
	// <BillingURL>".
	TextCreditBalance = "Credit balance is too low"
	// TextCreditAddFunds follows TextCreditBalance when Anthropic's own
	// API (api.anthropic.com) refused the request (Claude Code 2.1.353:
	// "Credit balance is too low · Add funds: clau.de/add-funds").
	TextCreditAddFunds = " · Add funds: clau.de/add-funds"
	// BillingURL is where Anthropic API credits are bought.
	BillingURL = "https://platform.claude.com/spending/billing"
	// TextPromptTooLong is the message of a request whose prompt does not
	// fit the context window; the TUI draws it as "Context limit reached
	// · /compact or /clear to continue".
	TextPromptTooLong = "Prompt is too long"
	// TextRequestTimedOut is the message of a request that timed out.
	TextRequestTimedOut = "Request timed out"
	// TextInvalidAPIKey is the message of a 401 refusing the x-api-key.
	TextInvalidAPIKey = "Invalid API key · Fix external API key"
	// TextKeyHelperFailing is the message of a request whose
	// apiKeyHelper gave no key.
	TextKeyHelperFailing = "Your apiKeyHelper script is failing · This usually means you need to re-authenticate with your provider · Run /status to see the script's error output"
	// TextRepeated529 names the failure of a model that stayed
	// overloaded (HTTP 529) for Repeated529Limit attempts in a row.
	TextRepeated529 = "Repeated 529 Overloaded errors"
	// TextContentFiltered is the API's message for an answer its content
	// filter stopped; it reaches the user as "API Error: 400 Output
	// blocked by content filtering policy".
	TextContentFiltered = "Output blocked by content filtering policy"
	// TextUnprocessable is the API's message for a 422 (shown as
	// "API Error: 422 Request rejected as unprocessable ...").
	TextUnprocessable = "Request rejected as unprocessable by the model (too many or oversized images, or unsupported parameters)"
	// StatusPageURL is Anthropic's status page.
	StatusPageURL = "https://status.claude.com"
	// TextNetworkEdgeBlocked is the message of a 403 that Anthropic's
	// network edge sent before the request reached the API.
	TextNetworkEdgeBlocked = APIErrorPrefix + ": Request blocked before it reached Anthropic's API (HTTP 403) · the network this request came from isn't allowed: usually an unsupported region, or a VPN, proxy or hosting network · signing in again won't change this · check your VPN or network and retry · supported regions: https://anthropic.com/supported-countries"
	// TextDisabledOrg is the message of a 400 refusing an
	// ANTHROPIC_API_KEY whose organization is disabled.
	TextDisabledOrg = "Your ANTHROPIC_API_KEY belongs to a disabled organization · Update or unset the environment variable"
	// TextRequestTooLargeHint ends the 413 messages (interactive).
	TextRequestTooLargeHint = "Accumulated images and attachments in the conversation pushed the request over the limit. Run /compact, or double press esc to go back and remove attachments."
	// RequestBodyLimit is the API's request size limit (Xfn, 32 MB).
	RequestBodyLimit = 32 << 20
)

// Repeated529Limit is how many overloaded (HTTP 529) answers in a row
// end the retries of an Opus, Fable or Mythos model that has no fallback
// model (Claude Code's gEe = 3): the call fails with TextRepeated529.
const Repeated529Limit = 3

// Repeated529Error ends a model call after Repeated529Limit overloaded
// answers in a row. It wraps the last one, so the provider's *Error
// (kind overloaded) is still found in the chain.
type Repeated529Error struct{ Err error }

func (e *Repeated529Error) Error() string { return TextRepeated529 + ": " + e.Err.Error() }
func (e *Repeated529Error) Unwrap() error { return e.Err }

// IsOverloaded529 reports whether err is an overloaded answer as Claude
// Code counts them toward the repeated-529 limit: HTTP 529, or an
// overloaded_error in the body or stream.
func IsOverloaded529(err error) bool {
	pe, ok := AsError(err)
	if !ok {
		return false
	}
	return pe.StatusCode == 529 || strings.Contains(pe.Body, `"type":"overloaded_error"`) || strings.Contains(pe.Msg, `"type":"overloaded_error"`)
}

// GivesUpOnRepeated529 reports whether model belongs to the families for
// which Claude Code stops retrying after Repeated529Limit overloaded
// answers (Opus, Fable, Mythos: R8e, u5t, Kvo).
func GivesUpOnRepeated529(model string) bool {
	m := strings.ToLower(model)
	return strings.Contains(m, "opus") || strings.Contains(m, "fable") || strings.Contains(m, "mythos")
}

// APIErrorMessage is Claude Code's API error message for a failed model
// call.
type APIErrorMessage struct {
	// Text is what the user reads (the message's content).
	Text string
	// Error is Claude Code's error class of the message: rate_limit,
	// server_error, invalid_request, authentication_failed,
	// billing_error, model_not_found or unknown.
	Error string
	// APIError names some failures more precisely (prompt_too_long,
	// request_too_large, request_timeout, network_edge_blocked,
	// connection_failed, no_response, stream_idle_timeout).
	APIError string
	// Details is the raw error, kept where Claude Code keeps it
	// (errorDetails: a prompt that is too long, a request too large).
	Details string
	// Status is the HTTP status of the refusal (0 for none).
	Status int
	// RequestID is the server's request id (Claude Code stores it with
	// the message and does not print it).
	RequestID string
	// Refusal is set for a refused response (refusal.go).
	Refusal *RefusalInfo
	// Model is the id of the model the request named.
	Model string
	// ErrorType is Claude Code's api_error_type: the response body's
	// error.type when it is an identifier (authentication_error,
	// invalid_request_error, …); "" otherwise.
	ErrorType string
	// ResetsAt is when the usage limit resets (APIErrorUsageLimit).
	ResetsAt time.Time
}

// Described is an error that is not a provider's failure and still ends
// the turn with one of Claude Code's API error messages: a request that
// is not sent because the context is at the blocking limit.
type Described interface {
	error
	APIErrorMessage() APIErrorMessage
}

// APIErrorUsageLimit is Claude Code's apiError of a request a plan's
// usage limit refused.
const APIErrorUsageLimit = "usage_limit_reached"

// DescribeAPIError maps a failed model call onto Claude Code's API error
// message. ok is false when err is not a provider failure (a hook, the
// iteration limit, storage).
func DescribeAPIError(err error) (m APIErrorMessage, ok bool) {
	return DescribeAPIErrorFor(err, nil)
}

// ModelDisplayFunc names a model for the user (the catalog's display
// name) or returns "" when it knows none.
type ModelDisplayFunc func(provider, model string) string

// DescribeAPIErrorFor is DescribeAPIError with the model catalog's
// display names: the 404 row names a known model by its display name,
// as Claude Code's Jne does, and any other model by its id.
func DescribeAPIErrorFor(err error, display ModelDisplayFunc) (m APIErrorMessage, ok bool) {
	m, ok = describeAPIError(err, display)
	if pe, isPE := AsError(err); ok && isPE {
		m.ErrorType = pe.bodyErrorType()
	}
	return m, ok
}

var identifierRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// bodyErrorType is the error.type of an Anthropic-style error body
// ({"type":"error","error":{"type":"…"}}) when it is an identifier.
func (e *Error) bodyErrorType() string {
	var b struct {
		Error struct {
			Type string `json:"type"`
		} `json:"error"`
	}
	if json.Unmarshal([]byte(strings.TrimSpace(e.Body)), &b) != nil || !identifierRe.MatchString(b.Error.Type) {
		return ""
	}
	return b.Error.Type
}

func describeAPIError(err error, display ModelDisplayFunc) (m APIErrorMessage, ok bool) {
	var d Described
	if errors.As(err, &d) {
		return d.APIErrorMessage(), true
	}
	pe, isPE := AsError(err)
	if !isPE {
		return APIErrorMessage{}, false
	}
	if pe.Kind == ErrCancelled {
		return APIErrorMessage{}, false
	}
	m = describe(pe, err, display)
	if h := hintOf(err); h != "" {
		m.Text += "\n\n" + h // WithErrorHint
	}
	m.RequestID, m.Model = pe.RequestID, pe.Model
	if !pe.Stream {
		m.Status = pe.StatusCode
	}
	return m, true
}

func describe(pe *Error, chain error, display ModelDisplayFunc) APIErrorMessage {
	status := pe.StatusCode
	if pe.Stream {
		status = 0 // an error event of the stream carries no HTTP status
	}
	raw := pe.raw()
	lower := strings.ToLower(raw)
	switch {
	case pe.Refusal != nil:
		name := pe.Refusal.ModelName
		if name == "" {
			name = modelName(pe.Provider, pe.Model, display)
		}
		return APIErrorMessage{Text: RefusalText(pe.Model, name, pe.RequestID, *pe.Refusal),
			Error: "invalid_request", APIError: APIErrorRefusal, Refusal: pe.Refusal}
	case pe.NoKey:
		return APIErrorMessage{Text: pe.Msg, Error: "authentication_failed"}
	case pe.HeaderValue != nil:
		// Claude Code: error invalid_request, api_error
		// invalid_credential_header for a credential the user supplied.
		m := APIErrorMessage{Text: pe.HeaderValue.Text(), Error: "invalid_request"}
		if pe.HeaderValue.UserSupplied() && pe.HeaderValue.Header != "other" {
			m.APIError = "invalid_credential_header"
		}
		return m
	case pe.Kind == ErrTimeout && status == 0:
		return timeoutMessage(pe, chain)
	case status == http.StatusTooManyRequests:
		return rateLimitMessage(pe, raw)
	case promptTooLong(pe, status, raw):
		m := APIErrorMessage{Text: TextPromptTooLong, Error: "invalid_request", Details: pe.detail()}
		if t := errorTextOf(chain); t != "" {
			m.Text = t // why the refusal stands (WithErrorText)
		}
		if status == 400 || status == 413 || status == 0 {
			m.APIError = "prompt_too_long"
		}
		return m
	case status == http.StatusRequestEntityTooLarge:
		return APIErrorMessage{Text: fmt.Sprintf("Request too large (max %s). %s", formatBytes(RequestBodyLimit), TextRequestTooLargeHint),
			Error: "invalid_request", APIError: "request_too_large", Details: "request_too_large: " + pe.detail()}
	case strings.Contains(lower, "credit balance is too low"):
		text := TextCreditBalance
		if pe.Anthropic && firstPartyHost(pe.Host) {
			// Claude Code 2.1.353 names where to add funds when the
			// refusal is Anthropic's own API's (parity run
			// errors/credit-api: api.anthropic.com; a gateway's,
			// errors/credit, keeps the plain text).
			text += TextCreditAddFunds
		}
		return APIErrorMessage{Text: text, Error: "billing_error"}
	case status == 400 && strings.Contains(lower, "organization has been disabled") && envKeySet():
		return APIErrorMessage{Text: TextDisabledOrg, Error: "invalid_request", APIError: "org_disabled_credential"}
	case strings.HasPrefix(pe.Msg, "apiKeyHelper failed"):
		return APIErrorMessage{Text: TextKeyHelperFailing, Error: "invalid_request"}
	case strings.Contains(lower, "x-api-key") && (status == 0 || status == 401 || status == 403):
		return APIErrorMessage{Text: TextInvalidAPIKey, Error: "authentication_failed"}
	case status == 403 && pe.Edge && pe.Anthropic && firstPartyHost(pe.Host) && !hasErrorType(raw):
		return APIErrorMessage{Text: TextNetworkEdgeBlocked, Error: "invalid_request", APIError: "network_edge_blocked"}
	case status == http.StatusForbidden && !aboutCredentials(pe, lower):
		// Claude Code 2.1.346: no sign-in advice when the API refuses
		// a request for another reason than the credentials (a blocked
		// IP address, a permission the key lacks): a 403
		// permission_error reads as the plain API error, where 2.1.345
		// said "Failed to authenticate. API Error: 403 …" (probe
		// 2026-12-13, captures/cc-2.1.346/api-refusals).
		m := APIErrorMessage{Text: APIErrorPrefix + ": " + httpDetail(pe, status, raw), Error: "unknown"}
		if pe.Anthropic && (pe.bodyErrorType() != "permission_error" || !firstPartyHost(pe.Host)) {
			// Behind a gateway a permission_error says so too (Claude
			// Code 2.1.353, harness runs step5/ok-then-403 of
			// 2026-12-21: api_error request_forbidden, api_error_type
			// permission_error on the result and the message).
			// Claude Code 2.1.347 and later (D347-14; probe of 2.1.351,
			// 2026-12-17): a plain-text 403 (a firewall's or proxy's
			// page) or a body of another type gets no sign-in advice
			// either; the result says authentication_failed with
			// api_error request_forbidden.
			m.Error, m.APIError = "authentication_failed", "request_forbidden"
		}
		return m
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		// Claude Code: "Please run /login · API Error: 401 …". sxh has
		// no login: its key is external, so Claude Code's own remedy
		// for an external key names the fix.
		return APIErrorMessage{Text: "Fix external API key · " + APIErrorPrefix + ": " + httpDetail(pe, status, raw), Error: "authentication_failed"}
	case status == http.StatusNotFound:
		return APIErrorMessage{Text: fmt.Sprintf("There's an issue with the selected model (%s). It may not exist or you may not have access to it. Run /model to pick a different model.", modelName(pe.Provider, pe.Model, display)),
			Error: "model_not_found"}
	case isRepeated529(chain):
		return APIErrorMessage{Text: APIErrorPrefix + ": " + TextRepeated529 + ". The API is at capacity — this is usually temporary. Try again in a moment." + statusHint(pe),
			Error: "server_error"}
	case status >= 500:
		d := strings.TrimRight(httpDetail(pe, status, raw), ".!?…")
		return APIErrorMessage{Text: APIErrorPrefix + ": " + d + ". This is a server-side issue, usually temporary — try again in a moment." + statusHint(pe),
			Error: "server_error"}
	case status != 0:
		return APIErrorMessage{Text: APIErrorPrefix + ": " + httpDetail(pe, status, raw), Error: "unknown"}
	case pe.Kind == ErrNetwork && !pe.Stream:
		return connectionMessage(pe, chain)
	}
	if raw == "" {
		return APIErrorMessage{Text: APIErrorPrefix + ": Wait a moment and try again.", Error: "unknown"}
	}
	return APIErrorMessage{Text: APIErrorPrefix + ": " + streamDetail(raw), Error: "unknown"}
}

// raw is the failure's own text: the response body, else the message
// without sxh's "stream error: " prefix.
func (e *Error) raw() string {
	if e.Body != "" {
		return strings.TrimSpace(e.Body)
	}
	msg := strings.TrimSpace(e.Msg)
	if e.StatusCode != 0 && msg == fmt.Sprintf("http %d", e.StatusCode) {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(msg, "stream error:"))
}

// detail is the raw error as Claude Code keeps it in errorDetails: the
// SDK's message, "<status> <body>".
func (e *Error) detail() string {
	raw := e.raw()
	if e.StatusCode != 0 && !e.Stream {
		if raw == "" {
			return fmt.Sprintf("%d status code (no body)", e.StatusCode)
		}
		return fmt.Sprintf("%d %s", e.StatusCode, raw)
	}
	return raw
}

var (
	// Claude Code's q4e: "prompt is too long" wordings (and the
	// OpenAI-compatible ones PromptTooLong knows).
	promptTooLongRe = regexp.MustCompile(`(?i)prompt is too long|input length and ` + "`?max_tokens`?" + ` exceed context limit|context_length_exceeded|maximum context length`)
	htmlTitleRe     = regexp.MustCompile(`(?is)<title>([^<]+)</title>`)
	htmlRe          = regexp.MustCompile(`(?i)<!DOCTYPE html|<html\b`)
)

// credentialsRe matches a refusal that is about the credentials.
var credentialsRe = regexp.MustCompile(`api[ _-]?key|auth|token|credential|log ?in|sign ?in|expired|revoked`)

// aboutCredentials reports whether a 403 gets the advice to fix the
// key. Claude Code 2.1.346 left it out for a Messages API body of type
// permission_error only (live, captures/cc-2.1.346/api-refusals);
// 2.1.347 and later leave it out for a plain-text 403 and a body of
// another type too (D347-14, probe of 2.1.351 2026-12-17: "API Error:
// 403 Access denied by corporate proxy policy."). Another vendor's API,
// which Claude Code does not speak, is judged by its words.
func aboutCredentials(pe *Error, lower string) bool {
	t := pe.bodyErrorType()
	if pe.Anthropic {
		// 2.1.347 and later: only an authentication_error body keeps it.
		return t == "authentication_error"
	}
	if t != "" && strings.HasSuffix(t, "_error") {
		return t == "authentication_error"
	}
	return lower == "" || credentialsRe.MatchString(lower)
}

func promptTooLong(pe *Error, status int, raw string) bool {
	if status != 0 && status != 400 && status != 413 && status != 422 {
		return false
	}
	return promptTooLongRe.MatchString(raw)
}

// jsonMessage is the message of an API error body (Claude Code's PLt):
// error.message (Anthropic, OpenAI), else message.
func jsonMessage(body string) string {
	var v struct {
		Error   json.RawMessage `json:"error"`
		Message any             `json:"message"`
	}
	if json.Unmarshal([]byte(body), &v) != nil {
		return ""
	}
	var inner struct {
		Message any `json:"message"`
	}
	if len(v.Error) > 0 && json.Unmarshal(v.Error, &inner) == nil {
		if s, ok := inner.Message.(string); ok && strings.TrimSpace(s) != "" {
			return stripHTML(s)
		}
	}
	if s, ok := v.Message.(string); ok && strings.TrimSpace(s) != "" {
		return stripHTML(s)
	}
	return ""
}

// LastResortDetail is what Claude Code quotes of a refusal that made a
// turn switch models as a last resort ("Switched to X because Y
// returned an error that could not be retried (400 messages: text
// content blocks must be non-empty)"): the status and the API's
// message. "" for an error with no HTTP status.
func LastResortDetail(err error) string {
	pe, ok := AsError(err)
	if !ok || pe.StatusCode == 0 || pe.Stream {
		return ""
	}
	return httpDetail(pe, pe.StatusCode, pe.raw())
}

// hasErrorType reports whether a body is an API error with a type.
func hasErrorType(body string) bool {
	var v struct {
		Error struct {
			Type string `json:"type"`
		} `json:"error"`
	}
	return json.Unmarshal([]byte(body), &v) == nil && v.Error.Type != ""
}

// stripHTML is Claude Code's zAo: an HTML page gives way to its title
// ("" without one).
func stripHTML(s string) string {
	if !htmlRe.MatchString(s) {
		return s
	}
	if m := htmlTitleRe.FindStringSubmatch(s); m != nil {
		return strings.TrimSpace(m[1])
	}
	return ""
}

// httpDetail is Claude Code's Fae for an HTTP refusal: "<status>
// <message>", the message read from a JSON body or an HTML page's title.
func httpDetail(pe *Error, status int, raw string) string {
	if status == 0 {
		return streamDetail(raw)
	}
	if raw == "" {
		return fmt.Sprintf("%d status code (no body)", status)
	}
	if strings.Contains(raw, `{"`) {
		if m := jsonMessage(raw); m != "" {
			return fmt.Sprintf("%d %s", status, m)
		}
	}
	if htmlRe.MatchString(raw) {
		t := stripHTML(raw)
		if t == "" {
			if txt := http.StatusText(status); txt != "" {
				return fmt.Sprintf("%d %s", status, txt)
			}
			return strconv.Itoa(status)
		}
		if !containsNumber(t, status) {
			return fmt.Sprintf("%d %s", status, t)
		}
		return t
	}
	return fmt.Sprintf("%d %s", status, raw)
}

// streamDetail is the message of a failure without an HTTP status (an
// error event of the stream).
func streamDetail(raw string) string {
	if strings.Contains(raw, `{"`) {
		if m := jsonMessage(raw); m != "" {
			return m
		}
	}
	if t := stripHTML(raw); t != "" {
		return t
	}
	return raw
}

func containsNumber(s string, n int) bool {
	for _, f := range regexp.MustCompile(`\d+`).FindAllString(s, -1) {
		if f == strconv.Itoa(n) {
			return true
		}
	}
	return false
}

// rateLimitMessage is Claude Code's 429 message for an API key (no
// subscription): "API Error: Request rejected (429) · <the API's
// message>", or a capacity hint when the API gave none.
func rateLimitMessage(pe *Error, raw string) APIErrorMessage {
	if l := pe.UsageLimit; l != nil {
		// Claude Code 2.1.354 (capture cc-2.1.354/subagent-results,
		// usage-limit): "You've hit your 5-hour limit · resets 2:21pm
		// (Europe/Berlin)".
		text := "You've hit your " + l.Label()
		if !l.ResetsAt.IsZero() {
			text += " · resets " + ResetTime(l.ResetsAt, rateLimitNow().Local())
		}
		return APIErrorMessage{Text: text, Error: "rate_limit", APIError: APIErrorUsageLimit, ResetsAt: l.ResetsAt}
	}
	msg := ""
	if raw != "" {
		if strings.Contains(raw, "{") {
			var probe any
			if json.Unmarshal([]byte(raw), &probe) == nil {
				msg = jsonMessage(raw)
				if msg == "" {
					msg = raw
				}
			} else {
				msg = stripHTML(raw)
			}
		} else {
			msg = stripHTML(raw)
		}
	}
	if msg == "" {
		msg = "this may be a temporary capacity issue." + statusHint(pe)
	}
	return APIErrorMessage{Text: APIErrorPrefix + ": Request rejected (429) · " + msg, Error: "rate_limit"}
}

// timeoutMessage is Claude Code's message for a request that timed out
// on the client: the header timeout (API_TIMEOUT_MS), the stream's idle
// timeout, or the first-byte watchdog.
func timeoutMessage(pe *Error, chain error) APIErrorMessage {
	var te *TimeoutError
	if !errors.As(chain, &te) {
		te = pe.Timeout
	}
	if te == nil {
		return APIErrorMessage{Text: TextRequestTimedOut, Error: "server_error", APIError: "request_timeout"}
	}
	switch te.Kind {
	case TimeoutFirstByte:
		return APIErrorMessage{Text: fmt.Sprintf("%s: No response from API (waited %s). If a proxy or gateway on your network holds responses until they complete, raise API_TIMEOUT_MS or CLAUDE_STREAM_FIRST_BYTE_TIMEOUT_MS to wait longer.", APIErrorPrefix, formatWait(te.Limit)),
			Error: "server_error", APIError: "no_response"}
	case TimeoutIdle:
		tail := ""
		if !te.HeaderOff {
			tail = ", and API_TIMEOUT_MS at least as high"
		}
		return APIErrorMessage{Text: TextRequestTimedOut + ". " + idleAdvice(te, func(set string) string {
			return "If a proxy or gateway on your network holds responses until they complete, " + set + tail + "."
		}), Error: "server_error", APIError: "request_timeout"}
	case TimeoutHeader:
		limit := "the limit in force (600000 by default)"
		if te.Configured {
			limit = strconv.FormatInt(te.Limit.Milliseconds(), 10)
		}
		return APIErrorMessage{Text: TextRequestTimedOut + ". If the API is slow to answer, or a proxy or gateway holds responses, set API_TIMEOUT_MS above " + limit + ".",
			Error: "server_error", APIError: "request_timeout"}
	}
	return APIErrorMessage{Text: TextRequestTimedOut, Error: "server_error", APIError: "request_timeout"}
}

// idleAdvice is Claude Code's Fro: how long no data arrived, and how to
// wait longer.
func idleAdvice(te *TimeoutError, advise func(set string) string) string {
	const def, most = 300000, 1800000
	ms := int64(def)
	if te.Configured && te.Limit.Milliseconds() > def {
		ms = min(te.Limit.Milliseconds(), most)
	}
	head := fmt.Sprintf("No data arrived for more than %d minutes.", ms/60000)
	limit := fmt.Sprintf("the limit in force (%d by default, up to %d)", def, most)
	if te.Configured {
		limit = fmt.Sprintf("%d (up to %d)", ms, most)
	}
	if ms < most {
		return head + " " + advise("set CLAUDE_STREAM_IDLE_TIMEOUT_MS above "+limit)
	}
	return head + " That is the longest CLAUDE_STREAM_IDLE_TIMEOUT_MS allows, and API_FORCE_IDLE_TIMEOUT=0 removes this limit."
}

// formatWait is Claude Code's hS: a wait rounded to whole minutes from
// a minute on ("30s", "2m", "1h 5m").
func formatWait(d time.Duration) string {
	ms := d.Milliseconds()
	if ms >= 60000 {
		ms = int64(math.Round(float64(ms)/60000)) * 60000
	}
	s := ms / 1000
	switch {
	case ms < 1000:
		return strconv.FormatInt(ms, 10) + "ms"
	case s < 60:
		return strconv.FormatInt(s, 10) + "s"
	}
	h, m := s/3600, (s%3600)/60
	if h == 0 {
		return strconv.FormatInt(m, 10) + "m"
	}
	if m == 0 {
		return strconv.FormatInt(h, 10) + "h"
	}
	return strconv.FormatInt(h, 10) + "h " + strconv.FormatInt(m, 10) + "m"
}

// connectionMessage is Claude Code's message for a request that never
// got an answer (APIConnectionError): the cause by its error code.
func connectionMessage(pe *Error, chain error) APIErrorMessage {
	m := APIErrorMessage{Error: "server_error"}
	if strings.HasPrefix(pe.Msg, "TLS certificate verification failed") {
		m.Text = APIErrorPrefix + ": " + certificateDetail(pe.Msg)
		return m
	}
	code := pe.NetCode
	if code == "" {
		code = netCode(chain)
	}
	var d string
	switch code {
	case "":
		d = "Unable to connect to API. Check your internet connection"
	case "ECONNRESET", "EPIPE", "ECONNABORTED":
		d = "Connection dropped (" + code + ")"
		m.APIError = "connection_failed"
	case "ECONNREFUSED":
		d = "Connection refused — a firewall or proxy may be blocking it (" + code + ")"
		m.APIError = "connection_failed"
	case "ENOTFOUND", "EAI_AGAIN":
		d = "Can't reach the API server — check your internet or DNS (" + code + ")"
		m.APIError = "connection_failed"
	case "ENETUNREACH", "ENETDOWN", "EHOSTUNREACH", "EHOSTDOWN":
		d = "No internet route — check your connection or VPN (" + code + ")"
		m.APIError = "connection_failed"
	case "ETIMEDOUT":
		d = "Request timed out. Check your internet connection and proxy settings"
	case "ERR_PROXY_TUNNEL":
		d = "Couldn't connect through your proxy (" + code + ") — the proxy refused the tunnel: check its credentials and that it allows this host"
	default:
		d = "Unable to connect to API (" + code + ")"
	}
	hint := ""
	if strings.HasPrefix(d, "Connection dropped (") && pe.Anthropic {
		var where []string
		if src := proxySource(); src != "" {
			where = append(where, "the proxy set in "+src)
		}
		if !firstPartyHost(pe.Host) && pe.Host != "" {
			where = append(where, "the gateway set in ANTHROPIC_BASE_URL")
		}
		if len(where) > 0 {
			hint = ". Check " + strings.Join(where, " and ") + ", then try again."
		} else {
			hint = ". A VPN, firewall, or security software can cause this. Check those or switch networks, then try again."
		}
	}
	m.Text = APIErrorPrefix + ": " + d + hint
	return m
}

// certificateDetail is Claude Code's text for a certificate the client
// does not accept.
func certificateDetail(msg string) string {
	l := strings.ToLower(msg)
	switch {
	case strings.Contains(l, "not yet valid") && strings.Contains(l, "is before"):
		return "Unable to connect to API: SSL certificate is not yet valid"
	case strings.Contains(l, "expired"):
		return "Unable to connect to API: SSL certificate has expired"
	case strings.Contains(l, "certificate is valid for") || strings.Contains(l, "not valid for any names") || strings.Contains(l, "doesn't contain any ip sans"):
		return "Unable to connect to API: SSL certificate hostname mismatch"
	case strings.Contains(l, "self-signed") || strings.Contains(l, "self signed"):
		return "Unable to connect to API: Self-signed certificate detected (SELF_SIGNED_CERT_IN_CHAIN). The certificate comes from an authority Claude Code doesn't trust, usually a TLS-inspecting corporate proxy or a gateway signed by a private CA: set NODE_EXTRA_CA_CERTS to that CA bundle, or add it to the system certificate store · see https://code.claude.com/docs/en/network-config"
	}
	return "Unable to connect to API: SSL certificate verification failed (UNABLE_TO_GET_ISSUER_CERT_LOCALLY). The certificates the server sent don't lead to a trusted authority. If the server leaves out an intermediate certificate, which browsers fetch by themselves, whoever runs it must have it send its full chain. If it is a TLS-inspecting corporate proxy or a gateway signed by a private CA, set NODE_EXTRA_CA_CERTS to that CA bundle, or add it to the system certificate store · see https://code.claude.com/docs/en/network-config"
}

// netCode names a transport failure as Node does (ECONNREFUSED,
// ENOTFOUND, ...); "" when it has no such code.
func netCode(err error) string {
	if err == nil {
		return ""
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		if dns.IsTemporary || dns.IsTimeout {
			return "EAI_AGAIN"
		}
		return "ENOTFOUND"
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		switch errno {
		case syscall.ECONNREFUSED:
			return "ECONNREFUSED"
		case syscall.ECONNRESET:
			return "ECONNRESET"
		case syscall.EPIPE:
			return "EPIPE"
		case syscall.ECONNABORTED:
			return "ECONNABORTED"
		case syscall.ENETUNREACH:
			return "ENETUNREACH"
		case syscall.ENETDOWN:
			return "ENETDOWN"
		case syscall.EHOSTUNREACH:
			return "EHOSTUNREACH"
		case syscall.EHOSTDOWN:
			return "EHOSTDOWN"
		case syscall.ETIMEDOUT:
			return "ETIMEDOUT"
		}
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "ETIMEDOUT"
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "connection refused"):
		return "ECONNREFUSED"
	case strings.Contains(msg, "connection reset"):
		return "ECONNRESET"
	case strings.Contains(msg, "broken pipe"):
		return "EPIPE"
	case strings.Contains(msg, "no such host"):
		return "ENOTFOUND"
	case strings.Contains(msg, "network is unreachable"):
		return "ENETUNREACH"
	case strings.Contains(msg, "no route to host"):
		return "EHOSTUNREACH"
	case strings.Contains(msg, "proxyconnect"):
		return "ERR_PROXY_TUNNEL"
	case strings.Contains(msg, "unexpected eof") || strings.Contains(msg, "server closed"):
		return "ECONNRESET"
	}
	return ""
}

// proxySource names the variable a proxy comes from ("" for none).
func proxySource() string {
	for _, n := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
		if strings.TrimSpace(os.Getenv(n)) != "" {
			return n
		}
	}
	return ""
}

// envKeySet reports whether the daemon's key comes from ANTHROPIC_API_KEY.
func envKeySet() bool { return strings.TrimSpace(os.Getenv("ANTHROPIC_API_KEY")) != "" }

// firstPartyHost reports whether host is Anthropic's API.
func firstPartyHost(host string) bool {
	h := strings.ToLower(host)
	if i := strings.LastIndexByte(h, ':'); i >= 0 && !strings.Contains(h[i:], "]") {
		h = h[:i]
	}
	return h == "api.anthropic.com" || h == "api-staging.anthropic.com"
}

// statusHint is Claude Code's XXs, the end of a capacity or server
// failure: where to look when it persists. Anthropic's API names its
// status page, any other endpoint is a gateway; endpoints of other
// vendors (sxh only) name their own status.
func statusHint(pe *Error) string {
	switch {
	case pe.Host == "" && pe.Anthropic, firstPartyHost(pe.Host):
		return " If it persists, check " + StatusPageURL + "."
	case strings.EqualFold(hostOnly(pe.Host), "api.openai.com"):
		return " If it persists, check your OpenAI service status."
	case pe.Host != "":
		return " If it persists, check your inference gateway (" + pe.Host + ")."
	}
	return ""
}

func hostOnly(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		return h
	}
	return host
}

func isRepeated529(err error) bool {
	var r *Repeated529Error
	return errors.As(err, &r)
}

// modelName is the model a 404 names.
func modelName(provider, model string, display ModelDisplayFunc) string {
	if model == "" {
		return "the configured model"
	}
	if display != nil {
		if d := display(provider, model); d != "" {
			return d
		}
	}
	return model
}

// formatBytes is Claude Code's Sn: "32MB".
func formatBytes(n int64) string {
	trim := func(f float64) string { return strings.TrimSuffix(strconv.FormatFloat(f, 'f', 1, 64), ".0") }
	kb := float64(n) / 1024
	if kb < 1 {
		return strconv.FormatInt(n, 10) + " bytes"
	}
	if r, _ := strconv.ParseFloat(strconv.FormatFloat(kb, 'f', 1, 64), 64); r < 1024 {
		return trim(kb) + "KB"
	}
	mb := kb / 1024
	if r, _ := strconv.ParseFloat(strconv.FormatFloat(mb, 'f', 1, 64), 64); r < 1024 {
		return trim(mb) + "MB"
	}
	return trim(mb/1024) + "GB"
}

// WithErrorText wraps a refused request's error with the text the user
// reads in place of the default one of its kind. The agent loop uses it
// for a prompt that is still too long after a compaction (Claude Code
// 2.1.346: "Prompt is too long · compacted, but …").
func WithErrorText(err error, text string) error {
	if err == nil || text == "" {
		return err
	}
	return &textError{err: err, text: text}
}

type textError struct {
	err  error
	text string
}

func (e *textError) Error() string { return e.text }
func (e *textError) Unwrap() error { return e.err }

func errorTextOf(err error) string {
	var te *textError
	if errors.As(err, &te) {
		return te.text
	}
	return ""
}

// WithErrorHint adds a paragraph after the message Claude Code shows for
// a failed model call (DescribeAPIError), as its hints after the API
// error ("If other sessions work and this one keeps failing, …").
func WithErrorHint(err error, hint string) error {
	if err == nil || hint == "" {
		return err
	}
	return &hintError{err: err, hint: hint}
}

type hintError struct {
	err  error
	hint string
}

func (e *hintError) Error() string { return e.err.Error() }
func (e *hintError) Unwrap() error { return e.err }

func hintOf(err error) string {
	var he *hintError
	if errors.As(err, &he) {
		return he.hint
	}
	return ""
}
