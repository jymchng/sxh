package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sxh-io/sxh/internal/netx"
)

// httpTransport implements MCP streamable HTTP: every client message is
// a POST; the response is either one JSON message or an SSE stream of
// messages. After initialize an optional GET stream carries
// server-initiated notifications (list_changed).
type httpTransport struct {
	url     string
	headers map[string]string
	auth    *authState
	client  *http.Client
	handle  func([]byte)
	// forms counts the server's forms open on this connection: no
	// request times out while one is (Claude Code 2.1.348, D348-40).
	forms *atomic.Int32

	mu        sync.Mutex
	sessionID string
	version   string
	listening bool

	ctx    context.Context
	cancel context.CancelFunc
	doneCh chan struct{}
	once   sync.Once
	endErr error
}

func newHTTPTransport(url string, headers map[string]string, client *http.Client, auth *authState) *httpTransport {
	if client == nil {
		// No overall timeout: calls are bounded by their contexts and
		// the listener stream is long-lived.
		client = netx.Client(0)
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &httpTransport{url: url, headers: headers, auth: auth, client: client, ctx: ctx, cancel: cancel, doneCh: make(chan struct{})}
}

func (t *httpTransport) start(handle func([]byte)) error {
	t.handle = handle
	return nil
}

func (t *httpTransport) fail(err error) {
	t.once.Do(func() {
		t.mu.Lock()
		t.endErr = err
		t.mu.Unlock()
		t.cancel()
		close(t.doneCh)
	})
}

func (t *httpTransport) newRequest(ctx context.Context, method string, body []byte) (*http.Request, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, t.url, rd)
	if err != nil {
		return nil, err
	}
	for k, v := range t.headers {
		req.Header.Set(k, v)
	}
	// The marked arguments of an events request (x-mcp-header).
	for k, v := range requestHeadersFrom(ctx) {
		req.Header.Set(k, v)
	}
	t.auth.apply(req)
	t.mu.Lock()
	if t.sessionID != "" {
		req.Header.Set("Mcp-Session-Id", t.sessionID)
	}
	if t.version != "" {
		req.Header.Set("MCP-Protocol-Version", t.version)
	}
	t.mu.Unlock()
	return req, nil
}

func (t *httpTransport) send(ctx context.Context, msg []byte) error {
	select {
	case <-t.doneCh:
		return &connError{err: ErrClosed, notRun: true}
	default:
	}
	// The request ends with the caller's context or the transport.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(t.ctx, cancel)
	defer stop()

	t.auth.prepare(ctx)
	post := func() (*http.Response, error) {
		req, err := t.newRequest(ctx, http.MethodPost, msg)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		return doWithin(t.client, req, cancel, t.forms)
	}
	resp, err := post()
	if err == nil && resp.StatusCode == http.StatusUnauthorized && t.auth.retryAfter401(ctx) {
		resp.Body.Close()
		resp, err = post()
	}
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if id := resp.Header.Get("Mcp-Session-Id"); id != "" {
		t.mu.Lock()
		t.sessionID = id
		t.mu.Unlock()
	}
	switch {
	case resp.StatusCode == http.StatusAccepted || resp.StatusCode == http.StatusNoContent:
		return nil
	case resp.StatusCode == http.StatusUnauthorized,
		resp.StatusCode == http.StatusForbidden && t.auth != nil:
		// Claude Code: a 401 or a 403 flags the server as needing
		// authentication (a server with its own Authorization header
		// has no OAuth state and reports the 403 as it is).
		return unauthorized(resp, t.url)
	case resp.StatusCode == http.StatusNotFound:
		t.mu.Lock()
		had := t.sessionID != ""
		t.mu.Unlock()
		if had {
			err := sessionEnded("server ended the session (HTTP 404)")
			t.fail(err)
			return err
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return &httpStatusError{Status: 404, Body: string(body), text: fmt.Sprintf("HTTP 404 from %s", t.url)}
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		t.mu.Lock()
		had := t.sessionID != ""
		t.mu.Unlock()
		if had && sessionGone(string(body)) {
			// A server that restarted no longer knows the session and
			// may say so with another status than 404 (400 "Invalid
			// session ID"): the connection is over and the pool
			// connects again (Claude Code 2.1.353).
			err := sessionEnded(fmt.Sprintf("server ended the session (HTTP %d: %s)", resp.StatusCode, firstLineOf(string(body), 200)))
			t.fail(err)
			return err
		}
		snippet := body
		if len(snippet) > 512 {
			snippet = snippet[:512]
		}
		return &httpStatusError{Status: resp.StatusCode, Body: string(body),
			text: fmt.Sprintf("HTTP %d from server: %s", resp.StatusCode, strings.TrimSpace(string(snippet)))}
	}
	mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if mt == "text/event-stream" {
		err := readSSE(resp.Body, t.handle)
		if cutOffWanted(ctx) {
			// The caller tells a stream that ended, whole or broken,
			// from one that carried its answer (roundTrip).
			return &sseEndError{cause: err}
		}
		return err
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxMessageBytes+1))
	if err != nil {
		return err
	}
	if len(body) > maxMessageBytes {
		return errResponseTooLarge
	}
	if len(bytes.TrimSpace(body)) > 0 {
		t.handle(body)
	}
	return nil
}

// sessionEnded is the error of the request the server refused because it
// does not know the session: it did not run.
func sessionEnded(text string) error {
	return &connError{err: errors.New(text), ended: true, notRun: true}
}

// sessionGone reports an error body that says the server does not know
// the session the request named: "Invalid session ID", "Session not
// found", "Unknown session", "Session expired", "No valid session ID
// provided" and the like. A body that only asks for the header
// ("Mcp-Session-Id header is required") does not count.
func sessionGone(body string) bool {
	b := strings.ToLower(body)
	if !strings.Contains(b, "session") {
		return false
	}
	for _, w := range []string{"invalid session", "session not found", "unknown session", "session expired", "expired session",
		"no valid session", "session id not found", "session does not exist", "session not initialized", "session terminated", "session has been terminated"} {
		if strings.Contains(b, w) {
			return true
		}
	}
	return false
}

// firstLineOf is the first line of s, cut to max bytes.
func firstLineOf(s string, max int) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i]
	}
	if len(s) > max {
		s = s[:max]
	}
	return s
}

// readSSE parses a server-sent event stream and passes the data of each
// message event to handle until the stream ends.
func readSSE(r io.Reader, handle func([]byte)) error {
	return readSSEEvents(r, func(event string, data []byte) {
		if event == "" || event == "message" {
			handle(data)
		}
	})
}

// readSSEEvents parses a server-sent event stream and passes each
// event's type ("" when none was named) and data to handle.
func readSSEEvents(r io.Reader, handle func(event string, data []byte)) error {
	br := bufio.NewReaderSize(r, 64<<10)
	var data []byte
	var event string
	hasData := false
	flush := func() {
		if hasData {
			handle(event, data)
		}
		data, event, hasData = nil, "", false
	}
	for {
		line, err := readLine(br, maxMessageBytes, errEventTooLarge)
		s := strings.TrimRight(string(line), "\r\n")
		switch {
		case len(line) == 0 && err != nil:
		case s == "":
			flush()
		case strings.HasPrefix(s, "data:"):
			if hasData {
				data = append(data, '\n')
			}
			hasData = true
			data = append(data, strings.TrimPrefix(strings.TrimPrefix(s, "data:"), " ")...)
		case strings.HasPrefix(s, "event:"):
			event = strings.TrimSpace(strings.TrimPrefix(s, "event:"))
		}
		if err != nil {
			flush()
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

// setProtocolVersion records the negotiated version and starts the
// optional notification stream (the handshake is complete).
func (t *httpTransport) setProtocolVersion(v string) {
	t.mu.Lock()
	t.version = v
	// Revision 2026-07-28 has no GET stream: notifications come on the
	// subscriptions/listen request.
	start := !t.listening && !isModernVersion(v)
	t.listening = true
	t.mu.Unlock()
	if start {
		go t.listen()
	}
}

// listen keeps a GET SSE stream open for server-initiated messages.
// Servers that do not offer one (405 or any error status) are left
// alone: list_changed is then simply never delivered.
func (t *httpTransport) listen() {
	backoff := time.Second
	for {
		req, err := t.newRequest(t.ctx, http.MethodGet, nil)
		if err != nil {
			return
		}
		req.Header.Set("Accept", "text/event-stream")
		resp, err := t.client.Do(req)
		if err == nil {
			mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
			if resp.StatusCode != http.StatusOK || mt != "text/event-stream" {
				resp.Body.Close()
				return
			}
			backoff = time.Second
			_ = readSSE(resp.Body, t.handle)
			resp.Body.Close()
		}
		select {
		case <-t.ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

func (t *httpTransport) close() error {
	t.mu.Lock()
	id := t.sessionID
	t.mu.Unlock()
	if id != "" {
		// Best-effort session termination.
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		if req, err := t.newRequest(ctx, http.MethodDelete, nil); err == nil {
			if resp, err := t.client.Do(req); err == nil {
				resp.Body.Close()
			}
		}
		cancel()
	}
	t.fail(nil)
	return nil
}

func (t *httpTransport) done() <-chan struct{} { return t.doneCh }

func (t *httpTransport) err() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.endErr
}

// RequestTimeout bounds one HTTP request of a remote server until its
// response starts (Claude Code: 60 s per request for HTTP and SSE
// servers; the response stream itself is bounded by the call).
var RequestTimeout = 60 * time.Second

// doWithin sends a request and gives up, through cancel, when no
// response has started within RequestTimeout. While forms counts an
// open form the limit waits: a person is answering the server.
func doWithin(client *http.Client, req *http.Request, cancel context.CancelFunc, forms *atomic.Int32) (*http.Response, error) {
	var (
		mu       sync.Mutex
		finished bool
		timedOut bool
		timer    *time.Timer
	)
	var fire func()
	fire = func() {
		mu.Lock()
		defer mu.Unlock()
		if finished {
			return
		}
		if forms != nil && forms.Load() > 0 {
			timer = time.AfterFunc(RequestTimeout, fire)
			return
		}
		timedOut = true
		cancel()
	}
	mu.Lock()
	timer = time.AfterFunc(RequestTimeout, fire)
	mu.Unlock()
	resp, err := client.Do(req)
	mu.Lock()
	finished = true
	timer.Stop()
	late := timedOut
	mu.Unlock()
	if err != nil && late {
		return nil, fmt.Errorf("request timed out after %s", RequestTimeout)
	}
	return resp, err
}

// httpStatusError is a POST answered with an error status. Its text is
// what sxh always reported; the version probe reads a JSON-RPC error
// from the body.
type httpStatusError struct {
	Status int
	Body   string
	text   string
}

func (e *httpStatusError) Error() string { return e.text }

// rpcError is the JSON-RPC error of the body (an SSE "data:" line or a
// JSON document), or nil.
func (e *httpStatusError) rpcError() *RPCError {
	body := e.Body
	for _, line := range strings.Split(body, "\n") {
		if d, ok := strings.CutPrefix(strings.TrimRight(line, "\r"), "data:"); ok {
			body = d
			break
		}
	}
	var msg struct {
		Error *RPCError `json:"error"`
	}
	if json.Unmarshal([]byte(strings.TrimSpace(body)), &msg) != nil || msg.Error == nil {
		return nil
	}
	return msg.Error
}
