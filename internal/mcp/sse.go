package mcp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sxh-io/sxh/internal/netx"
)

// sseTransport implements the legacy HTTP+SSE transport (MCP protocol
// 2024-11-05): the client opens a GET event stream; the server's first
// event, "endpoint", names the URL the client POSTs its messages to;
// every server message arrives as a "message" event on the stream.
type sseTransport struct {
	url     string
	headers map[string]string
	auth    *authState
	client  *http.Client
	handle  func([]byte)
	// forms: see httpTransport.forms.
	forms *atomic.Int32

	mu       sync.Mutex
	endpoint string

	ctx    context.Context
	cancel context.CancelFunc
	doneCh chan struct{}
	once   sync.Once
	endErr error
}

// sseEndpointTimeout bounds the wait for the "endpoint" event.
const sseEndpointTimeout = 30 * time.Second

func newSSETransport(url string, headers map[string]string, client *http.Client, auth *authState) *sseTransport {
	if client == nil {
		client = netx.Client(0)
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &sseTransport{url: url, headers: headers, auth: auth, client: client, ctx: ctx, cancel: cancel, doneCh: make(chan struct{})}
}

func (t *sseTransport) fail(err error) {
	t.once.Do(func() {
		t.mu.Lock()
		t.endErr = err
		t.mu.Unlock()
		t.cancel()
		close(t.doneCh)
	})
}

func (t *sseTransport) setHeaders(req *http.Request) {
	for k, v := range t.headers {
		req.Header.Set(k, v)
	}
	t.auth.apply(req)
}

// start opens the event stream and waits for the endpoint event.
func (t *sseTransport) start(handle func([]byte)) error {
	t.handle = handle
	req, err := http.NewRequestWithContext(t.ctx, http.MethodGet, t.url, nil)
	if err != nil {
		return err
	}
	t.setHeaders(req)
	req.Header.Set("Accept", "text/event-stream")
	resp, err := t.client.Do(req)
	if err != nil {
		t.fail(err)
		return err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		err := unauthorized(resp, t.url)
		resp.Body.Close()
		t.fail(err)
		return err
	}
	mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if resp.StatusCode != http.StatusOK || mt != "text/event-stream" {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		resp.Body.Close()
		err := fmt.Errorf("SSE stream: HTTP %d (%s) from %s: %s", resp.StatusCode, mt, t.url, strings.TrimSpace(string(snippet)))
		t.fail(err)
		return err
	}
	ready := make(chan error, 1)
	go func() {
		defer resp.Body.Close()
		got := false
		err := readSSEEvents(resp.Body, func(event string, data []byte) {
			switch event {
			case "endpoint":
				ep, err := t.resolve(strings.TrimSpace(string(data)))
				if err == nil {
					t.mu.Lock()
					t.endpoint = ep
					t.mu.Unlock()
				}
				if !got {
					got = true
					ready <- err
				}
			case "", "message":
				t.handle(data)
			}
		})
		if err == nil {
			err = errors.New("the server closed the SSE stream")
		}
		if !got {
			ready <- err
		}
		t.fail(err)
	}()
	timer := time.NewTimer(sseEndpointTimeout)
	defer timer.Stop()
	select {
	case err := <-ready:
		if err != nil {
			t.fail(err)
		}
		return err
	case <-timer.C:
		err := errors.New("the server sent no endpoint event on its SSE stream")
		t.fail(err)
		return err
	}
}

// resolve turns the endpoint event's data into an absolute URL. It must
// stay on the stream's origin: a server cannot redirect the client's
// messages (and headers) to another host.
func (t *sseTransport) resolve(ref string) (string, error) {
	base, err := url.Parse(t.url)
	if err != nil {
		return "", err
	}
	u, err := base.Parse(ref)
	if err != nil {
		return "", fmt.Errorf("invalid endpoint %q: %w", ref, err)
	}
	if u.Scheme != base.Scheme || u.Host != base.Host {
		return "", fmt.Errorf("endpoint %q is not on the server's origin %s://%s", ref, base.Scheme, base.Host)
	}
	return u.String(), nil
}

func (t *sseTransport) send(ctx context.Context, msg []byte) error {
	select {
	case <-t.doneCh:
		return &connError{err: ErrClosed, notRun: true}
	default:
	}
	t.mu.Lock()
	ep := t.endpoint
	t.mu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(t.ctx, cancel)
	defer stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ep, bytes.NewReader(msg))
	if err != nil {
		return err
	}
	t.setHeaders(req)
	req.Header.Set("Content-Type", "application/json")
	// Claude Code 2.1.358 (live, a localhost SSE server): the POST of a
	// message accepts what a streamable HTTP one does.
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := doWithin(t.client, req, cancel, t.forms)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return unauthorized(resp, t.url)
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("HTTP %d from server: %s", resp.StatusCode, strings.TrimSpace(string(snippet)))
	}
	// Replies come on the stream; a server that also answers in the
	// POST body is honoured.
	mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if mt == "application/json" {
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxMessageBytes+1))
		if err == nil && len(body) <= maxMessageBytes && len(bytes.TrimSpace(body)) > 0 {
			t.handle(body)
		}
	}
	return nil
}

func (t *sseTransport) setProtocolVersion(string) {}

func (t *sseTransport) close() error {
	t.fail(nil)
	return nil
}

func (t *sseTransport) done() <-chan struct{} { return t.doneCh }

func (t *sseTransport) err() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.endErr
}
