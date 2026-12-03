package procs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/gorilla/websocket"

	"github.com/sxh-io/sxh/internal/domain"
)

// WebSocket monitor sources (BG-19, Claude Code's Monitor `ws` source).
// The daemon opens the socket itself: there is no child process. The
// source is a "virtual" managed process, so it has the same record, log,
// events, stop and detail view as a command: every text frame is
// written to its stdout (and so becomes monitor lines), a binary frame
// is written as `[binary frame, N bytes]`, and the end of the socket
// ends the process (exit 0 for a normal close, 1 otherwise) with the
// reason in its detail. Hosts that resolve to a private, loopback,
// link-local, unspecified, multicast or cloud-metadata address are
// refused (both before the record is made and again at connect time,
// against DNS rebinding) unless the manager allows them
// (monitors.ws_allow_private, meant for tests and closed networks).

// virtualRun is the runtime of a managed process without a child.
type virtualRun struct {
	cancel context.CancelFunc
}

// virtualSource runs until ctx ends or the source does; it writes its
// output to stdout/stderr and returns the exit code and a detail.
type virtualSource func(ctx context.Context, stdout, stderr io.Writer) (code int, detail string)

// spawnVirtual records and starts a virtual process (see spawn).
func (m *Manager) spawnVirtual(spec StartSpec, run virtualSource, pre func(p *proc)) (*proc, error) {
	if err := os.MkdirAll(m.cfg.Dir, 0o700); err != nil {
		return nil, fmt.Errorf("procs: create log dir: %w", err)
	}
	id := domain.NewID(PrefixProcess)
	logPath := filepath.Join(m.cfg.Dir, id+".log")
	rl, err := openRingLog(logPath, m.cfg.LogCapBytes)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &proc{
		m: m, log: rl, virt: &virtualRun{cancel: cancel},
		subs: map[int]func(string){}, done: make(chan struct{}),
		rec: Process{
			ID: id, SessionID: spec.SessionID, TurnID: spec.TurnID, CallID: spec.CallID,
			Name: spec.Name, Command: spec.Command, Cwd: spec.Cwd, StartedBy: spec.StartedBy,
			Status: StatusRunning, NotifyOnExit: spec.NotifyOnExit, LogPath: logPath,
		},
	}
	if pre != nil {
		pre(p)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	m.mu.Lock()
	if m.closing {
		m.mu.Unlock()
		cancel()
		rl.remove()
		return nil, ErrClosed
	}
	p.rec.StartedAt = time.Now().UTC()
	p.lastOutput = time.Now()
	m.live[id] = p
	m.wg.Add(1)
	m.mu.Unlock()

	rec := p.rec
	sctx, scancel := context.WithTimeout(context.Background(), 30*time.Second)
	err = m.deps.Store.InsertProcess(sctx, &rec, Event{Type: EventProcessStarted, Payload: startedPayload(rec)})
	scancel()
	if err != nil {
		cancel()
		go func() { // the source never ran: end it as an unmanaged run
			defer m.wg.Done()
			m.finish(p, 1, "", "could not be recorded")
		}()
		return nil, fmt.Errorf("procs: record process: %w", err)
	}
	p.managed = true
	go func() {
		defer m.wg.Done()
		code, detail := run(ctx, procWriter{p: p, stream: "stdout"}, procWriter{p: p, stream: "stderr"})
		cancel()
		m.finish(p, code, "", detail)
	}()
	return p, nil
}

// WSSource is the WebSocket of a monitor.
type WSSource struct {
	URL       string   `json:"url"`
	Protocols []string `json:"protocols,omitempty"`
}

var wsToken = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$")

// validateWS checks a WebSocket source as Claude Code does: an ASCII
// ws:// or wss:// URL without userinfo, whitespace or control
// characters, and unique RFC 6455 protocol tokens.
func validateWS(src WSSource) (*url.URL, error) {
	raw := src.URL
	for _, r := range raw {
		if r > 0x7e || r < 0x21 {
			if r < 0x20 || r == 0x7f {
				return nil, fmt.Errorf("%w: url contains control characters that would be hidden in the approval dialog", ErrInvalid)
			}
			return nil, fmt.Errorf("%w: url must be a valid ASCII ws:// or wss:// URL with no userinfo or whitespace", ErrInvalid)
		}
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "ws" && u.Scheme != "wss") || u.User != nil || u.Host == "" {
		return nil, fmt.Errorf("%w: url must be a valid ASCII ws:// or wss:// URL with no userinfo or whitespace", ErrInvalid)
	}
	seen := map[string]bool{}
	for _, p := range src.Protocols {
		if !wsToken.MatchString(p) {
			return nil, fmt.Errorf("%w: protocol must be an RFC 6455 token", ErrInvalid)
		}
		if seen[p] {
			return nil, fmt.Errorf("%w: protocols must be unique", ErrInvalid)
		}
		seen[p] = true
	}
	return u, nil
}

// deniedAddr reports why an address may not be dialled ("" = allowed).
func deniedAddr(a netip.Addr) string {
	a = a.Unmap()
	switch {
	case a.IsLoopback():
		return "loopback"
	case a.IsUnspecified():
		return "unspecified"
	case a.IsLinkLocalUnicast(), a.IsLinkLocalMulticast():
		return "link-local"
	case a.IsMulticast(), a.IsInterfaceLocalMulticast():
		return "multicast"
	case a.IsPrivate():
		return "private"
	case a == netip.MustParseAddr("169.254.169.254"), a == netip.MustParseAddr("fd00:ec2::254"),
		a == netip.MustParseAddr("100.100.100.200"):
		return "cloud-metadata"
	case a.Is4() && a.As4()[0] == 100 && a.As4()[1]&0xc0 == 64: // 100.64.0.0/10 (carrier-grade NAT)
		return "private"
	case a.Is4() && a.As4()[0] == 0:
		return "unspecified"
	case a == netip.MustParseAddr("255.255.255.255"):
		return "broadcast"
	}
	return ""
}

// checkWSHost resolves a host and refuses it when any address is in a
// denied range.
func checkWSHost(ctx context.Context, host string) error {
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return fmt.Errorf("%w: could not resolve %s: %v", ErrInvalid, host, err)
	}
	for _, a := range addrs {
		if why := deniedAddr(a); why != "" {
			return fmt.Errorf("%w: %s resolves to %s, which is in a private, link-local, or cloud-metadata range (%s); WebSocket monitors may not connect there", ErrInvalid, host, a.Unmap(), why)
		}
	}
	return nil
}

// maxWSFrame bounds one WebSocket frame.
const maxWSFrame = 1 << 20

// wsSource returns the virtual source of a WebSocket monitor.
func (m *Manager) wsSource(u *url.URL, protocols []string) virtualSource {
	allowPrivate := m.cfg.WSAllowPrivate
	return func(ctx context.Context, stdout, stderr io.Writer) (int, string) {
		dialer := &net.Dialer{Timeout: 15 * time.Second}
		if !allowPrivate {
			// Checked on the connected address too: a name that resolved
			// to a public address earlier may not rebind to a private one.
			dialer.Control = func(_, address string, _ syscall.RawConn) error {
				ap, err := netip.ParseAddrPort(address)
				if err != nil {
					return err
				}
				if why := deniedAddr(ap.Addr()); why != "" {
					return fmt.Errorf("%s is in a private, link-local, or cloud-metadata range (%s)", ap.Addr().Unmap(), why)
				}
				return nil
			}
		}
		d := websocket.Dialer{
			NetDialContext:   dialer.DialContext,
			HandshakeTimeout: 20 * time.Second,
			Subprotocols:     protocols,
			Proxy:            nil, // direct: a proxy would bypass the address check
		}
		conn, resp, err := d.DialContext(ctx, u.String(), http.Header{"User-Agent": {"sxh-daemon monitor"}})
		if err != nil {
			if ctx.Err() != nil {
				return 0, "stopped"
			}
			msg := fmt.Sprintf("[WebSocket error: %v]", err)
			if errors.Is(err, websocket.ErrBadHandshake) && resp != nil {
				msg = fmt.Sprintf("[WebSocket upgrade rejected: HTTP %d]", resp.StatusCode)
			}
			_, _ = io.WriteString(stderr, msg+"\n")
			return 1, strings.Trim(msg, "[]")
		}
		defer conn.Close()
		conn.SetReadLimit(maxWSFrame)
		stop := context.AfterFunc(ctx, func() {
			_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, "monitor stopped"), time.Now().Add(time.Second))
			_ = conn.Close()
		})
		defer stop()
		for {
			typ, data, err := conn.ReadMessage()
			if err != nil {
				if ctx.Err() != nil {
					return 0, "stopped"
				}
				var ce *websocket.CloseError
				if errors.As(err, &ce) {
					msg := fmt.Sprintf("WebSocket closed: %d", ce.Code)
					if ce.Text != "" {
						msg += " " + oneLine(ce.Text, 200)
					}
					_, _ = io.WriteString(stderr, "["+msg+"]\n")
					switch ce.Code {
					case websocket.CloseNormalClosure, websocket.CloseGoingAway, websocket.CloseNoStatusReceived:
						return 0, msg
					}
					return 1, msg
				}
				if errors.Is(err, websocket.ErrReadLimit) {
					msg := fmt.Sprintf("Dropped a frame larger than %d bytes; closing", maxWSFrame)
					_, _ = io.WriteString(stderr, "["+msg+"]\n")
					return 1, msg
				}
				msg := fmt.Sprintf("WebSocket error: %v", err)
				_, _ = io.WriteString(stderr, "["+msg+"]\n")
				return 1, msg
			}
			if typ == websocket.BinaryMessage {
				_, _ = fmt.Fprintf(stdout, "[binary frame, %d bytes]\n", len(data))
				continue
			}
			text := strings.TrimRight(string(data), "\n")
			_, _ = io.WriteString(stdout, text+"\n")
		}
	}
}
