// Package rpccount is the counting client of the RPC-count guards
// (PERF-GUARD-03): a dialer for daemonlink.Options.Dial that counts the
// requests a link sends, by method. Test code only (the TUI packages
// never open connections themselves, HEAD-07).
package rpccount

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"github.com/sxh-io/sxh/pkg/client"
)

// Counter counts the requests a link sends to the daemon, by method,
// on every connection it dials (control and session sockets). It is
// the counting client of the RPC-count guards (PERF-GUARD-03,
// docs/perf/prd-06-perf-guards.md): set daemonlink.Options.Dial to its
// Dial.
type Counter struct {
	mu      sync.Mutex
	counts  map[string]int
	closers []func()
}

// New returns an empty counter.
func New() *Counter { return &Counter{counts: map[string]int{}} }

// Counts returns a copy of the counts so far.
func (r *Counter) Counts() map[string]int {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]int, len(r.counts))
	for m, n := range r.counts {
		out[m] = n
	}
	return out
}

// Reset clears the counts.
func (r *Counter) Reset() {
	r.mu.Lock()
	r.counts = map[string]int{}
	r.mu.Unlock()
}

// Methods lists the counted methods, sorted.
func (r *Counter) Methods() []string {
	c := r.Counts()
	out := make([]string, 0, len(c))
	for m := range c {
		out = append(out, m)
	}
	sort.Strings(out)
	return out
}

// Close stops the proxies of the connections dialled so far.
func (r *Counter) Close() {
	r.mu.Lock()
	cl := r.closers
	r.closers = nil
	r.mu.Unlock()
	for _, f := range cl {
		f()
	}
}

func (r *Counter) count(line []byte) {
	var req struct {
		Method string `json:"method"`
	}
	if json.Unmarshal(line, &req) != nil || req.Method == "" {
		return
	}
	r.mu.Lock()
	r.counts[req.Method]++
	r.mu.Unlock()
}

// Dial connects through a counting proxy: the SDK client has no
// constructor over a net.Conn, so each dial gets a private socket that
// forwards to the real one and counts the request lines on the way.
func (r *Counter) Dial(ctx context.Context, socket string, o client.Options) (*client.Client, error) {
	dir, err := os.MkdirTemp("", "sxrc")
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "p.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	var conns sync.WaitGroup
	stop := func() { _ = ln.Close(); _ = os.RemoveAll(dir) }
	r.mu.Lock()
	r.closers = append(r.closers, stop)
	r.mu.Unlock()
	go func() {
		defer stop()
		down, err := ln.Accept()
		if err != nil {
			return
		}
		var d net.Dialer
		up, err := d.DialContext(context.Background(), "unix", socket)
		if err != nil {
			_ = down.Close()
			return
		}
		conns.Add(1)
		go func() {
			defer conns.Done()
			br := bufio.NewReaderSize(down, 64<<10)
			for {
				line, err := br.ReadBytes('\n')
				if len(line) > 0 {
					r.count(bytes.TrimSpace(line))
					if _, werr := up.Write(line); werr != nil {
						break
					}
				}
				if err != nil {
					break
				}
			}
			_ = up.Close()
		}()
		_, _ = io.Copy(down, up)
		_ = down.Close()
		conns.Wait()
	}()
	return client.DialUnix(ctx, path, o)
}
