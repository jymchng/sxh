# Transport security

The daemon speaks the same protocol over three transports. They differ
in who can reach them and how a caller is authenticated.

| Transport | Default | Reachable by | Authentication |
|---|---|---|---|
| Unix socket (`socket.path`) | on | the daemon's user only (socket mode `0600`, see [Unix socket](#unix-socket)) | none without `auth.tokens` (admin); with tokens, anonymous is observer and `runtime.auth` upgrades |
| HTTP `POST /rpc` and WebSocket `GET /ws` (`http.listen`) | **off** | every local process, every local user, and web pages in a local browser | **bearer token on every request**, plus Host and Origin checks |

The Unix socket is the local transport: `sxh` (UI and subcommands) and
`client.DialUnix` use it and need no configuration. Enable HTTP only for
a client that cannot use a Unix socket (a remote machine, a browser):

```json
{ "http": { "enabled": true } }
```

Capability string: `http_auth_token` in `runtime.capabilities.features`
(the HTTP and WebSocket transports require a token and the daemon
generates one when `auth.tokens` is empty).

`runtime.capabilities.transports` lists what this daemon serves:
`["unix"]`, plus `"http"` and `"ws"` only when `http.enabled` is set.

## Unix socket

The Unix socket has no handshake token. Without `auth.tokens`, whoever
can connect to it is `admin`. **File modes are the trust boundary**, so
the daemon sets them itself and does not rely on the umask:

| Path | Mode | Why |
|---|---|---|
| `socket.path` | `0600` | connecting needs write permission on the socket: only the daemon's user can |
| the runtime directory (default home of the socket) | `0700`, owned by the daemon's user, verified | see [Runtime directory](#runtime-directory) |
| `data_dir`, `artifacts.dir`, and the directories of `database.path` and `socket.path` when the daemon creates them | `0700` | holds the socket, the database, the token file, artifacts, process logs, plans |
| `database.path` and its `-wal`, `-shm` and `.lock` files | `0600` | every conversation is in the database |
| `<data_dir>/http.token` | `0600` | the HTTP bearer token |

The socket never exists with a wider mode: it is bound inside a new
`0700` directory next to its final path, set to `0600` there, and then
renamed into place. (When the path is too long for that, it is bound
directly under a temporary restrictive umask.)

### Runtime directory

By default the socket is `<runtime dir>/sxh.sock`. The runtime directory
is the first of `$SXH_RUNTIME_DIR/<id>`, `$XDG_RUNTIME_DIR/sxh/<id>`,
`<temp dir>/sxh-<uid>/<id>` and `<data_dir>/run` that passes the
ownership, mode and symlink checks described in
[configuration.md](../configuration.md#runtime-directory). A directory
that fails is never used; the daemon logs why and tries the next one.

Capability string: `runtime_dir` in `runtime.capabilities.features`. The
result of `runtime.capabilities` then carries:

```json
"runtime": {
  "dir": "/run/user/1000/sxh/3f9a1c2e",
  "source": "XDG_RUNTIME_DIR",
  "socket": "/run/user/1000/sxh/3f9a1c2e/sxh.sock",
  "refused": [
    {"dir": "/custom/3f9a1c2e", "source": "SXH_RUNTIME_DIR",
     "reason": "'/custom' is owned by another user (owner 0:0, mode 0700) — use a private directory (SXH_RUNTIME_DIR / XDG_RUNTIME_DIR), or pass --socket"}
  ]
}
```

| Field | Meaning |
|---|---|
| `dir` | directory of the socket |
| `source` | `SXH_RUNTIME_DIR`, `XDG_RUNTIME_DIR`, `tmp`, `data_dir`, or `explicit` when the socket path was configured |
| `socket` | the socket path the daemon listens on |
| `refused` | candidates tried before `dir`, in order, each with a one-line `reason` (empty array when none) |

**Clients and the previous socket path.** Until this change the socket was
`<data_dir>/sxh.sock`. A client without a configured path uses the socket
in the runtime directory; when nothing listens there and a daemon answers
at `<data_dir>/sxh.sock`, it connects to that one.

**Stale sockets.** A socket file is removed only after a connection
attempt shows that nobody listens on it. A live socket makes the daemon
exit ("socket in use by another daemon"), and a path that is not a socket
is never deleted.

**Existing installations.** At every start the daemon tightens what an
older version created with wider modes (a `0755` data directory, a
`0644` database):

- `data_dir` and `artifacts.dir` are set to `0700`, and so are the
  database and socket directories when they lie inside `data_dir`;
- the database, WAL, SHM and lock files are set to `0600`;
- only paths **owned by the daemon's user** are changed. The daemon
  never changes the mode of a path that belongs to another user.

**Directories the daemon does not make private.** A `WARN` at startup
(`STATE DIRECTORY IS WRITABLE BY OTHER USERS`, with the `path`) reports
a state directory that other users can write to and that the daemon
left alone, because it belongs to another user, or because it is a
database or socket directory outside `data_dir` (a directory you chose,
which may hold other things). The daemon still starts, and its own
files in that directory are still `0600`. The risk is that someone who
can write to the directory can delete or replace the socket and the
database in it: put their own socket there and act as the daemon towards
your clients (receiving your prompts), or destroy the conversations.
A sticky directory such as `/tmp` does not have this problem and is not
reported. The fix is a directory owned by the daemon's user with mode
`0700`.

To let another user control the daemon, do not widen these modes:
enable HTTP with `auth.tokens` and give that user a token with the role
they need.

## Why the checks exist

A TCP port on `127.0.0.1` is not private. Any process of any local user
can connect to it, and so can JavaScript on any web page open in a
browser on the machine: a page can `fetch("http://127.0.0.1:7600/rpc",
{method: "POST", body: ...})` without the user noticing. A caller that
reaches the protocol as admin can create a session, submit a turn and
approve its own tool calls, which is code execution as the daemon's
user. The gate below closes each path.

## The gate

Every request passes these checks, in this order, before any handler
runs. They apply to `/rpc`, to the `/ws` upgrade, and to `/healthz`,
`/metrics` and `/`.

| # | Check | Refusal | Body `error` |
|---|---|---|---|
| 1 | **Host.** The `Host` header names a loopback host (`localhost`, `127.0.0.0/8`, `::1`), the host of `http.listen` (when it is a specific address, not a wildcard), or an entry of `http.allowed_hosts`. | `403` | `host not allowed` |
| 2 | **Origin.** A request that carries an `Origin` header is refused unless the value is listed in `http.allowed_origins` (exact string match, for example `https://app.example`; no wildcard, and `null` never matches). | `403` | `origin not allowed` |
| 3 | **Token.** `Authorization: Bearer <token>` holds a valid token. | `401` with `WWW-Authenticate: Bearer realm="sxh"` | `bearer token required` or `invalid token` |
| 4 | **Content type** (`POST /rpc` only). `Content-Type` is `application/json` (parameters such as `charset` are allowed). | `415` | `Content-Type must be application/json` |

A refusal is a JSON object `{"error": "<reason>", "status": <code>}`.
It never contains the token or any part of it. The daemon logs refusals
at `info` level (`http request refused`, with status, reason, method,
path and remote address, never credentials), rate-limited to a burst of
5 and then one line per 10 seconds; the next line carries the number of
suppressed refusals.

What each check stops:

- **Host** stops DNS rebinding. An attacker's page on `evil.example` can
  make `evil.example` resolve to `127.0.0.1` and then read responses as
  "same origin"; its requests still carry `Host: evil.example`.
- **Origin** stops cross-site requests. Browsers attach `Origin` to
  every cross-site `POST` and to every WebSocket upgrade (which is not
  subject to CORS at all). Non-browser clients send no `Origin` and are
  not affected. The daemon's own address is not an allowed origin unless
  listed.
- **Token** stops other local users and processes, and is what
  authenticates a remote client.
- **Content type** removes the "simple request" path: a browser can send
  `text/plain`, form and multipart bodies cross-site without a
  preflight, but `application/json` (and the `Authorization` header)
  always needs one, and the daemon grants preflights to
  `http.allowed_origins` only.

### Browser clients

For an origin listed in `http.allowed_origins` the daemon answers the
CORS preflight (`OPTIONS` with `Access-Control-Request-Method`) with
`204`, `Access-Control-Allow-Origin: <that origin>`,
`Access-Control-Allow-Methods: GET, POST` and
`Access-Control-Allow-Headers: Authorization, Content-Type, X-Sxh-Client`,
and adds `Access-Control-Allow-Origin` to the responses. The preflight
itself carries no token; the request that follows does. Browsers cannot
set headers on a WebSocket upgrade, so `/ws` also accepts the token as a
query parameter, `ws://host/ws?token=<token>`. `/rpc` does not. A token
in a URL can end up in logs and history: prefer the header wherever the
client can set it.

## Tokens

- **`auth.tokens` configured** (or `SXH_AUTH_TOKEN`): a request needs
  one of those tokens and gets its role (`observer`, `controller`,
  `approver`, `admin`). There is no anonymous HTTP or WebSocket
  connection. No token file is written.
- **No `auth.tokens`** (the default): the daemon generates a random
  256-bit token at startup and requires it. Its role is `admin`.

### The token file

The generated token is stored in `<data_dir>/http.token` (default
`~/.local/share/sxh/http.token`): one line, the token, file mode `0600`.

- The file is written atomically (temporary file in the same directory,
  then rename) and **reused across restarts**, so a client configured
  once keeps working.
- An existing file is reused only if it is a regular file that only its
  owner can access and holds a well-formed token; otherwise it is
  replaced by a new token.
- To rotate the token, stop the daemon, delete the file and start it
  again.
- The file is removed at startup when `auth.tokens` are configured or
  `http.insecure_no_auth` is set, so a stale token is never left behind.
- The daemon logs the path (`token_file`) when the transport starts,
  never the token.

### How a client finds the token

- By hand: `curl -H "Authorization: Bearer $(cat ~/.local/share/sxh/http.token)" -H 'Content-Type: application/json' -d '{"jsonrpc":"2.0","id":1,"method":"runtime.health","params":{}}' http://127.0.0.1:7600/rpc`
- Go SDK (`pkg/client`), `DialHTTP` and `DialWS`, in this order:
  1. `Options.Token`;
  2. `Options.TokenFile` (an error if it cannot be read);
  3. for a **loopback URL only**, `client.DefaultTokenFile()`:
     `$SXH_DATA_DIR/http.token`, or `~/.local/share/sxh/http.token`.
     The local token is never sent to a non-loopback host on its own.

  So `client.DialWS(ctx, "ws://127.0.0.1:7600/ws", client.Options{})`
  works for the daemon's user without configuration. A refusal is a
  `*client.HTTPStatusError` with the status code and the reason.
- Prometheus: `authorization: { credentials_file: <data_dir>/http.token }`.

## Listen address

- **Loopback** (`127.0.0.1`, `localhost`, `::1`): the default. Token
  from `auth.tokens` or the token file.
- **Anything else** (`0.0.0.0:7600`, `:7600`, a LAN address): the daemon
  **refuses to start** unless `auth.tokens` are configured. The
  generated token is for local use only. Clients then reach the daemon
  under a name or address that is not loopback, so list it in
  `http.allowed_hosts` unless it is the literal listen address. The
  transport is plain HTTP: put TLS (a reverse proxy or a tunnel) in
  front of it; a bearer token over an untrusted network is readable by
  anyone on the path.

## Opting out: `http.insecure_no_auth`

```json
{ "http": { "enabled": true, "insecure_no_auth": true } }
```

This turns check 3 off: every request is `admin` without a token. The
Host, Origin and content-type checks stay on, so web pages are still
refused, but **every local user and process controls the daemon**. Use
it only on a single-user machine or inside a container.

- The daemon logs a `WARN` at startup:
  `HTTP TRANSPORT AUTHENTICATION IS DISABLED (http.insecure_no_auth)`.
- It is refused on a non-loopback listen address, with or without
  `auth.tokens`: the daemon does not start.

## Auxiliary endpoints

`/healthz`, `/metrics` and `/` pass the same gate, including the token.
`/metrics` exposes counters and gauges only (no session contents), but
their names and values describe the daemon's activity, so it is not
public either. `runtime.health` over the Unix socket is the
unauthenticated local liveness probe.

## Configuration summary

| Key | Env | Default | Meaning |
|---|---|---|---|
| `http.enabled` | `SXH_HTTP_ENABLED` | `false` | serve HTTP and WebSocket |
| `http.listen` | `SXH_HTTP_LISTEN` | `127.0.0.1:7600` | listen address |
| `http.allowed_hosts` | `SXH_HTTP_ALLOWED_HOSTS` (comma-separated) | `[]` | extra accepted `Host` values: `name` (any port) or `name:port` |
| `http.allowed_origins` | `SXH_HTTP_ALLOWED_ORIGINS` (comma-separated) | `[]` | accepted `Origin` values, `scheme://host[:port]`, exact match |
| `http.insecure_no_auth` | `SXH_HTTP_INSECURE_NO_AUTH` | `false` | no token (loopback only) |
| `auth.tokens` | `SXH_AUTH_TOKEN` (adds one admin token) | `{}` | token to role map |

## Limits

- A bearer token on loopback is sent in clear text to whatever process
  listens on the port. If the daemon is not running, another local user
  can bind the port and collect the token from a client that connects.
  The Unix socket does not have this weakness; prefer it locally.
- There is no TLS and no per-client token issuance or expiry.
- The Unix socket is not covered by the gate; it relies on the file
  modes described under [Unix socket](#unix-socket). `root` and the
  daemon's own user can always connect.
- Files the daemon's tools write into a workspace keep the modes the
  tool or the umask gives them; only the daemon's own state is private.
