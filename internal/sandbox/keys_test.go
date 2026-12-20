package sandbox

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// namedServer answers every connection with name and the first line it
// received.
func namedServer(t *testing.T, network, addr, name string) net.Listener {
	t.Helper()
	ln, err := net.Listen(network, addr)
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
			go func() {
				defer c.Close()
				line, _ := bufio.NewReader(c).ReadString('\n')
				fmt.Fprintf(c, "%s got %q\n", name, line)
			}()
		}
	}()
	return ln
}

// PERM-17: sandbox.network.httpProxyPort and socksProxyPort. The relay
// sends HTTP to the user's HTTP proxy and SOCKS to the user's SOCKS
// proxy; the kind without one goes to the daemon's proxy, or nowhere.
func TestRelaySendsTrafficToTheUsersProxies(t *testing.T) {
	port := func(ln net.Listener) int { return ln.Addr().(*net.TCPAddr).Port }
	httpProxy := namedServer(t, "tcp", "127.0.0.1:0", "http-proxy")
	socksProxy := namedServer(t, "tcp", "127.0.0.1:0", "socks-proxy")
	dir := t.TempDir()
	own := filepath.Join(dir, "own.sock")
	namedServer(t, "unix", own, "daemon-proxy")

	ask := func(r *Relay, first string) string {
		t.Helper()
		sock := filepath.Join(dir, fmt.Sprintf("relay%d.sock", time.Now().UnixNano()))
		if err := r.ListenUnix(sock); err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		c, err := net.Dial("unix", sock)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		fmt.Fprint(c, first)
		b, _ := io.ReadAll(c)
		return string(b)
	}
	both := func() *Relay { return &Relay{HTTPPort: port(httpProxy), SocksPort: port(socksProxy)} }
	if got := ask(both(), "CONNECT example.com:443 HTTP/1.1\n"); !strings.HasPrefix(got, `http-proxy got "CONNECT example.com:443`) {
		t.Errorf("HTTP with both proxies: %q", got)
	}
	if got := ask(both(), "\x05\x01\x00\n"); !strings.HasPrefix(got, "socks-proxy got") {
		t.Errorf("SOCKS with both proxies: %q", got)
	}
	onlyHTTP := func() *Relay {
		return &Relay{HTTPPort: port(httpProxy), FallbackNetwork: "unix", FallbackAddr: own}
	}
	if got := ask(onlyHTTP(), "GET http://example.com/ HTTP/1.1\n"); !strings.HasPrefix(got, "http-proxy got") {
		t.Errorf("HTTP with an HTTP proxy only: %q", got)
	}
	if got := ask(onlyHTTP(), "\x05\x01\x00\n"); !strings.HasPrefix(got, "daemon-proxy got") {
		t.Errorf("SOCKS with an HTTP proxy only: %q", got)
	}
	if got := ask(&Relay{SocksPort: port(socksProxy)}, "GET http://example.com/ HTTP/1.1\n"); got != "" {
		t.Errorf("HTTP with a SOCKS proxy only and no allowed domain: %q", got)
	}
	// The TCP entry (macOS) works the same way.
	r := both()
	p, err := r.ListenTCP()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	c, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", p))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	fmt.Fprint(c, "GET / HTTP/1.1\n")
	if b, _ := io.ReadAll(c); !strings.HasPrefix(string(b), "http-proxy got") {
		t.Errorf("TCP entry: %q", b)
	}
}

// PERM-17: the macOS profile carries the network and Mach keys as
// Claude Code 2.1.337's profile does.
func TestSeatbeltProfileKeys(t *testing.T) {
	plain := profile(Spec{WriteDirs: []string{"/w"}, DenyRead: []string{"/w/secret"}, AllowRead: []string{"/w/secret/pub"}, ProxyPort: 4100})
	for _, want := range []string{
		"(deny file-write*)\n", `(deny file-read* (subpath "/w/secret"))`, `(allow file-read* (subpath "/w/secret/pub"))`,
		"(deny network*)\n", `(deny network-bind network-inbound (local ip "*:4100"))`, `(allow network-outbound (remote ip "localhost:4100"))`,
		"(deny mach-lookup)\n", `(global-name "com.apple.securityd.xpc")`, "(deny appleevent-send)\n",
	} {
		if !strings.Contains(plain, want) {
			t.Errorf("default profile lacks %q:\n%s", want, plain)
		}
	}
	if strings.Index(plain, `(deny file-read* (subpath "/w/secret"))`) > strings.Index(plain, `(allow file-read* (subpath "/w/secret/pub"))`) {
		t.Errorf("allowRead does not follow denyRead:\n%s", plain)
	}
	// D352-05: allowLocalPorts opens connecting to the listed ports,
	// and no binding or accepting.
	ports := profile(Spec{WriteDirs: []string{"/w"}, AllowLocalPorts: []int{5432, 3000}})
	for _, want := range []string{`(allow network-outbound (remote ip "localhost:5432"))`, `(allow network-outbound (remote ip "localhost:3000"))`} {
		if !strings.Contains(ports, want) {
			t.Errorf("allowLocalPorts profile lacks %q:\n%s", want, ports)
		}
	}
	if strings.Contains(ports, "network-bind") || strings.Contains(ports, `"localhost:*"`) || strings.Contains(plain, `"localhost:5432"`) {
		t.Errorf("allowLocalPorts opened more than its ports:\n%s", ports)
	}
	for _, not := range []string{"trustd", "AF_UNIX", `(local ip "*:*")`, "appleevents"} {
		if strings.Contains(plain, not) {
			t.Errorf("default profile has %q:\n%s", not, plain)
		}
	}
	open := profile(Spec{
		NoFilesystem: true, WriteDirs: []string{"/w"}, DenyRead: []string{"/w/secret"}, HideDirs: []string{"/state"},
		AllowLocalBinding: true, AllowUnixSockets: []string{"/run/agent.sock"}, WeakerNetwork: true, AppleEvents: true,
		AllowMachLookup: []string{"com.apple.CoreSimulator.*", "com.example.svc"},
	})
	for _, want := range []string{
		`(deny file-read* file-write* (subpath "/state"))`,
		`(allow network-bind (local ip "*:*"))`, `(allow network-inbound (local ip "*:*"))`, `(allow network-outbound (remote ip "localhost:*"))`,
		"(allow system-socket (socket-domain AF_UNIX))", `(allow network-outbound (remote unix-socket (subpath "/run/agent.sock")))`,
		`(allow mach-lookup (global-name "com.apple.trustd.agent"))`, `(global-name "com.apple.coreservices.appleevents")`,
		`(allow mach-lookup (global-name-prefix "com.apple.CoreSimulator."))`, `(allow mach-lookup (global-name "com.example.svc"))`,
	} {
		if !strings.Contains(open, want) {
			t.Errorf("profile lacks %q:\n%s", want, open)
		}
	}
	for _, not := range []string{"(deny file-write*)", `(subpath "/w")`, "/w/secret", "appleevent-send"} {
		if strings.Contains(open, not) {
			t.Errorf("profile without file-system isolation has %q:\n%s", not, open)
		}
	}
	all := profile(Spec{AllowAllUnixSockets: true, AllowUnixSockets: []string{"/run/agent.sock"}})
	if !strings.Contains(all, `(allow network-outbound (remote unix-socket (path-regex #"^/")))`) || strings.Contains(all, "agent.sock") {
		t.Errorf("allowAllUnixSockets:\n%s", all)
	}
}
