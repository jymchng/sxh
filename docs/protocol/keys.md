# Provider keys: `runtime.keys`, `runtime.restart {env}` and `session.keys.set`

Capability strings: `restart_env` (with the method `runtime.keys`);
`session_keys` (with `session.keys.set` and `shell.status`'s `key_env`).
Requirements AUTH-03, AUTH-04, AUTH-09, AUTH-10, AUTH-11.

sxh-daemon reads provider keys from its own environment, which is fixed
when it starts. These two calls let a client see which credential
variables the daemon holds (by name, never by value), compare its own
values with the daemon's without sending them, and restart the daemon
with its values. `sxh auth status`, `sxh daemon env`, `sxh doctor`,
`sxh daemon restart` and `/status` use them
([configuration.md, API keys and the daemon](../configuration.md#api-keys-and-the-daemon)).

Both are **admin** calls: served on the control socket to a local
client of the same user, or over HTTP to a token with the `admin` role;
never on a session socket. No key value is ever part of a response, an
error message or the daemon's log.

## `runtime.keys {salt?, hashes?, session_id?}`

```json
{"salt": "9f0c…", "hashes": {"GATEWAY_API_KEY": "3b1e0f6a9c27d4e8"}}
```

→

```json
{
  "store": "secret-tool",
  "default": "gateway",
  "providers": [
    {"name": "gateway", "type": "openai", "source": "env", "env": "GATEWAY_API_KEY",
     "env_set": true, "stored": false, "key_id": "a1b2c3d4"}
  ],
  "variables": [
    {"name": "GATEWAY_API_KEY", "role": "api_key", "providers": ["gateway"],
     "set": true, "source": "launch", "match": false}
  ]
}
```

- `store`: the backend `sxh auth set` writes to on the daemon's machine:
  `keychain` (macOS), `secret-tool` (Linux secret service) or `file`
  (`~/.sxh/credentials.json`).
- `providers[]`, one per `openai` or `anthropic` provider:
  - `source` is what the daemon's next request uses when the session's
    settings `env` supplies nothing, in precedence order: `headers` (an
    authorization header from `headerEnv` or `customHeadersEnv`), `env`
    (`apiKeyEnv` in the daemon's environment), `helper` (`apiKeyHelper`),
    `stored` (`sxh auth set`), `none`.
  - `env` is the provider's `apiKeyEnv` (`ANTHROPIC_API_KEY` for an
    `anthropic` provider without one); `env_set` whether the daemon's
    environment holds it.
  - `helper`, `headers`: the provider has an `apiKeyHelper`, or header
    settings that may carry the credentials.
  - `stored` and `stored_in`: a key is stored, and in which backend.
  - `origin`: the origin (scheme, host, port) the provider's key goes
    to under the daemon's environment (its base URL's, else
    `https://api.anthropic.com` or `https://api.openai.com`; absent when
    the base URL cannot be parsed); `stored_origin`: the origin the
    stored key was stored for; `origin_mismatch`: the stored key is not
    sent there (`source` is then not `stored`); `unbound`: the stored
    key has no recorded origin (stored before origins were recorded)
    and goes wherever the provider points. Each request is checked
    against the URL it goes to, so a session whose settings `env` moves
    the base URL does not get the key.
  - `key_id`: 8 hex digits of SHA-256 of the key in use (`env` or
    `stored`) salted with the install's private random salt
    (`credentials-meta.json`, mode `0600`), to tell two keys apart.
    Never part of the key, and useless to check a guess without the
    salt.
- With `session_id`, `providers[]` describe that session's requests:
  `source`, `env_set`, `origin` and `key_id` are taken under the
  session's environment (its settings `env` and the key variables of the
  shell that started it, `session.keys.set`), and `shell: true` says the
  key in use is the launching shell's variable (`source` is then `env`).
  `/status` asks this way. `variables[]` always describe the daemon's own
  environment.
- `variables[]`: the credential variables of the configuration, sorted:
  each provider's `apiKeyEnv`, `headerEnv` values and `customHeadersEnv`;
  `ANTHROPIC_API_KEY` and `ANTHROPIC_CUSTOM_HEADERS` for an `anthropic`
  provider that names none; the web-search key variable when a search
  backend that takes one is configured; `ANTHROPIC_API_KEY` and
  `OPENAI_API_KEY` when the provider was detected from them; and the
  `SXH_` alias of each (`SXH_ANTHROPIC_API_KEY`, ...). The names come
  from the running configuration and from the settings files as they
  are now, so a provider added since the start is included.
  - `role`: `api_key`, `header`, `custom_headers`, `web_search` or
    `detect`; `providers` the providers that use it.
  - `set`: the daemon's environment holds a non-empty value.
  - `source` of a set variable: `launch` (the environment the daemon was
    started with) or `restart` (carried from a caller by
    `runtime.restart {env}`, kept across later restarts).
  - `match` is present for each variable named in `hashes`: `true` when
    the daemon holds the same value.

**Comparing without sending.** The client picks a random `salt` (at
least 16 bytes, hex) for each call and sends, for each variable it
holds, the first 16 hex digits of
`SHA-256("sxh-env-hash" 0x00 salt 0x00 name 0x00 value)`
(`credstore.EnvHash`; `pkg/client.KeysParams` builds the params). The
daemon computes the same over its own value and answers `match`. A
variable the client does not hold is left out of `hashes`.

## `runtime.restart {drain_ms?, env?}`

`env` (feature `restart_env`) is an object of variable names to values
for the new daemon's environment:

```json
{"drain_ms": 30000, "env": {"GATEWAY_API_KEY": "sk-…"}}
```

→ `{restarting, pid, drain_ms, carried_env, ignored_env}`

- Only names listed by `runtime.keys` in `variables` are set; any other
  name is ignored and listed in `ignored_env` (names only). So a caller
  cannot change `PATH`, `LD_PRELOAD` or any other variable of the
  daemon.
- Every other variable is kept from the old daemon, including a
  credential variable the caller left out: a variable the caller has
  unset keeps the old daemon's value. An empty value is ignored like an
  absent one.
- `carried_env` lists the names the new daemon received from a caller,
  this call's and earlier restarts'. The names (never the values) go to
  the successor in the handover manifest (`carried_env`), so
  `runtime.keys` reports them as `source: "restart"`.
- The values travel only in this request, over the authenticated
  connection, and then in the new process's environment: never on a
  command line, in a file, in the handover manifest or in the log.
- SIGHUP has no caller: the successor keeps the old environment.
- **Who may send `env`** (security review 2026-12-11 and its
  re-review, AUTH-09): only a client of the control Unix socket that
  the daemon judged, when it connected, not to be a process an sxh
  session started. Otherwise `-32004` denied, with the reason in the
  message:
  - over HTTP or WebSocket (always: `sxh` and its terminal use the
    socket, and those transports have no TLS), or on a session's socket;
  - the client's process cannot be identified or read (no peer pid,
    an unreadable `/proc/<pid>` on Linux, an unsupported platform), or
    it exited before the check finished (pid reuse);
  - it descends from the daemon, or it or a same-user ancestor carries
    `SXH_SESSION_ID` or `SXHCODE` (Linux reads `/proc/<pid>/environ`;
    macOS checks the ancestry only);
  - it is detached: it has no controlling terminal, and its parent, or
    the parent of the shell that runs it, is pid 1 or a reaper
    (`systemd`, `launchd`, `init`, `tini`, ...). With a terminal such a
    parent is ordinary (WSL2's `/init`, a container's pid 1 or `tini`,
    `docker exec`'s ppid 0).

  This prevents accidents; it is not a security boundary against code
  running as the user, which can always start a process outside the
  daemon's tree. `sxh daemon restart` then restarts without `env` and
  says so; run inside a session (`SXH_SESSION_ID`, `SXHCODE` or
  `CLAUDECODE` set) it sends no `env` at all.
- An older daemon (no `restart_env`) ignores `env`; `sxh daemon restart`
  checks the feature first and says when the key cannot be carried.

Errors: `-32602` for params that do not decode (the message never quotes
them), otherwise as `runtime.restart` ([transport](transport.md#session-sockets-across-restarts)).

## `session.keys.set {session_id, keys}`

Feature `session_keys` (OWN-100, AUTH-11). Role: **approver** attachment
on the session, as `session.env.set`.

```json
{"session_id": "ses_…", "keys": {"GATEWAY_API_KEY": "…"}}
```

→

```json
{"session_id": "ses_…", "keys": ["GATEWAY_API_KEY"], "ignored": ["HOME"]}
```

Replaces the provider key variables of the shell that started or
resumed the session (Claude Code reads `ANTHROPIC_API_KEY` from the
shell that started it; sxh-daemon outlives that shell). `sxh` sends it
right after `session.env.set` when it starts or resumes a session
(also as a step of `session.open`), on `/resume`, and again after it
reconnects to a restarted daemon. An empty `keys` drops the session's
keys (a shell without the variable).

- **Names.** Only the names `shell.status` lists as `key_env` are kept:
  each provider's `apiKeyEnv`, `headerEnv` values and
  `customHeadersEnv`; `ANTHROPIC_API_KEY`, `ANTHROPIC_CUSTOM_HEADERS`
  and `ANTHROPIC_AUTH_TOKEN` for an Anthropic provider that reads them;
  the `SXH_` alias of each; and the base-URL variable of each provider
  that reads one (`ANTHROPIC_BASE_URL` for an Anthropic provider without
  a configured `baseUrl`, as Claude Code reads it from its shell). Others,
  empty values, values with a NUL or a line break and base URLs that are
  not `http(s)` URLs are dropped and named in `ignored`. Web-search keys
  are not taken.
- **Where they apply.** The values stay in the daemon's memory, never
  in the session database, an event or the log; the answer names the
  variables only. They are a layer of the session's request environment
  between the daemon's process environment and the settings `env` (a
  settings value wins), for the model requests and model discovery of
  the session and of its subagents. They are not part of the settings
  overlay, so they never reach the session's shell commands, hooks, MCP
  servers or another session.
- **Bound to origins.** Each key variable is bound to the origins
  (scheme, host, port) of the providers that read it, under the
  session's environment with the shell's base URLs when it is set. When
  a settings `env` later moves one of those providers elsewhere, the
  variable is withheld from the session's requests (the daemon's value,
  the helper or the stored key apply).
- **The shell's endpoint gets no other credential.** When the shell's
  base URL moves a provider to another origin than the daemon's, the
  key and header variables of that provider the shell did not send are
  masked for the session (the daemon's own values are not sent there),
  and a stored key not stored for that origin, or stored without one,
  is withheld. `apiKeyHelper` still runs.
- **Who may send it.** Keys (a non-empty `keys`) are accepted only over
  the control Unix socket, from a client that passed the same check as
  `runtime.restart {env}` at accept (not a session's process, not
  detached); otherwise `-32004` with the reason (`keys are refused …`).
  Clients inside a session's environment (`SXH_SESSION_ID`, `SXHCODE`
  or `CLAUDECODE` set) send nothing. A subagent session is refused
  (`-32602`): its keys are its main session's.
- **Lifetime.** Until the next `session.keys.set` or the session's
  deletion. A planned restart hands them to the next daemon in the
  hand-over manifest (`session_keys`, a pipe; `ExportSessionKeys`,
  `ImportSessionKeys`), and clients send them again when they reconnect.
  After a crash the next daemon has only the names (the file
  `<socket>.keys`, names only, a protected path): a request of such a
  session waits for its keys at most 10 seconds after the daemon
  started.

Errors: `-32602` for params that do not decode (the message never quotes
them), `-32004` for a role below approver or a refused client, the usual
session errors otherwise.
