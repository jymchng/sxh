package server

import (
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
)

// wsUpgrader upgrades HTTP connections to the WebSocket transport.
var wsUpgrader = websocket.Upgrader{
	ReadBufferSize:  64 * 1024,
	WriteBufferSize: 64 * 1024,
	// The HTTP security gate (httpguard.go) has already refused every
	// Origin that is not in http.allowed_origins before the upgrade.
	CheckOrigin: func(*http.Request) bool { return true },
}

// handleWS upgrades and serves one WebSocket JSON-RPC connection. Text
// frames carry request/response/notification JSON. A slow reader is
// dropped after the pong deadline; a durable-overflow writer closes the
// connection (client reconnect + replay semantics).
func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	// The role was resolved by the HTTP security gate; a request that did
	// not pass it is never upgraded.
	role, ok := httpRole(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	clientID := r.URL.Query().Get("client_id")
	if clientID == "" {
		clientID = "ws-" + observabilityRand()
	}

	conn, err := wsUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	ci := s.newStreamConnInfo(r.Context(), "ws", clientID, role)
	ci.loopback = loopbackAddr(r.RemoteAddr)
	if s.auth.Enabled() {
		tok := BearerToken(r.Header.Get("Authorization"))
		if tok == "" {
			tok = r.URL.Query().Get("token")
		}
		ci.setPrincipalToken(tok)
	}
	defer func() {
		ci.closeConn()
		s.hub.remove(ci)
		_ = conn.Close()
		s.connGone(ci)
	}()

	stall := s.stallTimeout
	if stall <= 0 {
		stall = DefaultStallTimeout
	}
	var writeMu sync.Mutex
	send := func(data []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		// A peer that stops reading must not wedge the connection: the
		// write fails after the stall timeout and the connection closes.
		_ = conn.SetWriteDeadline(time.Now().Add(stall))
		return conn.WriteMessage(websocket.TextMessage, data)
	}

	// Writer pump: responses and notifications from the outbound queue.
	done := make(chan struct{})
	ci.bindTransport(func() { _ = conn.Close() }, done)
	go func() {
		defer close(done)
		for {
			data, ok := ci.out.next()
			if !ok {
				return
			}
			if err := send(data); err != nil {
				ci.closeConn()
				return
			}
		}
	}()

	// Reader loop with keepalive.
	_ = conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	})
	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()
	go func() {
		for {
			select {
			case <-ticker.C:
				writeMu.Lock()
				err := conn.WriteMessage(websocket.PingMessage, nil)
				writeMu.Unlock()
				if err != nil {
					return
				}
			case <-done:
				return
			case <-r.Context().Done():
				return
			}
		}
	}()

	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			break
		}
		if len(data) == 0 || len(data) > maxRequestBytes {
			continue
		}
		req, rerr := jsonrpc.ParseRequest(data)
		if rerr != nil {
			if !ci.Send(mustJSON(jsonrpc.NewErrorResponse(nil, rerr)), kindResponse) {
				break
			}
			continue
		}
		// Responses travel through the same ordered queue as durable
		// notifications; they are never dropped (a stalled connection is
		// closed instead).
		if !s.dispatch(ci, req, func(resp *jsonrpc.Response) bool {
			return ci.Send(mustJSON(resp), kindResponse)
		}) {
			break
		}
	}
	ci.drainOrdered()
	ci.closeConn()
	<-done
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return []byte(`{"jsonrpc":"2.0","id":null,"error":{"code":-32603,"message":"encode failure"}}`)
	}
	return b
}
