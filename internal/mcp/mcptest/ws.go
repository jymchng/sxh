package mcptest

import (
	"encoding/json"
	"net/http"
	"sync"

	"github.com/gorilla/websocket"
)

// WSHandler serves the server over a WebSocket with the "mcp"
// subprotocol: one JSON-RPC message per text frame, as Claude Code's
// "ws" transport speaks it.
func (s *Server) WSHandler() http.Handler {
	up := websocket.Upgrader{Subprotocols: []string{"mcp"}, CheckOrigin: func(*http.Request) bool { return true }}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		var mu sync.Mutex
		send := func(v any) {
			b, _ := json.Marshal(v)
			mu.Lock()
			defer mu.Unlock()
			_ = conn.WriteMessage(websocket.TextMessage, b)
		}
		s.mu.Lock()
		s.notify = func(method string) { send(map[string]any{"jsonrpc": "2.0", "method": method}) }
		s.notifyP = func(method string, p any) {
			msg := map[string]any{"jsonrpc": "2.0", "method": method}
			if p != nil {
				msg["params"] = p
			}
			send(msg)
		}
		s.mu.Unlock()
		for {
			_, body, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var req request
			if json.Unmarshal(body, &req) != nil {
				continue
			}
			if resp := s.handle(req); resp != nil {
				send(resp)
			}
		}
	})
}
