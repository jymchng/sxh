package sandbox

import (
	"bufio"
	"net"
	"os"
	"strconv"
	"sync"
	"time"
)

// Relay is the entry of sandboxed traffic when the user runs proxies of
// their own (sandbox.network.httpProxyPort, socksProxyPort): as in
// Claude Code, such a proxy is used instead of the daemon's. Sandboxed
// commands keep one proxy address; the relay looks at the first byte of
// a connection and sends SOCKS to the SOCKS proxy and everything else to
// the HTTP proxy. A kind without a proxy of the user's goes to the
// daemon's filtering proxy (Fallback), or is closed when there is none.
type Relay struct {
	// HTTPPort and SocksPort are the user's proxies on 127.0.0.1 (0:
	// none).
	HTTPPort, SocksPort int
	// FallbackNetwork and FallbackAddr reach the daemon's proxy ("unix"
	// and a socket path, or "tcp" and an address; "" for none).
	FallbackNetwork, FallbackAddr string

	mu        sync.Mutex
	listeners []net.Listener
}

// ListenUnix serves on a Unix socket (bound into Linux sandboxes).
func (r *Relay) ListenUnix(path string) error {
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	_ = os.Chmod(path, 0o600)
	r.serve(ln)
	return nil
}

// ListenTCP serves on a loopback port and returns it (macOS).
func (r *Relay) ListenTCP() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	r.serve(ln)
	return ln.Addr().(*net.TCPAddr).Port, nil
}

// Close stops the relay.
func (r *Relay) Close() {
	r.mu.Lock()
	lns := r.listeners
	r.listeners = nil
	r.mu.Unlock()
	for _, ln := range lns {
		_ = ln.Close()
	}
}

func (r *Relay) serve(ln net.Listener) {
	r.mu.Lock()
	r.listeners = append(r.listeners, ln)
	r.mu.Unlock()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go r.handle(c)
		}
	}()
}

// target is where a connection starting with first goes.
func (r *Relay) target(first byte) (network, addr string) {
	port := r.HTTPPort
	if first == 0x05 || first == 0x04 { // SOCKS5, SOCKS4
		port = r.SocksPort
	}
	if port > 0 {
		return "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	}
	return r.FallbackNetwork, r.FallbackAddr
}

func (r *Relay) handle(c net.Conn) {
	defer c.Close()
	br := bufio.NewReader(c)
	_ = c.SetReadDeadline(time.Now().Add(30 * time.Second))
	first, err := br.Peek(1)
	if err != nil {
		return
	}
	_ = c.SetReadDeadline(time.Time{})
	network, addr := r.target(first[0])
	if addr == "" {
		return
	}
	up, err := net.DialTimeout(network, addr, 10*time.Second)
	if err != nil {
		return
	}
	defer up.Close()
	pipe(&peeked{Conn: c, r: br}, up)
}

// peeked is a connection whose first bytes were read ahead.
type peeked struct {
	net.Conn
	r *bufio.Reader
}

func (p *peeked) Read(b []byte) (int, error) { return p.r.Read(b) }

// CloseWrite passes the half-close on, so that pipe ends cleanly.
func (p *peeked) CloseWrite() error {
	if cw, ok := p.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return nil
}
