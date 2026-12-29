package stub

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

const script = `{"rules":[
 {"name":"fail-once","match":{"prompt":"retry"},"times":1,"reply":{"status":529,"headers":{"retry-after":"1"}}},
 {"name":"call","match":{"prompt":"hello","step":0,"tools":true},"reply":{"content":[{"type":"thinking","thinking":"hmm"},{"type":"text","text":"calling"},{"type":"tool_use","name":"Bash","input":{"command":"ls"}}]}},
 {"name":"final","match":{"prompt":"hello","step":1},"reply":{"content":[{"type":"text","text":"done"}]}},
 {"name":"credit","match":{"last":"money"},"reply":{"status":400}}
]}`

func start(t *testing.T) (*Server, *bytes.Buffer) {
	t.Helper()
	sc, err := ParseScript([]byte(script))
	if err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	s := New(sc, Options{Log: &log, Secrets: []string{"sk-secret"}})
	if err := s.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, &log
}

func post(t *testing.T, c *http.Client, url, body string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest("POST", url, strings.NewReader(body))
	req.Header.Set("x-api-key", "sk-secret")
	req.Header.Set("anthropic-beta", "a,b")
	req.Header.Set("x-note", "key sk-secret here")
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func TestScriptAnswersAndRecords(t *testing.T) {
	s, log := start(t)
	c := http.DefaultClient
	tools := `"tools":[{"name":"Bash"}]`

	resp, body := post(t, c, s.URL()+"/v1/messages", `{"model":"m","stream":true,`+tools+`,"messages":[{"role":"user","content":"hello"}]}`)
	if resp.StatusCode != 200 || resp.Header.Get("content-type") != "text/event-stream" {
		t.Fatalf("stream: %d %s", resp.StatusCode, resp.Header.Get("content-type"))
	}
	for _, want := range []string{"event: message_start", `"thinking_delta"`, `"signature_delta"`, `"text_delta"`, `"input_json_delta"`, `"stop_reason":"tool_use"`, "event: message_stop"} {
		if !strings.Contains(body, want) {
			t.Errorf("stream lacks %s:\n%s", want, body)
		}
	}

	_, body = post(t, c, s.URL()+"/v1/messages", `{"model":"m",`+tools+`,"messages":[{"role":"user","content":[{"type":"text","text":"hello"}]},{"role":"assistant","content":"x"},{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":"out"}]}]}`)
	var msg struct {
		Content    []map[string]any `json:"content"`
		StopReason string           `json:"stop_reason"`
	}
	if err := json.Unmarshal([]byte(body), &msg); err != nil || msg.StopReason != "end_turn" || msg.Content[0]["text"] != "done" {
		t.Fatalf("second step: %v %s", err, body)
	}

	resp, body = post(t, c, s.URL()+"/v1/messages", `{"model":"m","messages":[{"role":"user","content":"retry please"}]}`)
	if resp.StatusCode != 529 || resp.Header.Get("retry-after") != "1" || !strings.Contains(body, "overloaded_error") {
		t.Fatalf("529: %d %s", resp.StatusCode, body)
	}
	resp, _ = post(t, c, s.URL()+"/v1/messages", `{"model":"m","messages":[{"role":"user","content":"retry please"}]}`)
	if resp.StatusCode != 200 {
		t.Fatalf("the error rule answers once: %d", resp.StatusCode)
	}
	resp, body = post(t, c, s.URL()+"/v1/messages", `{"model":"m","messages":[{"role":"user","content":"no money"}]}`)
	if resp.StatusCode != 400 || !strings.Contains(body, "credit balance is too low") {
		t.Fatalf("credit: %d %s", resp.StatusCode, body)
	}

	resp, err := c.Get(s.URL() + "/v1/models")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("models: %v", err)
	}
	resp.Body.Close()

	recs := s.Records()
	if len(recs) != 6 {
		t.Fatalf("records: %d", len(recs))
	}
	r := recs[0]
	if r.Rule != "call" || r.Headers["x-api-key"] != "<masked>" || r.Headers["x-note"] != "key <masked> here" || r.Headers["anthropic-beta"] != "a,b" {
		t.Errorf("record: %+v", r)
	}
	if recs[2].Rule != "fail-once" || recs[2].Status != 529 || recs[3].Rule != "" {
		t.Errorf("rules: %q %d %q", recs[2].Rule, recs[2].Status, recs[3].Rule)
	}
	if strings.Contains(log.String(), "sk-secret") || strings.Count(log.String(), "\n") != 6 {
		t.Errorf("log:\n%s", log.String())
	}
}

func TestProxyTerminatesTLS(t *testing.T) {
	s, _ := start(t)
	ca, err := NewCA()
	if err != nil {
		t.Fatal(err)
	}
	s.EnableProxy(ca)
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(ca.PEM)
	proxy, _ := url.Parse(s.URL())
	c := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxy), TLSClientConfig: &tls.Config{RootCAs: pool}}}
	resp, body := post(t, c, "https://api.anthropic.com/v1/messages", `{"model":"m","messages":[{"role":"user","content":"no money"}]}`)
	if resp.StatusCode != 400 || !strings.Contains(body, "credit") {
		t.Fatalf("through the proxy: %d %s", resp.StatusCode, body)
	}
	recs := s.Records()
	if len(recs) != 2 || recs[0].Method != "CONNECT" || recs[0].Path != "api.anthropic.com:443" || recs[1].Headers["host"] != "api.anthropic.com" {
		t.Fatalf("records: %+v", recs)
	}
}

// A script takes ids and folders from the request it answers.
func TestFillFound(t *testing.T) {
	req := &Request{System: json.RawMessage(`"in /w now"`), Messages: []Message{
		{Role: "user", Content: json.RawMessage(`"Task ID: w1"`)},
		{Role: "user", Content: json.RawMessage(`[{"type":"tool_result","content":"Task ID: w2 \"x\""}]`)},
	}}
	for in, want := range map[string]string{
		`{"task_id":"{{Task ID: (\\w+)}}"}`: `{"task_id":"w2"}`,
		`{"path":"{{in (\\S+)}}/a"}`:        `{"path":"/w/a"}`,
		`{"x":"{{none: (\\w+)}}"}`:          `{"x":"{{none: (\\w+)}}"}`,
		`{"x":{"y":{}}}`:                    `{"x":{"y":{}}}`,
	} {
		if got := string(fillFound(json.RawMessage(in), req)); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

// A held answer (delay_ms) ends when the program gives the request up,
// and the request is recorded all the same: a scenario can hold a
// subagent's answer longer than its own time limit, so that the
// subagent cannot end before it is stopped, and still see what the
// subagent was told.
func TestHeldAnswerIsRecordedWhenGivenUp(t *testing.T) {
	sc, err := ParseScript([]byte(`{"rules":[{"name":"held","match":{"prompt":"wait"},"reply":{"delay_ms":600000,"content":[{"type":"text","text":"late"}]}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	s := New(sc, Options{})
	if err := s.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "POST", s.URL()+"/v1/messages", strings.NewReader(`{"model":"m","messages":[{"role":"user","content":"wait here"}]}`))
	done := make(chan error, 1)
	go func() {
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			resp.Body.Close()
		}
		done <- err
	}()
	time.Sleep(200 * time.Millisecond)
	cancel()
	if err := <-done; err == nil {
		t.Fatal("the held request was answered")
	}
	deadline := time.Now().Add(10 * time.Second)
	for len(s.Records()) == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	recs := s.Records()
	if len(recs) != 1 || recs[0].Rule != "held" || recs[0].Status != 499 {
		t.Fatalf("records %+v", recs)
	}
}
