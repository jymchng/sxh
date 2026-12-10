package nouns

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
)

// $.http: requests through the host, never a mod's own network.
func init() {
	host.RegisterNoun(host.NounFunc{N: "http", M: []host.Method{
		{Name: "fetch", Event: host.EventSame, Input: httpInput, Call: httpFetch},
		{Name: "stream", Kind: host.StreamMethod, Stream: httpStream, Wrap: streamWrap},
	}})
}

// Fetch bounds.
const (
	httpDefaultTimeout = 30 * time.Second
	httpMaxTimeout     = 10 * time.Minute
	httpMaxRedirects   = 5
)

func httpInput(c *host.Call) (host.Value, error) {
	u, ok := c.Arg(0).(string)
	if !ok {
		return nil, errors.New("takes (url, init)")
	}
	e := jsrt.NewObject("url", u)
	if init, ok := c.Arg(1).(*jsrt.Object); ok {
		e.Set("init", init)
	}
	return e, nil
}

// httpRequest is a fetch's request, read from e.
type httpRequest struct {
	url      string
	method   string
	headers  [][2]string
	body     []byte
	socket   string
	timeout  time.Duration
	manual   bool
	hasAuth  bool
	compress string
}

func readRequest(e host.Value) (*httpRequest, error) {
	r := &httpRequest{url: jsrt.StringField(e, "url"), method: "GET", timeout: httpDefaultTimeout}
	pu, err := url.Parse(r.url)
	if err != nil || (pu.Scheme != "http" && pu.Scheme != "https") || pu.Host == "" {
		return nil, fmt.Errorf("%q is no http or https URL", r.url)
	}
	init, _ := jsrt.Field(e, "init")
	if m := jsrt.StringField(init, "method"); m != "" {
		r.method = strings.ToUpper(m)
	}
	if h, ok := jsrt.Field(init, "headers"); ok {
		if o, ok := h.(*jsrt.Object); ok {
			for _, k := range o.Keys {
				v, _ := o.Values[k].(string)
				r.headers = append(r.headers, [2]string{k, v})
			}
		}
	}
	if b, ok := jsrt.Field(init, "body"); ok {
		switch x := b.(type) {
		case string:
			if utf8.RuneCountInString(x) > ByteLimit {
				return nil, fmt.Errorf("the body is over the %d-character limit", ByteLimit)
			}
			r.body = []byte(x)
		case jsrt.Undefined, nil:
		default:
			raw, err := base64.StdEncoding.DecodeString(jsrt.StringField(x, "base64"))
			if err != nil {
				return nil, errors.New("body is a text, or bytes as { base64 }")
			}
			if len(raw) > ByteLimit {
				return nil, fmt.Errorf("the body is over the %d-byte limit", ByteLimit)
			}
			r.body = raw
		}
	}
	r.socket = jsrt.StringField(init, "socketPath")
	if t, ok := jsrt.Field(init, "timeoutMs"); ok {
		if f, ok := t.(float64); ok && f > 0 {
			r.timeout = time.Duration(f) * time.Millisecond
			if r.timeout > httpMaxTimeout {
				r.timeout = httpMaxTimeout
			}
		}
	}
	r.manual = jsrt.StringField(init, "redirect") == "manual"
	_, r.hasAuth = jsrt.Field(init, "auth")
	if cv, ok := jsrt.Field(init, "compress"); ok {
		switch x := cv.(type) {
		case bool:
			if x {
				r.compress = "gzip"
			}
		case string:
			r.compress = x
		default:
			r.compress = jsrt.StringField(x, "encoding")
		}
	}
	return r, nil
}

// keptAcrossOrigins are the headers a cross-origin redirect keeps.
var keptAcrossOrigins = map[string]bool{"accept": true, "accept-language": true, "content-type": true, "user-agent": true}

func (r *httpRequest) client() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = http.ProxyFromEnvironment
	tr.DisableCompression = false
	if r.socket != "" {
		sock := r.socket
		tr.Proxy = nil
		tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sock)
		}
	}
	origin := ""
	if u, err := url.Parse(r.url); err == nil {
		origin = u.Scheme + "://" + u.Host
	}
	return &http.Client{Transport: tr, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if r.manual {
			return http.ErrUseLastResponse
		}
		if len(via) > httpMaxRedirects {
			return coded{fmt.Sprintf("ERR_TOO_MANY_REDIRECTS: more than %d redirects", httpMaxRedirects)}
		}
		if req.URL.Scheme+"://"+req.URL.Host != origin {
			for k := range req.Header {
				if !keptAcrossOrigins[strings.ToLower(k)] {
					req.Header.Del(k)
				}
			}
		}
		return nil
	}}
}

// send makes the request; the response body is left open.
func (r *httpRequest) send(ctx context.Context) (*http.Response, context.CancelFunc, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	body := r.body
	var enc string
	if len(body) > 0 && r.compress != "" {
		var buf bytes.Buffer
		switch r.compress {
		case "gzip":
			w := gzip.NewWriter(&buf)
			_, _ = w.Write(body)
			_ = w.Close()
			body, enc = buf.Bytes(), "gzip"
		case "deflate":
			w, _ := flate.NewWriter(&buf, flate.DefaultCompression)
			_, _ = w.Write(body)
			_ = w.Close()
			body, enc = buf.Bytes(), "deflate"
		}
	}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, r.method, r.url, rd)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	for _, h := range r.headers {
		req.Header.Add(h[0], h[1])
	}
	if enc != "" {
		req.Header.Set("Content-Encoding", enc)
	}
	resp, err := r.client().Do(req)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	return resp, cancel, nil
}

func headersOf(resp *http.Response) *jsrt.Object {
	o := jsrt.NewObject()
	for k, v := range resp.Header {
		o.Set(strings.ToLower(k), strings.Join(v, ", "))
	}
	return o
}

// fetchFailed words a request that did not complete:
// "$.http.fetch(<url>) failed: ECONNREFUSED: <message>".
func fetchFailed(u string, err error) error {
	code, msg := "ERR", err.Error()
	var ue *url.Error
	if errors.As(err, &ue) {
		msg = ue.Err.Error()
	}
	var c coded
	switch {
	case errors.As(err, &c):
		code, msg = c.code, ""
	case errors.Is(err, syscall.ECONNREFUSED):
		code, msg = "ECONNREFUSED", "ECONNREFUSED: Unable to connect. Is the computer able to access the url?"
	case errors.Is(err, syscall.ECONNRESET):
		code = "ECONNRESET"
	case errors.Is(err, context.DeadlineExceeded), os.IsTimeout(err):
		code, msg = "ETIMEDOUT", "The operation timed out."
	default:
		var dns *net.DNSError
		if errors.As(err, &dns) {
			code = "ENOTFOUND"
		}
	}
	if msg == "" {
		return &host.Refusal{Reason: fmt.Sprintf("$.http.fetch(%s) failed: %s", u, code)}
	}
	return &host.Refusal{Reason: fmt.Sprintf("$.http.fetch(%s) failed: %s: %s", u, code, msg)}
}

func overLimit(resp *http.Response, method string) bool {
	switch resp.StatusCode {
	case 204, 205, 304:
		return false
	}
	return method != "HEAD" && resp.ContentLength > ByteLimit
}

func httpFetch(c *host.Call) (host.Value, error) {
	r, err := readRequest(c.Input)
	if err != nil {
		return nil, err
	}
	if r.hasAuth {
		return nil, &host.Refusal{Reason: fmt.Sprintf("%s: $.http.fetch: auth names a credential of an Anthropic account; this session has none", c.Mod.Name)}
	}
	resp, cancel, err := r.send(c.Ctx)
	if err != nil {
		return nil, fetchFailed(r.url, err)
	}
	defer cancel()
	defer resp.Body.Close()
	if overLimit(resp, r.method) {
		return nil, &host.Refusal{Reason: fmt.Sprintf("$.http.fetch(%s) failed: the response is over the %d-byte limit", r.url, ByteLimit)}
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, ByteLimit+1))
	if err != nil {
		return nil, fetchFailed(r.url, err)
	}
	if len(b) > ByteLimit {
		return nil, &host.Refusal{Reason: fmt.Sprintf("$.http.fetch(%s) failed: the response is over the %d-byte limit", r.url, ByteLimit)}
	}
	return jsrt.NewObject("status", float64(resp.StatusCode), "ok", resp.StatusCode >= 200 && resp.StatusCode < 300,
		"headers", headersOf(resp), "text", toText(b)), nil
}

// httpStream is $.http.stream: heard once as http.fetch. With a hook on
// http.fetch the body comes as one piece once the hooks are done; else
// piece by piece as it arrives.
func httpStream(c *host.Call) (host.Stream, error) {
	in, err := httpInput(c)
	if err != nil {
		return nil, err
	}
	asBytes := jsrt.StringField(c.Arg(2), "as") == "bytes"
	piece := func(b []byte) host.Value {
		if asBytes {
			return jsrt.NewObject("base64", base64.StdEncoding.EncodeToString(b))
		}
		return jsrt.NewObject("text", toText(b))
	}
	h := c.Host()
	if h != nil && h.Hooked("http.fetch") {
		r, err := c.Raise(host.Event{Name: "http.fetch", Input: in, Core: func(ctx context.Context, e host.Value) (host.Value, error) {
			cc := *c
			cc.Ctx, cc.Input = ctx, e
			v, err := httpFetch(&cc)
			if err != nil {
				var rf *host.Refusal
				if errors.As(err, &rf) {
					return host.Deny(rf.Reason), nil
				}
				return nil, err
			}
			return host.Answer(v), nil
		}})
		if err != nil {
			return nil, err
		}
		if d, ok := jsrt.Field(r, "deny"); ok {
			return nil, &host.Refusal{Reason: fmt.Sprint(d)}
		}
		v, _ := jsrt.Field(r, "value")
		text := jsrt.StringField(v, "text")
		final := jsrt.Clone(v)
		if o, ok := final.(*jsrt.Object); ok {
			o.Set("text", "")
		}
		ch := make(chan host.Value, 1)
		if text != "" {
			ch <- piece([]byte(text))
		}
		close(ch)
		return &host.ChanStream{C: ch, Result: func() (host.Value, error) { return final, nil }}, nil
	}
	c.Input = in
	r, err := readRequest(in)
	if err != nil {
		return nil, err
	}
	if r.hasAuth {
		return nil, &host.Refusal{Reason: fmt.Sprintf("%s: $.http.stream: auth names a credential of an Anthropic account; this session has none", c.Mod.Name)}
	}
	ctx, stop := context.WithCancel(c.Ctx)
	resp, cancel, err := r.send(ctx)
	if err != nil {
		stop()
		return nil, fetchFailed(r.url, err)
	}
	if overLimit(resp, r.method) {
		resp.Body.Close()
		cancel()
		stop()
		return nil, &host.Refusal{Reason: fmt.Sprintf("$.http.fetch(%s) failed: the response is over the %d-byte limit", r.url, ByteLimit)}
	}
	ch := make(chan host.Value, 4)
	var readErr error
	go func() {
		defer close(ch)
		defer cancel()
		defer resp.Body.Close()
		buf := make([]byte, 32<<10)
		total := 0
		for {
			n, err := resp.Body.Read(buf)
			if n > 0 {
				total += n
				if total > ByteLimit {
					readErr = &host.Refusal{Reason: fmt.Sprintf("$.http.fetch(%s) failed: the response is over the %d-byte limit", r.url, ByteLimit)}
					return
				}
				select {
				case ch <- piece(append([]byte(nil), buf[:n]...)):
				case <-ctx.Done():
					return
				}
			}
			if err == io.EOF {
				return
			}
			if err != nil {
				readErr = fetchFailed(r.url, err)
				return
			}
		}
	}()
	final := jsrt.NewObject("status", float64(resp.StatusCode), "ok", resp.StatusCode >= 200 && resp.StatusCode < 300,
		"headers", headersOf(resp), "text", "")
	return &host.ChanStream{C: ch, Result: func() (host.Value, error) {
		if readErr != nil {
			return nil, readErr
		}
		return final, nil
	}, Stop: stop}, nil
}

// streamWrap gives a stream member its `result` promise and its abort
// `signal` (which does not cross into Go).
const streamWrap = `(call) => function stream(...args) {
  let signal;
  const last = args.length - 1;
  if (last >= 0 && args[last] && typeof args[last] === 'object' && args[last].signal) {
    const { signal: s, ...rest } = args[last];
    signal = s;
    args[last] = rest;
  }
  const it = call(...args);
  let settle, fail;
  const result = new Promise((res, rej) => { settle = res; fail = rej; });
  result.catch(() => {});
  let ended = false;
  const end = () => { if (!ended) { ended = true; it.return && it.return(); fail(new Error('the stream was cancelled')); } };
  if (signal) { if (signal.aborted) end(); else signal.addEventListener('abort', end, { once: true }); }
  return {
    result,
    next() {
      if (ended) return Promise.resolve({ value: undefined, done: true });
      return it.next().then((r) => { if (r.done) { ended = true; settle(r.value); } return r; }, (err) => { ended = true; fail(err); throw err; });
    },
    return(v) { end(); return Promise.resolve({ value: v, done: true }); },
    [Symbol.asyncIterator]() { return this; },
  };
}`
