# Claude Code runtime directories: sockets, daemon state, protected folders

Study of Claude Code 2.1.335 (stream RUNDIR-1, 2026-12-03), prompted by this
start-up warning on the owner's machine:

```
‼ Cross-session messaging is off: its socket directory could not be set up:
'/tmp/cc-socks-1000' is owned by another user (owner 0:0, mode 0700) — use a
private directory (XDG_RUNTIME_DIR / CLAUDE_CODE_TMPDIR), or pass
--messaging-socket-path · restart with --debug-file <path> to write a debug
log explaining why
```

Sources:

- **BIN**: strings of the 2.1.335 binary (minified JavaScript included).
  Quotes are exact; identifiers such as `g8d` are minifier names.
- **HELP**: `claude --help`.
- **LS**: names, modes and owners under `~/.claude/` and `/tmp` on this
  machine (uid 1000). No file content was read.

## 1. Summary

Claude Code keeps three kinds of state in three places:

| Kind | Place | Mode |
|---|---|---|
| Persistent daemon state (roster, keys, auth, dispatch) | `<config dir>/daemon/`, plus `daemon.json`, `daemon.lock`, `daemon.log`, `daemon.status.json` in the config dir | folder 0700, key files 0600 |
| Daemon sockets (control, PTY, rendezvous) | `/tmp/cc-daemon-<uid>/<8 hex of sha256(config dir)>/` | every level 0700 |
| Per-session messaging sockets | `$XDG_RUNTIME_DIR/cc-socks/<pid>.sock`, else `<tmp>/cc-socks/<pid>.sock`; fallback `/tmp/cc-socks-<uid>/<pid>.sock` | folder 0700, socket 0600 |
| Per-session messaging keys | `<config dir>/sessions/<pid>.<sha256(socket path)>.key` | folder 0700, file 0600 |

Sockets never live in the config directory. Every socket directory is vetted
(owner, mode, symlinks, ancestors) before a bind. A failed vet turns the
feature off with a message that names the offending path, its owner and mode,
and the settings that fix it. It never aborts the session and never binds in a
directory someone else controls.

The owner's warning is this machine's state (LS): the process runs as uid
1000 with `XDG_RUNTIME_DIR=/run/user/0` (root's, mode 0700), so the primary
directory is refused; the per-uid fallback `/tmp/cc-socks-1000` exists but is
`drwx------ root root`, so the fallback is refused as `foreign_owner`.

## 2. Findings and evidence

### 2.1 Where the messaging socket goes (questions 1, 2, 5)

BIN, the default path:

```js
var ne=103;
function g8d(){let e=s.XDG_RUNTIME_DIR||dm(),
  n=pe(K(e,"cc-socks",`${process.pid}.sock`));
  if(Buffer.byteLength(n)<=ne)return n;return nxl()}
function nxl(e=process.getuid?.()??0){
  let n=s.TERMUX_VERSION?s.PREFIX:void 0,r=n?K(n,"tmp"):"/tmp";
  return K(r,`cc-socks-${e}`,`${process.pid}.sock`)}
function dm(){let e=s.CLAUDE_CODE_TMPDIR;if(e)return e;return m()}   // m = os.tmpdir
```

- Order: `$XDG_RUNTIME_DIR/cc-socks`, else `$CLAUDE_CODE_TMPDIR/cc-socks`,
  else `os.tmpdir()/cc-socks`.
- One socket per process: `<pid>.sock`.
- A path longer than 103 bytes (the `sun_path` limit) goes straight to the
  per-uid fallback `/tmp/cc-socks-<uid>/<pid>.sock`.
- BIN lists the directory shapes it recognises:
  `^\/tmp\/cc-socks(?:-(0|[1-9]\d*))?$`,
  `^\/private\/tmp\/cc-socks(?:-(0|[1-9]\d*))?$`,
  `^\/run\/user\/(0|[1-9]\d*)\/cc-socks$`.
- LS: `/tmp/cc-socks-0` (root), `/tmp/cc-socks-1000` (root, the refused one),
  `/tmp/cc-socks-1001` (ai-slave2), all `drwx------`.

### 2.2 Where the daemon's sockets go (question 1)

BIN:

```js
function TVe(){let t=process.getuid?.()??0,
  e=s.TERMUX_VERSION&&s.PREFIX?r(s.PREFIX,"tmp"):"/tmp";
  return r(e,`cc-daemon-${t}`,at())}
function at(){return J("sha256").update(st(ot())).digest("hex").slice(0,8)}  // ot() = config dir
function yUe(){...return P(),r(TVe(),"control.sock")}
function Won(){return r(TVe(),"pty")}      // <id>.sock
function PXr(){return r(TVe(),"rv")}       // <id>.sock
function qIe(){return r(TVe(),"spare")}    // <id>.pty.sock, <id>.claim.sock
```

- The daemon does not use `XDG_RUNTIME_DIR`: always `/tmp/cc-daemon-<uid>/`,
  then one folder per config directory (8 hex digits of its SHA-256), so two
  config directories of one user never share a control socket.
- LS: `/tmp/cc-daemon-1000/dc65d477/{control.sock,pty/,rv/,spare/}`, every
  directory `drwx------ ai-slave`. The socket files themselves are
  `srwxrwxr-x`: the daemon relies on the 0700 directories, not on socket
  modes.
- On Windows the same role is a named pipe `\\.\pipe\cc-daemon-<nonce>-<name>`
  with the nonce in `<config dir>/daemon/pipe.key` (0600).

### 2.3 Checks before a bind (question 3)

Messaging directory (`Ae`, BIN). It walks every ancestor of the directory up to
the root, then the directory itself:

- the leaf must not be a symlink:
  "sockets directory is a symlink — refusing to use it";
- the leaf must be a directory:
  "sockets directory exists but is not a directory";
- the leaf must be owned by the current uid:
  "sockets directory is owned by another user — refusing to use it";
- every ancestor must be a directory owned by the user or root, and not
  group- or world-writable unless sticky:
  "a sockets-directory component is not a private-or-sticky directory owned
  by us or root — refusing to use it";
- a symlink among the ancestors is followed only when the user or root owns
  it: "a sockets-directory component is a symlink owned by another user —
  refusing to use it"; more than 16 levels is `symlink_loop`;
- a user namespace without a uid mapping is refused, because ownership cannot
  be verified (`uid_collapse`);
- missing levels are created `mkdir(…, {mode: 448})` (0700). A level that
  appears meanwhile and is not ours is `raced`: "a sockets-directory
  component appeared while being created and is not our directory";
- finally `if((T.mode&511)!==448)await Ie(e,448)`: a directory we own with a
  wider mode is tightened to 0700, not refused.

The failure kinds are an enum:
`["directory_rule","foreign_owner","leaf_shape","dangling_link","raced","not_directory","symlink_loop","uid_collapse","internal"]`.

Daemon socket directories (`w`, BIN) are checked the same way but more simply:
owner must be the uid ("refusing to bind: `<dir>` is owned by uid `<n>`"), it
must be a real folder ("refusing to use `<dir>`: it is a link or a file, not a
folder. Delete it with rm (not rm -r) and try again."), and a wider mode is
fixed by `open(O_DIRECTORY|O_NOFOLLOW)` + `fchmod(0700)`. The persistent
folder gets the same owner check: "refusing to use daemon dir: `<dir>` is
owned by uid `<n>`".

After the bind the messaging socket is `chmod 0600` (`await Ie(e,384)`).

### 2.4 What happens when a check fails (question 4)

BIN, in `mn`:

```js
try{await Ae(h)}catch(y){
  let C=ln(y)?await qYo():void 0, I=C===void 0?void 0:pe(nxl(C)), _=...K(I,"..");
  if(I===void 0||_===void 0||_===h)return Ce(h,y,$e(y));
  t(`[uds-messaging] sockets directory ${h} refused (${d(y)}…); trying the per-uid fallback ${_}`,{level:"warn"});
  try{await Ae(_)}catch(O){return Ce(_,O,$e(O))}
  e=I, me("primary_dir_refused_fell_back")}
```

- A refused primary directory is logged as a warning and the per-uid fallback
  `/tmp/cc-socks-<uid>` is vetted in turn. Only failures of kinds
  `directory_rule`, `foreign_owner`, `leaf_shape`, `not_directory` and the
  errno set `EACCES EPERM EROFS ENOSPC EDQUOT ENOTDIR` fall back; races and
  loops do not.
- When the fallback is refused too, the feature is turned off, the session
  continues: "[uds-messaging] Failed to set up sockets directory `<dir>`
  (refusing to bind — cross-session messaging is OFF for this session)".
- The user-facing line is built from the refused component:

  ```js
  u=`(owner ${n.uid}:${n.gid}, mode ${r})`, f="or pass --messaging-socket-path"
  case"foreign_owner":return`${w} is owned by another user ${u} — use a private directory (XDG_RUNTIME_DIR / CLAUDE_CODE_TMPDIR), ${f}`
  ```

  with siblings "is not owned by you or root", "is world-writable without the
  sticky bit … chmod o-w `<path>` (or chmod +t)", "is group-writable without
  the sticky bit", "is not a directory … remove it or use a private
  directory". The path is quoted, and characters outside
  `[A-Za-z0-9._/ ~+=:@,#%-]` are replaced by `?`.
- A second sentence gives the general advice: "Point XDG_RUNTIME_DIR or
  CLAUDE_CODE_TMPDIR at a private (0700) directory you own to use a different
  location."
- The start-up screen wraps it: "Cross-session messaging is off:" + "its
  socket directory could not be set up: " + detail + " · restart with
  --debug-file `<path>` to write a debug log explaining why".

### 2.5 Keys and tokens (question 6)

- Messaging: two random 16-byte tokens per session
  (`{peerToken, childToken}`, 32 hex digits). The peer token is published to
  `<config dir>/sessions/<pid>.<sha256(socket path)>.key`; the folder is
  created 0700 and the file written 0600 (`yo(O,D,384)`). Children get the
  child token in `CLAUDE_CODE_MESSAGING_TOKEN`, next to
  `CLAUDE_CODE_MESSAGING_SOCKET`. The key file is removed on shutdown and by
  an `exit` handler.
- Daemon: `<config dir>/daemon/control.key`, 16 random bytes as hex, written
  0600 inside the 0700 folder. LS: `-rw------- … 32 control.key`.
- A key that cannot be published does not abort: "Failed to publish the inbox
  auth key: no other session can authenticate, so this inbox is not
  advertised to them".

### 2.6 Stale sockets (question 7)

BIN:

```js
function _e(e){…r.on("connect",()=>u("live")),r.on("error",()=>u("dead")),r.setTimeout(250,()=>u("dead")),r.connect({path:e})}
async function on(e,n){ if(await rn(n),await re(e,n))return n;
  if(await _e(n)!=="live"){try{await ue(n)}catch{} if(await re(e,n))return n}
  for(let r=0;r<3;r++){let u=sn(n); …"is another session's live socket (sibling pid namespace?); binding at ${u} instead"… }
```

- Bind first. On `EADDRINUSE`, connect with a 250 ms timeout: only a path
  nobody answers on is unlinked, then the bind is retried.
- A live socket at the automatic path is never removed; the session binds a
  sibling `<pid>-<8 hex>.sock`. Dead siblings are reaped at the next start
  ("Reaped stale moved-aside socket").
- The daemon probes other config-hash folders by `{"op":"ping"}` on their
  `control.sock` and removes a folder only when nothing answers, it is older
  than 10 s and has no `rv`, `pty` or `spare` entries.
- An explicit path that is live is an error: "--messaging-socket-path points
  to a live socket: `<path>`. Another process is listening there. Remove it or
  choose a different path."

### 2.7 `--messaging-socket-path` (question 8)

- BIN describes the flag: "Cross-session messaging server path: a Unix domain
  socket on Mac/Linux, a \\\\.\\pipe\\ name on Windows (defaults to an
  auto-generated path)". HELP does not list it (hidden flag); HELP lists
  `--debug-file <path>  Write debug logs to a specific file path`.
- The explicit path is validated more strictly than the default, and failures
  are fatal (`AA` errors) instead of degrading:
  - "must be an absolute path", "must not contain '..' segments", "must name
    a socket file inside a directory", "is too long for a Unix socket";
  - "directory must be a real directory, not a symlink";
  - "directory `<dir>` is not owned by you (uid `<n>`)";
  - "directory `<dir>` is not private (mode `<m>`); the socket directory must
    be mode 0700 so no other user or group can reach or replace the socket."
    Here a wider mode is refused, not tightened (`(_.mode&63)!==0`);
  - advice: "Use a private directory you own that only you use, e.g. mkdir -m
    700 `<dir>` (or chmod 700 an existing one)."
- Restricted sessions ignore it: "[uds-messaging] Skipped: restricted session
  (--messaging-socket-path ignored)".

### 2.8 The config-directory `daemon/` folder (question 9)

LS (`~/.claude`, names only):

```
drwx------  daemon/            attach-journal/ auth/ dispatch/ gateway-routed/  (all 0700)
                               control.key (0600)  roster.json (0600)
-rw-rw-r--  daemon.lock  daemon.log  daemon.status.json
drwx------  sessions/          <pid>.json
drwxrwxr-x  jobs/  session-env/  shell-snapshots/
```

BIN names more children of `daemon/`: `pipe.key`, `host-managed`, `sign-in`,
`held-to-auto`, `kept-route`, `pty-pids`. `daemon.json` (the service
definition, "Config file (default: ~/.claude/daemon.json)") sits next to the
folder.

The file tools refuse to write these, in every permission mode. BIN:

- "This path is in, or leads into, the daemon folder of the Claude Code config
  directory ($CLAUDE_CONFIG_DIR or ~/.claude) … The service that runs
  background sessions acts on the files there, so they cannot be written
  directly. A person can check the service with `claude daemon status`."
- "This writes to the Claude Code daemon folder. A file there can start a
  background session without asking anyone."
- The same pair exists for the **jobs** folder ("Claude Code restarts
  background sessions from the files there"), the **shell-snapshots** folder
  ("Each Bash command first runs a snapshot, kept there"), the **session-env**
  folder ("Claude Code runs the scripts that hooks leave there ahead of Bash
  commands") and **daemon.json** ("The service that runs background sessions
  starts the workers listed there, so it cannot be written directly. A person
  can change it in an editor.").
- "or leads into": a link, temp file or short name that resolves into the
  folder counts as the folder. When the target cannot be resolved the write is
  refused too: "where that leads on disk could not be determined. So this may
  write to the jobs, daemon, shell-snapshots or session-env folder …".

Each refusal names the folder, says why the folder is sensitive, and tells the
person what to do instead.

### 2.9 Live confirmation: craft's captures

The sister project craft (`/root/rust_projects/craft`) launched the same study.
At 2026-12-03 08:40 it has no written study, only raw captures of isolated
Claude Code 2.1.335 sessions, saved in commit `fd59aae` under
`docs/research/tui/captures/daemon-dirs/` ("saved after the study agent
stopped"). They are live runs, which this document's binary reading lacks.
They agree with §2.1–2.4 and add three facts (CRAFT = that folder):

- CRAFT `A-xdgroot-notmpdir/uds.txt`, with `XDG_RUNTIME_DIR=/run/user/0`:

  ```
  [WARN] [uds-messaging] sockets directory /run/user/0/cc-socks refused (EACCES: permission denied, lstat '/run/user/0/cc-socks'); trying the per-uid fallback /tmp/cc-socks-1000
  [ERROR] [uds-messaging] Failed to set up sockets directory /tmp/cc-socks-1000 (refusing to bind — cross-session messaging is OFF for this session): sockets directory is owned by another user — refusing to use it. Refused component: '/tmp/cc-socks-1000' is owned by another user (owner 0:0, mode 0700) — …
  ```

  The primary directory under root's `/run/user/0` fails as a plain `EACCES`
  (the user cannot search a 0700 directory of root), not as an ownership
  refusal. A resolver must treat permission errors as "try the next
  candidate", as `cn=new Set(["EACCES","EPERM",…])` does.
- CRAFT `C-xdgroot-claudetmpdir/uds.txt`: with the same root-owned
  `XDG_RUNTIME_DIR` **and** a private `CLAUDE_CODE_TMPDIR`, messaging is still
  off, with the same two lines. `XDG_RUNTIME_DIR` wins over
  `CLAUDE_CODE_TMPDIR` in `g8d`, and the fallback `nxl` is the fixed
  `/tmp/cc-socks-<uid>`, so the remedy the warning names
  ("XDG_RUNTIME_DIR / CLAUDE_CODE_TMPDIR") only works for the first variable
  here. sxh should try every candidate in turn rather than one fixed fallback.
- CRAFT `D-claudetmpdir-only/uds.txt`: without `XDG_RUNTIME_DIR`,
  "[INFO] [uds-messaging] Listening: `<CLAUDE_CODE_TMPDIR>`/cc-socks/622820.sock"
  and "a connection that sends no complete line within 30000 ms is closed".
- CRAFT `s1-status-peer-address.txt`: `/status` repeats the refusal on a
  "Peer address: unavailable — its socket directory could not be set up: …
  (details in the --debug log)" row. The diagnosis is shown where the user
  looks for status, not only at start-up.

No disagreement was found between the captures and the binary reading. After
the captures, the owner gave `/tmp/cc-socks-1000` to uid 1000 (LS at 08:40:
`drwx------ ai-slave ai-slave`); `/run/user/0` is still root's.

## 3. Claude Code → sxh

| # | Claude Code | sxh before RUNDIR-1 | sxh after RUNDIR-1 |
|---|---|---|---|
| 1 | Sockets live outside the config directory, in a runtime or temp directory. | Socket at `<data_dir>/sxh.sock`, next to the database. | Socket at `<runtime dir>/sxh.sock`. |
| 2 | `$XDG_RUNTIME_DIR/cc-socks`, else `$CLAUDE_CODE_TMPDIR`/tmp, else `/tmp/cc-socks-<uid>`. | No runtime directory. | `$SXH_RUNTIME_DIR/<id>`, else `$XDG_RUNTIME_DIR/sxh/<id>`, else `<os.TempDir()>/sxh-<uid>/<id>`, else `<data_dir>/run`. Every candidate is tried in turn (§2.9: Claude Code's single fixed fallback leaves its own remedy ineffective). |
| 3 | One folder per config directory under the per-uid daemon folder (8 hex of its hash). | One socket per data directory, by construction. | The same: `<id>` is 8 hex digits of `sha256(data_dir path)`, for every data directory, the default one included (two homes of one uid would otherwise share `/tmp/sxh-<uid>/sxh.sock`). The folder is removed when the daemon stops and it is empty. |
| 4 | Leaf: real directory, owned by the uid, tightened to 0700. Ancestors: owned by the user or root, not group/world-writable unless sticky; foreign symlinks refused. | SEC-2: data dirs 0700, WARN (not refusal) for a directory others can write. | Same checks as Claude Code for the runtime directory. The uid-namespace check is not ported (gap). |
| 5 | A refused directory falls back once, then the feature is off with a message naming path, owner, mode and the fix. | n.a. | Each refused candidate is logged with Claude Code's wording; the next candidate is tried; `<data_dir>/run` is last. The daemon needs its socket, so when every candidate is refused it exits with all the refusals. |
| 6 | An explicit path wins and its errors are fatal. | `socket.path`, `SXH_SOCKET_PATH`, `--socket`. | Explicit paths win. One that points into a candidate runtime directory is verified like the default and a failure is fatal (the TUI starts the daemon with `--socket <resolved path>`). Others are not vetted beyond SEC-2 (creation 0600 in a staged 0700 directory, WARN on loose directories): unlike Claude Code, a loose explicit directory is not refused. |
| 7 | Socket 0600; key files 0600 in a 0700 folder. | SEC-2: socket 0600; `http.token` 0600. | Unchanged. |
| 8 | A socket is unlinked only after a failed connect; a live one is never removed. | B17: `removeStaleSocket`. | Reused unchanged at the new path. |
| 9 | (No old location to migrate from.) | n.a. | Clients that find no socket at the new default connect to a live daemon at `<data_dir>/sxh.sock`. |
| 10 | File tools refuse the daemon, jobs, shell-snapshots and session-env folders and `daemon.json`, with a reason, in every mode. | Protected paths (`.git`, `.sxh`, rc files) always ask; nothing covers the daemon's own state. | Writes into the runtime directories and the daemon's state (`sxh.pid`, database and lock, `http.token`, `sxhd.log`, `<data_dir>/shell` except its `output` folder, `<data_dir>/procs`, `<data_dir>/run`) are denied in every mode, links resolved. Shell commands are covered for redirections and file commands. |
| 11 | `claude daemon status` prints `sock dir:` and `control.sock:` reachability. | `/doctor` shows the socket path. | `runtime.capabilities.runtime` reports the runtime directory, its source, the socket path and the refused candidates; `/doctor` shows them. |
| 12 | Per-process sockets, peer keys, moved-aside siblings, uid-namespace detection, Windows pipes. | n.a. | Not ported: sxh has one daemon socket, not one per session. |

## 4. What a port needs (specification)

For craft, and for anyone re-implementing this. Each step cites the
finding it comes from. sxh's implementation is `internal/runtimedir`
(resolution and checks) and `internal/permissions/daemonstate.go`
(protected state).

1. **Candidates** (§2.1, §2.2, §2.9). An ordered list of directories: an
   own override variable, `$XDG_RUNTIME_DIR/<app>`, `<tmp>/<app>-<uid>`,
   and a folder inside the persistent state directory. Append one folder
   per state directory (8 hex of `sha256(path)`), as `TVe` does. Try every
   candidate in order; do not stop after one fallback.
2. **Length** (§2.1). Skip a candidate whose socket path exceeds 103 bytes.
3. **Ancestors** (§2.3). For each existing ancestor, from the parent up to
   the root, `lstat`:
   - a symlink must be owned by the user or root; then check its target's
     chain the same way, at most 16 levels;
   - anything else must be a directory owned by the user or root;
   - not world-writable unless sticky; group-writable only when sticky, or
     when the user owns it, its gid is the user's gid, and gid == uid.
4. **Create** (§2.3). `mkdir` each missing level with mode 0700. After
   `EEXIST`, `lstat` again: it must be a directory the user owns
   (`raced` otherwise).
5. **Leaf** (§2.3). `lstat` the directory: not a symlink, a directory,
   owned by the user. If its mode is not 0700, `chmod 0700` (Claude Code's
   daemon uses `open(O_DIRECTORY|O_NOFOLLOW)` + `fchmod`, which is
   race-free; sxh uses `chmod` after the `lstat`).
6. **Errors** (§2.4, §2.9). `EACCES`, `EPERM`, `EROFS`, `ENOSPC`,
   `EDQUOT`, `ENOTDIR` on any step refuse the candidate and move on. The
   observed case is `EACCES` at `lstat` under another user's
   `XDG_RUNTIME_DIR`.
7. **Message** (§2.4). One line: the quoted path of the component that
   failed (characters outside `[A-Za-z0-9._/ ~+=:@,#%-]` shown as `?`),
   what is wrong, `(owner <uid>:<gid>, mode <4 octal digits>)`, then the
   remedy naming the variables and the flag. Show it where the user looks
   for status (§2.9), not only in a log.
8. **Bind** (§2.3, §2.6). Bind, then `chmod 0600` the socket (or bind in a
   0700 staging folder and rename, as sxh does). On `EADDRINUSE`, connect
   with a short timeout (Claude Code: 250 ms): unlink and rebind only when
   nobody answers; never remove a live socket.
9. **Exit** (§2.6). Unlink the socket; remove the per-instance folder when
   it is empty.
10. **Keys** (§2.5). Secrets never go in the socket directory: 0600 files
    in a 0700 folder of the persistent state directory.
11. **Protected state** (§2.8). The model's file tools refuse the daemon's
    folders in every permission mode, resolving links ("in, or leads
    into"), and refuse when the target cannot be resolved. The refusal
    names the folder, why it is sensitive, and what a person can do.
12. **Not required for a single-daemon design** (§2.1, §2.5, §2.6):
    per-process socket names, moved-aside sibling sockets, the session
    registry (`<config dir>/sessions/<pid>.json` records
    `messagingSocketPath`, `pid`, `procStart`, `pidDomain`: peers find a
    session's socket there, not by listing the socket directory; CRAFT
    `D-claudetmpdir-only/session-record.json`, key names only), peer and
    child tokens.
13. **Open in both projects**: the user-namespace check (`uid_collapse`,
    §2.3). Claude Code reads `/proc/self/uid_map` and
    `/proc/sys/kernel/overflowuid` and refuses when its own uid reads as
    the overflow uid.

## 5. Requirement rows

Added to `docs/tui/research/requirements.md` by RUNDIR-1 (with a starred
priority, as non-matrix rows).


Free IDs on `main` at 2026-12-03: ARCH-12..14, PERM-20 (LAUNCH-20..22 are
taken by the release stream).

| ID | Requirement | Evidence | Class | Applicability | Pri | Side |
|---|---|---|---|---|---|---|
| ARCH-12 | The daemon's socket lives in a runtime directory separate from persistent data: `$SXH_RUNTIME_DIR/<id>`, else `$XDG_RUNTIME_DIR/sxh/<id>`, else `<temp dir>/sxh-<uid>/<id>`, else `<data_dir>/run`, where `<id>` is 8 hex digits of the hash of the data directory path. One resolver decides the default socket path for the daemon, the CLI and the TUI; an explicit `socket.path`, `SXH_SOCKET_PATH` or `--socket` wins. | RD §2.1–2.2 (`g8d`, `nxl`, `TVe`) | observed | adapted: Claude Code has one socket per session and a fixed `/tmp/cc-daemon-<uid>` for its daemon; sxh has one daemon socket | P1 | both |
| ARCH-13 | A runtime directory is used only after it is verified: a real directory (not a symlink) owned by the current user, mode 0700 (created so, or tightened when the user owns it), under ancestors owned by the user or root that others cannot write unless sticky. A refused directory is never used: the daemon logs which path was refused, its owner and mode and the settings that fix it (`SXH_RUNTIME_DIR`, `XDG_RUNTIME_DIR`, `--socket`), and tries the next candidate. `runtime.capabilities` and `/doctor` report the directory in use and each refusal. | RD §2.3–2.4 (`Ae`, `xe`; the start-up warning) | observed | adapted: the daemon cannot run without a socket, so it exits when every candidate is refused instead of turning a feature off | P1 | both |
| ARCH-14 | Moving the socket does not strand a running daemon: a client that finds no live socket at the default path connects to a live daemon at the previous default `<data_dir>/sxh.sock`. A socket file is removed only after a failed connect shows nobody listens on it. | RD §2.6 (`_e`, `on`) | inferred | applicable | P1 | both |
| PERM-20 | The model's tools cannot write the daemon's own state: the runtime directories and, in the data directory, the pid file, database and lock, HTTP token, daemon log and the `shell` (except saved output), `procs` and `run` folders. The write is denied in every permission mode, bypassPermissions included, and no allow rule lifts it. A path that leads there through a link counts. The reason names the folder and says the daemon acts on its files. | RD §2.8 ("This path is in, or leads into, the daemon folder …") | observed | adapted: sxh's folder list replaces Claude Code's daemon, jobs, shell-snapshots and session-env folders | P1 | daemon |

(RD = this document.)
