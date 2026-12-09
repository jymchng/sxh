package stub

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// The stub doubles as an HTTPS proxy: a CONNECT request is answered,
// the TLS connection inside it is terminated with a certificate for the
// requested host signed by the stub's own certificate authority, and
// the requests inside are served (and recorded) as any other. Pointing
// a program at the stub with HTTPS_PROXY, and trusting the authority
// (NODE_EXTRA_CA_CERTS for Claude Code, SSL_CERT_FILE for sxh), shows
// what it sends to api.anthropic.com itself and to which other hosts it
// tries to connect, while nothing leaves the machine.

// CA is the stub's certificate authority.
type CA struct {
	cert  *x509.Certificate
	key   *ecdsa.PrivateKey
	PEM   []byte
	mu    sync.Mutex
	certs map[string]*tls.Certificate
}

// NewCA creates a fresh authority.
func NewCA() (*CA, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(time.Now().UnixNano()),
		Subject:               pkix.Name{CommonName: "sxh parity stub CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(7 * 24 * time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	return &CA{cert: cert, key: key, certs: map[string]*tls.Certificate{},
		PEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})}, nil
}

// WritePEM writes the authority's certificate to path.
func (c *CA) WritePEM(path string) error { return os.WriteFile(path, c.PEM, 0o600) }

func (c *CA) leaf(host string) (*tls.Certificate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if crt, ok := c.certs[host]; ok {
		return crt, nil
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: host},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(7 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	if ip := net.ParseIP(host); ip != nil {
		tmpl.IPAddresses = []net.IP{ip}
	} else {
		tmpl.DNSNames = []string{host}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, c.cert, &key.PublicKey, c.key)
	if err != nil {
		return nil, err
	}
	crt := &tls.Certificate{Certificate: [][]byte{der, c.cert.Raw}, PrivateKey: key}
	c.certs[host] = crt
	return crt, nil
}

// EnableProxy makes the server answer CONNECT requests with ca.
func (s *Server) EnableProxy(ca *CA) { s.ca = ca }

// connect handles a CONNECT request: the tunnel is recorded, then its
// TLS is terminated and the requests inside are served by s.
func (s *Server) connect(w http.ResponseWriter, r *http.Request) {
	host := r.Host
	s.recordConnect(r)
	if s.ca == nil {
		http.Error(w, "stub: not a proxy", http.StatusMethodNotAllowed)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "stub: cannot hijack", http.StatusInternalServerError)
		return
	}
	conn, brw, err := hj.Hijack()
	if err != nil {
		return
	}
	_, _ = conn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
	name, _, err := net.SplitHostPort(host)
	if err != nil {
		name = host
	}
	var raw net.Conn = conn
	if brw != nil && brw.Reader.Buffered() > 0 {
		raw = &bufConn{Conn: conn, r: brw.Reader}
	}
	tconn := tls.Server(raw, &tls.Config{
		GetCertificate: func(h *tls.ClientHelloInfo) (*tls.Certificate, error) {
			if h.ServerName != "" {
				return s.ca.leaf(h.ServerName)
			}
			return s.ca.leaf(name)
		},
		NextProtos: []string{"http/1.1"},
	})
	if err := tconn.Handshake(); err != nil {
		_ = conn.Close()
		return
	}
	inner := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host == "" {
			r.Host = name
		}
		r.URL.Scheme = "https"
		s.ServeHTTP(w, r)
	}), ReadHeaderTimeout: 10 * time.Second}
	_ = inner.Serve(&oneConnListener{conn: tconn})
}

func (s *Server) recordConnect(r *http.Request) {
	rec := Record{
		Time:    time.Now().UTC().Format(time.RFC3339Nano),
		Method:  http.MethodConnect,
		Path:    r.Host,
		Headers: map[string]string{},
		Status:  200,
	}
	for k, v := range r.Header {
		lk := strings.ToLower(k)
		val := strings.Join(v, ", ")
		if secretHeaders[lk] {
			val = "<masked>"
		}
		rec.Headers[lk] = s.mask(val)
	}
	s.store(rec)
}

type bufConn struct {
	net.Conn
	r *bufio.Reader
}

func (b *bufConn) Read(p []byte) (int, error) { return b.r.Read(p) }

// oneConnListener serves a single connection and then reports closed
// once that connection is done.
type oneConnListener struct {
	conn net.Conn
	once sync.Once
	done chan struct{}
	mu   sync.Mutex
}

func (l *oneConnListener) Accept() (net.Conn, error) {
	l.mu.Lock()
	if l.done == nil {
		l.done = make(chan struct{})
	}
	done := l.done
	l.mu.Unlock()
	var c net.Conn
	l.once.Do(func() { c = &closeNotifyConn{Conn: l.conn, done: done} })
	if c != nil {
		return c, nil
	}
	<-done
	return nil, errors.New("listener closed")
}

func (l *oneConnListener) Close() error   { return nil }
func (l *oneConnListener) Addr() net.Addr { return l.conn.LocalAddr() }

type closeNotifyConn struct {
	net.Conn
	done chan struct{}
	once sync.Once
}

func (c *closeNotifyConn) Close() error {
	c.once.Do(func() { close(c.done) })
	return c.Conn.Close()
}
