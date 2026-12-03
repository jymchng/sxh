package client_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/sxh-io/sxh/pkg/client"
)

// The examples in this file talk to a real sxh-daemon and are compiled but not
// run. See example_http_test.go for examples that run against an
// in-process fake daemon.

// Connect to the daemon over its Unix socket, check its health and close
// the connection.
func ExampleDialUnix() {
	ctx := context.Background()
	c, err := client.DialUnix(ctx, "/home/me/.local/share/sxh/sxh.sock", client.Options{
		ClientID: "my-tool", // stable identity for session attachments
		Token:    "",        // bearer token, only for daemons with auth.tokens
	})
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()

	health, err := c.Health(ctx)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(health["status"])
}

// Connect over WebSocket, which supports live event push like the Unix
// socket does.
func ExampleDialWS() {
	ctx := context.Background()
	c, err := client.DialWS(ctx, "ws://127.0.0.1:7600/ws", client.Options{Token: "secret"})
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()
}

// The whole life of a request: create a session, attach, submit a turn,
// follow the session's events and approve a tool call when the daemon
// asks for permission.
func Example() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	c, err := client.DialUnix(ctx, "/home/me/.local/share/sxh/sxh.sock", client.Options{})
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()

	// session.create is idempotent for a given key.
	sess, err := c.SessionCreate(ctx, "refactor", "/home/me/project", "create-refactor-1")
	if err != nil {
		log.Fatal(err)
	}
	sessionID := sess["id"].(string)

	// Approver implies controller: it may submit turns and resolve approvals.
	if _, err := c.SessionAttach(ctx, sessionID, "approver"); err != nil {
		log.Fatal(err)
	}

	// Subscribe before submitting so no event of the turn is missed.
	var latest struct {
		Sequence int64 `json:"sequence"`
	}
	if err := c.Do(ctx, "events.latest", map[string]any{"session_id": sessionID}, &latest); err != nil {
		log.Fatal(err)
	}
	stream, err := c.Subscribe(ctx, sessionID, latest.Sequence, 128)
	if err != nil {
		log.Fatal(err)
	}
	defer stream.Unsubscribe()

	if _, err := c.TurnSubmit(ctx, sessionID, "add a unit test for parser.go", "turn-1"); err != nil {
		log.Fatal(err)
	}

	for {
		env, ok := stream.Next(ctx)
		if !ok {
			return // stream closed or ctx done
		}
		switch env.Type {
		case "permission.requested":
			var p struct {
				ApprovalID string `json:"approval_id"`
				Tool       string `json:"tool"`
			}
			if err := json.Unmarshal(env.Payload, &p); err != nil {
				log.Fatal(err)
			}
			fmt.Println("approving", p.Tool)
			if _, err := c.Approve(ctx, p.ApprovalID, "looks fine"); err != nil {
				log.Fatal(err)
			}
		case "turn.completed", "turn.failed", "turn.cancelled", "turn.interrupted":
			fmt.Println("turn ended:", env.Type)
			return
		}
	}
}

// Subscribe from a saved cursor and detect gaps. Durable events carry a
// strictly increasing per-session Sequence; ephemeral ones have Sequence 0.
func ExampleClient_Subscribe() {
	ctx := context.Background()
	c, err := client.DialUnix(ctx, "/home/me/.local/share/sxh/sxh.sock", client.Options{})
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()

	last := int64(41) // persisted by the caller from a previous run
	stream, err := c.Subscribe(ctx, "ses_123", last, 256)
	if err != nil {
		log.Fatal(err)
	}
	defer stream.Unsubscribe()

	for {
		env, ok := stream.Next(ctx)
		if !ok {
			return
		}
		if env.Sequence == 0 {
			continue // ephemeral progress signal (message.delta, ...)
		}
		if env.Sequence != last+1 {
			// The local buffer overflowed: backfill the durable log.
			var page struct {
				Events []json.RawMessage `json:"events"`
				Cursor int64             `json:"cursor"`
			}
			err := c.Do(ctx, "events.replay", map[string]any{
				"session_id": "ses_123", "after": last, "limit": 500,
			}, &page)
			if err != nil {
				log.Fatal(err)
			}
			// ... process page.Events, then continue from page.Cursor.
		}
		last = env.Sequence
		fmt.Println(env.Sequence, env.Type)
	}
}

// Resolve pending approvals. Approving or denying requires an attachment
// with the approver (or admin) role on the approval's session.
func ExampleClient_Approve() {
	ctx := context.Background()
	c, err := client.DialUnix(ctx, "/home/me/.local/share/sxh/sxh.sock", client.Options{})
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()

	if _, err := c.SessionAttach(ctx, "ses_123", "approver"); err != nil {
		log.Fatal(err)
	}
	var list struct {
		Approvals []struct {
			ID   string `json:"id"`
			Tool string `json:"tool"`
		} `json:"approvals"`
	}
	err = c.Do(ctx, "permission.list", map[string]any{"session_id": "ses_123", "state": "PENDING"}, &list)
	if err != nil {
		log.Fatal(err)
	}
	for _, a := range list.Approvals {
		if a.Tool == "execute_shell" {
			if _, err := c.Deny(ctx, a.ID, "no shell today"); err != nil {
				log.Fatal(err)
			}
			continue
		}
		if _, err := c.Approve(ctx, a.ID, ""); err != nil {
			log.Fatal(err)
		}
	}
}

// Handle protocol errors: the *client.RPCError carries the JSON-RPC code.
func ExampleIsNotFound() {
	ctx := context.Background()
	c, err := client.DialUnix(ctx, "/home/me/.local/share/sxh/sxh.sock", client.Options{})
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()

	var out map[string]any
	err = c.Do(ctx, "session.get", map[string]any{"session_id": "ses_missing"}, &out)
	var rpcErr *client.RPCError
	switch {
	case client.IsNotFound(err):
		fmt.Println("no such session")
	case errors.As(err, &rpcErr):
		fmt.Println("daemon refused:", rpcErr.Code, rpcErr.Message)
	case errors.Is(err, client.ErrClosed):
		fmt.Println("connection lost")
	case err != nil:
		log.Fatal(err)
	}
}
