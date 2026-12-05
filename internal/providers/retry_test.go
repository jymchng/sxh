package providers

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func lookup(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

// NET-RETRY-01: Claude Code's backoff: min(32s, 500ms*2^(n-1)) plus up to
// 25% jitter; Retry-After wins when longer; more than 60 s fails.
func TestRetryPolicyDelayTable(t *testing.T) {
	p := DefaultRetryPolicy()
	p.Random = func() float64 { return 0 }
	want := []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 32 * time.Second, 32 * time.Second, 32 * time.Second, 32 * time.Second}
	for i, w := range want {
		if d, ok := p.Delay(i+1, nil); !ok || d != w {
			t.Errorf("retry %d: %v %v, want %v", i+1, d, ok, w)
		}
	}
	p.Random = func() float64 { return 0.999999 }
	if d, _ := p.Delay(1, nil); d < 624*time.Millisecond || d > 625*time.Millisecond {
		t.Errorf("max jitter on 500ms = %v, want ~625ms", d)
	}
	p.Random = func() float64 { return 0 }
	ra := &Error{Kind: ErrRateLimit, Retryable: true, RetryAfter: 7 * time.Second}
	if d, ok := p.Delay(1, ra); !ok || d != 7*time.Second {
		t.Errorf("retry-after 7s: %v %v", d, ok)
	}
	short := &Error{Kind: ErrRateLimit, Retryable: true, RetryAfter: 100 * time.Millisecond}
	if d, _ := p.Delay(3, short); d != 2*time.Second {
		t.Errorf("short retry-after keeps the backoff: %v", d)
	}
	long := &Error{Kind: ErrRateLimit, Retryable: true, RetryAfter: 2 * time.Minute}
	if _, ok := p.Delay(1, long); ok {
		t.Error("retry-after of 2 minutes must not be waited for")
	}
	// Overloaded delays follow their own variables.
	q := RetryPolicyFromEnv(lookup(map[string]string{"CLAUDE_CODE_OVERLOADED_RETRY_BASE_DELAY_MS": "2000", "CLAUDE_CODE_OVERLOADED_RETRY_MAX_DELAY_MS": "5000"}), nil)
	q.Random = func() float64 { return 0 }
	over := &Error{Kind: ErrOverloaded, Retryable: true}
	if d, _ := q.Delay(1, over); d != 2*time.Second {
		t.Errorf("overloaded base: %v", d)
	}
	if d, _ := q.Delay(4, over); d != 5*time.Second {
		t.Errorf("overloaded cap: %v", d)
	}
	if d, _ := q.Delay(1, &Error{Kind: ErrServer}); d != 500*time.Millisecond {
		t.Errorf("server error keeps the default base: %v", d)
	}
}

// NET-RETRY-02: retry count from CLAUDE_CODE_MAX_RETRIES / SXH_MAX_RETRIES
// (capped at 15) or network.max_retries.
func TestRetryPolicyFromEnv(t *testing.T) {
	five := 5
	cases := []struct {
		env  map[string]string
		cfg  *int
		want int
	}{
		{nil, nil, 10},
		{nil, &five, 5},
		{map[string]string{"CLAUDE_CODE_MAX_RETRIES": "3"}, &five, 3},
		{map[string]string{"SXH_MAX_RETRIES": "1", "CLAUDE_CODE_MAX_RETRIES": "3"}, nil, 1},
		{map[string]string{"CLAUDE_CODE_MAX_RETRIES": "99"}, nil, 15},
		{map[string]string{"CLAUDE_CODE_MAX_RETRIES": "0"}, nil, 0},
		{map[string]string{"CLAUDE_CODE_MAX_RETRIES": "x"}, nil, 10},
	}
	for i, c := range cases {
		if got := RetryPolicyFromEnv(lookup(c.env), c.cfg).MaxRetries; got != c.want {
			t.Errorf("case %d: %d, want %d", i, got, c.want)
		}
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	h := func(kv ...string) http.Header {
		out := http.Header{}
		for i := 0; i < len(kv); i += 2 {
			out.Set(kv[i], kv[i+1])
		}
		return out
	}
	cases := []struct {
		h    http.Header
		want time.Duration
	}{
		{h(), 0},
		{h("Retry-After", "3"), 3 * time.Second},
		{h("Retry-After", "1.5"), 1500 * time.Millisecond},
		{h("retry-after-ms", "250", "Retry-After", "9"), 250 * time.Millisecond},
		{h("Retry-After", now.Add(20*time.Second).Format(http.TimeFormat)), 20 * time.Second},
		{h("Retry-After", "0"), 0},
		{h("Retry-After", "soon"), 0},
	}
	for i, c := range cases {
		if got := ParseRetryAfter(c.h, now); got != c.want {
			t.Errorf("case %d: %v, want %v", i, got, c.want)
		}
	}
}

// NET-RETRY-03: which responses are retried.
func TestClassifyResponseTable(t *testing.T) {
	cases := []struct {
		status    int
		hdr       map[string]string
		kind      ErrorKind
		retryable bool
	}{
		{400, nil, ErrBadRequest, false},
		{401, nil, ErrAuth, false},
		{403, nil, ErrAuth, false},
		{404, nil, ErrBadRequest, false},
		{408, nil, ErrTimeout, true},
		{409, nil, ErrServer, true},
		{413, nil, ErrBadRequest, false},
		{429, nil, ErrRateLimit, true},
		{429, map[string]string{"x-should-retry": "false"}, ErrRateLimit, false},
		{400, map[string]string{"x-should-retry": "true"}, ErrBadRequest, true},
		{500, nil, ErrServer, true},
		{502, nil, ErrServer, true},
		{503, nil, ErrOverloaded, true},
		{529, nil, ErrOverloaded, true},
		{529, map[string]string{"X-Should-Retry": "false"}, ErrOverloaded, false},
	}
	for _, c := range cases {
		resp := &http.Response{StatusCode: c.status, Header: http.Header{}, Request: &http.Request{Header: http.Header{"X-Client-Request-Id": {"cli-1"}}}}
		for k, v := range c.hdr {
			resp.Header.Set(k, v)
		}
		pe := ClassifyResponse("p", resp, []byte("body"))
		if pe.Kind != c.kind || pe.Retryable != c.retryable || pe.Msg != "body" || pe.ClientRequestID != "cli-1" {
			t.Errorf("%d %v: %+v", c.status, c.hdr, pe)
		}
	}
	resp := &http.Response{StatusCode: 500, Header: http.Header{"Request-Id": {"req_123"}, "Retry-After": {"2"}}}
	pe := ClassifyResponse("p", resp, []byte(`{"error":"x"}`))
	if pe.RequestID != "req_123" || pe.RetryAfter != 2*time.Second || !strings.Contains(pe.Error(), "request id: req_123") {
		t.Errorf("request id / retry-after: %+v %q", pe, pe.Error())
	}
	resp = &http.Response{StatusCode: 500, Header: http.Header{}, Request: &http.Request{Header: http.Header{"X-Client-Request-Id": {"cli-9"}}}}
	if s := ClassifyResponse("p", resp, nil).Error(); !strings.Contains(s, "client request id: cli-9") {
		t.Errorf("client request id: %q", s)
	}
}

// NET-TIMEOUT-01: the header timeout fails a request whose headers do
// not come; it does not limit a body that keeps streaming.
func TestSendHeaderTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow-headers" {
			select {
			case <-release:
			case <-r.Context().Done():
			}
			return
		}
		w.WriteHeader(200)
		fl := w.(http.Flusher)
		for i := 0; i < 5; i++ {
			_, _ = io.WriteString(w, "x")
			fl.Flush()
			time.Sleep(40 * time.Millisecond)
		}
	}))
	defer srv.Close()
	defer close(release)
	o := HTTPOptions{Client: srv.Client(), HeaderTimeout: 100 * time.Millisecond, IdleTimeout: time.Second}
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/slow-headers", nil)
	start := time.Now()
	_, err := o.Send(req)
	var te *TimeoutError
	if !errors.As(err, &te) || time.Since(start) > 2*time.Second {
		t.Fatalf("slow headers: %v after %v", err, time.Since(start))
	}
	pe := Classify("p", 0, err)
	if pe.Kind != ErrTimeout || !pe.Retryable || !strings.Contains(pe.Msg, "API_TIMEOUT_MS") {
		t.Fatalf("classified as %+v", pe)
	}
	// A body streaming for longer than the header timeout is fine.
	req, _ = http.NewRequest(http.MethodGet, srv.URL+"/stream", nil)
	resp, err := o.Send(req)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || string(b) != "xxxxx" {
		t.Fatalf("stream: %q %v", b, err)
	}
	if req.Header.Get("X-Client-Request-Id") == "" {
		t.Error("no X-Client-Request-Id")
	}
}

// NET-TIMEOUT-02: a stream silent for the idle timeout is aborted with
// a retryable timeout.
func TestSendIdleTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		_, _ = io.WriteString(w, "first")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	o := HTTPOptions{Client: srv.Client(), IdleTimeout: 150 * time.Millisecond}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL, nil)
	resp, err := o.Send(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	start := time.Now()
	b, err := io.ReadAll(resp.Body)
	if string(b) != "first" || err == nil || time.Since(start) > 3*time.Second {
		t.Fatalf("idle: %q %v after %v", b, err, time.Since(start))
	}
	pe := Classify("p", 0, err)
	if pe.Kind != ErrTimeout || !pe.Retryable || !strings.Contains(pe.Msg, "stream idle timeout") {
		t.Fatalf("classified as %+v", pe)
	}
}

func TestResolveTimeouts(t *testing.T) {
	d := func(x time.Duration) *time.Duration { return &x }
	cases := []struct {
		env               map[string]string
		prov, api, idle   *time.Duration
		wantHdr, wantIdle time.Duration
	}{
		{nil, nil, nil, nil, 10 * time.Minute, 5 * time.Minute},
		{nil, d(time.Minute), d(time.Hour), nil, time.Minute, 5 * time.Minute},
		{nil, nil, d(time.Hour), nil, time.Hour, 5 * time.Minute},
		{map[string]string{"API_TIMEOUT_MS": "30000"}, d(time.Minute), nil, nil, 30 * time.Second, 5 * time.Minute},
		{map[string]string{"API_TIMEOUT_MS": "0"}, nil, nil, nil, 0, 5 * time.Minute},
		{map[string]string{"SXH_API_TIMEOUT": "2m", "API_TIMEOUT_MS": "1"}, nil, nil, nil, 2 * time.Minute, 5 * time.Minute},
		{map[string]string{"API_FORCE_IDLE_TIMEOUT": "0"}, nil, nil, nil, 10 * time.Minute, 0},
		{map[string]string{"CLAUDE_STREAM_IDLE_TIMEOUT_MS": "1000"}, nil, nil, nil, 10 * time.Minute, 5 * time.Minute},
		{map[string]string{"CLAUDE_STREAM_IDLE_TIMEOUT_MS": "600000"}, nil, nil, nil, 10 * time.Minute, 10 * time.Minute},
		{map[string]string{"CLAUDE_STREAM_IDLE_TIMEOUT_MS": "99999999"}, nil, nil, nil, 10 * time.Minute, 30 * time.Minute},
		{map[string]string{"SXH_STREAM_IDLE_TIMEOUT": "30s"}, nil, nil, nil, 10 * time.Minute, 30 * time.Second},
		{nil, nil, nil, d(0), 10 * time.Minute, 0},
	}
	for i, c := range cases {
		h, idle := ResolveTimeouts(lookup(c.env), c.prov, c.api, c.idle)
		if h != c.wantHdr || idle != c.wantIdle {
			t.Errorf("case %d: %v/%v, want %v/%v", i, h, idle, c.wantHdr, c.wantIdle)
		}
	}
}
