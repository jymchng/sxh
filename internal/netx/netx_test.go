package netx

import (
	"bufio"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func env(m map[string]string) Lookup {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func mustURL(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// NET-03: NO_PROXY matching (Claude Code's s7d/i7d semantics plus
// CIDR blocks).
func TestBypassTable(t *testing.T) {
	cases := []struct {
		noProxy, url string
		want         bool
	}{
		{"", "https://api.example.com", false},
		{"*", "https://api.example.com", true},
		{" * ", "http://x", true},
		{"example.com", "https://example.com/v1", true},
		{"example.com", "https://api.example.com", false}, // exact only
		{".example.com", "https://api.example.com", true},
		{".example.com", "https://example.com", true},
		{"*.example.com", "https://a.b.example.com", true},
		{"*.example.com", "https://notexample.com", false},
		{"localhost 192.168.1.1 example.com .example.com", "http://192.168.1.1:8080", true},
		{"localhost,192.168.1.1", "http://localhost:4000/v1", true},
		{"EXAMPLE.com", "https://example.COM", true},
		{"example.com.", "https://example.com.", true},
		{"example.com:8443", "https://example.com:8443", true},
		{"example.com:8443", "https://example.com", false},
		{"example.com:443", "https://example.com", true}, // default port
		{"example.com:80", "http://example.com", true},
		{"10.0.0.0/8", "http://10.1.2.3:4000", true},
		{"10.0.0.0/8", "http://11.1.2.3", false},
		{"10.0.0.0/8", "http://ten.example", false},
		{"fd00::/8", "http://[fd12::1]:80", true},
		{"::1", "http://[::1]:4000", true},
		{"[::1]:4000", "http://[::1]:4000", true},
		{"[::1]:4000", "http://[::1]:4001", false},
		{"127.0.0.1", "http://127.0.0.1:4000", true},
		{"127.0.0.1", "http://localhost:4000", false},
		{"a.com,,b.com", "https://b.com", true},
		{"a.com\tb.com", "https://b.com", true},
		{"other.com,*", "https://b.com", true},
	}
	for _, c := range cases {
		if got := Bypass(c.noProxy, mustURL(t, c.url)); got != c.want {
			t.Errorf("Bypass(%q, %s) = %v, want %v", c.noProxy, c.url, got, c.want)
		}
	}
}

// NET-01: proxy variable order and NO_PROXY merging.
func TestFromEnvProxyPrecedence(t *testing.T) {
	cases := []struct {
		env  map[string]string
		cfg  Config
		want string
		src  string
	}{
		{map[string]string{"HTTPS_PROXY": "http://upper:1", "https_proxy": "http://lower:1"}, Config{}, "http://lower:1", "https_proxy"},
		{map[string]string{"HTTP_PROXY": "http://h:1", "HTTPS_PROXY": "http://s:1"}, Config{}, "http://s:1", "HTTPS_PROXY"},
		{map[string]string{"HTTP_PROXY": "http://h:1"}, Config{}, "http://h:1", "HTTP_PROXY"},
		{map[string]string{"http_proxy": "http://hl:1", "HTTP_PROXY": "http://h:1"}, Config{}, "http://hl:1", "http_proxy"},
		{map[string]string{}, Config{Proxy: "http://cfg:3128"}, "http://cfg:3128", "network.proxy"},
		{map[string]string{"HTTPS_PROXY": "http://env:1"}, Config{Proxy: "http://cfg:3128"}, "http://env:1", "HTTPS_PROXY"},
		{map[string]string{"ALL_PROXY": "http://all:1"}, Config{}, "", ""},
		{map[string]string{"HTTPS_PROXY": "proxy.corp:8080"}, Config{}, "http://proxy.corp:8080", "HTTPS_PROXY"},
		{map[string]string{"HTTPS_PROXY": "https://u:p@secure:443"}, Config{}, "https://u:p@secure:443", "HTTPS_PROXY"},
	}
	for i, c := range cases {
		s, err := FromEnv(env(c.env), c.cfg)
		if err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		got := ""
		if s.Proxy != nil {
			got = s.Proxy.String()
		}
		if got != c.want || s.ProxySource != c.src {
			t.Errorf("case %d: proxy %q from %q, want %q from %q", i, got, s.ProxySource, c.want, c.src)
		}
	}
	s, _ := FromEnv(env(map[string]string{"no_proxy": "a.com", "NO_PROXY": "b.com"}), Config{})
	if s.NoProxy != "a.com,b.com" {
		t.Errorf("merged NO_PROXY = %q", s.NoProxy)
	}
	s, _ = FromEnv(env(map[string]string{"no_proxy": "a.com", "NO_PROXY": "*"}), Config{})
	if s.NoProxy != "*" {
		t.Errorf("NO_PROXY * = %q", s.NoProxy)
	}
	s, _ = FromEnv(env(nil), Config{NoProxy: "cfg.local"})
	if s.NoProxy != "cfg.local" {
		t.Errorf("config no_proxy = %q", s.NoProxy)
	}
	s, _ = FromEnv(env(map[string]string{"HTTPS_PROXY": "proxy:1"}), Config{})
	if len(s.Warnings) == 0 {
		t.Error("a proxy without scheme should warn")
	}
}

// NET-04, fact 01:36: a SOCKS proxy is refused per request with Claude
// Code's text (nothing fails at start; NO_PROXY hosts still go direct);
// other schemes are an error naming the variable.
func TestFromEnvRejectsSOCKS(t *testing.T) {
	for _, v := range []string{"socks5://127.0.0.1:1080", "socks5h://h:1", "socks4://h:1", "SOCKS://h:1"} {
		s, err := FromEnv(env(map[string]string{"HTTPS_PROXY": v, "NO_PROXY": "direct.example"}), Config{})
		if err != nil || !s.ProxyRefused || s.Proxy != nil || s.ProxySource != "HTTPS_PROXY" || len(s.Warnings) != 1 {
			t.Fatalf("%s: %+v, %v", v, s, err)
		}
		if _, err := s.proxyFunc(mustURL(t, "https://api.example/v1")); err != ErrProxyNotHTTP {
			t.Errorf("%s: err = %v", v, err)
		}
		if u, err := s.proxyFunc(mustURL(t, "https://direct.example/v1")); u != nil || err != nil {
			t.Errorf("%s: a NO_PROXY host: %v, %v", v, u, err)
		}
		req, _ := http.NewRequest(http.MethodGet, "http://api.example/", nil)
		_, err = New(s).Client(time.Second).Do(req)
		if err == nil || !strings.Contains(err.Error(), "The proxy setting (HTTPS_PROXY or ALL_PROXY) is not an http or https URL, so this request was not sent.") {
			t.Errorf("%s: request error = %v", v, err)
		}
	}
	if ErrProxyNotHTTP.Error() != "The proxy setting (HTTPS_PROXY or ALL_PROXY) is not an http or https URL, so this request was not sent." {
		t.Error("the refusal is not Claude Code's text")
	}
	if _, err := FromEnv(env(map[string]string{"HTTPS_PROXY": "ftp://h:21"}), Config{}); err == nil || !strings.Contains(err.Error(), "HTTPS_PROXY") {
		t.Errorf("ftp: err = %v", err)
	}
	// The daemon's own network.proxy is still checked at start.
	if _, err := FromEnv(env(nil), Config{Proxy: "socks5://h:1"}); err == nil {
		t.Error("network.proxy socks5 accepted")
	}
	_, err := FromEnv(env(map[string]string{"HTTPS_PROXY": "http://u:secret@:8080"}), Config{})
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("hostless proxy: err = %v (must not leak the password)", err)
	}
}

// Fact 01:35: CLAUDE_CODE_DISABLE_PROXY_SCHEME_REPAIR leaves a
// host:port proxy unrepaired, so it is no http or https URL.
func TestProxySchemeRepairOptOut(t *testing.T) {
	s, err := FromEnv(env(map[string]string{"HTTPS_PROXY": "proxy.corp:8080"}), Config{})
	if err != nil || s.Proxy == nil || s.Proxy.String() != "http://proxy.corp:8080" || s.ProxyRefused {
		t.Fatalf("repair: %+v, %v", s, err)
	}
	for _, name := range []string{"CLAUDE_CODE_DISABLE_PROXY_SCHEME_REPAIR", "SXH_DISABLE_PROXY_SCHEME_REPAIR"} {
		s, err = FromEnv(env(map[string]string{"HTTPS_PROXY": "proxy.corp:8080", name: "1"}), Config{})
		if err != nil || s.Proxy != nil || !s.ProxyRefused {
			t.Fatalf("%s: %+v, %v", name, s, err)
		}
	}
	s, err = FromEnv(env(map[string]string{"HTTPS_PROXY": "http://proxy.corp:8080", "CLAUDE_CODE_DISABLE_PROXY_SCHEME_REPAIR": "1"}), Config{})
	if err != nil || s.Proxy == nil || s.ProxyRefused {
		t.Fatalf("a full URL with the opt-out: %+v, %v", s, err)
	}
}

func TestWebSocketLoopbackNeverProxied(t *testing.T) {
	s, _ := FromEnv(env(map[string]string{"HTTPS_PROXY": "http://p:1"}), Config{})
	if s.ProxyFor(mustURL(t, "ws://127.0.0.1:9/x")) != nil || s.ProxyFor(mustURL(t, "wss://localhost/x")) != nil {
		t.Error("loopback websocket went to the proxy")
	}
	if s.ProxyFor(mustURL(t, "http://127.0.0.1:4000/v1")) == nil {
		t.Error("loopback HTTP should be proxied unless NO_PROXY names it (Claude Code behaviour)")
	}
	if s.ProxyFor(mustURL(t, "wss://remote.example/x")) == nil {
		t.Error("remote websocket should be proxied")
	}
}

// forwardProxy is a minimal HTTP proxy recording what it served.
type forwardProxy struct {
	mu       sync.Mutex
	requests []string
	auth     []string
}

func (p *forwardProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	p.requests = append(p.requests, r.Method+" "+r.Host)
	p.auth = append(p.auth, r.Header.Get("Proxy-Authorization"))
	p.mu.Unlock()
	if r.Method == http.MethodConnect {
		up, err := net.Dial("tcp", r.Host)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		down, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		_, _ = down.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n"))
		go func() { _, _ = io.Copy(up, down); _ = up.Close() }()
		go func() { _, _ = io.Copy(down, up); _ = down.Close() }()
		return
	}
	out := r.Clone(r.Context())
	out.RequestURI = ""
	out.Header.Del("Proxy-Authorization")
	resp, err := http.DefaultTransport.RoundTrip(out)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for k, vs := range resp.Header {
		w.Header()[k] = vs
	}
	w.Header().Set("X-Via-Test-Proxy", "1")
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func (p *forwardProxy) seen() ([]string, []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.requests...), append([]string(nil), p.auth...)
}

// NET-02: requests go through the proxy with Basic auth from the
// URL; NO_PROXY sends them direct.
func TestTransportUsesProxyAndNoProxy(t *testing.T) {
	var ua atomic.Value
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ua.Store(r.Header.Get("User-Agent"))
		_, _ = io.WriteString(w, "origin")
	}))
	defer origin.Close()
	fp := &forwardProxy{}
	proxy := httptest.NewServer(fp)
	defer proxy.Close()
	pu := mustURL(t, proxy.URL)
	pu.User = url.UserPassword("alice", "s3cret")

	s, err := FromEnv(env(map[string]string{"HTTPS_PROXY": pu.String()}), Config{})
	if err != nil {
		t.Fatal(err)
	}
	n := New(s)
	resp, err := n.Client(5 * time.Second).Get(origin.URL + "/x")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.Header.Get("X-Via-Test-Proxy") != "1" {
		t.Fatal("request did not go through the proxy")
	}
	reqs, auth := fp.seen()
	if len(reqs) != 1 || !strings.HasPrefix(auth[0], "Basic ") {
		t.Fatalf("proxy saw %v auth %v", reqs, auth)
	}
	if got, _ := ua.Load().(string); !strings.HasPrefix(got, "sxh/") || !strings.Contains(got, "(external, daemon)") {
		t.Errorf("User-Agent = %q", got)
	}

	host := mustURL(t, origin.URL).Hostname()
	s2, _ := FromEnv(env(map[string]string{"HTTPS_PROXY": pu.String(), "NO_PROXY": host}), Config{})
	resp, err = New(s2).Client(5 * time.Second).Get(origin.URL + "/y")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.Header.Get("X-Via-Test-Proxy") != "" {
		t.Fatal("NO_PROXY host went through the proxy")
	}
	if reqs, _ := fp.seen(); len(reqs) != 1 {
		t.Fatalf("proxy saw %v after the bypassed request", reqs)
	}
}

// NET-02: HTTPS origins are tunnelled with CONNECT.
func TestTransportTunnelsHTTPS(t *testing.T) {
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "secure")
	}))
	defer origin.Close()
	fp := &forwardProxy{}
	proxy := httptest.NewServer(fp)
	defer proxy.Close()
	caFile := writePEM(t, "origin-ca.pem", "CERTIFICATE", origin.Certificate().Raw)
	s, err := FromEnv(env(map[string]string{"HTTPS_PROXY": proxy.URL, "NODE_EXTRA_CA_CERTS": caFile}), Config{})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := New(s).Client(5 * time.Second).Get(origin.URL)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	reqs, _ := fp.seen()
	if string(b) != "secure" || len(reqs) != 1 || !strings.HasPrefix(reqs[0], "CONNECT ") {
		t.Fatalf("body %q, proxy saw %v", b, reqs)
	}
}

func TestDialVia(t *testing.T) {
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		c, err := echo.Accept()
		if err != nil {
			return
		}
		_, _ = io.Copy(c, c)
		c.Close()
	}()
	fp := &forwardProxy{}
	proxy := httptest.NewServer(fp)
	defer proxy.Close()
	u := mustURL(t, proxy.URL)
	u.User = url.UserPassword("bob", "pw")
	n := New(Settings{})
	c, err := n.DialVia(context.Background(), u, echo.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, _ = c.Write([]byte("ping\n"))
	line, err := bufio.NewReader(c).ReadString('\n')
	if err != nil || line != "ping\n" {
		t.Fatalf("echo = %q, %v", line, err)
	}
	if _, auth := fp.seen(); len(auth) != 1 || auth[0] == "" {
		t.Fatalf("proxy auth %v", auth)
	}
}

// --- TLS fixtures ---

type pki struct {
	caCert  *x509.Certificate
	caKey   *ecdsa.PrivateKey
	caPEM   []byte
	serial  int64
	tempDir string
}

func newPKI(t *testing.T) *pki {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "sxh test CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := x509.ParseCertificate(der)
	return &pki{caCert: c, caKey: key, caPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), serial: 1, tempDir: t.TempDir()}
}

func (p *pki) issue(t *testing.T, cn string, client bool) (certPEM []byte, key *ecdsa.PrivateKey) {
	t.Helper()
	p.serial++
	key, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(p.serial), Subject: pkix.Name{CommonName: cn},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature,
	}
	if client {
		tpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	} else {
		tpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
		tpl.IPAddresses = []net.IP{net.ParseIP("127.0.0.1")}
		tpl.DNSNames = []string{"localhost"}
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, p.caCert, &key.PublicKey, p.caKey)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), key
}

func keyPEM(t *testing.T, k *ecdsa.PrivateKey) []byte {
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
}

func writePEM(t *testing.T, name, typ string, der []byte) string {
	t.Helper()
	return writeFile(t, name, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}))
}

func writeFile(t *testing.T, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// tlsServer serves "ok" over TLS with a certificate of p; requireClient
// demands a client certificate signed by p.
func tlsServer(t *testing.T, p *pki, requireClient bool) *httptest.Server {
	t.Helper()
	certPEM, key := p.issue(t, "localhost", false)
	pair, err := tls.X509KeyPair(certPEM, keyPEM(t, key))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cn := ""
		if r.TLS != nil && len(r.TLS.PeerCertificates) > 0 {
			cn = r.TLS.PeerCertificates[0].Subject.CommonName
		}
		_, _ = io.WriteString(w, "ok "+cn)
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{pair}}
	if requireClient {
		pool := x509.NewCertPool()
		pool.AddCert(p.caCert)
		srv.TLS.ClientCAs, srv.TLS.ClientAuth = pool, tls.RequireAndVerifyClientCert
	}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

func get(t *testing.T, n *Network, u string) (string, error) {
	t.Helper()
	c := n.Client(5 * time.Second)
	resp, err := c.Get(u)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	n.HTTPTransport().CloseIdleConnections()
	return string(b), nil
}

// NET-05: an extra CA file makes a private CA trusted; without it
// the handshake fails as a certificate error.
func TestExtraCACerts(t *testing.T) {
	p := newPKI(t)
	srv := tlsServer(t, p, false)
	if _, err := get(t, New(Settings{}), srv.URL); err == nil || !IsCertificateError(err) {
		t.Fatalf("without the CA: err = %v (want a certificate error)", err)
	}
	// The file may hold junk besides the certificate: the readable
	// certificates are used and a warning names the problem.
	data := append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("garbage")}), p.caPEM...)
	ca := writeFile(t, "ca.pem", data)
	for _, name := range []string{"NODE_EXTRA_CA_CERTS", "SXH_EXTRA_CA_CERTS"} {
		s, err := FromEnv(env(map[string]string{name: ca}), Config{})
		if err != nil {
			t.Fatal(err)
		}
		n := New(s)
		body, err := get(t, n, srv.URL)
		if err != nil || !strings.HasPrefix(body, "ok") {
			t.Fatalf("%s: %q %v", name, body, err)
		}
		if w := strings.Join(n.Warnings(), "\n"); !strings.Contains(w, "only the 1 certificates") {
			t.Errorf("%s: warnings %q", name, w)
		}
	}
	// A file without any certificate is ignored with a warning.
	n := New(Settings{ExtraCACerts: writeFile(t, "empty.pem", []byte("nothing")), ExtraCASource: "NODE_EXTRA_CA_CERTS"})
	if w := strings.Join(n.Warnings(), "\n"); !strings.Contains(w, "ignored all of") {
		t.Errorf("warnings %q", w)
	}
	// NODE_TLS_REJECT_UNAUTHORIZED=0 skips verification.
	s, _ := FromEnv(env(map[string]string{"NODE_TLS_REJECT_UNAUTHORIZED": "0"}), Config{})
	if body, err := get(t, New(s), srv.URL); err != nil || !strings.HasPrefix(body, "ok") {
		t.Fatalf("insecure: %q %v", body, err)
	}
	if len(s.Warnings) == 0 {
		t.Error("NODE_TLS_REJECT_UNAUTHORIZED=0 must warn")
	}
}

// NET-06: mutual TLS with CLAUDE_CODE_CLIENT_CERT/KEY, plain,
// PKCS#8-encrypted and legacy-encrypted keys, and rotation.
func TestMutualTLS(t *testing.T) {
	p := newPKI(t)
	srv := tlsServer(t, p, true)
	ca := writeFile(t, "ca.pem", p.caPEM)

	// Without a client certificate the server refuses the handshake.
	s, _ := FromEnv(env(map[string]string{"NODE_EXTRA_CA_CERTS": ca}), Config{})
	if _, err := get(t, New(s), srv.URL); err == nil {
		t.Fatal("handshake without a client certificate succeeded")
	}

	certPEM, key := p.issue(t, "client-one", true)
	certFile := writeFile(t, "client.pem", certPEM)
	keyFile := writeFile(t, "client.key", keyPEM(t, key))
	s, _ = FromEnv(env(map[string]string{"NODE_EXTRA_CA_CERTS": ca, "CLAUDE_CODE_CLIENT_CERT": certFile, "CLAUDE_CODE_CLIENT_KEY": keyFile}), Config{})
	n := New(s)
	if body, err := get(t, n, srv.URL); err != nil || body != "ok client-one" {
		t.Fatalf("mTLS: %q %v", body, err)
	}

	// Rotation: new files at the same paths are used by the next
	// connection.
	cert2, key2 := p.issue(t, "client-two", true)
	time.Sleep(20 * time.Millisecond)
	if err := os.WriteFile(certFile, cert2, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, keyPEM(t, key2), 0o600); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(certFile, future, future)
	_ = os.Chtimes(keyFile, future, future)
	if body, err := get(t, n, srv.URL); err != nil || body != "ok client-two" {
		t.Fatalf("after rotation: %q %v", body, err)
	}
	// A half-written rotation (key of another pair) keeps the last good
	// pair.
	_, key3 := p.issue(t, "client-three", true)
	_ = os.WriteFile(keyFile, keyPEM(t, key3), 0o600)
	later := future.Add(2 * time.Second)
	_ = os.Chtimes(keyFile, later, later)
	if body, err := get(t, n, srv.URL); err != nil || body != "ok client-two" {
		t.Fatalf("mismatched rotation: %q %v", body, err)
	}

	// CLAUDE_CODE_DISABLE_MTLS_RELOAD_ON_STALE_CONNECTION (Claude Code
	// 2.1.337 `YWo`: no re-read of the files with it set): the pair read
	// first stays, whatever the files become.
	for _, name := range []string{"CLAUDE_CODE_DISABLE_MTLS_RELOAD_ON_STALE_CONNECTION", "SXH_DISABLE_MTLS_RELOAD_ON_STALE_CONNECTION"} {
		certA, keyA := p.issue(t, "client-kept", true)
		cf, kf := writeFile(t, "kept.pem", certA), writeFile(t, "kept.key", keyPEM(t, keyA))
		s, _ = FromEnv(env(map[string]string{"NODE_EXTRA_CA_CERTS": ca, "CLAUDE_CODE_CLIENT_CERT": cf, "CLAUDE_CODE_CLIENT_KEY": kf, name: "1"}), Config{})
		if !s.ClientCertNoReload {
			t.Fatalf("%s is not read", name)
		}
		kept := New(s)
		if body, err := get(t, kept, srv.URL); err != nil || body != "ok client-kept" {
			t.Fatalf("%s: %q %v", name, body, err)
		}
		certB, keyB := p.issue(t, "client-new", true)
		_ = os.WriteFile(cf, certB, 0o600)
		_ = os.WriteFile(kf, keyPEM(t, keyB), 0o600)
		at := time.Now().Add(3 * time.Second)
		_ = os.Chtimes(cf, at, at)
		_ = os.Chtimes(kf, at, at)
		if body, err := get(t, kept, srv.URL); err != nil || body != "ok client-kept" {
			t.Fatalf("%s, after the files changed: %q %v", name, body, err)
		}
	}
	if s, _ := FromEnv(env(map[string]string{"CLAUDE_CODE_DISABLE_MTLS_RELOAD_ON_STALE_CONNECTION": "0"}), Config{}); s.ClientCertNoReload {
		t.Fatal("0 turned the re-read off")
	}

	// Encrypted PKCS#8 key with the passphrase variable.
	cert4, key4 := p.issue(t, "client-enc", true)
	der, _ := x509.MarshalPKCS8PrivateKey(key4)
	enc := encryptPKCS8(t, der, "pass phrase")
	encFile := writePEM(t, "enc.key", "ENCRYPTED PRIVATE KEY", enc)
	certFile4 := writeFile(t, "enc.pem", cert4)
	for _, names := range [][3]string{
		{"CLAUDE_CODE_CLIENT_CERT", "CLAUDE_CODE_CLIENT_KEY", "CLAUDE_CODE_CLIENT_KEY_PASSPHRASE"},
		{"SXH_CLIENT_CERT", "SXH_CLIENT_KEY", "SXH_CLIENT_KEY_PASSPHRASE"},
	} {
		s, _ = FromEnv(env(map[string]string{"NODE_EXTRA_CA_CERTS": ca, names[0]: certFile4, names[1]: encFile, names[2]: "pass phrase"}), Config{})
		if body, err := get(t, New(s), srv.URL); err != nil || body != "ok client-enc" {
			t.Fatalf("%v: encrypted key: %q %v", names, body, err)
		}
	}
	// Wrong passphrase: a warning, and the handshake fails.
	s, _ = FromEnv(env(map[string]string{"NODE_EXTRA_CA_CERTS": ca, "CLAUDE_CODE_CLIENT_CERT": certFile4, "CLAUDE_CODE_CLIENT_KEY": encFile, "CLAUDE_CODE_CLIENT_KEY_PASSPHRASE": "wrong"}), Config{})
	n = New(s)
	if w := strings.Join(n.Warnings(), "\n"); !strings.Contains(w, "mTLS") {
		t.Errorf("wrong passphrase warnings %q", w)
	}
	if _, err := get(t, n, srv.URL); err == nil {
		t.Error("wrong passphrase: handshake succeeded")
	}

	// Legacy OpenSSL-encrypted EC key.
	cert5, key5 := p.issue(t, "client-legacy", true)
	ecDER, _ := x509.MarshalECPrivateKey(key5)
	//nolint:staticcheck // the legacy format is what is being tested.
	blk, err := x509.EncryptPEMBlock(rand.Reader, "EC PRIVATE KEY", ecDER, []byte("legacy"), x509.PEMCipherAES256)
	if err != nil {
		t.Fatal(err)
	}
	legacyFile := writeFile(t, "legacy.key", pem.EncodeToMemory(blk))
	s, _ = FromEnv(env(map[string]string{"NODE_EXTRA_CA_CERTS": ca, "CLAUDE_CODE_CLIENT_CERT": writeFile(t, "legacy.pem", cert5), "CLAUDE_CODE_CLIENT_KEY": legacyFile, "CLAUDE_CODE_CLIENT_KEY_PASSPHRASE": "legacy"}), Config{})
	if body, err := get(t, New(s), srv.URL); err != nil || body != "ok client-legacy" {
		t.Fatalf("legacy key: %q %v", body, err)
	}

	// Only one of the two files: a warning, no certificate.
	s, _ = FromEnv(env(map[string]string{"CLAUDE_CODE_CLIENT_CERT": certFile}), Config{})
	if len(s.Warnings) == 0 {
		t.Error("certificate without key must warn")
	}
}

// encryptPKCS8 is the inverse of decryptPKCS8 (PBES2, PBKDF2-SHA256,
// AES-256-CBC), as `openssl pkcs8 -topk8 -v2 aes256` writes it.
func encryptPKCS8(t *testing.T, der []byte, pass string) []byte {
	t.Helper()
	salt, iv := make([]byte, 16), make([]byte, 16)
	_, _ = rand.Read(salt)
	_, _ = rand.Read(iv)
	key, err := pbkdf2.Key(sha256.New, pass, salt, 2048, 32)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := aes.NewCipher(key)
	pad := 16 - len(der)%16
	plain := append(append([]byte{}, der...), make([]byte, pad)...)
	for i := len(der); i < len(plain); i++ {
		plain[i] = byte(pad)
	}
	out := make([]byte, len(plain))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(out, plain)
	kdfParams, _ := asn1.Marshal(pbkdf2Params{Salt: salt, Iterations: 2048, PRF: pkix.AlgorithmIdentifier{Algorithm: oidHMACSHA256, Parameters: asn1.NullRawValue}})
	ivDER, _ := asn1.Marshal(iv)
	params, _ := asn1.Marshal(pbes2Params{
		KDF:    pkix.AlgorithmIdentifier{Algorithm: oidPBKDF2, Parameters: asn1.RawValue{FullBytes: kdfParams}},
		Scheme: pkix.AlgorithmIdentifier{Algorithm: oidAES256CBC, Parameters: asn1.RawValue{FullBytes: ivDER}},
	})
	info, err := asn1.Marshal(encryptedPrivateKeyInfo{
		Algorithm: pkix.AlgorithmIdentifier{Algorithm: oidPBES2, Parameters: asn1.RawValue{FullBytes: params}},
		Data:      out,
	})
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func TestDisableResponseCompression(t *testing.T) {
	var ae atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ae.Store(r.Header.Get("Accept-Encoding"))
	}))
	defer srv.Close()
	s, _ := FromEnv(env(map[string]string{"CLAUDE_CODE_DISABLE_RESPONSE_COMPRESSION": "1"}), Config{})
	if _, err := get(t, New(s), srv.URL); err != nil {
		t.Fatal(err)
	}
	if v, _ := ae.Load().(string); v != "" {
		t.Errorf("Accept-Encoding = %q with compression disabled", v)
	}
	if _, err := get(t, New(Settings{}), srv.URL); err != nil {
		t.Fatal(err)
	}
	if v, _ := ae.Load().(string); v != "gzip" {
		t.Errorf("Accept-Encoding = %q by default", v)
	}
}

func TestMillisAndDuration(t *testing.T) {
	l := env(map[string]string{"A": "1500", "B": "90s", "C": "bad", "D": "-1"})
	if d, ok := Millis(l, "A"); !ok || d != 1500*time.Millisecond {
		t.Errorf("Millis A = %v %v", d, ok)
	}
	if d, ok := Duration(l, "B"); !ok || d != 90*time.Second {
		t.Errorf("Duration B = %v %v", d, ok)
	}
	if d, ok := Duration(l, "A"); !ok || d != 1500*time.Millisecond {
		t.Errorf("Duration A = %v %v", d, ok)
	}
	for _, k := range []string{"C", "D", "missing"} {
		if _, ok := Duration(l, k); ok {
			t.Errorf("Duration %s accepted", k)
		}
	}
}
