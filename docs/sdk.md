# Go SDK (`pkg/client`)

`github.com/sxh-io/sxh/pkg/client` is the Go client of the sxh protocol
([protocol.md](protocol.md)). It holds no daemon logic: it dials, calls
methods, follows event streams and, when asked to, reconnects.

## First request

Start the daemon with `sxh daemon start`. It prints the socket path; use that
path for the following program. If a daemon is already running, use its
configured socket path. Do not assume the path is always under the data
directory: see [runtime directory](daemon-settings.md#runtime-directory).

In a Go module that depends on `github.com/sxh-io/sxh`, save this as
`main.go`:

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/sxh-io/sxh/pkg/client"
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: health SOCKET_PATH")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	c, err := client.DialUnix(ctx, os.Args[1], client.Options{
		ClientID: "health-example",
		Token:    os.Getenv("SXH_AUTH_TOKEN"),
	})
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()

	health, err := c.RuntimeHealth(ctx)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("status=%s version=%s database=%t\n", health.Status, health.Version, health.Database)
}
```

Run `go run . /path/to/sxh.sock`. Set `SXH_AUTH_TOKEN` when the daemon
requires a token; the default local Unix socket does not require one. This
checks the daemon only: it does not create a session or submit a prompt.
See [transport security](protocol/transport.md) for authentication and
[troubleshooting](troubleshooting.md) if the connection fails.

## Connect

```go
c, err := client.DialUnix(ctx, socketPath, client.Options{
	ClientID:       "my-tool",        // stable identity: attachments survive reconnects
	Token:          os.Getenv("SXH_AUTH_TOKEN"), // auth-enabled daemons only
	RequestTimeout: 30 * time.Second, // deadline for calls whose ctx has none (0 = none)
})
if err != nil {
	return err
}
defer c.Close()
```

`DialWS` (`ws://host/ws`) and `DialHTTP` (polling, no live push) take the
same options. Both transports are off in the daemon by default
(`daemon.http.enabled`) and need a bearer token: `Options.Token`, else
`Options.TokenFile`, else, for a loopback URL, the daemon's generated
token in `client.DefaultTokenFile()` (`$SXH_DATA_DIR/http.token`,
`$SXH_CONFIG_DIR/http.token` or `~/.sxh/http.token`). A refused request is a
`*client.HTTPStatusError` (401, 403 or 415); see
[transport security](protocol/transport.md). `c.Done()` is closed when the client can no longer be used;
`c.Err()` then says why (`ErrClosed` after `Close`, an error matching
`ErrConnectionLost` when the transport failed).

## Call methods

Every method is reachable through `c.Do(ctx, method, params, &result)`.
Typed helpers decode into the SDK's own structs:

| Area | Helpers |
|---|---|
| runtime | `RuntimeHealth`, `RuntimeStatus`, `Capabilities` (`Has(feature)`, `HasMethod`) |
| sessions | `SessionCreateWith`, `SessionGet`, `SessionList`, `SessionConfigure`, `Attach`, `Detach` |
| turns | `TurnSubmitWith` (`SubmitOptions{IdempotencyKey, Queue, Effort}`), `TurnGet`, `TurnList`, `TurnCancelTyped`, `TurnQueueList`, `TurnQueueRemove` |
| conversation | `ConversationList`, `ConversationGet`, `ConversationHistory` |
| events | `Subscribe`, `EventsReplay`, `EventsLatest` |
| permissions | `PermissionList`, `PermissionGet`, `PermissionDecide` |
| workers, tools | `WorkerList`, `ToolsList` |
| models, usage | `ModelList`, `SessionUsage`, `RuntimeUsage` ([protocol/models.md](protocol/models.md)) |
| more | `SubscribeAll`, `AgentCancelAll`, `ScheduleMove`, `SandboxStatus`, `GoalSet`/`GoalGet`/`GoalClear`, `MCPList` and the other `MCP*`, `PluginList`/`PluginEnable`/`PluginDisable`/`PluginValidate`, `Workflow*`, `Profiles*` |
| session sockets | `DialSession`, `SessionSocketDialer` ([protocol/transport.md](protocol/transport.md#session-sockets)) |

Methods without a typed helper, such as `agent.autofix_pr`,
`permission.auto_mode.setup.*` and `runtime.heapdump`, go through `Do`.

The first helpers (`Health`, `SessionCreate`, `SessionAttach`,
`TurnSubmit`, `TurnCancel`, `Approve`, `Deny`) still return
`map[string]any` for source compatibility.

Protocol errors are `*client.RPCError{Code, Message, Data}`; test them
with `client.IsNotFound`, `client.IsConflict` or `errors.As`.

```go
sess, _ := c.SessionCreateWith(ctx, client.CreateOptions{Name: "demo", WorkspacePath: dir})
_, _ = c.Attach(ctx, sess.ID, "controller")
_, _ = c.SessionConfigure(ctx, sess.ID, client.ConfigureOptions{Model: client.String("luna"), Effort: client.String(client.EffortHigh)})
tr, _ := c.TurnSubmitWith(ctx, sess.ID, "fix the tests", client.SubmitOptions{Effort: client.EffortMax})
```

## Follow events

```go
st, err := c.Subscribe(ctx, sess.ID, cursor, 1024)
for {
	env, ok := st.Next(ctx)
	if !ok {
		break // st.Err(): nil after Unsubscribe/Close, else *StreamClosedError{Cursor}
	}
	switch p := mustDecode(env).(type) {
	case *client.DeltaEvent: // message.delta / agent.thinking (ephemeral)
	case *client.TurnEvent: // turn.*
	case *client.UsageRecordedEvent: // tokens, cost, session_totals
	}
}

func mustDecode(env client.Envelope) any { v, _ := client.DecodeEvent(env); return v }
```

- Durable envelopes have `Sequence > 0` and arrive exactly once, in
  order: the stream drops duplicates, backfills gaps through
  `events.replay` (`seq != last+1`), and resubscribes from its cursor
  when the server ends a subscription.
- Ephemeral envelopes (`Sequence == 0`) are best effort and may be
  dropped when the consumer is slow (`st.Dropped()`).
- A stream that cannot continue ends with `*StreamClosedError`; resume
  with `Subscribe(ctx, sessionID, err.Cursor, …)`.
- `DecodeEvent` returns a typed pointer for every known event type and
  the raw payload (`json.RawMessage`) for types it does not know.

## Reconnect (opt-in)

A plain `Client` is one connection; when it drops, calls fail and
streams end. `OpenSessionStream` adds reconnection for one session:

```go
s, err := client.OpenSessionStream(ctx, nil, client.SessionStreamOptions{
	SessionID: sessionID,
	Role:      "controller", // attach now and after every reconnect ("" = don't attach)
	Cursor:    lastSeenSequence,
	Reconnect: true,
	Dial:      client.UnixDialer(socketPath, client.Options{ClientID: "my-tool"}),
	Backoff:   client.Backoff{Initial: 100 * time.Millisecond, Max: 5 * time.Second},
})
defer s.Close()
for env := range s.C {
	switch env.Type {
	case client.EventClientDisconnected, client.EventClientReconnected, client.EventClientBackfilled:
		// synthetic, Sequence 0, payload client.ClientEvent
	default:
		// daemon events, durable ones exactly once and in order
	}
}
err = s.Err() // nil after Close
```

On a lost connection the stream:

1. emits `client.disconnected {cursor, reason}`;
2. redials with `Dial`, waiting `Backoff.Delay(n)` before attempt `n`
   (`MaxAttempts` > 0 gives up after that many failures);
3. re-attaches with the same `ClientID` and `Role`, runs `OnReconnect`
   (e.g. to re-attach other sessions), reads `events.latest` and
   subscribes from the last delivered durable sequence;
4. emits `client.reconnected {cursor, attempts}`, then the durable
   events committed while it was away and, when there were any,
   `client.backfilled {from, to, count}` once sequence `to` (the latest
   at reconnect) has been delivered.

A gap that cannot be explained by the connection (a missing sequence
inside one subscription) is filled from `events.replay` and reported
with `client.backfilled` as well. Errors no reconnect can cure (session
not found, attachment denied) end the stream with that error.

`s.Do(ctx, method, params, &out)` runs a call on the current
connection, waiting for a reconnect when needed; `s.Connected(ctx)`
returns the live `*Client`. Calls that fail because the connection
dropped are not retried automatically (not every method is idempotent);
retry `turn.submit` with an `idempotency_key`.

The TUI uses its own reconnect loop (`internal/tui/daemonlink`) over the
plain client; `SessionStream` is for other SDK users.
