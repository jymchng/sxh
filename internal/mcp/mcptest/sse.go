package mcptest

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
)

// SSEHandler serves the server over the legacy HTTP+SSE transport
// (protocol 2024-11-05): GET <prefix>/sse opens the event stream, whose
// first event "endpoint" names <prefix>/messages?session=N; POSTs there
// are answered 202 and their responses are sent as "message" events.
func (s *Server) SSEHandler() http.Handler {
	var mu sync.Mutex
	streams := map[string]chan []byte{}
	next := 0
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/sse"):
			fl, ok := w.(http.Flusher)
			if !ok {
				http.Error(w, "no flush", http.StatusInternalServerError)
				return
			}
			mu.Lock()
			next++
			id := fmt.Sprint(next)
			ch := make(chan []byte, 64)
			streams[id] = ch
			mu.Unlock()
			defer func() {
				mu.Lock()
				delete(streams, id)
				mu.Unlock()
			}()
			s.mu.Lock()
			s.notify = func(method string) {
				b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method})
				select {
				case ch <- b:
				default:
				}
			}
			s.notifyP = func(method string, p any) {
				msg := map[string]any{"jsonrpc": "2.0", "method": method}
				if p != nil {
					msg["params"] = p
				}
				b, _ := json.Marshal(msg)
				select {
				case ch <- b:
				default:
				}
			}
			s.mu.Unlock()
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			ep := strings.TrimSuffix(r.URL.Path, "/sse") + "/messages?session=" + id
			fmt.Fprintf(w, "event: endpoint\ndata: %s\n\n", ep)
			fl.Flush()
			for {
				select {
				case b := <-ch:
					fmt.Fprintf(w, "event: message\ndata: %s\n\n", b)
					fl.Flush()
				case <-r.Context().Done():
					return
				}
			}
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/messages"):
			mu.Lock()
			ch := streams[r.URL.Query().Get("session")]
			mu.Unlock()
			if ch == nil {
				http.Error(w, "unknown session", http.StatusNotFound)
				return
			}
			body, _ := io.ReadAll(io.LimitReader(r.Body, 8<<20))
			var req request
			if err := json.Unmarshal(body, &req); err != nil {
				http.Error(w, "bad json", http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusAccepted)
			if resp := s.handle(req); resp != nil {
				b, _ := json.Marshal(resp)
				ch <- b
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}
