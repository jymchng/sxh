# Protocol: profiles

Profiles and the flag scope: named settings files a session selects, and
a settings object given to one session. The concept, file locations and
merge rules are in [../config.md](../config.md#profiles); the scope files
themselves are in [settings.md](settings.md).

- A **profile** is a JSON file with the keys of `settings.json` plus an
  optional `description`. User profiles:
  `~/.sxh/profiles/<name>.json`. Project profiles:
  `<workspace>/.sxh/profiles/<name>.json`, used only in trusted
  workspaces; they shadow user profiles of the same name. Names match
  `^[a-z0-9][a-z0-9_-]{0,63}$`.
- The **flag scope** of a session is its session settings (`flag`) above
  its active profile (`profile`). Precedence:
  `managed > flag > profile > local > project > user > system`.

## Capability string

`profiles` in `runtime.capabilities.features`.

## Selecting: `session.create` and `session.configure`

```json
{"method": "session.create", "params": {"name": "review", "workspace_path": "/work/proj",
  "profile": "review", "settings": {"model": "gpt-6-luna", "env": {"CI": "1"}}}}
```

- `profile` (optional): the active profile. It must exist for the
  workspace and be valid: unknown name `-32001`, a project profile of an
  untrusted workspace `-32006`, a bad name or a file with errors `-32602`.
  A profile whose `permissions.defaultMode` is `bypassPermissions` can be
  selected only by a caller who may select that mode (an admin, or
  `permissions.allow_bypass`), else `-32004`.
- `settings` (optional): a settings **object** for this session only (a
  launcher resolves `--settings <file>` to the file's content). Invalid
  keys or values are `-32602`; at most 256 KiB. `permissions.defaultMode:
  "bypassPermissions"` in it needs the right to select that mode
  (an admin, or `permissions.allow_bypass`), else `-32004`.
- Giving either needs the **approver** role on the connection (`-32004`).
- Without `profile`, the `defaultProfile` setting of the user (or
  managed) scope applies when that profile exists and is valid; otherwise
  the session has no profile (the daemon logs why).

Both are stored in the session configuration (`Session.config.profile`,
`Session.config.settings` as JSON text) and survive a daemon restart.

**Redaction.** `env` often carries tokens, and the session record is
readable by observers. Wherever a `Session` is returned (`session.get`,
`session.list`, the results of `session.create` and `session.configure`,
…), `config.settings` has every `env` value replaced by `"<redacted>"`;
the variable names and all other keys stay. This holds for every caller,
the creator included: read the values with `settings.get` as an approver.
The durable `session.config_changed` event carries the same redacted text
(as `shell.env_changed` names variables without values). The daemon
keeps and applies the real values.

```json
{"method": "session.configure", "params": {"session_id": "ses_…", "profile": "release"}}
{"method": "session.configure", "params": {"session_id": "ses_…", "settings": {"outputStyle": "terse"}}}
```

- `setting_sources` (session.configure only): which of the user, project
  and local settings files load for the session, as Claude Code's
  `--setting-sources`: a comma-separated list in the order `user`,
  `project`, `local` (for example `"user,local"`), or `"none"`. `""`
  clears the limit (all three load). Other spellings, unknown names and
  the full list are `-32602` (the error names the canonical form). The
  managed policy, the flag scope, the profile and the daemon defaults
  always load. Leaving a file out drops its rules, deny rules included,
  so this key needs the approver role too. `settings.get` reports the
  result as `sources`; the change sends `settings.changed` with
  `reason: "profile"` and `scopes: ["user", "project", "local"]`.
- `profile: ""` and `settings: ""` clear the key. The same checks as at
  creation apply.
- These keys (`profile`, `settings`, `setting_sources`) need the **approver** attachment role on the session
  (`-32004` for a controller), because they can change the permission
  rules. The other keys of the same call keep their own rules; one refused
  key rejects the whole call.
- The switch applies from the next tool call (rules, modes), model call
  (`model`, `effortLevel`) or turn (`env`, directories).
- Events: the durable `session.config_changed`
  `{session_id, changed: {"profile": "release"}, by}` and the ephemeral
  `settings.changed` with `reason: "profile"` for that session.

Subagent and fork sessions without keys of their own use their parent's
profile and session settings.

## `profiles.list`

Params: `{session_id}` or `{workspace_path}` (absolute; `""` or neither:
user profiles only). A read: no attachment needed.

```json
{
  "session_id": "ses_…",
  "workspace_path": "/work/proj",
  "trusted": true,
  "active": "review",
  "default": "base",
  "user_dir": "/home/me/.sxh/profiles",
  "project_dir": "/work/proj/.sxh/profiles",
  "profiles": [
    {"name": "release", "scope": "project", "path": "/work/proj/.sxh/profiles/release.json",
     "description": "Release work", "valid": true},
    {"name": "review", "scope": "user", "path": "/home/me/.sxh/profiles/review.json",
     "description": "Review only", "valid": true},
    {"name": "old", "scope": "user", "path": "…/old.json", "valid": false,
     "error": "…/old.json:3:12: model: must be a string"}
  ]
}
```

- Project profiles come first, then user profiles, each sorted by name.
- `valid` is false when the file has errors (`error` is the first). Such
  a profile cannot be selected.
- `shadowed: true`: a user profile hidden by a project profile of the
  same name. `skipped: "untrusted workspace"`: a project profile that
  cannot be used until the workspace is trusted.
- `active` is the session's profile (`""` without a session or profile);
  `default` is the `defaultProfile` setting.

## `profiles.get`

Params: `{name, scope?, session_id? | workspace_path?}`. `scope` (`user`
or `project`) picks one file; without it the name is resolved as a session
does (project profile of a trusted workspace, else user). A read.

```json
{
  "profile": {"name": "review", "scope": "user", "path": "…/review.json", "description": "Review only", "valid": true},
  "active": true,
  "content": {"description": "Review only", "model": "gpt-6-luna", "permissions": {"defaultMode": "plan"}},
  "text": "{\n  \"description\": \"Review only\", …\n}\n",
  "diagnostics": [],
  "effective": { "…": "a settings.get result" }
}
```

- `content` is the file's JSON object (`null` when the file is not valid
  JSON); `text` is the file as stored.
- `effective` is what `settings.get` would return for the session (or
  workspace) with this profile active, including the session's own
  session settings. It is computed by name: for a user profile that a
  project profile shadows, it shows the project profile's effect.
- `env` values are for approvers. A caller sees them only with the
  approver role (or above) on the connection and, when the call names a
  session, on its attachment to that session. Every other caller
  (observers, controllers, unattached clients) gets `"<redacted>"` in
  place of each `env` value in `content`, `text` and `effective`, with
  the variable names kept and `redacted: true`. For such a caller `text`
  is the redacted object re-serialized, not the file's bytes; when the
  file is not valid JSON, `text` is empty.
- Errors: unknown profile `-32001`; bad name or scope `-32602`.

## `profiles.save`

Params: `{session_id, name, scope, content}`; `scope` is `user` or
`project`, `content` the profile's JSON object. Requires the **approver**
role on the session, for user profiles too.

Result: `{"profile": Profile, "created": true}`.

- The content is validated as a settings file first; any error rejects
  the call (`-32602`) and nothing is written. Unknown keys are kept.
- The file is written atomically (temporary file and rename) with mode
  `0600`, pretty-printed. A project profile is written inside the
  workspace only (symbolic links that lead outside are refused).
- `-32006`: project scope of an untrusted workspace.
- `-32004`: `permissions.defaultMode: "bypassPermissions"` in a user
  profile without an admin attachment or `permissions.allow_bypass`. In a
  project profile that value is always `-32602`.
- Sessions that use the profile get `settings.changed` at once.

## `profiles.delete`

Params: `{session_id, name, scope}`. Requires the **approver** role.
Result: `{"deleted": true, "name", "scope", "path"}`. Unknown profile:
`-32001`; project scope of an untrusted workspace: `-32006`.

Sessions that use the profile keep its name and get nothing from it:
`settings.get` carries an error diagnostic (`scope: "profile"`, "does not
exist") until the profile exists again or the session switches.

## Hot reload and events

Profile files are watched like the other settings files (polled about
once a second; an invalid file keeps its last valid values).

| Event | When | Payload |
|---|---|---|
| `settings.changed` (ephemeral), `reason: "file"`, `scopes: ["profile"]` | the file of a profile changed, appeared or disappeared | sent to the sessions whose active profile it is; `profile`, `files`, `keys`, `errors` |
| `settings.changed`, `reason: "profile"` | a session switched its profile or session settings | sent to that session; `profile` is the new one, `scopes` is `profile` and/or `flag` |
| `settings.changed`, `reason: "trust"` | the workspace's trust changed (project profiles start or stop loading) | see [settings.md](settings.md) |
| `session.config_changed` (durable) | `session.configure` changed `profile` or `settings` | `{session_id, changed, by}` |

`settings.get {session_id}` reports the active profile (`profile`), the
`flag` and `profile` layers in `scopes`, and `scope: "flag" | "profile"`
on the values and rules that come from them. `permission.rules.list`
lists their rules with `source: "settings"` and that scope.

## Authorization summary

| Method | Transport | Attachment on the session |
|---|---|---|
| `profiles.list`, `profiles.get` | — | — (reads; `env` values need the approver role, see `profiles.get`) |
| `profiles.save`, `profiles.delete` | — | approver (`session_id`) |
| `session.create` with `profile` or `settings` | approver | — |
| `session.configure` with `profile` or `settings` | — | approver (`session_id`) |

## Clients

- **Launcher** (`sxh`): `--profile <name>` (else `SXH_PROFILE` for a new
  session; `--profile ""` clears), `--settings <file-or-json>` (Claude
  Code's flag: a value starting with `{` is a JSON object, anything else
  the path of a JSON file, sent as `settings`) and `--setting-sources
  <list>` (Claude Code's flag; `""` loads none of the three files). The
  launcher sends them with `session.configure` as approver after
  selecting the session, before the TUI or `-p` starts; a refusal ends
  the launch with exit status 1 (a session the launcher just created is
  archived and deleted). Unlike Claude Code, whose flags last one
  process, the values are stored with the session: resuming it without
  the flags keeps them.
- **CLI**: `sxh profile list | show <name> [--effective] | create <name>
  [--from-current] [--description TEXT] [--force] | edit <name> |
  delete <name>`, with `--scope user|project`, `--workspace DIR`,
  `--session ID` and `--json`. Writes go through `profiles.save` and
  `profiles.delete` on `--session` or a temporary session that the
  command removes. `create --from-current` copies the model, effort,
  permission mode, output style and session settings of `--session` (or
  the newest session of the workspace). `edit` opens `$VISUAL`/`$EDITOR`
  and saves through the daemon, which validates the result.
- **TUI**: `/profile` lists the profiles by scope (active, default,
  invalid, shadowed and untrusted ones marked); Enter shows a profile
  with "Switch to", "Show settings" and "Back"; "No profile" clears.
  `/profile <name>`, `/profile none` and `/profile show [name]` do the
  same directly. `/status` names the active profile among the setting
  sources (`Profile review (user)`), and a `Profile` row when the active
  profile's file is missing.

## Hooks

`hooks` in a profile or in session settings run for that session, after
the hooks of the other settings files, as Claude Code runs the hooks of
its `--settings` source. Their `scope` is `profile` or `flag`.
