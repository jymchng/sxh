package push

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type recorded struct {
	path, body string
	header     http.Header
}

func recorder(t *testing.T, status int) (*httptest.Server, func() []recorded) {
	t.Helper()
	var mu sync.Mutex
	var got []recorded
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = append(got, recorded{r.URL.Path, string(b), r.Header.Clone()})
		mu.Unlock()
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []recorded { mu.Lock(); defer mu.Unlock(); return append([]recorded(nil), got...) }
}

// PUSH-02: ntfy gets the message as its body, the title and the bearer
// token read from the environment variable tokenEnv names.
func TestSendNtfy(t *testing.T) {
	srv, got := recorder(t, 200)
	cfg, err := Parse(map[string]any{"ntfy": map[string]any{"url": srv.URL + "/", "topic": "my-topic", "tokenEnv": "NTFY_TOKEN"}})
	if err != nil {
		t.Fatal(err)
	}
	s := &Sender{Getenv: func(k string) string {
		if k == "NTFY_TOKEN" {
			return "tk_secret"
		}
		return ""
	}}
	if err := s.Send(context.Background(), cfg, Message{Title: "sxh · é", Message: "build failed: 2 auth tests", Kind: KindPush}); err != nil {
		t.Fatal(err)
	}
	g := got()
	if len(g) != 1 || g[0].path != "/my-topic" || g[0].body != "build failed: 2 auth tests" {
		t.Fatalf("ntfy got %+v", g)
	}
	if a := g[0].header.Get("Authorization"); a != "Bearer tk_secret" {
		t.Errorf("Authorization = %q", a)
	}
	if ti := g[0].header.Get("Title"); !strings.HasPrefix(ti, "=?utf-8?q?") {
		t.Errorf("Title = %q, want RFC 2047", ti)
	}
}

// PUSH-03: a webhook gets the JSON message, with the header taken from
// the environment.
func TestSendWebhook(t *testing.T) {
	srv, got := recorder(t, 204)
	cfg, err := Parse(map[string]any{"webhook": map[string]any{"url": srv.URL + "/hook", "headerName": "X-Token", "headerEnv": "HOOK_SECRET"}})
	if err != nil {
		t.Fatal(err)
	}
	s := &Sender{Getenv: func(k string) string { return map[string]string{"HOOK_SECRET": "s3"}[k] }}
	if err := s.Send(context.Background(), cfg, Message{Title: "sxh", Message: "done", Kind: KindInputNeeded, SessionID: "ses_1"}); err != nil {
		t.Fatal(err)
	}
	g := got()
	if len(g) != 1 || g[0].path != "/hook" || g[0].header.Get("X-Token") != "s3" {
		t.Fatalf("webhook got %+v", g)
	}
	var m Message
	if err := json.Unmarshal([]byte(g[0].body), &m); err != nil || m.Message != "done" || m.Kind != KindInputNeeded || m.SessionID != "ses_1" || m.SentAt == "" {
		t.Fatalf("webhook body %s (%v)", g[0].body, err)
	}
}

// A refusing channel is reported; the other one still gets the message.
func TestSendReportsFailures(t *testing.T) {
	bad, _ := recorder(t, 500)
	good, got := recorder(t, 200)
	cfg := &Config{Ntfy: &Ntfy{URL: bad.URL, Topic: "t"}, Webhook: &Webhook{URL: good.URL}}
	err := (&Sender{}).Send(context.Background(), cfg, Message{Message: "x"})
	if err == nil || !strings.Contains(err.Error(), "ntfy: HTTP 500") {
		t.Fatalf("err = %v", err)
	}
	if len(got()) != 1 {
		t.Fatal("webhook not called")
	}
}

func TestParseValidates(t *testing.T) {
	for _, v := range []any{
		map[string]any{"ntfy": map[string]any{"url": "ftp://x", "topic": "t"}},
		map[string]any{"ntfy": map[string]any{"url": "https://x", "topic": ""}},
		map[string]any{"webhook": map[string]any{"url": "https://x", "headerEnv": "1BAD"}},
		map[string]any{"webhook": map[string]any{"url": "https://x"}, "other": 1},
	} {
		if _, err := Parse(v); err == nil {
			t.Errorf("Parse(%v) accepted", v)
		}
	}
	if c, err := Parse(map[string]any{}); err != nil || !c.Configured() || c.HasTransport() {
		t.Fatalf("empty object: %+v %v", c, err)
	}
	if c, err := Parse(nil); err != nil || c.Configured() {
		t.Fatalf("nil: %+v %v", c, err)
	}
}

// PUSH-01: the tool's outcomes and texts are Claude Code's.
func TestToolOutcomes(t *testing.T) {
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	transport := &Config{Ntfy: &Ntfy{URL: "https://n", Topic: "t"}}
	cases := []struct {
		name      string
		cfg       *Config
		agentPush bool
		pres      Presence
		sendErr   error
		want      string
		sent      bool
	}{
		{"config off", transport, false, Presence{}, nil, ResultConfigOff, false},
		{"user focused", transport, true, Presence{Interactive: true, FocusKnown: true, Focused: true}, nil, ResultUserPresent, false},
		{"recent keypress", transport, true, Presence{Interactive: true, LastInteraction: now.Add(-30 * time.Second)}, nil, ResultUserPresent, false},
		{"away", transport, true, Presence{Interactive: true, FocusKnown: true}, nil, "Terminal notification sent. Mobile push requested.", true},
		{"old keypress", transport, true, Presence{Interactive: true, LastInteraction: now.Add(-2 * time.Minute)}, nil, "Terminal notification sent. Mobile push requested.", true},
		{"headless", transport, true, Presence{}, nil, "Mobile push requested.", true},
		{"no transport, terminal", &Config{}, false, Presence{Interactive: true, FocusKnown: true}, nil, "Terminal notification sent. " + ResultNoTransport, false},
		{"no transport, headless", &Config{}, true, Presence{}, nil, ResultNoTransport, false},
		{"channel refused", transport, true, Presence{}, io.ErrUnexpectedEOF, "Mobile push not sent (unexpected EOF).", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sent := false
			tool := &Tool{
				Settings: func(context.Context) (*Config, bool) { return c.cfg, c.agentPush },
				Presence: func() Presence { return c.pres },
				Send:     func(context.Context, *Config, Message) error { sent = true; return c.sendErr },
				Now:      func() time.Time { return now },
			}
			res, err := tool.Execute(context.Background(), json.RawMessage(`{"message":"build ready","status":"proactive"}`))
			if err != nil {
				t.Fatal(err)
			}
			if res.Output != c.want || sent != c.sent {
				t.Fatalf("got %q sent=%v, want %q sent=%v", res.Output, sent, c.want, c.sent)
			}
		})
	}
}

func TestToolDefinitionIsClaudeCodes(t *testing.T) {
	d := (&Tool{}).Definition()
	if d.Name != "PushNotification" || !strings.Contains(d.Description, "If an ntfy or webhook channel is configured, it also pushes to their phone.") {
		t.Fatalf("definition %q", d.Description[:120])
	}
	if !strings.Contains(string(d.InputSchema), `"const":"proactive"`) {
		t.Fatalf("schema %s", d.InputSchema)
	}
	if !strings.Contains(Description(true), "<routine_summary>") {
		t.Fatal("scheduled description")
	}
}

func TestPresenceCheckCanBeDisabled(t *testing.T) {
	tool := &Tool{
		Settings: func(context.Context) (*Config, bool) { return &Config{Webhook: &Webhook{URL: "https://w"}}, true },
		Presence: func() Presence { return Presence{Interactive: true, FocusKnown: true, Focused: true} },
		Getenv: func(k string) string {
			return map[string]string{"CLAUDE_CODE_DISABLE_NOTIFICATION_PRESENCE_CHECK": "1"}[k]
		},
	}
	res, _ := tool.Execute(context.Background(), json.RawMessage(`{"message":"m"}`))
	if res.Output != "Terminal notification sent. Mobile push requested." {
		t.Fatal(res.Output)
	}
}
