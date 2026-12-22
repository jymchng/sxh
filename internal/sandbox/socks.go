package sandbox

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strconv"
	"sync"
	"time"
)

// The proxy serves HTTP and SOCKS5 on the same listener, as Claude Code's
// sandbox proxy can: the first byte of a connection tells them apart
// (0x05 is a SOCKS5 greeting; HTTP starts with a method name). SOCKS
// carries what does not speak HTTP proxying (ftp_proxy, git over ssh
// through nc -X 5, any socks5h:// client). Only CONNECT without
// authentication is offered; the destination goes through the same
// allow and deny lists as HTTP.

// muxListener hands HTTP connections to the http.Server and serves SOCKS
// connections itself.
type muxListener struct {
	net.Listener
	ctx   context.Context // the listener's own, naming its run (OpenRun)
	p     *Proxy
	conns chan net.Conn
	done  chan struct{}
	once  sync.Once
}

func newMuxListener(ctx context.Context, ln net.Listener, p *Proxy) *muxListener {
	m := &muxListener{Listener: ln, ctx: ctx, p: p, conns: make(chan net.Conn), done: make(chan struct{})}
	go m.loop()
	return m
}

func (m *muxListener) loop() {
	for {
		c, err := m.Listener.Accept()
		if err != nil {
			m.shut()
			return
		}
		go m.classify(c)
	}
}

func (m *muxListener) classify(c net.Conn) {
	_ = c.SetReadDeadline(time.Now().Add(30 * time.Second))
	br := bufio.NewReader(c)
	first, err := br.Peek(1)
	_ = c.SetReadDeadline(time.Time{})
	if err != nil {
		_ = c.Close()
		return
	}
	pc := &peekedConn{Conn: c, r: br}
	if first[0] == 0x05 {
		m.p.serveSOCKS(m.ctx, pc)
		return
	}
	select {
	case m.conns <- pc:
	case <-m.done:
		_ = c.Close()
	}
}

func (m *muxListener) Accept() (net.Conn, error) {
	select {
	case c := <-m.conns:
		return c, nil
	case <-m.done:
		return nil, net.ErrClosed
	}
}

func (m *muxListener) shut() { m.once.Do(func() { close(m.done) }) }

func (m *muxListener) Close() error {
	m.shut()
	return m.Listener.Close()
}

// peekedConn replays the bytes read while classifying.
type peekedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *peekedConn) Read(p []byte) (int, error) { return c.r.Read(p) }

func (c *peekedConn) CloseWrite() error {
	if cw, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return nil
}

// SOCKS5 reply codes (RFC 1928).
const (
	socksSucceeded       = 0x00
	socksGeneralFailure  = 0x01
	socksNotAllowed      = 0x02
	socksHostUnreachable = 0x04
	socksRefused         = 0x05
	socksCmdUnsupported  = 0x07
	socksAddrUnsupported = 0x08
)

// serveSOCKS handles one SOCKS5 connection.
func (p *Proxy) serveSOCKS(ctx context.Context, c net.Conn) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(30 * time.Second))
	host, port, err := socksHandshake(c)
	if err != nil {
		return
	}
	// The user may be asked: no deadline while the answer is awaited.
	_ = c.SetDeadline(time.Time{})
	ok, literal, _ := p.decide(ctx, host, port)
	_ = c.SetDeadline(time.Now().Add(30 * time.Second))
	if !ok {
		_ = socksReply(c, socksNotAllowed)
		return
	}
	ctx = context.WithValue(ctx, literalKey{}, literal)
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	up, err := p.dialOut(ctx, "https", host, port)
	cancel()
	if err != nil {
		code := byte(socksHostUnreachable)
		var ne *net.OpError
		if errors.As(err, &ne) && ne.Op == "dial" {
			code = socksRefused
		}
		_ = socksReply(c, code)
		return
	}
	defer up.Close()
	if err := socksReply(c, socksSucceeded); err != nil {
		return
	}
	_ = c.SetDeadline(time.Time{})
	pipe(c, up)
}

// socksHandshake reads the greeting and the CONNECT request.
func socksHandshake(c net.Conn) (string, int, error) {
	var hdr [2]byte
	if _, err := io.ReadFull(c, hdr[:]); err != nil || hdr[0] != 0x05 {
		return "", 0, errors.New("socks: bad greeting")
	}
	methods := make([]byte, hdr[1])
	if _, err := io.ReadFull(c, methods); err != nil {
		return "", 0, err
	}
	noAuth := false
	for _, m := range methods {
		if m == 0x00 {
			noAuth = true
		}
	}
	if !noAuth {
		_, _ = c.Write([]byte{0x05, 0xff})
		return "", 0, errors.New("socks: no acceptable method")
	}
	if _, err := c.Write([]byte{0x05, 0x00}); err != nil {
		return "", 0, err
	}
	var req [4]byte
	if _, err := io.ReadFull(c, req[:]); err != nil || req[0] != 0x05 {
		return "", 0, errors.New("socks: bad request")
	}
	var host string
	switch req[3] {
	case 0x01:
		var a [4]byte
		if _, err := io.ReadFull(c, a[:]); err != nil {
			return "", 0, err
		}
		host = net.IP(a[:]).String()
	case 0x04:
		var a [16]byte
		if _, err := io.ReadFull(c, a[:]); err != nil {
			return "", 0, err
		}
		host = net.IP(a[:]).String()
	case 0x03:
		var n [1]byte
		if _, err := io.ReadFull(c, n[:]); err != nil {
			return "", 0, err
		}
		name := make([]byte, n[0])
		if _, err := io.ReadFull(c, name); err != nil {
			return "", 0, err
		}
		host = string(name)
	default:
		_ = socksReply(c, socksAddrUnsupported)
		return "", 0, errors.New("socks: address type")
	}
	var pb [2]byte
	if _, err := io.ReadFull(c, pb[:]); err != nil {
		return "", 0, err
	}
	if req[1] != 0x01 {
		_ = socksReply(c, socksCmdUnsupported)
		return "", 0, errors.New("socks: only CONNECT is supported")
	}
	port := int(binary.BigEndian.Uint16(pb[:]))
	if host == "" || port == 0 {
		_ = socksReply(c, socksGeneralFailure)
		return "", 0, errors.New("socks: bad destination " + host + ":" + strconv.Itoa(port))
	}
	return host, port, nil
}

func socksReply(c net.Conn, code byte) error {
	_, err := c.Write([]byte{0x05, code, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
	return err
}
