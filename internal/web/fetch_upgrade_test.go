package web

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"strconv"
	"syscall"
	"testing"
)

// refusingFetcher's connections are all refused by the address dialled,
// as a machine with nothing listening there answers; dialled records
// the addresses.
func refusingFetcher(dialled *[]string) *Fetcher {
	tr := &http.Transport{DialContext: func(_ context.Context, network, addr string) (net.Conn, error) {
		*dialled = append(*dialled, addr)
		host, port, _ := net.SplitHostPort(addr)
		n, _ := strconv.Atoi(port)
		if net.ParseIP(host) == nil {
			return nil, &net.OpError{Op: "dial", Net: network, Err: &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}}
		}
		return nil, &net.OpError{Op: "dial", Net: network, Addr: &net.TCPAddr{IP: net.ParseIP(host), Port: n}, Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
	}}
	return &Fetcher{Client: func(context.Context) *http.Client { return &http.Client{Transport: tr} }}
}

// Claude Code 2.1.353 (D353-59, captures/cc-2.1.353/webfetch-upgrade):
// an http address with no port of its own is fetched on https's port,
// and when the site refuses that connection the error says so. An
// address with its own port, an https address and a name that does not
// resolve get the error alone.
func TestFetchUpgradeNote(t *testing.T) {
	const note = ". The URL was upgraded to HTTPS. The site may be down or blocked, or may serve only plain HTTP, which this tool does not fetch."
	for _, tc := range []struct{ url, dial, want string }{
		{"http://192.0.2.10/y", "192.0.2.10:443", "connect ECONNREFUSED 192.0.2.10:443" + note},
		{"http://192.0.2.10:80/y", "192.0.2.10:443", "connect ECONNREFUSED 192.0.2.10:443" + note},
		{"http://192.0.2.10:1/x", "192.0.2.10:1", "connect ECONNREFUSED 192.0.2.10:1"},
		{"http://192.0.2.10:443/y", "192.0.2.10:443", "connect ECONNREFUSED 192.0.2.10:443"},
		{"http://192.0.2.10:8443/y", "192.0.2.10:8443", "connect ECONNREFUSED 192.0.2.10:8443"},
		{"https://192.0.2.10/y", "192.0.2.10:443", "connect ECONNREFUSED 192.0.2.10:443"},
		{"http://nonexistent-host.invalid/z", "nonexistent-host.invalid:443", "getaddrinfo ENOTFOUND nonexistent-host.invalid"},
	} {
		var dialled []string
		_, err := refusingFetcher(&dialled).Fetch(context.Background(), "k", tc.url)
		var fe *Error
		if !errors.As(err, &fe) || fe.Msg != tc.want || fe.Code != "transport" {
			t.Errorf("%s: error %v, want %q", tc.url, err, tc.want)
		}
		if len(dialled) != 1 || dialled[0] != tc.dial {
			t.Errorf("%s: dialled %v, want %s", tc.url, dialled, tc.dial)
		}
	}
}

// A proxy that refuses the connection is not the site: no note
// (2.1.353 with HTTPS_PROXY on a closed port: `connect ECONNREFUSED
// 127.0.0.1:9`).
func TestFetchUpgradeNoteNotForProxy(t *testing.T) {
	tr := &http.Transport{DialContext: func(_ context.Context, network, _ string) (net.Conn, error) {
		return nil, &net.OpError{Op: "dial", Net: network, Addr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 9}, Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
	}}
	f := &Fetcher{Client: func(context.Context) *http.Client { return &http.Client{Transport: tr} }}
	_, err := f.Fetch(context.Background(), "k", "http://192.0.2.10/y")
	if err == nil || err.Error() != "connect ECONNREFUSED 127.0.0.1:9" {
		t.Fatalf("error %v", err)
	}
}

// The real error of a closed port has the shape the mapping reads.
func TestFetchRefusedRealPort(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	f := &Fetcher{}
	_, err = f.Fetch(context.Background(), "k", "http://"+addr+"/x")
	if err == nil || err.Error() != "connect ECONNREFUSED "+addr {
		t.Fatalf("error %v, want connect ECONNREFUSED %s", err, addr)
	}
}
