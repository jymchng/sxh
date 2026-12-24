# Protocol: settings

The layered settings files (user, project, local, managed) and what the
daemon makes of them. The file format, keys, rule syntax and precedence
are in [../config.md](../config.md); this page is the protocol.

The daemon is authoritative: it reads, merges, validates, applies and
writes the settings files. Clients never touch them; they call
`settings.get` and `settings.update`. Client-only preferences (theme,
keybindings, editor mode) are not settings and stay in the client's own
files.

## Capability string

`runtime.capabilities.features` contains `settings` when the daemon has
`settings.get`, `settings.update` and the `settings.changed` event, and
`settings.validation` when `settings.get` returns `validation_errors`
(Claude Code's validation: a schema error skips the whole file, unknown
keys are silent; see below).

## `settings.get`

Role: read (no attachment). Params: `{session_id}` or `{workspace_path}`
(absolute), or neither for the user and managed scopes only. Giving both
is `-32602`.

```json
{
  "session_id": "ses_…",
  "workspace_path": "/work/proj",
  "trusted": true,
  "profile": "",
  "sources": ["user", "project", "local"],
  "precedence": ["managed", "flag", "profile", "local", "project", "user", "system", "global"],
  "scopes": [
    {"scope": "managed", "path": "/etc/sxh/managed-settings.json", "exists": false, "loaded": true, "writable": false, "errors": 0},
    {"scope": "local", "path": "/work/proj/.sxh/settings.local.json", "exists": true, "loaded": true, "writable": true, "errors": 0},
    {"scope": "project", "path": "/work/proj/.sxh/settings.json", "exists": true, "loaded": true, "writable": true, "errors": 1},
    {"scope": "user", "path": "/home/u/.sxh/settings.json", "exists": true, "loaded": true, "writable": true, "errors": 0}
  ],
  "settings": [
    {"key": "permissions.allow", "type": "string_list", "status": "applied",
     "description": "Rules for tool calls that run without asking.",
     "set": true, "value": ["Bash(make test *)", "Read"],
     "items": [
       {"value": "Bash(make test *)", "scope": "local", "file": "/work/proj/.sxh/settings.local.json"},
       {"value": "Read", "scope": "user", "file": "/home/u/.sxh/settings.json"}
     ],
     "by_scope": {"local": ["Bash(make test *)"], "user": ["Read"]}},
    {"key": "permissions.defaultMode", "type": "enum",
     "enum": ["acceptEdits", "auto", "bypassPermissions", "default", "dontAsk", "plan"],
     "status": "applied", "description": "…", "set": true, "value": "acceptEdits",
     "scope": "user", "file": "/home/u/.sxh/settings.json",
     "by_scope": {"user": "acceptEdits", "system": "default"}},
    {"key": "env", "type": "string_map", "status": "applied", "description": "…",
     "set": true, "value": {"EDITOR": "vim"},
     "items": [{"name": "EDITOR", "value": "vim", "scope": "user", "file": "…"}],
     "by_scope": {"user": {"EDITOR": "vim"}}},
    {"key": "statusLine", "type": "object", "status": "applied",
     "note": "For clients: the TUI acts on it (the daemon serves it with settings.get).",
     "description": "…", "set": false, "value": null, "by_scope": {}}
  ],
  "diagnostics": [
    {"kind": "validation", "scope": "project", "file": "/work/proj/.sxh/settings.json", "line": 4, "column": 15,
     "key": "permissions.allow", "severity": "warning",
     "message": "Invalid permission rule \"Bash(\" was skipped: Malformed Tool(content) rule. …"}
  ],
  "validation_errors": [
    {"file": "/work/proj/.sxh/settings.json", "path": "permissions.allow", "severity": "warning",
     "message": "Invalid permission rule \"Bash(\" was skipped: Malformed Tool(content) rule. …",
     "invalid_value": "Bash(", "line": 4, "column": 15, "scope": "project"},
    {"file": "/home/u/.sxh/settings.json", "path": "permissions.defaultMode", "severity": "fatal",
     "message": "Invalid value. Expected one of: \"acceptEdits\", \"auto\", \"bypassPermissions\", \"default\", \"dontAsk\", \"plan\"",
     "suggestion": "Valid modes: …", "doc_link": "https://code.claude.com/docs/en/iam#permission-modes",
     "expected": "…", "invalid_value": "yolo", "line": 3, "column": 20, "scope": "user"}
  ],
  "tool_aliases": {"Task": ["Agent"], "Read": ["Read", "Glob", "Grep"], "Edit": ["Edit", "Write"], "…": []}
}
```

- With `session_id` the result includes the session's flag scope
  ([profiles.md](profiles.md)): `profile` is the active profile (`""` =
  none), and `scopes` has a `flag` entry (the session settings; `path` is
  a description, not a file) and a `profile` entry (`profile`,
  `profile_scope: user|project`, `path`). Values and rules that come from
  them carry `scope: "flag"` or `"profile"`. With `workspace_path` only
  the files are merged.
- `sources` lists which of the user, project and local files load for
  the session: all three unless the session limits them with
  `session.configure {setting_sources}` ([profiles.md](profiles.md),
  `--setting-sources`). A file left out has `loaded: false` and
  `skipped: "excluded by setting sources"` (when it exists); the
  managed, flag, profile and system layers always load.
- `scopes` lists the scope files, highest precedence first. `loaded` is
  false for the project and local files of an untrusted workspace
  (`skipped: "untrusted workspace"` when the file exists). `writable`
  says whether `settings.update` accepts the scope for this workspace.
  A scope without a file here (no workspace given) is left out.
- `settings` has one entry per known key, set or not, in a stable order.
  `type` is `string`, `bool`, `int`, `number`, `enum`, `string_list`,
  `string_map`, `list`, `object`, `union` or `any`. `status` is `applied` (the daemon uses the value) or
  `stored` (validated, merged, served and written only; `note` says why).
- A scalar or object entry carries the `scope` and `file` its value comes
  from; `scope` is `system` when it comes from the daemon configuration
  file. Lists and maps carry the origin of each element in `items`
  (`name` is the entry of a map). `by_scope` is what each scope sets
  before merging.
- `diagnostics` are the problems of the files, with sxh's location
  (`line`, `column`, 1-based, absent for an unreadable file) and `kind`:
  `validation` (Claude Code's validation, mirrored in
  `validation_errors`) or `note` (a key the scope may not set, an `env`
  variable a project may not set, a lenient key treated as unset; the
  file still loads). `severity` `error` means the whole file is skipped
  (`scopes[].skipped: "invalid"`); `warning` means only a malformed rule
  was dropped, or, in a managed source, that one invalid value was
  repaired: a managed file, a drop-in and `--managed-settings` are read
  value by value and never skipped for a schema error (a lock takes its
  restrictive value, an allowlist becomes empty, grants are withheld
  beside an unreadable deny list, another field is ignored alone;
  docs/config.md). `kept_last_valid: true`: the file became invalid while the
  daemon ran and its last valid version stays in effect. Unknown keys
  are not reported (Claude Code tolerates them).
- `validation_errors` (feature `settings.validation`) is Claude Code's
  list of validation errors, in its order (lowest source first): `file`,
  `path` (dotted key, `""` for invalid JSON), `message` (Claude Code's
  text), `severity` (`fatal`: the file is skipped; `warning`: a rule was
  dropped), and when known `suggestion`, `doc_link`, `expected`,
  `invalid_value`, `line`, `column`, `scope`. Clients show it as Claude
  Code does: the TUI's Settings Error / Settings Warning dialog at an
  interactive start, `/doctor` as `- <file> › <path>:
  <message>` lines. Always present (an empty list when nothing is wrong).
- **Managed settings of a session** (`--managed-settings <json>`,
  Claude Code's SDK parent tier): `session.create {managed_settings}` or
  `session.configure {managed_settings}`, a settings object (approver
  role; stored as the session configuration key `managed_settings`,
  inherited by subagents, `env` values redacted in `session.get`). Only
  what restricts is kept (deny and ask rules, `deniedModels`,
  `availableModels`, `disable*` switches set on, `allowManaged*Only`
  locks, `maxEffortLevel`, an `"exact"` `availableModelsMatch`, the
  sandbox deny lists, …). Without managed files it is the managed scope
  alone; with them it is left out unless they set
  `parentSettingsBehavior: "merge"`, which merges it under them
  (`scopes` then lists it with `path` "session managed settings
  (--managed-settings)", or `skipped` when left out).
- `session.configure {model}` refuses a model the settings do not allow
  with code `-32602`, Claude Code's message `Model 'x' is not available.
  Your organization restricts model selection.` and, as `data`, the line
  Claude Code's print mode shows before it runs on the default model:
  `Model "x" is restricted by your organization's settings. Using
  <default> instead.` (`sxh` prints it on stderr and continues). A family
  alias whose newest model is not allowed is accepted when an older one
  is. With feature `model_notice`, `session.configure` and `session.get`
  return `model_notice`: that line, whenever the session runs on another
  model than the one its configuration, `ANTHROPIC_MODEL` or the `model`
  setting names (absent otherwise). `session.configure {typed_model:
  true}` (not a configuration key) says that a user typed the name after
  `/model`: the default model, otherwise exempt from the list, is then
  refused by name (`default` still selects it).
- When `deniedModels` or an `"exact"` list leaves no model that can be
  the default, a turn is refused with code `-32602` and a message that
  starts with `sxh can't start: `.
- The `plugin` scope is the `settings.json` at the root of an enabled
  plugin: the lowest layer of the files, below the user file. A plugin
  may set only `agent` and `subagentStatusLine`; other keys are left out
  with a `note` diagnostic. It is never writable.
- The `global` scope is the `env` of `~/.sxh.json`, the lowest source of
  `env` (Claude Code reads `env` from `~/.claude.json`). It is listed in
  `scopes` only when the file exists and is never writable.
- `env` values may be secrets and are for approvers. A caller sees them
  only with the approver role (or above) on the connection and, when the
  call names a session, on its attachment to that session. For every
  other caller (observers, controllers, unattached clients) each value is
  replaced by `"<redacted>"` in `value`, `items` and `by_scope`, and the
  entry has `redacted: true`. The variable names and the scope and file
  each comes from are always reported. The same rule applies to
  `profiles.get` ([profiles.md](profiles.md)); `session.get` never shows
  the `env` values of session settings.

Errors: `-32602` relative `workspace_path` or both selectors; `-32001`
unknown session; `-32005` the daemon runs without the settings module.

## `settings.update`

Role: **approver** on `session_id`, a session of the workspace whose
settings are written. Every key shapes what sessions may do (permission
rules, the environment of commands, hooks), so the role is required for
every key and every scope, the user scope included.

Params:

| Field | |
|---|---|
| `session_id` | required; selects the workspace and carries the authorization |
| `scope` | `user`, `project` or `local` (`managed` is refused) |
| `key` | a key name (`permissions.allow`, `model`, …), one entry of a map key (`env.NAME`), or a member below an object whose members the schema does not name (`providers.<name>.baseUrl`, `daemon.http.enabled`, `sandbox.enabled`, `hooks.<event>`): the object is validated as the file would hold it after the write |
| `op` | `set` (default), `unset`, `add`, `remove` |
| `value` | `set`: the JSON value of the key (a string for `env.NAME`). `add` / `remove` (list keys only): a string or a list of strings. Ignored by `unset`. |

Result:

```json
{"scope": "local", "path": "/work/proj/.sxh/settings.local.json", "key": "permissions.allow",
 "changed": true, "created": true, "git_ignore": "added", "settings": { "…": "as settings.get" }}
```

`changed` is false when the file already had the requested content
(nothing is written, no event). `created` says the file did not exist.
`git_ignore` is present when the local file was created: `added` (the
file was appended to the clone's `info/exclude`), `already_ignored`,
`not_a_repository` or `failed`. `settings` is the merged view after the
write, as `settings.get` returns it for the session.

The write is atomic (temporary file and rename), keeps the keys the
daemon does not know and the order of keys, and takes effect immediately:
the next tool call sees it.

Refusals:

| Case | Error |
|---|---|
| caller attached below approver | `-32004` denied |
| caller not attached to the session | `-32000` unauthorized |
| `scope: managed` | `-32004` denied (read-only) |
| `project` or `local` scope of an untrusted workspace | `-32006` `untrusted_workspace` `{path}` |
| `permissions.defaultMode = bypassPermissions` by a caller who may not select that mode (needs an admin attachment or `permissions.allow_bypass`) | `-32004` denied |
| unknown scope, unknown key, invalid value or rule, `add`/`remove` on a key that is not a list, an allow rule naming no tool, `bypassPermissions` as default in the project or local scope | `-32602` |
| the file on disk has syntax errors (it is not overwritten) | `-32002` conflict |
| a `ConfigChange` hook of the session vetoed the change (exit 2 or `{"decision": "block"}`; it runs before the write; docs/protocol/extensions.md) | `-32004` `blocked by a ConfigChange hook: <reason>`, data `{reason: "blocked_by_hook", hook_event: "ConfigChange", message}` |
| unknown session | `-32001` |

## Event `settings.changed`

Ephemeral, sent on the event stream of every live session of the affected
workspace (for the user and managed files: every workspace the daemon has
been asked about). A client that missed it reads `settings.get`.

```json
{"session_id": "ses_…", "workspace_path": "/work/proj", "profile": "", "scopes": ["project"],
 "files": ["/work/proj/.sxh/settings.json"], "keys": ["permissions.allow"],
 "errors": 0, "reason": "file", "by": "cli-1"}
```

- `reason`: `file` (the file changed on disk), `update`
  (`settings.update`; `by` is the client), `trust` (the workspace's
  trust changed, so the project and local scopes started or stopped
  loading), `profile` (the session switched its profile or its session
  settings; sent to that session only, `scopes` is `profile` and/or
  `flag`) or `blocked` (a file changed on disk and a `ConfigChange` hook
  of the session refused it: the payload also has
  `blocked_by_hook: true` and `message`, the hook's reason, and the
  session keeps the settings it had).
- `profile`: the session's active profile after the change. A change of
  a profile file (`scopes: ["profile"]`) is sent only to the sessions
  whose active profile it is.
- `keys`: the keys whose value in that file changed. Empty when only
  diagnostics changed (for example the file became invalid and keeps its
  last valid values).
- `errors`: the number of error diagnostics of the file now.

The daemon polls the files about once a second. New values apply from the
next tool call (rules and modes), the next model call (`model`) or the
next turn (`env`, `permissions.additionalDirectories`), never in the
middle of a call.

Every reader of a session sees the same settings at the same moment: the
permission checks, `permission.rules.list`, `session.configure`'s checks
(such as the `disableBypassPermissionsMode` refusal) and the turn. When
the poll finds a changed file it holds the sessions the file concerns at
the settings they last read, in the same step as the reload, until their
`ConfigChange` hooks have run; a session never sees the new values and
then the old ones again. A session whose hook refused the change keeps
the old values until a change it accepts.

## Effect on other methods

- `permission.rules.list` lists the settings rules after the grants, with
  `source: "settings"`, the rule as written in `rule`, its `scope` and
  `file`, and `match` (`""`, `path` or `domain`). They are not removable
  through `permission.rules.remove`; use `settings.update`. `mode_source`
  is `settings` when the mode comes from `permissions.defaultMode` or was
  forced back to `default` by `permissions.disableBypassPermissionsMode`
  or `permissions.disableAutoMode`.
- The auto mode reads `permissions.disableAutoMode`, `autoMode.allow`,
  `autoMode.soft_deny`, `autoMode.hard_deny`, `autoMode.environment`
  (never from the project and local scopes), `autoMode.classifyAllShell`
  and `useAutoModeDuringPlan`
  ([permissions.md](permissions.md#auto-mode)); `permission.rules.list`
  returns the result in `auto_mode`. A client edits the user's lists
  with `settings.update` on `autoMode.<list>` (scope `user`).
- `permissions.blockReadsOutsideWorkingDirectories: true` makes the file
  tools refuse reads outside the working directories
  ([permissions.md](permissions.md#reads-outside-the-working-directories));
  `permission.deny {block_outside_reads: true}` writes it to the user
  scope.
- `session.configure {permission_mode: bypassPermissions}` is `-32004`
  when a settings scope disables that mode.
- `hooks.list` reports hooks of the settings files with scope `user`,
  `project`, `local` or `managed`, and those of the session's profile
  and session settings with scope `profile` or `flag`.
- Evaluation order with settings rules:
  [permissions.md](permissions.md#evaluation-order).

## Authorization summary

| Method | Transport | Attachment on the session |
|---|---|---|
| `settings.get` | — | — (read; `env` values need the approver role, names are shown to everyone) |
| `settings.update` | — | approver (`session_id`) |

## Clients

- The TUI's `/config` and `/permissions` panels read and write through
  these methods.
- `sxh config` (an sxh addition, [../cli.md](../cli.md#sxh-config-sxh-only))
  reads and writes the settings files directly, with the same
  validation, and needs no running daemon; `sxh doctor` lists invalid
  settings.

## Not implemented

- Keys reported with `status: "stored"` have no effect in the daemon
  (`note` says why; see [../config.md](../config.md#keys)).
