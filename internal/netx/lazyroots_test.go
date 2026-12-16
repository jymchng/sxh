package netx

import (
	"crypto/x509"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
)

// PERF-BOOT-03: building a network does not read the system certificate
// store; the first request does, once, and trusts the same certificates
// (the system store plus the extra CA file) with the same errors.
func TestRootPoolLoadedOnFirstRequest(t *testing.T) {
	var reads atomic.Int32
	old := systemCertPool
	systemCertPool = func() (*x509.CertPool, error) { reads.Add(1); return old() }
	t.Cleanup(func() { systemCertPool = old })

	p := newPKI(t)
	srv := tlsServer(t, p, false)
	plain := New(Settings{})
	extra := New(Settings{ExtraCACerts: writeFile(t, "ca.pem", p.caPEM), ExtraCASource: "NODE_EXTRA_CA_CERTS"})
	_ = plain.Client(0)
	_ = plain.Transport()
	if n := reads.Load(); n != 0 {
		t.Fatalf("the system store was read %d times before any request", n)
	}
	// Without the private CA: the certificate error of a system pool.
	_, err := get(t, plain, srv.URL)
	if err == nil || !IsCertificateError(err) || !strings.Contains(err.Error(), "certificate signed by unknown authority") {
		t.Fatalf("without the CA: err = %v", err)
	}
	if n := reads.Load(); n != 1 {
		t.Fatalf("the system store was read %d times after the first request (want 1)", n)
	}
	_, _ = get(t, plain, srv.URL)
	if n := reads.Load(); n != 1 {
		t.Fatalf("the system store was read %d times after two requests (want 1)", n)
	}
	// With it: trusted, the system store read once more (another network).
	if body, err := get(t, extra, srv.URL); err != nil || !strings.HasPrefix(body, "ok") {
		t.Fatalf("with the CA: %q %v", body, err)
	}
	if n := reads.Load(); n != 2 {
		t.Fatalf("reads %d (want 2)", n)
	}
	// The pool holds the system roots too: as many subjects as the
	// system pool plus the CA.
	sys, serr := old()
	if serr == nil && sys != nil {
		want := len(sys.Subjects()) + 1                           //nolint:staticcheck
		if got := len(extra.roots.pool.Subjects()); got != want { //nolint:staticcheck
			t.Errorf("pool subjects %d, want %d", got, want)
		}
	}
}

// PERF-BOOT-03: a system store that cannot be read gives the same
// warning as before, once it was read; HTTPTransport fills the pool for
// callers that use its TLS configuration directly.
func TestRootPoolWarningAndHTTPTransport(t *testing.T) {
	old := systemCertPool
	systemCertPool = func() (*x509.CertPool, error) { return nil, errors.New("no roots") }
	t.Cleanup(func() { systemCertPool = old })
	n := New(Settings{})
	if w := strings.Join(n.Warnings(), "\n"); strings.Contains(w, "system certificate store") {
		t.Fatalf("warned before reading: %q", w)
	}
	_ = n.HTTPTransport()
	if loaded, _ := n.roots.state(); !loaded {
		t.Fatal("HTTPTransport did not fill the pool")
	}
	if w := strings.Join(n.Warnings(), "\n"); !strings.Contains(w, "CA certs: the system certificate store could not be read: no roots") {
		t.Errorf("warnings %q", w)
	}
}
