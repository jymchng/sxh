// Command rpcproxy sits between an sxh client and sxh-daemon's Unix
// socket and logs every JSON-RPC frame, for the wire performance study
// (docs/perf/research/wire.md):
//
//	go run ./scripts/perf/rpcproxy -listen /tmp/p.sock -target /tmp/d/s.sock -log /tmp/frames.log
//
// Each log line is
//
//	<unix ns> <conn> <dir> <kind> <name> <bytes> <latency µs>
//
// dir is ">" (client to daemon) or "<"; kind is req, resp, event or
// notify; name is the method (resp: the request's method), or the event
// type; latency is set on responses (request written to response read).
// Session sockets bypass the proxy: run the daemon with
// SXH_NO_SESSION_SOCKETS=1 so every session's traffic crosses it.
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

type frame struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params struct {
		Envelope struct {
			Type string `json:"type"`
		} `json:"envelope"`
	} `json:"params"`
}

type logger struct {
	mu sync.Mutex
	w  *bufio.Writer
}

func (l *logger) line(conn int64, dir, kind, name string, n int, lat time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	fmt.Fprintf(l.w, "%d %d %s %s %s %d %d\n", time.Now().UnixNano(), conn, dir, kind, name, n, lat.Microseconds())
}

func main() {
	listen := flag.String("listen", "", "socket path to serve")
	target := flag.String("target", "", "daemon socket path")
	logPath := flag.String("log", "frames.log", "frame log")
	flag.Parse()
	if *listen == "" || *target == "" {
		log.Fatal("rpcproxy: -listen and -target are required")
	}
	f, err := os.Create(*logPath)
	if err != nil {
		log.Fatal(err)
	}
	lg := &logger{w: bufio.NewWriterSize(f, 1<<16)}
	_ = os.Remove(*listen)
	ln, err := net.Listen("unix", *listen)
	if err != nil {
		log.Fatal(err)
	}
	go func() {
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
		<-sig
		_ = ln.Close()
		lg.mu.Lock()
		_ = lg.w.Flush()
		lg.mu.Unlock()
		os.Exit(0)
	}()
	go func() {
		for range time.Tick(500 * time.Millisecond) {
			lg.mu.Lock()
			_ = lg.w.Flush()
			lg.mu.Unlock()
		}
	}()
	var nconn atomic.Int64
	for {
		down, err := ln.Accept()
		if err != nil {
			return
		}
		id := nconn.Add(1)
		go serve(id, down, *target, lg)
	}
}

func serve(id int64, down net.Conn, target string, lg *logger) {
	up, err := net.Dial("unix", target)
	if err != nil {
		_ = down.Close()
		return
	}
	var mu sync.Mutex
	pending := map[string]struct {
		m  string
		at time.Time
	}{}
	pipe := func(dst io.Writer, src io.Reader, dir string) {
		r := bufio.NewReaderSize(src, 1<<20)
		for {
			line, err := r.ReadBytes('\n')
			if len(line) > 0 {
				if _, werr := dst.Write(line); werr != nil {
					return
				}
				var fr frame
				_ = json.Unmarshal(line, &fr)
				switch {
				case dir == ">" && fr.Method != "":
					if len(fr.ID) > 0 {
						mu.Lock()
						pending[string(fr.ID)] = struct {
							m  string
							at time.Time
						}{fr.Method, time.Now()}
						mu.Unlock()
					}
					lg.line(id, dir, "req", fr.Method, len(line), 0)
				case dir == "<" && fr.Method == "event":
					lg.line(id, dir, "event", fr.Params.Envelope.Type, len(line), 0)
				case dir == "<" && fr.Method != "":
					lg.line(id, dir, "notify", fr.Method, len(line), 0)
				default:
					mu.Lock()
					p, ok := pending[string(fr.ID)]
					delete(pending, string(fr.ID))
					mu.Unlock()
					name, lat := "?", time.Duration(0)
					if ok {
						name, lat = p.m, time.Since(p.at)
					}
					lg.line(id, dir, "resp", name, len(line), lat)
				}
			}
			if err != nil {
				return
			}
		}
	}
	go func() { pipe(up, down, ">"); _ = up.Close() }()
	pipe(down, up, "<")
	_ = down.Close()
}
