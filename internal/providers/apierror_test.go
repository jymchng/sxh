package providers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

// refusal builds the *Error of an HTTP refusal as an adapter does.
func refusal(t *testing.T, endpoint string, status int, body string, hdr map[string]string) *Error {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, endpoint, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasSuffix(endpoint, "/v1/messages") {
		req.Header.Set("anthropic-version", "2023-06-01")
	}
	h := http.Header{}
	for k, v := range hdr {
		h.Set(k, v)
	}
	resp := &http.Response{StatusCode: status, Header: h, Request: req, Body: io.NopCloser(strings.NewReader(body))}
	return ClassifyResponse("anthropic", resp, []byte(body))
}

const anthropicURL = "https://api.anthropic.com/v1/messages"

func anthropicBody(typ, msg string) string {
	return fmt.Sprintf(`{"type":"error","error":{"type":%q,"message":%q},"request_id":"req_011CXYZ"}`, typ, msg)
}

func TestDescribeAPIError(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("https_proxy", "")
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("http_proxy", "")
	t.Setenv("ANTHROPIC_API_KEY", "")
	reqID := map[string]string{"request-id": "req_011CXYZ"}
	cases := []struct {
		name      string
		err       error
		text      string
		class     string
		apiError  string
		details   string
		status    int
		requestID string
	}{
		{
			name:  "credit balance",
			err:   refusal(t, anthropicURL, 400, anthropicBody("invalid_request_error", "Your credit balance is too low to access the Anthropic API. Please go to Plans & Billing to upgrade or purchase credits."), reqID),
			text:  "Credit balance is too low · Add funds: clau.de/add-funds",
			class: "billing_error", status: 400, requestID: "req_011CXYZ",
		},
		{
			// A gateway's refusal keeps the plain text (Claude Code
			// 2.1.353, parity runs errors/credit and errors/credit-api).
			name:  "credit balance behind a gateway",
			err:   refusal(t, "http://127.0.0.1:4000/v1/messages", 400, anthropicBody("invalid_request_error", "Your credit balance is too low to access the Anthropic API. Please go to Plans & Billing to upgrade or purchase credits."), reqID),
			text:  "Credit balance is too low",
			class: "billing_error", status: 400, requestID: "req_011CXYZ",
		},
		{
			name:  "invalid API key (401)",
			err:   refusal(t, anthropicURL, 401, anthropicBody("authentication_error", "invalid x-api-key"), reqID),
			text:  "Invalid API key · Fix external API key",
			class: "authentication_failed", status: 401, requestID: "req_011CXYZ",
		},
		{
			name:  "invalid API key of another vendor (401)",
			err:   refusal(t, "https://api.openai.com/v1/chat/completions", 401, `{"error":{"message":"Incorrect API key provided: sk-abc.","type":"invalid_request_error","code":"invalid_api_key"}}`, nil),
			text:  "Fix external API key · API Error: 401 Incorrect API key provided: sk-abc.",
			class: "authentication_failed", status: 401,
		},
		{
			name:  "permission denied (403)",
			err:   refusal(t, anthropicURL, 403, anthropicBody("permission_error", "Your API key does not have permission to use the specified resource."), reqID),
			text:  "API Error: 403 Your API key does not have permission to use the specified resource.",
			class: "unknown", status: 403, requestID: "req_011CXYZ",
		},
		{
			// D346-20: no key advice for a refusal that is not about
			// the credentials (Claude Code 2.1.346, probe 2026-12-13).
			name:  "blocked IP address (403)",
			err:   refusal(t, anthropicURL, 403, anthropicBody("permission_error", "Request not allowed: your IP address is blocked by your organization's IP allowlist"), reqID),
			text:  "API Error: 403 Request not allowed: your IP address is blocked by your organization's IP allowlist",
			class: "unknown", status: 403, requestID: "req_011CXYZ",
		},
		{
			// Claude Code 2.1.353 behind a gateway (harness runs
			// step5/ok-then-403, 2026-12-21).
			name:  "permission denied by a Messages API gateway (403)",
			err:   refusal(t, "https://gateway.example/v1/messages", 403, anthropicBody("permission_error", "nope"), reqID),
			text:  "API Error: 403 nope",
			class: "authentication_failed", apiError: "request_forbidden", status: 403, requestID: "req_011CXYZ",
		},
		{
			name:  "authentication refused with 403",
			err:   refusal(t, anthropicURL, 403, anthropicBody("authentication_error", "This credential is not allowed here"), reqID),
			text:  "Fix external API key · API Error: 403 This credential is not allowed here",
			class: "authentication_failed", status: 403, requestID: "req_011CXYZ",
		},
		{
			// Claude Code 2.1.347 and later (D347-14; probe of 2.1.351):
			// a gateway's plain 403 gets no advice either.
			name:  "plain 403 of a Messages API gateway",
			err:   refusal(t, "https://gateway.example/v1/messages", 403, "Forbidden by the gateway", nil),
			text:  "API Error: 403 Forbidden by the gateway",
			class: "authentication_failed", apiError: "request_forbidden", status: 403,
		},
		{
			name:  "403 of another type from a Messages API gateway",
			err:   refusal(t, "https://gateway.example/v1/messages", 403, `{"error":{"message":"Your IP address is blocked by policy.","type":"forbidden","code":"ip_blocked"}}`, nil),
			text:  "API Error: 403 Your IP address is blocked by policy.",
			class: "authentication_failed", apiError: "request_forbidden", status: 403,
		},
		{
			name:  "another vendor's 403 about the key",
			err:   refusal(t, "https://api.openai.com/v1/chat/completions", 403, `{"error":{"message":"This API key is not allowed to use the model.","code":"forbidden"}}`, nil),
			text:  "Fix external API key · API Error: 403 This API key is not allowed to use the model.",
			class: "authentication_failed", status: 403,
		},
		{
			name:  "another vendor's 403 about the country",
			err:   refusal(t, "https://api.openai.com/v1/chat/completions", 403, `{"error":{"message":"Country, region, or territory not supported","code":"unsupported_country_region_territory"}}`, nil),
			text:  "API Error: 403 Country, region, or territory not supported",
			class: "unknown", status: 403,
		},
		{
			name: "region or network blocked at the edge (403)",
			err: refusal(t, anthropicURL, 403, `<html><head><title>403 Forbidden</title></head><body>cloudflare</body></html>`,
				map[string]string{"cf-ray": "8f1a2b3c4d5e6f70-AMS", "Server": "cloudflare"}),
			text:     TextNetworkEdgeBlocked,
			class:    "invalid_request",
			apiError: "network_edge_blocked", status: 403,
		},
		{
			name:     "prompt too long",
			err:      refusal(t, anthropicURL, 400, anthropicBody("invalid_request_error", "prompt is too long: 215000 tokens > 200000 maximum"), nil),
			text:     "Prompt is too long",
			class:    "invalid_request",
			apiError: "prompt_too_long",
			details:  "400 " + anthropicBody("invalid_request_error", "prompt is too long: 215000 tokens > 200000 maximum"),
			status:   400,
		},
		{
			name:     "context length of an OpenAI-compatible endpoint",
			err:      refusal(t, "http://localhost:4000/v1/chat/completions", 400, `{"error":{"message":"This model's maximum context length is 128000 tokens. However, your messages resulted in 130000 tokens.","code":"context_length_exceeded"}}`, nil),
			text:     "Prompt is too long",
			class:    "invalid_request",
			apiError: "prompt_too_long",
			details:  `400 {"error":{"message":"This model's maximum context length is 128000 tokens. However, your messages resulted in 130000 tokens.","code":"context_length_exceeded"}}`,
			status:   400,
		},
		{
			name:     "request too large (413)",
			err:      refusal(t, anthropicURL, 413, anthropicBody("request_too_large", "Request exceeds the maximum size"), nil),
			text:     "Request too large (max 32MB). Accumulated images and attachments in the conversation pushed the request over the limit. Run /compact, or double press esc to go back and remove attachments.",
			class:    "invalid_request",
			apiError: "request_too_large",
			details:  "request_too_large: 413 " + anthropicBody("request_too_large", "Request exceeds the maximum size"),
			status:   413,
		},
		{
			name:  "overloaded (529)",
			err:   refusal(t, anthropicURL, 529, anthropicBody("overloaded_error", "Overloaded"), reqID),
			text:  "API Error: 529 Overloaded. This is a server-side issue, usually temporary — try again in a moment. If it persists, check https://status.claude.com.",
			class: "server_error", status: 529, requestID: "req_011CXYZ",
		},
		{
			name:  "repeated 529",
			err:   fmt.Errorf("agent: provider anthropic: %w", &Repeated529Error{Err: refusal(t, anthropicURL, 529, anthropicBody("overloaded_error", "Overloaded"), nil)}),
			text:  "API Error: Repeated 529 Overloaded errors. The API is at capacity — this is usually temporary. Try again in a moment. If it persists, check https://status.claude.com.",
			class: "server_error", status: 529,
		},
		{
			name:  "rate limit (429)",
			err:   refusal(t, anthropicURL, 429, anthropicBody("rate_limit_error", "This request would exceed the rate limit for your organization of 50 requests per minute."), reqID),
			text:  "API Error: Request rejected (429) · This request would exceed the rate limit for your organization of 50 requests per minute.",
			class: "rate_limit", status: 429, requestID: "req_011CXYZ",
		},
		{
			name:  "rate limit without a message (429)",
			err:   refusal(t, anthropicURL, 429, "", nil),
			text:  "API Error: Request rejected (429) · this may be a temporary capacity issue. If it persists, check https://status.claude.com.",
			class: "rate_limit", status: 429,
		},
		{
			name:  "server error (500)",
			err:   refusal(t, anthropicURL, 500, anthropicBody("api_error", "Internal server error"), nil),
			text:  "API Error: 500 Internal server error. This is a server-side issue, usually temporary — try again in a moment. If it persists, check https://status.claude.com.",
			class: "server_error", status: 500,
		},
		{
			name:  "gateway's HTML error page (502)",
			err:   refusal(t, "http://localhost:4000/v1/chat/completions", 502, "<!DOCTYPE html><html><head><title>502 Bad Gateway</title></head></html>", nil),
			text:  "API Error: 502 Bad Gateway. This is a server-side issue, usually temporary — try again in a moment. If it persists, check your inference gateway (localhost:4000).",
			class: "server_error", status: 502,
		},
		{
			name:  "model not found (404)",
			err:   withModel(refusal(t, anthropicURL, 404, anthropicBody("not_found_error", "model: claude-nope"), nil), "claude-nope"),
			text:  "There's an issue with the selected model (claude-nope). It may not exist or you may not have access to it. Run /model to pick a different model.",
			class: "model_not_found", status: 404,
		},
		{
			name:  "content filtered",
			err:   refusal(t, anthropicURL, 400, anthropicBody("invalid_request_error", "Output blocked by content filtering policy"), nil),
			text:  "API Error: 400 Output blocked by content filtering policy",
			class: "unknown", status: 400,
		},
		{
			name:  "unprocessable (422)",
			err:   refusal(t, anthropicURL, 422, anthropicBody("invalid_request_error", TextUnprocessable), nil),
			text:  "API Error: 422 " + TextUnprocessable,
			class: "unknown", status: 422,
		},
		{
			name:  "other refusal (400)",
			err:   refusal(t, anthropicURL, 400, anthropicBody("invalid_request_error", "messages: at least one message is required"), nil),
			text:  "API Error: 400 messages: at least one message is required",
			class: "unknown", status: 400,
		},
		{
			name:  "plain-text refusal",
			err:   refusal(t, "http://localhost:4000/v1/chat/completions", 400, "bad things happened", nil),
			text:  "API Error: 400 bad things happened",
			class: "unknown", status: 400,
		},
		{
			name:     "header timeout (API_TIMEOUT_MS)",
			err:      Classify("anthropic", 0, &TimeoutError{Msg: "no response headers within 10m0s", Kind: TimeoutHeader, Limit: 10 * time.Minute}),
			text:     "Request timed out. If the API is slow to answer, or a proxy or gateway holds responses, set API_TIMEOUT_MS above the limit in force (600000 by default).",
			class:    "server_error",
			apiError: "request_timeout",
		},
		{
			name:     "header timeout set by API_TIMEOUT_MS",
			err:      Classify("anthropic", 0, &TimeoutError{Msg: "no response headers within 2m0s", Kind: TimeoutHeader, Limit: 2 * time.Minute, Configured: true}),
			text:     "Request timed out. If the API is slow to answer, or a proxy or gateway holds responses, set API_TIMEOUT_MS above 120000.",
			class:    "server_error",
			apiError: "request_timeout",
		},
		{
			name:     "stream idle timeout",
			err:      Classify("anthropic", 0, &TimeoutError{Msg: "the response stream sent nothing for 5m0s", Kind: TimeoutIdle, Limit: 5 * time.Minute}),
			text:     "Request timed out. No data arrived for more than 5 minutes. If a proxy or gateway on your network holds responses until they complete, set CLAUDE_STREAM_IDLE_TIMEOUT_MS above the limit in force (300000 by default, up to 1800000), and API_TIMEOUT_MS at least as high.",
			class:    "server_error",
			apiError: "request_timeout",
		},
		{
			name:     "stream idle timeout at its longest",
			err:      Classify("anthropic", 0, &TimeoutError{Msg: "idle", Kind: TimeoutIdle, Limit: time.Hour, Configured: true}),
			text:     "Request timed out. No data arrived for more than 30 minutes. That is the longest CLAUDE_STREAM_IDLE_TIMEOUT_MS allows, and API_FORCE_IDLE_TIMEOUT=0 removes this limit.",
			class:    "server_error",
			apiError: "request_timeout",
		},
		{
			name:     "first-byte watchdog",
			err:      Classify("anthropic", 0, &TimeoutError{Msg: "no response headers within 30s", Kind: TimeoutFirstByte, Limit: 30 * time.Second, Configured: true}),
			text:     "API Error: No response from API (waited 30s). If a proxy or gateway on your network holds responses until they complete, raise API_TIMEOUT_MS or CLAUDE_STREAM_FIRST_BYTE_TIMEOUT_MS to wait longer.",
			class:    "server_error",
			apiError: "no_response",
		},
		{
			name:     "deadline",
			err:      Classify("anthropic", 0, context.DeadlineExceeded),
			text:     "Request timed out",
			class:    "server_error",
			apiError: "request_timeout",
		},
		{
			name:     "connection refused",
			err:      Classify("anthropic", 0, transportErr("http://localhost:4000/v1/messages", &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)})),
			text:     "API Error: Connection refused — a firewall or proxy may be blocking it (ECONNREFUSED)",
			class:    "server_error",
			apiError: "connection_failed",
		},
		{
			name:     "unknown host",
			err:      Classify("openai", 0, transportErr("https://nowhere.invalid/v1/chat/completions", &net.DNSError{Err: "no such host", Name: "nowhere.invalid", IsNotFound: true})),
			text:     "API Error: Can't reach the API server — check your internet or DNS (ENOTFOUND)",
			class:    "server_error",
			apiError: "connection_failed",
		},
		{
			name:     "connection dropped (Anthropic)",
			err:      Classify("anthropic", 0, transportErr(anthropicURL, &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", syscall.ECONNRESET)})),
			text:     "API Error: Connection dropped (ECONNRESET). A VPN, firewall, or security software can cause this. Check those or switch networks, then try again.",
			class:    "server_error",
			apiError: "connection_failed",
		},
		{
			name:     "connection dropped (Anthropic gateway)",
			err:      Classify("anthropic", 0, transportErr("http://localhost:4000/v1/messages", &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", syscall.ECONNRESET)})),
			text:     "API Error: Connection dropped (ECONNRESET). Check the gateway set in ANTHROPIC_BASE_URL, then try again.",
			class:    "server_error",
			apiError: "connection_failed",
		},
		{
			name:     "no internet route",
			err:      Classify("anthropic", 0, transportErr(anthropicURL, &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ENETUNREACH)})),
			text:     "API Error: No internet route — check your connection or VPN (ENETUNREACH)",
			class:    "server_error",
			apiError: "connection_failed",
		},
		{
			name:  "connection error without a code",
			err:   Classify("anthropic", 0, errors.New("something odd")),
			text:  "API Error: Unable to connect to API. Check your internet connection",
			class: "server_error",
		},
		{
			name:  "certificate signed by an unknown authority",
			err:   &Error{Provider: "anthropic", Kind: ErrNetwork, Msg: "TLS certificate verification failed: x509: certificate signed by unknown authority; hint"},
			text:  "API Error: Unable to connect to API: SSL certificate verification failed (UNABLE_TO_GET_ISSUER_CERT_LOCALLY). The certificates the server sent don't lead to a trusted authority. If the server leaves out an intermediate certificate, which browsers fetch by themselves, whoever runs it must have it send its full chain. If it is a TLS-inspecting corporate proxy or a gateway signed by a private CA, set NODE_EXTRA_CA_CERTS to that CA bundle, or add it to the system certificate store · see https://code.claude.com/docs/en/network-config",
			class: "server_error",
		},
		{
			name:  "expired certificate",
			err:   &Error{Provider: "anthropic", Kind: ErrNetwork, Msg: "TLS certificate verification failed: x509: certificate has expired or is not yet valid: current time 2026-12-09 is after 2026-01-01; hint"},
			text:  "API Error: Unable to connect to API: SSL certificate has expired",
			class: "server_error",
		},
		{
			name:  "overloaded error event of the stream",
			err:   &Error{Provider: "anthropic", Kind: ErrOverloaded, StatusCode: 529, Stream: true, Anthropic: true, Body: `{"type":"error","error":{"details":null,"type":"overloaded_error","message":"Overloaded"}}`},
			text:  "API Error: Overloaded",
			class: "unknown",
		},
		{
			name:  "apiKeyHelper failing",
			err:   Classify("anthropic", 0, errors.New("apiKeyHelper failed: exit status 1")),
			text:  TextKeyHelperFailing,
			class: "invalid_request",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, ok := DescribeAPIError(tc.err)
			if !ok {
				t.Fatalf("not described: %v", tc.err)
			}
			if m.Text != tc.text {
				t.Errorf("text\n got: %s\nwant: %s", m.Text, tc.text)
			}
			if m.Error != tc.class || m.APIError != tc.apiError || m.Details != tc.details || m.Status != tc.status || m.RequestID != tc.requestID {
				t.Errorf("got class %q apiError %q details %q status %d request id %q, want %q %q %q %d %q",
					m.Error, m.APIError, m.Details, m.Status, m.RequestID, tc.class, tc.apiError, tc.details, tc.status, tc.requestID)
			}
			if tc.requestID != "" && strings.Contains(m.Text, tc.requestID) {
				t.Errorf("the request id is printed: %s", m.Text)
			}
		})
	}
}

func TestDescribeAPIErrorOthers(t *testing.T) {
	if _, ok := DescribeAPIError(errors.New("agent: iteration limit")); ok {
		t.Error("a failure that is not the provider's is described")
	}
	if _, ok := DescribeAPIError(Classify("anthropic", 0, context.Canceled)); ok {
		t.Error("a cancelled request is described")
	}
}

func TestDisabledOrganization(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-test")
	m, _ := DescribeAPIError(refusal(t, anthropicURL, 400, anthropicBody("invalid_request_error", "This organization has been disabled."), nil))
	if m.Text != TextDisabledOrg {
		t.Errorf("got %q", m.Text)
	}
	t.Setenv("ANTHROPIC_API_KEY", "")
	m, _ = DescribeAPIError(refusal(t, anthropicURL, 400, anthropicBody("invalid_request_error", "This organization has been disabled."), nil))
	if m.Text != "API Error: 400 This organization has been disabled." {
		t.Errorf("got %q", m.Text)
	}
}

func TestConnectionDroppedBehindProxy(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://proxy.local:3128")
	m, _ := DescribeAPIError(Classify("anthropic", 0, transportErr(anthropicURL, &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", syscall.ECONNRESET)})))
	want := "API Error: Connection dropped (ECONNRESET). Check the proxy set in HTTPS_PROXY, then try again."
	if m.Text != want {
		t.Errorf("got  %s\nwant %s", m.Text, want)
	}
}

func TestRepeated529(t *testing.T) {
	over := refusal(t, anthropicURL, 529, anthropicBody("overloaded_error", "Overloaded"), nil)
	if !IsOverloaded529(over) || !IsOverloaded529(&Error{Kind: ErrOverloaded, Stream: true, Body: `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`}) {
		t.Error("an overloaded answer is not counted")
	}
	if IsOverloaded529(refusal(t, anthropicURL, 503, "unavailable", nil)) {
		t.Error("a 503 counts as a 529")
	}
	for model, want := range map[string]bool{"claude-opus-5-5": true, "claude-fable-5-2": true, "claude-mythos-5-2": true, "claude-sonnet-5": false, "gpt-6-luna": false} {
		if GivesUpOnRepeated529(model) != want {
			t.Errorf("%s: gives up %v", model, !want)
		}
	}
	var pe *Error
	if !errors.As(&Repeated529Error{Err: over}, &pe) || pe.Kind != ErrOverloaded {
		t.Error("the overloaded *Error is not in the chain")
	}
}

func TestFormatBytesAndWait(t *testing.T) {
	if got := formatBytes(RequestBodyLimit); got != "32MB" {
		t.Errorf("formatBytes = %q", got)
	}
	for d, want := range map[time.Duration]string{30 * time.Second: "30s", 90 * time.Second: "2m", 65 * time.Minute: "1h 5m", 2 * time.Hour: "2h"} {
		if got := formatWait(d); got != want {
			t.Errorf("formatWait(%s) = %q, want %q", d, got, want)
		}
	}
}

func withModel(pe *Error, model string) *Error {
	pe.Model = model
	return pe
}

func transportErr(endpoint string, err error) error {
	return &url.Error{Op: "Post", URL: endpoint, Err: err}
}

// The 404 row names a model the catalog knows by its display name, as
// Claude Code's Jne does, and any other model by its id.
func TestModelNotFoundDisplayName(t *testing.T) {
	err := withModel(refusal(t, anthropicURL, 404, anthropicBody("not_found_error", "model: claude-opus-4-7"), nil), "claude-opus-4-7")
	display := func(provider, model string) string {
		if model == "claude-opus-4-7" {
			return "Opus 4.7"
		}
		return ""
	}
	m, ok := DescribeAPIErrorFor(err, display)
	if !ok || m.Text != "There's an issue with the selected model (Opus 4.7). It may not exist or you may not have access to it. Run /model to pick a different model." {
		t.Fatalf("known model: %q", m.Text)
	}
	m, _ = DescribeAPIErrorFor(err, func(string, string) string { return "" })
	if !strings.Contains(m.Text, "(claude-opus-4-7)") {
		t.Fatalf("unknown model: %q", m.Text)
	}
}
