package application

import (
	"net"
	"strconv"
	"strings"
)

// openLocalPorts are the ports of sandbox.network.allowLocalPorts that
// no denied domain closes (Claude Code 2.1.352: "A local address in
// network.deniedDomains closes the port"): a denied "localhost",
// "127.0.0.1" or "::1" closes them all, with a port that one.
func openLocalPorts(ports []int, denied []string) []int {
	var out []int
	for _, p := range ports {
		closed := false
		for _, d := range denied {
			host, port := strings.ToLower(strings.TrimSpace(d)), ""
			if h, pt, err := net.SplitHostPort(host); err == nil {
				host, port = h, pt
			}
			host = strings.Trim(host, "[]")
			local := host == "localhost" || host == "::1" || host == "*" || strings.HasPrefix(host, "127.")
			if local && (port == "" || port == "*" || port == strconv.Itoa(p)) {
				closed = true
			}
		}
		if !closed {
			out = append(out, p)
		}
	}
	return out
}
