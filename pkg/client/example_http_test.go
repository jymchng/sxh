package client_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"time"

	"github.com/sxh-io/sxh/pkg/client"
)

// fakeDaemon is a minimal in-process JSON-RPC server over HTTP, enough to
// run the examples below deterministically without an sxh-daemon.
func fakeDaemon() *httptest.Server {
	types := []string{"", "session.created", "turn.started"}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				After int64 `json:"after"`
			} `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)

		resp := map[string]any{"jsonrpc": "2.0", "id": req.ID}
		switch req.Method {
		case "runtime.health":
			resp["result"] = map[string]any{"status": "ok"}
		case "session.create":
			resp["result"] = map[string]any{"id": "ses_demo", "status": "ACTIVE"}
		case "session.get":
			resp["error"] = map[string]any{"code": -32001, "message": "session not found"}
		case "events.replay":
			var evs []any
			for seq := req.Params.After + 1; seq <= 2; seq++ {
				evs = append(evs, map[string]any{
					"id": fmt.Sprintf("evt_%d", seq), "type": types[seq],
					"version": 1, "session_id": "ses_demo", "sequence": seq,
					"occurred_at": time.Unix(0, 0).UTC(), "payload": map[string]any{},
				})
			}
			resp["result"] = map[string]any{"events": evs, "cursor": 2}
		default:
			resp["result"] = map[string]any{}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
}

// Over HTTP the SDK posts each call to /rpc. DialHTTP verifies the daemon
// with a runtime.health call before returning.
func ExampleDialHTTP() {
	srv := fakeDaemon()
	defer srv.Close()

	ctx := context.Background()
	c, err := client.DialHTTP(ctx, srv.URL, client.Options{ClientID: "example"})
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()

	health, err := c.Health(ctx)
	if err != nil {
		log.Fatal(err)
	}
	sess, err := c.SessionCreate(ctx, "demo", "/tmp/demo", "key-1")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(c.ClientID(), health["status"], sess["id"])
	// Output: example ok ses_demo
}

// Protocol errors are returned as *RPCError; IsNotFound matches the
// not-found code.
func ExampleRPCError() {
	srv := fakeDaemon()
	defer srv.Close()

	ctx := context.Background()
	c, err := client.DialHTTP(ctx, srv.URL, client.Options{})
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()

	var out map[string]any
	err = c.Do(ctx, "session.get", map[string]any{"session_id": "ses_missing"}, &out)
	fmt.Println(err)
	fmt.Println(client.IsNotFound(err))
	// Output:
	// rpc -32001: session not found
	// true
}

// Over HTTP, Subscribe polls events.replay; cancel the context to stop the
// poller. Events arrive in sequence order and the cursor tracks the
// highest sequence delivered.
func ExampleEventStream_Next() {
	srv := fakeDaemon()
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	c, err := client.DialHTTP(ctx, srv.URL, client.Options{})
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()

	stream, err := c.Subscribe(ctx, "ses_demo", 0, 16)
	if err != nil {
		log.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		env, ok := stream.Next(ctx)
		if !ok {
			log.Fatal("stream ended early")
		}
		fmt.Println(env.Sequence, env.Type)
	}
	fmt.Println("cursor:", stream.Cursor())
	// Output:
	// 1 session.created
	// 2 turn.started
	// cursor: 2
}
