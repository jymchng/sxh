# Transport security

The daemon speaks the same protocol over three transports. They differ
in who can reach them and how a caller is authenticated.

| Transport | Default | Reachable by | Authentication |
|---|---|---|---|
| Unix socket (`socket.path`) | on | the daemon's user only (socket mode `0600`, see [Unix socket](#unix-socket)) | none without `auth.tokens` (admin); with tokens, anonymous is observer and `runtime.auth` upgrades |
| HTTP `POST /rpc` and WebSocket `GET /ws` (`http.listen`) | **off** | every local process, every local user, and web pages in a local browser | **bearer token on every request**, plus Host and Origin checks |

The Unix socket is the local transport: `sxh` (UI and subcommands) and
`client.DialUnix` use it and need no configuration (with `auth.tokens`
set they present a token, see [Tokens](#how-a-client-finds-the-token)).
Enable HTTP only for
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

Nobody else can reach the socket before it is `0600`. In a private
directory (a real `0700` directory of the daemon's user, as the verified
runtime directory and the session socket folder) it is bound at its path
and then set to `0600`: no other user can enter the directory meanwhile,
and `ss -xlp` shows the real path, as for Claude Code's sockets. In any
other directory it is bound inside a new `0700` directory next to its
final path, set to `0600` there, and then renamed into place (`ss` then
shows the staging name). When the path is too long for that, it is bound
directly under a temporary restrictive umask.

### Runtime directory

By default the socket is `<runtime dir>/sxh.sock`. The runtime directory
is the first of `$SXH_RUNTIME_DIR/<id>`, `$XDG_RUNTIME_DIR/sxh/<id>`,
`<temp dir>/sxh-<uid>/<id>` and `<data_dir>/run` that passes the
ownership, mode and symlink checks described in
[configuration.md](../daemon-settings.md#runtime-directory). A directory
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

### Session sockets

Capability string: `session_sockets` in `runtime.capabilities.features`
(advertised only when the daemon serves them; `socket.no_session_sockets`
or `SXH_NO_SESSION_SOCKETS=1` turns them off). The Claude Code study and
the lag measurements are in
[docs/cc-parity/session-sockets.md](../cc-parity/session-sockets.md).

Beside the control socket (`sxh.sock`: session list and create, hub,
`events.subscribe_all`, everything else), the daemon serves **one socket
per open session**, so a session that streams a lot never delays another
session's events or answers on a shared connection:

```
<runtime dir>/sxh.sock              control socket
<runtime dir>/s/<short>.sock        one per open session
<data_dir>/sessions/<short>.json    registry file (0600)
<data_dir>/sessions/<short>.<sha256 of the socket path>.key   token file (0600)
```

`<short>` is the first 8 hex digits of the session id (`ses_<hex>`; 8 hex
digits of its SHA-256 for other ids). When `<runtime dir>/s` fails the
runtime directory checks, or a socket name would not fit 103 bytes, the
temp folder `<temp dir>/sxh-<uid>/<id>/s` is used. When the name is held
by a live socket (or by a file that is not a socket) the session gets the
moved-aside name `<short>-<8 hex>.sock`; dead moved-aside siblings and
every dead socket, registry and key file of a session that is no longer
open are removed (sockets of open sessions are bound again: see
[across restarts](#session-sockets-across-restarts)).
The folder is `0700`, the sockets `0600`, bound the same way as the
control socket.

**Opening.** `session.attach` (on any connection) opens the socket of a
session that is not archived; its result carries two extra fields:

| Field | Meaning |
|---|---|
| `socket_path` | the session's socket |
| `socket_token` | 32 hex digits the connection's first line presents |

`session.get` carries `socket_path` while the socket is open. Older
daemons send neither: clients keep using the control socket.

**Closing.** The socket, its registry and key files are removed when the
session is archived or deleted, when nobody has been connected to it for
60 seconds (`session.attach` opens it again), and when the daemon stops
(`sxh daemon stop`, SIGTERM, `runtime.shutdown`). Connections to it are
closed then; a client re-attaches on the control socket to get the new
path. A daemon **restart** keeps them (next section).

**Authentication.** The first complete line a session socket reads must
be a `runtime.auth` request with `{"token": "<socket_token>"}` (or a
token of `auth.tokens`, which gives that token's role). The answer is
`{"role": "...", "session_id": "..."}`. A blank line, an unparseable
line, any other request, a notification or a wrong token closes the
connection **without an answer**, and so does a connection that sends no
complete line within 30 seconds (Claude Code's messaging socket rule).
After that the connection has the control socket's role rules: anonymous
role, attachments.

**Scope.** A session socket serves its session only. Every request must
name it (`session_id`, or a `turn_id`, `execution_id`, `approval_id` or
`item_id` of that session; every other `*_session_id` field must name it
too). `runtime.health`, `runtime.capabilities`, `runtime.auth` and
`events.unsubscribe` are always allowed. `session.create`, `session.list`,
`session.delete`, `session.overview`, `session.tree`, `session.peers`,
`session.send_message`, `events.subscribe_all`, `events.unsubscribe_all`,
`runtime.shutdown`, `runtime.restart`, `runtime.keys` and
`runtime.heapdump` are never served there. A refused request gets
`-32000` with "this socket serves session <id> only: ... (use the control
socket)".

**Registry file** (Claude Code's `~/.claude/sessions/<pid>.json`):
`{pid, session_id, cwd, started_at, version, kind, socket_path, name,
status, waiting_for?, updated_at}`; `pid` is the daemon's, `status` is
`busy` (a turn runs), `waiting` (`waiting_for: "approval"`, and Claude
Code's `waitingFor: "permission prompt"`, or `"sandbox request"` when
the sandbox asks about a host; `waiting_for: "input needed"` while an
MCP server waits for input) or `idle`,
refreshed every 2 seconds. The same facts are also written under Claude
Code's keys: `sessionId`, `startedAt`, `updatedAt`, `statusUpdatedAt`,
`messagingSocketPath`, `entrypoint: "daemon"` and `nameSource` (`user`
or `derived`). The key file holds
`{token, session_id, socket_path, pid}`.

### Session sockets across restarts

Capability string: `daemon_restart` (with `runtime.restart`). A
session's socket path and token survive a restart of the daemon, so a
client reconnects where it was, as with Claude Code, whose session
sockets are served by per-session processes that outlive its daemon.

**Planned restart** (`sxh daemon restart [-drain 30s]`, `runtime.restart
{drain_ms?}`, SIGHUP to the daemon; autostart upgrades an older running
daemon the same way, and so does the daemon itself, see [Automatic
restarts](#automatic-restarts)): descriptor handover in the manner of
tableflip.

1. The daemon lets running turns finish for up to `drain`; a turn still
   running then is suspended and the successor resumes it (feature
   `turn_resume`, [turns](turns.md#6-turns-across-daemon-restarts)).
   Background shells keep running and the successor adopts them
   (feature `shell_adopt`, [processes](processes.md#background-shells-outlive-the-daemon-feature-shell_adopt-arch-19)).
2. It starts its own binary again (`/proc/self/exe`; an install that
   replaced the file starts the new version) with the same arguments,
   the listening sockets as inherited descriptors and
   `SXH_HANDOVER_FD=3`: fd 3 carries the manifest
   `{v, from_pid, status_fd, sockets: [{fd, kind: control|session, path,
   session_id?, token?, started_at?}], carried_env?, session_keys?}`, fd 4 is a status
   pipe, fd 5.. are the sockets. The successor drops the variable and
   makes the descriptors close-on-exec: nothing reaches the commands it
   runs. The successor's environment is the daemon's, with the
   credential variables of `runtime.restart {env}` set (feature
   `restart_env`; `carried_env` names them, never their values:
   [keys](keys.md)); SIGHUP keeps the environment unchanged.
3. The successor loads its configuration and reports `armed`. A
   successor that exits or stays silent for 30 s aborts the restart: the
   daemon keeps serving and logs why.
4. The daemon stops accepting (the listening sockets stay open in the
   successor: connection attempts queue in their backlog), closes every
   connection gracefully (answers being written are flushed), closes its
   services and exits, releasing the database lock.
5. The successor takes the lock, opens the services, serves the control
   socket and every inherited session socket (same path, same inode,
   same token), rewrites the pid, key and registry files, and reports
   `ready`. A session archived meanwhile loses its socket then.

The socket files never disappear and no connection attempt is refused;
measured: ~0.2 s from request to the successor serving.

**Crash** (kill -9, OOM): the socket files stay on disk with nobody
listening (connections are refused). The next daemon reads the key files
(`0600`) and binds the socket of every session that is still open again,
at the same path with the same token; files of sessions that are gone or
archived are reaped. The TUI starts the daemon again itself when its
socket refuses connections and autostart is on. Turns that were running
are resumed (after a crash once `daemon.workers.respawnDelay` has passed,
at most 19 times per turn, [turns](turns.md#6-turns-across-daemon-restarts)) and background
shells are adopted, as after a planned restart.

**Connections** do not survive a restart: their state (subscriptions,
attachments, queued frames) lives in the daemon process. Clients
reconnect to the same path with the same token, `runtime.auth`,
`session.attach` again and `events.subscribe {cursor}` from the last
durable sequence they saw (no repeat, no gap: `events.replay` fills
what was committed meanwhile). The TUI does so within a 2 s quiet window
without showing anything, and shows "reconnecting" only for longer
outages; the SDK does it with `OpenSessionStream{Reconnect, Dial:
SessionSocketDialer(socket, opts)}`. Older daemons offer no
`daemon_restart`: `sxh daemon restart` says to stop and start, and
clients fall back to the control socket as before.

### Automatic restarts

Capability string: `daemon_auto_restart` (advertised with
`daemon_restart` by a daemon that restarts itself; OWN-101). The daemon
restarts itself with the planned restart above, drain 30 s, once no
turn is running (an `ACTIVE` session), when:

| `reason` | When |
|---|---|
| `settings` | a daemon-level key (`providers`, `daemon`, `apiKeyHelper`, `customHeadersHelper`, `proxyAuthHelper`) changed in the user, flag or managed settings (and drop-ins): the files are checked every second, an edit counts once it stayed the same for one check, and its values are compared as canonical JSON, so formatting and other keys do not count |
| `provider` | the daemon runs without a provider (the `unconfigured` placeholder) and a key appeared that the next daemon detects: checked every 10 s and on a file change (a stored key, `apiKeyHelper`, `ANTHROPIC_API_KEY` or `ANTHROPIC_AUTH_TOKEN` in a settings file's `env`) |
| `binary` | the file at the daemon's executable path is another build (size or modification time changed, stable over two checks 5 s apart) and runs `-version` with a version not older than the running one |

It never restarts for an edit that does not load (the configuration is
kept), never twice for the same change (the successor gets
`SXH_DAEMON_RESTART_TARGET`, which it removes from its environment, and
does not restart for that change again), and never again for a change
whose restart failed. `SXH_DAEMON_AUTO_RESTART=0` in its environment
turns the feature off (not advertised then). A `runtime.restart` that
arrives while an automatic restart is being handed over is refused with
`-32005` "a restart is already under way"; `sxh daemon restart` then
waits for that restart.

Event `runtime.restarting` (ephemeral, sent to every live session):
`{session_id, reason: settings|provider|binary, phase, keys[],
version?, message}`. `phase` is `pending` (a turn runs; sent once),
`restarting` (the hand-over starts), `invalid` (an edit did not load and
is not applied; once per distinct error) or `failed` (the new daemon did
not start; this one keeps serving). `keys` lists the daemon-level keys
that changed (`reason` `settings`), `version` the new binary's
(`binary`). `message` is the line the TUI shows on its notifications
row, for example `sxh-daemon settings changed (providers) · restarting
to apply`, `Provider key found · sxh-daemon restarting to apply`,
`sxh-daemon 0.1.111 installed · restarting to apply`, `sxh-daemon
settings have an error and didn't load · run sxh doctor`.

**Build id.** `runtime.health` also returns `build_id` (the version, `+`,
then the executable's size and modification time in hex:
`0.1.110+2f3a1c0-1883b0c2d1e4f000`) and `executable` (its path, links
resolved) when the daemon knows them. A client (the TUI, `sxh -p`,
`sxh daemon start`) asks a running daemon to restart (`runtime.restart`)
when the file at `executable` is another build than `build_id` names and
`<executable> -version` reports a version not older than the daemon's:
a rebuilt binary with the same version is restarted, a newer client
never downgrades a daemon, and a restart onto the same file is never
asked for. A daemon without `build_id` is restarted when its version is
older than the client's, as before.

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
`~/.sxh/http.token`): one line, the token, file mode `0600`.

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

- By hand: `curl -H "Authorization: Bearer $(cat ~/.sxh/http.token)" -H 'Content-Type: application/json' -d '{"jsonrpc":"2.0","id":1,"method":"runtime.health","params":{}}' http://127.0.0.1:7600/rpc`
- Go SDK (`pkg/client`), `DialHTTP` and `DialWS`, in this order:
  1. `Options.Token`;
  2. `Options.TokenFile` (an error if it cannot be read);
  3. for a **loopback URL only**, `client.DefaultTokenFile()`:
     `$SXH_DATA_DIR/http.token`, else `$SXH_CONFIG_DIR/http.token`, else
     `~/.sxh/http.token` (the `~/.local/share/sxh/http.token` of an older
     daemon is used when the new file does not exist; see
     [storage layout](../cc-parity/claude-storage.md)).
     The local token is never sent to a non-loopback host on its own.

  So `client.DialWS(ctx, "ws://127.0.0.1:7600/ws", client.Options{})`
  works for the daemon's user without configuration. A refusal is a
  `*client.HTTPStatusError` with the status code and the reason.
- Unix socket, when `auth.tokens` is set (an anonymous connection is
  then an observer): `client.DialUnix` sends `runtime.auth` with
  `Options.Token` before it returns, and `sxh` (the terminal client,
  `-p` and the subcommands) passes the `SXH_AUTH_TOKEN` of its own
  environment. A token the daemon does not know is not an error: the
  connection keeps the role it has.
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

`/metrics` series of model usage (HEAD-22), counted from every
`usage.recorded` event and served only here (nothing is pushed):

| Series | Labels | Counts |
|---|---|---|
| `sxh_tokens_total` | `type` (`input`, `output`, `cache_read`, `cache_write`), `model`, `provider`, `session_kind` (`main`, `child`) | tokens |
| `sxh_cost_usd_total` | `model`, `provider`, `session_kind` | US dollars of priced requests |
| `sxh_model_requests_total` | `model`, `provider`, `session_kind` | model requests |

The counters start at zero when the daemon starts.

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
