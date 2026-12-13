package netx

import (
	"net"
	"net/netip"
	"net/url"
	"strings"
)

// Bypass reports whether a request to u goes direct under the NO_PROXY
// list noProxy (see the package documentation for the syntax).
func Bypass(noProxy string, u *url.URL) bool {
	if u == nil {
		return false
	}
	if strings.TrimSpace(noProxy) == "*" {
		return true
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "" {
		return false
	}
	port := u.Port()
	if port == "" {
		port = defaultPort(u.Scheme)
	}
	addr, addrErr := netip.ParseAddr(host)
	isIP := addrErr == nil
	if isIP {
		addr = addr.Unmap()
	}
	for _, e := range splitList(noProxy) {
		if e == "*" {
			return true
		}
		// An IP address or a CIDR block.
		if isIP {
			if p, err := netip.ParsePrefix(e); err == nil {
				if p.Masked().Contains(addr) {
					return true
				}
				continue
			}
			if a, err := netip.ParseAddr(strings.Trim(e, "[]")); err == nil {
				if a.Unmap() == addr {
					return true
				}
				continue
			}
		}
		// host:port (an IPv6 address with a port is bracketed).
		if h, p, err := net.SplitHostPort(e); err == nil && p != "" {
			if p == port && matchHost(strings.ToLower(h), host) {
				return true
			}
			continue
		}
		if matchHost(e, host) {
			return true
		}
	}
	return false
}

// matchHost matches one entry without a port against host.
func matchHost(entry, host string) bool {
	entry = strings.TrimSuffix(strings.Trim(entry, "[]"), ".")
	switch {
	case entry == "":
		return false
	case strings.HasPrefix(entry, "*."):
		entry = entry[1:]
		fallthrough
	case strings.HasPrefix(entry, "."):
		return host == entry[1:] || strings.HasSuffix(host, entry)
	}
	if a, err := netip.ParseAddr(entry); err == nil {
		if b, err := netip.ParseAddr(host); err == nil {
			return a.Unmap() == b.Unmap()
		}
		return false
	}
	return host == entry
}

func splitList(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
}

func defaultPort(scheme string) string {
	switch strings.ToLower(scheme) {
	case "https", "wss":
		return "443"
	}
	return "80"
}

// isLoopback reports whether u names this machine (localhost, ::1,
// 127.0.0.0/8).
func isLoopback(u *url.URL) bool {
	h := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	a, err := netip.ParseAddr(h)
	return err == nil && a.Unmap().IsLoopback()
}

// ProxyFor returns the proxy a request to u goes through, or nil.
func (s Settings) ProxyFor(u *url.URL) *url.URL {
	if s.Proxy == nil || u == nil {
		return nil
	}
	switch strings.ToLower(u.Scheme) {
	case "ws", "wss":
		// Claude Code never sends WebSocket connections to loopback
		// through the proxy.
		if isLoopback(u) {
			return nil
		}
	}
	if Bypass(s.NoProxy, u) {
		return nil
	}
	return s.Proxy
}

// proxyFunc is the transport's proxy choice: ProxyFor, and
// ErrProxyNotHTTP for a request that would go through a refused proxy.
func (s Settings) proxyFunc(u *url.URL) (*url.URL, error) {
	if !s.ProxyRefused || u == nil {
		return s.ProxyFor(u), nil
	}
	switch strings.ToLower(u.Scheme) {
	case "ws", "wss":
		if isLoopback(u) {
			return nil, nil
		}
	}
	if Bypass(s.NoProxy, u) {
		return nil, nil
	}
	return nil, ErrProxyNotHTTP
}
