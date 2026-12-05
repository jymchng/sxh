package sandbox

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// corpProxy is a stand-in corporate proxy that records what it served.
type corpProxy struct {
	mu   sync.Mutex
	seen []string
}

func (c *corpProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	c.seen = append(c.seen, r.Method+" "+r.Host)
	c.mu.Unlock()
	if r.Method == http.MethodConnect {
		up, err := net.Dial("tcp", r.Host)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		down, _, _ := w.(http.Hijacker).Hijack()
		_, _ = down.Write([]byte("HTTP/1.1 200 OK\r\n\r\n"))
		go func() { _, _ = io.Copy(up, down); up.Close() }()
		go func() { _, _ = io.Copy(down, up); down.Close() }()
		return
	}
	out := r.Clone(r.Context())
	out.RequestURI = ""
	resp, err := http.DefaultTransport.RoundTrip(out)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	w.Header().Set("X-Corp", "1")
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func (c *corpProxy) requests() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.seen...)
}

func echoServer(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(c, c); c.Close() }()
		}
	}()
	return ln.Addr().String()
}

// NET-SBX-01: with a corporate proxy configured, allowed sandbox traffic
// is tunnelled through it (CONNECT and plain HTTP), refused traffic never
// reaches it.
func TestProxyChainsThroughUpstream(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "origin")
	}))
	defer origin.Close()
	corp := &corpProxy{}
	corpSrv := httptest.NewServer(corp)
	defer corpSrv.Close()
	corpURL, _ := url.Parse(corpSrv.URL)

	p := NewProxy(func() ([]string, []string) { return []string{"127.0.0.1"}, nil })
	p.SetUpstream(func(*url.URL) *url.URL { return corpURL })
	defer p.Close()
	port, err := p.ListenTCP()
	if err != nil {
		t.Fatal(err)
	}
	c := proxyClient("127.0.0.1:" + strconv.Itoa(port))
	resp, err := c.Get(origin.URL + "/x")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(b) != "origin" || resp.Header.Get("X-Corp") != "1" {
		t.Fatalf("plain HTTP via upstream: %q, headers %v", b, resp.Header)
	}

	// CONNECT goes through the corporate proxy as CONNECT too.
	echo := echoServer(t)
	conn, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, _ = io.WriteString(conn, "CONNECT "+echo+" HTTP/1.1\r\nHost: "+echo+"\r\n\r\n")
	br := bufio.NewReader(conn)
	r, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil || r.StatusCode != 200 {
		t.Fatalf("CONNECT: %v %v", r, err)
	}
	_, _ = io.WriteString(conn, "hi\n")
	if line, _ := br.ReadString('\n'); line != "hi\n" {
		t.Fatalf("echo through tunnel = %q", line)
	}
	seen := corp.requests()
	if len(seen) != 2 || !strings.HasPrefix(seen[0], "GET ") || seen[1] != "CONNECT "+echo {
		t.Fatalf("corporate proxy saw %v", seen)
	}

	// A host outside the allow list is refused before the upstream.
	resp, err = c.Get("http://blocked.example/")
	if err == nil {
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("blocked host: %d", resp.StatusCode)
		}
	}
	if len(corp.requests()) != 2 {
		t.Fatalf("a refused request reached the corporate proxy: %v", corp.requests())
	}
}

func socksConnect(t *testing.T, proxy, host string, port int) (net.Conn, byte) {
	t.Helper()
	c, err := net.Dial("tcp", proxy)
	if err != nil {
		t.Fatal(err)
	}
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	_, _ = c.Write([]byte{0x05, 0x01, 0x00})
	var m [2]byte
	if _, err := io.ReadFull(c, m[:]); err != nil || m != [2]byte{5, 0} {
		t.Fatalf("method reply %v %v", m, err)
	}
	req := []byte{0x05, 0x01, 0x00, 0x03, byte(len(host))}
	req = append(req, host...)
	req = binary.BigEndian.AppendUint16(req, uint16(port))
	_, _ = c.Write(req)
	var rep [10]byte
	if _, err := io.ReadFull(c, rep[:]); err != nil {
		t.Fatalf("reply: %v", err)
	}
	return c, rep[1]
}

// NET-SBX-02: SOCKS5 on the proxy's listener, filtered by the same lists.
func TestProxySOCKS5(t *testing.T) {
	echo := echoServer(t)
	host, portStr, _ := net.SplitHostPort(echo)
	port, _ := strconv.Atoi(portStr)
	p := NewProxy(func() ([]string, []string) { return []string{"127.0.0.1"}, []string{"denied.example"} })
	p.SetUpstream(func(*url.URL) *url.URL { return nil })
	defer p.Close()
	pp, err := p.ListenTCP()
	if err != nil {
		t.Fatal(err)
	}
	addr := "127.0.0.1:" + strconv.Itoa(pp)
	c, code := socksConnect(t, addr, host, port)
	defer c.Close()
	if code != socksSucceeded {
		t.Fatalf("allowed SOCKS connect: code %d", code)
	}
	_, _ = c.Write([]byte("socks\n"))
	if line, _ := bufio.NewReader(c).ReadString('\n'); line != "socks\n" {
		t.Fatalf("echo = %q", line)
	}
	c2, code := socksConnect(t, addr, "denied.example", 443)
	c2.Close()
	if code != socksNotAllowed {
		t.Fatalf("denied SOCKS connect: code %d", code)
	}
	c3, code := socksConnect(t, addr, "other.example", 443)
	c3.Close()
	if code != socksNotAllowed {
		t.Fatalf("unlisted SOCKS connect: code %d", code)
	}
	if b := p.BlockedSince(time.Time{}); len(b) != 2 {
		t.Fatalf("blocked = %v", b)
	}
	// HTTP still works on the same port.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") }))
	defer srv.Close()
	resp, err := proxyClient(addr).Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("HTTP on the SOCKS port: %d", resp.StatusCode)
	}
}

// NET-SBX-03: the environment of sandboxed commands (Claude Code's
// sandbox runtime variables).
func TestProxyEnv(t *testing.T) {
	env := map[string]string{}
	for _, kv := range ProxyEnv("127.0.0.1:3128") {
		k, v, _ := strings.Cut(kv, "=")
		env[k] = v
	}
	want := map[string]string{
		"SANDBOX_RUNTIME": "1",
		"HTTP_PROXY":      "http://127.0.0.1:3128", "https_proxy": "http://127.0.0.1:3128",
		"ALL_PROXY": "http://127.0.0.1:3128", "grpc_proxy": "http://127.0.0.1:3128",
		"FTP_PROXY": "socks5h://127.0.0.1:3128", "RSYNC_PROXY": "127.0.0.1:3128",
		"DOCKER_HTTPS_PROXY": "http://127.0.0.1:3128", "CLOUDSDK_PROXY_TYPE": "http",
		"CLOUDSDK_PROXY_ADDRESS": "127.0.0.1", "CLOUDSDK_PROXY_PORT": "3128",
		"NO_PROXY": "localhost,127.0.0.1,::1,169.254.0.0/16,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16",
	}
	for k, v := range want {
		if env[k] != v {
			t.Errorf("%s = %q, want %q", k, env[k], v)
		}
	}
	if !strings.Contains(env["GIT_SSH_COMMAND"], connectArg+" 127.0.0.1:3128 %h %p") {
		t.Errorf("GIT_SSH_COMMAND = %q", env["GIT_SSH_COMMAND"])
	}
}

// NET-SBX-04: the ssh ProxyCommand helper tunnels stdin/stdout through
// CONNECT and reports a refusal.
func TestRunConnect(t *testing.T) {
	echo := echoServer(t)
	h, pt, _ := net.SplitHostPort(echo)
	p := NewProxy(func() ([]string, []string) { return []string{"127.0.0.1"}, nil })
	p.SetUpstream(func(*url.URL) *url.URL { return nil })
	defer p.Close()
	pp, err := p.ListenTCP()
	if err != nil {
		t.Fatal(err)
	}
	addr := "127.0.0.1:" + strconv.Itoa(pp)
	var out bytes.Buffer
	if code := runConnect(addr, h, pt, strings.NewReader("ssh-hello\n"), &out); code != 0 || out.String() != "ssh-hello\n" {
		t.Fatalf("runConnect = %d, %q", code, out.String())
	}
	out.Reset()
	if code := runConnect(addr, "nope.example", "22", strings.NewReader(""), &out); code == 0 {
		t.Fatal("refused tunnel returned 0")
	}
}
