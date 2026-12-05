# Local IPC: Claude Code 2.1.336 and sxh (session sockets)

Owner requests (2026-12-05): "Claude Code sessions have one .sock per
session, whereas sxh sessions use only 1 .sock; this can cause severe lag.
If Claude Code cannot create the socket in user space it creates it in
/tmp. Verify Claude Code behaviour and align sxh to it", then "make sure
in terms of networking, sxh is completely aligned to Claude Code". This
file covers **all local IPC** (Unix sockets, their directories, key and
registry files). Outbound HTTP, proxies, TLS and sandbox networking are
covered elsewhere.

Owner request (2026-12-05, later): "sxh runs every session in one
daemon, where Claude Code runs a process per session. So session sockets
don't survive a daemon restart; clients reconnect instead. Fix this."
Section 2.1 and the rows marked *restart* below answer it. Follow-up
(same day): running turns and background shells survive a restart and a
crash too (ARCH-18, ARCH-19).

Protocol contract of what sxh does: [docs/protocol/transport.md
"Session sockets"](../protocol/transport.md#session-sockets) and
["Session sockets across restarts"](../protocol/transport.md#session-sockets-across-restarts);
configuration: [docs/configuration.md "Runtime
directory"](../configuration.md#runtime-directory). Requirement: ARCH-15
(and ARCH-12..14).

## 1. Evidence

Claude Code 2.1.336 (`~/.local/share/claude/versions/2.1.336`), read from
a `strings` dump of the binary (minified bundle function names below) and
from the live state of this machine (uid 1002) on 2026-12-05.

Live sockets (`ss -xlp`, trimmed):

```
/tmp/cc-daemon-1002/86805ee3/control.sock        pid 934279  claude daemon run
/tmp/cc-daemon-1002/86805ee3/pty/b61ddc81.sock   pid 934324  claude bg-pty-host (per session)
/tmp/cc-daemon-1002/86805ee3/rv/b61ddc81.sock    pid 934356  the session process itself
/tmp/cc-daemon-1002/86805ee3/spare/3335ab45.pty.sock   / .claim.sock   prewarmed spare
/tmp/cc-socks-1002/934356.sock                   pid 934356  messaging socket of the session
/run/user/0/cc-socks/2013950.sock                root's session (its own XDG_RUNTIME_DIR)
```

Who is connected (`ss -xp`, peers resolved by inode):

- the daemon (934279) is the **client** of every `pty/<id>.sock` and
  `rv/<id>.sock`: it holds one connection per session socket;
- the `claude agents` client (3430038) holds **two** connections to
  `control.sock` and none to the session sockets: attach clients talk to
  the daemon, which relays each session over that session's own sockets.

Listing modes: `/tmp/cc-daemon-1002` and every subfolder `0700`; the
daemon's sockets `srwxrwxr-x` (bound under the default umask inside the
0700 folders); `/tmp/cc-socks-1002` `0700` with sockets `srw-------`;
`~/.claude/daemon/control.key` `0600`; `~/.claude/sessions/<pid>.json`
`0664` and `<pid>.<64 hex>.key` `0600`. The 64 hex digits are the SHA-256
of the socket path: `sha256("/tmp/cc-socks-1002/934356.sock")` =
`79609682…4a54`, the name of 934356's key file. The listen queue of
every Claude Code socket is 512 (`ss` Send-Q); Go listeners use the
kernel's `somaxconn` (4096 here).

Bundle (function names of 2.1.336):

| Name | What it is |
|---|---|
| `O6e()` | `/tmp/cc-daemon-<uid>/<at()>`, Termux `$PREFIX/tmp` when `TERMUX_VERSION` and `PREFIX` are set; `at()` = first 8 hex of SHA-256 of the config home |
| `V$(t)`, `Hln()` | `pty/<t>.sock` (Windows `\\.\pipe\pty-<t>`) |
| `Eer(t)`, `Oss()` | `rv/<t>.sock` ("rendezvous"; Windows `rv-<t>`) |
| `PLd`, `OLd`, `iLe()` | `spare/<id>.pty.sock`, `spare/<id>.claim.sock` |
| `xss()`, `TLd()` | `<config>/daemon/control.key`: 16 random bytes hex, file 0600, folder 0700, rewritten when not a file or > 4096 bytes |
| `ija()` | `pipe.key`: the nonce of the Windows pipe names `\\.\pipe\cc-daemon-<nonce>`; "daemon pipe.key is not a valid nonce" |
| `ALd()` | daemon folder: mkdir 0700 then "refusing to use daemon dir: … is owned by uid …" |
| `socketAuth()` | per session `rvAuth` and `ptyAuth`: 16 random bytes hex each, checked on the pty and rv sockets, kept in the roster so a restarted daemon re-adopts live sessions |
| `xLd()` | reaps old `cc-daemon-<uid>/<hash>` folders with no `rv`, `pty`, `spare` entries |
| `vsc()` | messaging socket `$XDG_RUNTIME_DIR/cc-socks/<pid>.sock`; when longer than `ne = 103` bytes, `n$l()` = `/tmp/cc-socks-<uid>/<pid>.sock` (Termux `$PREFIX/tmp`) |
| `rn`/`an` | the messaging path is held by a live session (EADDRINUSE + live probe within 250 ms): bind `<pid>-<8 hex>.sock`, reap dead moved-aside siblings |
| `dn` | refusal kinds `directory_rule, foreign_owner, leaf_shape, dangling_link, raced, not_directory, symlink_loop, uid_collapse, internal` |
| `Opi()`, `X()` | uid collapse: `/proc/self/uid_map` and `/proc/sys/kernel/overflowuid` |
| `QEi(pid, path)` | key file name `<pid>.<sha256(path)>.key` |
| `kk` (class) | messaging server: `authRequired`, `firstLineDeadlineMs = 30000` ("Closing a connection that sent no complete line within … ms"), "Dropped a blank line / an unparseable line / a bad auth frame / a '<type>' line from a connection that did not authenticate; closing it" |
| env | `CLAUDE_CODE_MESSAGING_SOCKET`, `CLAUDE_CODE_MESSAGING_TOKEN` exported to child processes; `--messaging-socket-path` flag; `CLAUDE_CODE_TMPDIR` override |
| `cc-msg-<32 hex>` | Windows messaging pipe names |

Refusal wording (Claude Code): "… is owned by another user (owner u:g,
mode 0700) — use a private directory (XDG_RUNTIME_DIR /
CLAUDE_CODE_TMPDIR), or pass --messaging-socket-path"; "Point
XDG_RUNTIME_DIR or CLAUDE_CODE_TMPDIR at a private (0700) directory you
own to use a different location."; uid collapse: "This process runs in a
user namespace without a uid mapping (its own uid reads as the kernel
overflow uid), so file ownership cannot be verified. Start it with a uid
map (e.g. `unshare -Ur` / `--map-current-user`), or pass
--messaging-socket-path."

## 2. The shape, and how sxh maps it

Claude Code runs **one process per session** (plus a pty host); the
daemon is a supervisor whose `control.sock` serves the attach clients,
and each session's bytes flow over that session's own sockets. A session
that floods output fills its own socket buffers only.

sxh runs every session **inside the daemon**: there are no session
processes to own sockets. Before this change every client used one
connection to `sxh.sock`, and the daemon writes each connection through
one ordered queue (`internal/server/conn.go`): a TUI following session A
and reading the hub, or session B, waited behind A's events, and the SDK
decodes every frame on one read loop.

The design chosen keeps the daemon and gives each open session its own
socket, served by the daemon:

```
<runtime dir>/sxh.sock              control (Claude Code control.sock)
<runtime dir>/s/<short>.sock        one per open session (pty/ + rv/ of Claude Code)
<data_dir>/sessions/<short>.json    registry (~/.claude/sessions/<pid>.json)
<data_dir>/sessions/<short>.<sha256 of the socket path>.key   token (<pid>.<sha256>.key)
```

The TUI (`internal/tui/daemonlink`) carries the attached session's
snapshot, event stream (with its heartbeat, enrichment and backfill) and
turn calls on the session socket; the hub, the global feed and every
other call stay on the control connection. With an older daemon, or when
the session socket closes, the session falls back to the control
connection; after a daemon restart the stream reconnects to the same
session socket (section 2.1).

### 2.1 Restarts: the sockets outlive the daemon process

In Claude Code a session's sockets belong to the session's process, so a
restart of the daemon leaves them listening: the restarted daemon
re-adopts the live sessions from its roster (their `rvAuth`/`ptyAuth`
tokens). Attach clients talk to `control.sock`, whose connections a
daemon restart does close: they reconnect.

sxh has no session processes, so the daemon keeps the sockets alive
itself:

- **Planned restart and upgrade** (`sxh daemon restart`, SIGHUP,
  `runtime.restart`; autostart restarts an older running daemon the same
  way): descriptor handover in the manner of tableflip
  (`internal/server/handover.go`). The daemon lets running turns finish
  (up to 30 s, `-drain`), starts its binary again with the control
  socket and every session socket as inherited descriptors and a
  manifest (path, session, token of each), stops once the new process
  is armed, closes its connections gracefully and exits; the new process
  serves the same listening sockets. The socket files (same inodes)
  never disappear and no connection attempt is refused: attempts made
  meanwhile wait in the socket's queue (live: 376 attempts during a
  restart, none refused; ~0.2 s from request to the new daemon serving).
  A new process that fails to start aborts the restart.
- **Crash, kill -9**: the next daemon binds every open session's socket
  again at the same path with the same token (from its 0600 key file);
  sessions archived or gone are reaped. The TUI starts the daemon again
  itself when its socket refuses connections (autostart on).
- **Running turns and background shells** (ARCH-18, ARCH-19): a turn
  still running when the drain expires, or when the daemon crashes, is
  resumed by the next daemon from its transcript (a tool call the
  restart cut off is reported to the model as interrupted; at most 2
  crash resumes per turn); background shells run under a shim outside
  the daemon process and are adopted by the next daemon
  ([turns](../protocol/turns.md#6-turns-across-daemon-restarts),
  [processes](../protocol/processes.md#background-shells-outlive-the-daemon-feature-shell_adopt-arch-19)).
- **Connections**: handing them over was rejected. Their state
  (subscriptions, attachments, queued frames, in-flight model calls)
  lives in the old process; serialising it is fragile, and the protocol
  already resumes exactly: the client reconnects to the same path with
  the same token, re-authenticates, re-attaches and resubscribes from its
  last durable sequence (`events.replay` fills the gap; no repeat, no
  gap). The TUI does this within a 2 s quiet window and shows nothing
  (no status, no toast, no transcript reload); only a longer outage shows
  "reconnecting". This is also what Claude Code's attach clients do with
  their `control.sock` connections.

## 3. Lag measurements

`internal/server/sessionsock_lag_test.go` (`go test ./internal/server -run
TestSessionSocketLag -v`; `BenchmarkSessionSocketLag`): session A commits
2000 durable events of 32 KiB (4 writers) while the client sends 40
`session.get` calls for session B and B gets 40 durable probe events. The
event latency is counted from the moment the daemon's bus published the
probe, so the daemon's commit-to-bus time (same in every mode) is
reported apart.

| Run (2026-12-05, this machine) | B RPC p50 | B RPC p99 | B event p50 | B event p99 | commit→bus p99 |
|---|---|---|---|---|---|
| before: one shared connection | 0.8–1.0 ms | 17–56 ms | 0.15–0.36 ms | 5–67 ms | 0.3–1.3 s |
| control socket, a 2nd connection | 0.8–0.9 ms | 1.4–15 ms | 0.2 ms | 0.3–1.4 ms | 0.3–1.1 s |
| after: per-session sockets | 0.9–1.0 ms | **1.2–2.2 ms** | 0.17–0.19 ms | **0.3–0.44 ms** | 0.2–0.8 s |

Re-run at 09:12 with the machine loaded (load average 30, other agents
building), after the graceful-stop fix: shared B rpc p99 98 ms, event p99
109 ms; two connections 82 ms / 4.0 ms; per-session sockets 96 ms /
**2.6 ms**. Under that load B's RPC p99 is dominated by CPU scheduling in
every mode; the event p99 still shows the per-socket gain (40x).

On a shared connection B's answers and events wait behind A's frames
(p99 tens of milliseconds, max 40–80 ms); on session sockets they do
not.

**Per-session event lanes (ARCH-17, 2026-12-05).** Up to then the
daemon's single outbox dispatcher published every session's durable
events in commit order, so under the same flood B's events reached the
bus 0.3–1.3 s late in every mode (0.3–5 s in other runs). Delivery now
runs in one lane per session (`internal/events/dispatcher`): a commit
hands its envelopes to its session's lane, which publishes them in
sequence order without reading the outbox; a small worker pool serves
ready lanes round-robin, at most 64 entries per turn; delivered rows are
marked asynchronously. A second shared path showed up once the queue was
gone: B's own commit waited for SQLite's write lock behind A's four
writers, and SQLite's busy handler (sleeps of up to 100 ms, no
fairness) let it lose for seconds. The daemon's write transactions now
queue FIFO in-process before `BEGIN IMMEDIATE`.

`TestEventLanesLag` (`internal/server/eventlanes_lag_test.go`, per-session
sockets, same flood) reports B's commit call, commit→bus and
commit→client latency:

| Run (2026-12-05, host load 10–40 from other builds) | B commit call p50 / p99 | commit→bus p50 / p99 | commit→client p99 |
|---|---|---|---|
| shared dispatcher (`TestSessionSocketLag`, before) | — | — / 0.6–1.25 s | ≥ 0.6 s |
| lanes, before the write gate | 90 ms / 2.2 s | 0.06 ms / 4.2 ms | 172 ms |
| lanes + FIFO write gate | **5 ms / 101 ms** | **0.07 ms / 3.5 ms** | 81 ms |

`TestSessionSocketLag` after the change: commit→bus p99 0.2–5 ms in every
mode (was 0.6–1.25 s); per-session sockets B event p99 (bus→client)
3.4 ms. The remaining commit→client tail is CPU: the test client and the
daemon share one process that encodes and decodes A's 64 MiB of frames
while the host runs other builds. The server's outbound queues and
subscription pumps are per connection and per subscription; only the
"shared" mode (one connection for both sessions) still serialises the
two sessions' frames, by design.

## 4. Item by item

Status: **aligned** (same behaviour, sxh names), **aligned+** (same, and
stricter), **differs by design** (with the reason), **n/a**.

### 4.1 Control socket

| Claude Code | Evidence | sxh before | sxh after | Status |
|---|---|---|---|---|
| Path `/tmp/cc-daemon-<uid>/<8 hex sha256 of config home>/control.sock` | `O6e`, `at`, `ss -xlp` | `$SXH_RUNTIME_DIR/<id>` → `$XDG_RUNTIME_DIR/sxh/<id>` → `<tmp>/sxh-<uid>/<id>` → `<data_dir>/run`, `<id>` = 8 hex SHA-256 of the data dir, socket `sxh.sock` | same | differs by design: sxh tries `XDG_RUNTIME_DIR` first, the rule Claude Code applies to its messaging sockets (`vsc`), with the same `/tmp/<name>-<uid>` fallback and the same 8-hex instance folder; moving an installed daemon's socket again would strand clients (ARCH-12/14) |
| Folders 0700, owner-checked ("refusing to use daemon dir … owned by uid") | `ALd`, listing | Vet: 0700, owner, ancestors, symlinks | same | aligned |
| Socket file `srwxrwxr-x` (umask) inside the 0700 folder | listing | `0600`, never wider (staged bind + rename) | same | aligned+ (stricter; the folder is the boundary in both) |
| `ss -xlp` names each socket by its path | `ss -xlp` | the staged bind left the staging name in the kernel (`…/.s1741621155/s`) | in a private (0700) folder the socket is bound at its path, then set to 0600 (nobody else can enter the folder meanwhile): `ss` shows `…/sxh.sock`, `…/s/<short>.sock`; the staged bind stays for shared folders | aligned |
| Listen backlog 512 | `ss` Send-Q | kernel `somaxconn` (Go) | same | differs (harmless: a larger queue; Go has no backlog parameter) |
| `control.key` (16 bytes hex, 0600) authenticates control clients | `xss`, `TLd`, `controlKey` | no handshake; file modes are the trust boundary; `auth.tokens` + `runtime.auth` when configured | same | differs by design: the key file is readable by exactly the users who can connect to the 0600 socket in its 0700 folder, so it adds no boundary on Unix; sxh keeps `auth.tokens` for real multi-principal setups |
| `pipe.key` nonce, `\\.\pipe\cc-daemon-<nonce>` | `ija`, `b()` | — | — | n/a: sxh-daemon does not run on Windows (`internal/runtimedir/owner_other.go`) |
| Refusal kinds `directory_rule, foreign_owner, leaf_shape, not_directory, raced, symlink_loop` | `dn` | all, plus `permission`, `too_long`, `relative` | same | aligned |
| `dangling_link` | `dn`, `ve()` | not detected (failed later at mkdir) | refused: "… is a symlink whose target does not exist — create the target (0700) or repoint the link, or …" | aligned |
| `uid_collapse` (user namespace without uid map) | `Opi`, `X`, `dn` | not detected (ARCH-13 partial) | refused on every candidate with Claude Code's text (`--socket` for `--messaging-socket-path`) | aligned |
| Refusal wording "… is owned by another user (owner u:g, mode 0700) — use a private directory (XDG_RUNTIME_DIR / CLAUDE_CODE_TMPDIR), or pass --messaging-socket-path" | `$e`, strings | "… is owned by another user (owner u:g, mode 0700) — use a private directory (SXH_RUNTIME_DIR / XDG_RUNTIME_DIR), or pass --socket" | same | aligned (sxh names) |
| `CLAUDE_CODE_TMPDIR` override | strings | `SXH_RUNTIME_DIR` (first candidate), `TMPDIR` for the temp candidate | same | aligned (sxh name) |
| Termux: `$PREFIX/tmp` | `O6e`, `n$l` | `os.TempDir()` = `$TMPDIR`, which Termux sets to `$PREFIX/tmp` | same | aligned |
| Foreign-owned `XDG_RUNTIME_DIR` (uid 1002 with `/run/user/0`) → `/tmp` | live: `/tmp/cc-socks-1002` | refused, `<tmp>/sxh-<uid>/<id>` used | same | aligned (`TestResolveWithRealForeignXDGRuntimeDir`, `TestResolveFallsBackFromRootOwnedXDGRuntimeDir`) |
| Old daemon folders reaped (`xLd`) | `xLd` | dead legacy socket removed; empty instance folder removed at stop | same, plus the sockets, registry and key files of sessions no longer open reaped at start (open sessions' sockets are bound again, section 2.1) | aligned |

### 4.2 Session sockets

| Claude Code | Evidence | sxh before | sxh after | Status |
|---|---|---|---|---|
| One set of sockets per session (`pty/<id>.sock`, `rv/<id>.sock`) beside `control.sock` | `V$`, `Eer`, `ss -xlp` | none: every session on `sxh.sock` | `<runtime dir>/s/<short>.sock`, one per open session, served by the daemon | aligned (one socket: sxh has no separate pty host; terminal bytes and RPC are one protocol) |
| Short id: 8 hex (`ft()`: `/^[0-9a-f]{8}$/`) | `ft` | — | first 8 hex of `ses_<hex>` (hash for other ids) | aligned |
| Per-session tokens (`rvAuth`, `ptyAuth`, 16 bytes hex) | `socketAuth` | — | `socket_token` (16 bytes hex) from `session.attach`; first line `runtime.auth {token}` | aligned |
| Unauthenticated lines dropped, connection closed without answer; 30 s first-line deadline | `kk`, `YEi = 30000` | — | same (blank, unparseable, other request, notification, wrong token, silence) | aligned |
| Socket path ≤ 103 bytes, else `/tmp` | `ne = 103`, `n$l` | control socket only | session folder must leave room for the longest name, else `<tmp>/sxh-<uid>/<id>/s` | aligned |
| Name taken by a live socket (250 ms probe) → `<name>-<8 hex>.sock`; dead siblings reaped | `rn`/`an` | — | same | aligned |
| Removed when the session ends, at daemon stop | roster cleanup | — | archive, delete, 60 s without connections, daemon stop | aligned |
| *restart* Sockets survive a daemon restart (owned by session processes, re-adopted from the roster) | `rosterEntry`, adopt path | sessions live in the daemon: a restart closed the sockets (files removed); clients re-attached and got a new path and token | planned restart/upgrade: the listening sockets are handed to the new process (fd inheritance + manifest), same files, never refused; crash: every open session's socket bound again at the same path with the same token | aligned (by other means: the daemon hands over or rebinds what Claude Code's session processes keep) |
| *restart* Session tokens survive a restart (kept in the roster) | `socketAuth`, roster | new token per run | same token: in the handover manifest, and in the 0600 key file after a crash | aligned |
| *restart* A restarted daemon re-adopts live sessions; dead ones are cleaned up | adopt path, `xLd` | every socket, key and registry file reaped at start | sockets of open sessions adopted (handover) or bound again (crash); files of archived or gone sessions reaped | aligned |
| *restart* Attach clients reconnect after a daemon restart (their `control.sock` connections close) | `ss -xp` (clients on `control.sock`) | the TUI fell back to the control socket, showed "connection lost · reconnecting" and re-attached | the TUI reconnects to the same session socket with the same token, re-attaches and resumes from its last sequence; nothing shown within 2 s; the control socket is redialed on the same path; the SDK: `OpenSessionStream{Reconnect, Dial: SessionSocketDialer}` | aligned |
| *restart* A turn keeps running while the daemon restarts (it runs in the session process) | process model | interrupted | a planned restart waits up to 30 s (`-drain`) for running turns; a turn still running then is suspended (`turn.suspended`) and the successor resumes it from its transcript (`turn.resumed`); a tool call the restart cut off is reported to the model as interrupted. Clients follow it through the ordinary event stream (feature `turn_resume`, ARCH-18) | aligned (by other means: the turn's committed transcript is its checkpoint). Left: the model call in flight is made again (its partial text was never committed) |
| *restart* A daemon crash leaves sessions running | process model | sessions stop with the daemon | the next daemon resumes every turn that was running: a tool call without a result is reported to the model as interrupted (never re-run) unless it is read-only or was still waiting for its approval (then it runs again); after 2 crash resumes a third crash ends the turn INTERRUPTED (`interrupted_by: "daemon_crash"`, "Interrupted · sxh-daemon stopped unexpectedly 3 times …") so a crash loop ends; the sockets come back with the next daemon | aligned in effect (ARCH-18); differs: a crash loses the work of the tool call in flight, which a Claude Code session process would only lose if it crashed itself |
| *restart* Background shells keep running when the daemon restarts (they belong to the session process) | process model | stopped at a restart (records `killed`/`lost`) | every child runs under a shim (the sxh-daemon binary, own session and process group) that writes its log and exit status; a planned restart hands background shells over and a crash leaves them running; the next daemon adopts them: output streams again (`process.output`), the end is recorded with its completion notice, stop/kill work; `!`-command backgrounds and model-started background Bash tasks alike (feature `shell_adopt`, ARCH-19) | aligned (by other means). Foreground calls still in progress end with the daemon (their turn reports them interrupted); monitors are not re-armed |
| Attach clients reach sessions through `control.sock`; the daemon is the client of the session sockets | `ss -xp` | — | the TUI connects to the session socket itself | differs by design: in sxh the daemon is the session, so the client connects to the session's socket directly; this is what removes the shared-queue lag |
| Session sockets serve only their session | rv/pty per session | — | scope check: every request must name that session; cross-session methods refused | aligned |
| Prewarmed spares (`spare/<id>.pty.sock`, `.claim.sock`) | `PLd`, `OLd` | — | — | n/a: spares prestart a Claude Code process so a new session starts fast; sxh sessions are rows in the daemon, created in milliseconds |

### 4.3 Messaging socket and registry

| Claude Code | Evidence | sxh before | sxh after | Status |
|---|---|---|---|---|
| Messaging socket per process `$XDG_RUNTIME_DIR/cc-socks/<pid>.sock`, fallback `/tmp/cc-socks-<uid>/<pid>.sock`, JSON lines, token auth | `vsc`, `n$l`, `kk` | inter-session messaging inside the daemon (`session.send_message`, `docs/protocol/messaging.md`) | the session socket is the per-session endpoint (same folder rules, JSON lines, token, first-line rule) | aligned in shape; messaging itself stays a daemon method (sessions share one process, so a message is a row, not a socket write) |
| Key file `<pid>.<sha256(socket path)>.key`, 0600, holds the peer token | `QEi`, listing, hash checked | — | `<data_dir>/sessions/<short>.<sha256(socket path)>.key`, 0600, `{token, session_id, socket_path, pid}` | aligned |
| Registry `~/.claude/sessions/<pid>.json`: pid, sessionId, cwd, startedAt, version, kind, messagingSocketPath, name, status (busy/idle/waiting), waitingFor, updatedAt | live file | — | `<data_dir>/sessions/<short>.json`: pid (daemon), session_id, cwd, started_at, version, kind, socket_path, name, status `busy`/`waiting`/`idle`, waiting_for, updated_at; 0600; refreshed every 2 s; removed with the socket | aligned (sxh field names; 0600 instead of 0664) |
| `CLAUDE_CODE_MESSAGING_SOCKET`, `CLAUDE_CODE_MESSAGING_TOKEN` exported to child processes | env list | — | not exported | differs by design: Claude Code's messaging socket only accepts peer messages (data, never consent); an sxh session socket is a full RPC endpoint that can approve permissions, so handing it to model-run commands would let a command approve itself. Children message peers through the SendMessage tool |
| `--messaging-socket-path` | strings | `--socket` / `SXH_SOCKET_PATH` (control) | session sockets follow the control socket's runtime folder; `SXH_RUNTIME_DIR` moves both; `socket.no_session_sockets` turns them off | aligned in effect |
| Windows messaging pipes `cc-msg-<32 hex>` | regex `up`/`Uu` | — | — | n/a (no Windows daemon) |

## 5. Tests

- `internal/runtimedir`: `TestSessionShort`, `TestSessionDirsAndFallback`
  (foreign-owned runtime folder → temp), `TestSessionDirTooLongFallsBack`,
  `TestVetRefusesUIDCollapse`, `TestVetRefusesDanglingLink`, and the
  existing foreign-`XDG_RUNTIME_DIR` tests.
- `internal/server` (L3, real daemon): `TestSessionSocketOpensWithFilesAndCapability`,
  `TestSessionSocketRequiresAuthFirst`, `TestSessionSocketServesOnlyItsSession`,
  `TestSessionSocketClosedOnArchiveDeleteIdleAndStop`,
  `TestSessionSocketMovedAsideAndReaped`, `TestSessionSocketsOffWithoutOption`,
  `TestSessionSocketArchiveOverItself` (archiving a session over its own
  socket answers, then the socket goes), `TestSessionSocketLag`.
- `internal/tui/daemonlink`: `TestLinkCarriesSessionOnItsSocket` (incl.
  daemon restart), `TestLinkFallsBackToControlSocket`,
  `TestLinkFallsBackWhenSessionSocketCloses`,
  `TestLinkResumesAcrossDaemonRestartAndCrash` (real binary:
  `runtime.restart` then kill -9 with respawn; same socket path, every
  sequence once, no reconnecting status for the planned restart).
- Restarts, against the real `sxh-daemon` (`internal/server`):
  `TestSessionSocketsSurviveRestartHandover` (same inodes, no refused
  connection or missing path while dialing every 5 ms, same token,
  resume and a new turn, registry pid updated),
  `TestDaemonRestartSIGHUPAndFailedRestart` (a successor that cannot
  start leaves the daemon serving), `TestSessionSocketsRebindAfterCrash`
  (kill -9; same path and token; a gone session's files reaped);
  `cmd/sxh` `TestDaemonRestartKeepsTheSocket`; `pkg/client`
  `TestSessionSocketStreamResumesAcrossHandover` (in-process handover,
  `daemontest.Handover`).
- Turns and background shells across restarts (ARCH-18, ARCH-19), real
  `sxh-daemon` (`internal/server`): `TestTurnSurvivesPlannedRestart`
  (drain 300 ms cuts a shell call: reported interrupted, turn
  completes), `TestTurnSurvivesCrash` (kill -9: the call is reported
  interrupted and never re-run), `TestTurnCrashLoopIsCapped` (third
  kill -9: INTERRUPTED `daemon_crash`), `TestShellsSurvivePlannedRestart`,
  `TestShellsSurviveCrash` (a model `run_in_background` shell and a `!`
  command moved to the background finish after the restart, with their
  logs and completion-notice turns; `process.stop` on an adopted
  shell); `tests/resilience` `TestCrashResumesTurnAndReportsInterruptedCalls`;
  `internal/procs` `TestShim*`.

## 6. Live check

`scripts/e2e-session-sockets.sh` (real TUI in tmux, gateway
`gpt-6-luna`, default runtime folder resolution; this machine's
`XDG_RUNTIME_DIR` is root's, so the temp fallback is used, as Claude
Code's `/tmp/cc-socks-1002`). Run of 2026-12-05, all PASS:

```
registry file f5bcd13e.json (600); key file f5bcd13e.029f6e75…key (600)
socket /tmp/sxh-1002/695f0b3b/s/f5bcd13e.sock (600, dir 700)
ss -xlp:
  u_str LISTEN /tmp/sxh-1002/695f0b3b/sxh.sock            sxh-daemon pid=2473 fd=16
  u_str LISTEN /tmp/sxh-1002/695f0b3b/s/f5bcd13e.sock     sxh-daemon pid=2473 fd=10
an established connection on the session socket; a turn answered over it
/clear: /tmp/sxh-1002/695f0b3b/s/3e7f1ef7.sock appears beside f5bcd13e.sock
quit + daemon stop: no session socket, registry or key file left; ss lists none
```

Re-run with the restart steps (2026-12-05, all PASS):

```
3. sxh daemon restart: "sxh daemon restarted, pid 311804 -> 312626; its sockets stayed open"
   before: LISTEN /tmp/sxh-1002/d0e9ab8f/s/19c9b301.sock  sxh-daemon pid=311804
   after:  LISTEN /tmp/sxh-1002/d0e9ab8f/s/19c9b301.sock  sxh-daemon pid=312626 (same inode)
   376 connection attempts during the restart, none refused, paths never missing
   same token accepted; the TUI reconnected to the session socket, showed
   no status, kept its transcript and answered a new turn
4. kill -9 312626: socket file stays; the TUI started pid 313389, which
   bound /tmp/sxh-1002/d0e9ab8f/s/19c9b301.sock again (same token);
   the TUI reconnected, kept its transcript and answered a new turn
```
