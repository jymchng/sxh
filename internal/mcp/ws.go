package mcp

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// wsTransport speaks JSON-RPC over a WebSocket (entry type "ws", the
// "mcp" subprotocol): one text frame per message, as Claude Code's
// WebSocket transport.
type wsTransport struct {
	url     string
	headers map[string]string
	client  *http.Client

	conn    *websocket.Conn
	writeMu sync.Mutex

	doneCh chan struct{}
	once   sync.Once
	mu     sync.Mutex
	endErr error
}

func newWSTransport(url string, headers map[string]string, client *http.Client) *wsTransport {
	return &wsTransport{url: url, headers: headers, client: client, doneCh: make(chan struct{})}
}

func (t *wsTransport) fail(err error) {
	t.once.Do(func() {
		t.mu.Lock()
		t.endErr = err
		t.mu.Unlock()
		if t.conn != nil {
			_ = t.conn.Close()
		}
		close(t.doneCh)
	})
}

func (t *wsTransport) start(handle func([]byte)) error {
	d := websocket.Dialer{Subprotocols: []string{"mcp"}, HandshakeTimeout: 30 * time.Second, Proxy: http.ProxyFromEnvironment}
	if t.client != nil {
		if tr, ok := t.client.Transport.(*http.Transport); ok && tr != nil {
			d.TLSClientConfig, d.Proxy = tr.TLSClientConfig, tr.Proxy
		}
	}
	h := http.Header{}
	for k, v := range t.headers {
		h.Set(k, v)
	}
	conn, _, err := d.Dial(t.url, h)
	if err != nil {
		t.fail(err)
		return err
	}
	conn.SetReadLimit(maxMessageBytes)
	t.conn = conn
	go func() {
		for {
			_, msg, err := conn.ReadMessage()
			if err != nil {
				if websocket.IsCloseError(err, websocket.CloseNormalClosure) {
					err = nil
				}
				t.fail(err)
				return
			}
			handle(msg)
		}
	}()
	return nil
}

func (t *wsTransport) send(ctx context.Context, msg []byte) error {
	select {
	case <-t.doneCh:
		return errors.New("mcp: connection closed")
	default:
	}
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	if dl, ok := ctx.Deadline(); ok {
		_ = t.conn.SetWriteDeadline(dl)
	} else {
		_ = t.conn.SetWriteDeadline(time.Time{})
	}
	if err := t.conn.WriteMessage(websocket.TextMessage, msg); err != nil {
		t.fail(err)
		return err
	}
	return nil
}

func (t *wsTransport) setProtocolVersion(string) {}

func (t *wsTransport) close() error {
	if t.conn != nil {
		t.writeMu.Lock()
		_ = t.conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
		t.writeMu.Unlock()
	}
	t.fail(nil)
	return nil
}

func (t *wsTransport) done() <-chan struct{} { return t.doneCh }

func (t *wsTransport) err() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.endErr
}
