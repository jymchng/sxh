// Command mcpstub serves the test MCP server on localhost over the three
// remote transports, for side-by-side runs of Claude Code and sxh:
//
//	http://127.0.0.1:<port>/sse   the legacy HTTP+SSE transport
//	http://127.0.0.1:<port>/mcp   streamable HTTP
//	ws://127.0.0.1:<port>/ws      WebSocket, subprotocol "mcp"
//
// It writes "127.0.0.1:<port>" to -addr-file and logs each request line
// to -log.
package main

import (
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/mcp/mcptest"
)

func main() {
	addrFile := flag.String("addr-file", "", "file that receives the listening address")
	logFile := flag.String("log", "", "file that receives one line per request")
	flag.Parse()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	var mu sync.Mutex
	logLine := func(r *http.Request) {
		if *logFile == "" {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		f, err := os.OpenFile(*logFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return
		}
		defer f.Close()
		fmt.Fprintf(f, "%s %s %s accept=%q proto=%q\n", time.Now().UTC().Format("15:04:05.000"), r.Method, r.URL.RequestURI(),
			r.Header.Get("Accept"), r.Header.Get("Sec-WebSocket-Protocol"))
	}
	// One server per transport, so each has its own notifications.
	sse, stream, ws := mcptest.NewServer().SSEHandler(), mcptest.NewServer().HTTPHandler(), mcptest.NewServer().WSHandler()
	mux := http.NewServeMux()
	wrap := func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { logLine(r); h.ServeHTTP(w, r) })
	}
	mux.Handle("/sse", wrap(sse))
	mux.Handle("/messages", wrap(sse))
	mux.Handle("/mcp", wrap(stream))
	mux.Handle("/ws", wrap(ws))
	if *addrFile != "" {
		if err := os.WriteFile(*addrFile, []byte(ln.Addr().String()), 0o600); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	fmt.Println("listening on", ln.Addr())
	_ = http.Serve(ln, mux)
}
