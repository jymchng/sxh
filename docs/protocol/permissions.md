# Protocol: permissions, modes, grants and workspace trust

This page documents the permission surface of the daemon: permission modes,
the approval prompt context, grants and rules, protected paths, and workspace
trust. Questions and plan approval are in [interactions.md](interactions.md).

The daemon is authoritative. A client never decides whether a tool may run; it
shows what the daemon asks, and sends the decision of an authorised human.

## Capability strings

`runtime.capabilities.features` contains:

| String | Meaning |
|---|---|
| `permission_modes` | `permission_mode` is enforced for every tool call; `runtime.capabilities.permission_modes` lists the accepted modes. |
| `permission_grants` | `permission.approve` accepts `scope`, `rule` and `then_mode`; approvals carry `title`, `risk`, `reason`, `effects`, `grant_options`, `then_modes` and `applied`. |
| `permission_rules` | `permission.rules.list`, `permission.rules.add` and `permission.rules.remove` exist. |
| `permission_blocked` | Policy denials are recorded (`permission.blocked`) and listed by `permission.blocked.list`. |
| `auto_mode` | The `auto` permission mode exists ([Auto mode](#auto-mode)): `session.create` takes `interactive`, `permission.rules.list` returns `auto_mode`, tool results carry `auto_mode`, `permission.blocked` has the source `classifier`, and a plan may be approved with `next_mode: "auto"`. |
| `tool_paths_outside` | The file tools accept any path, relative to the workspace root or absolute. A path outside the working directories is decided by the policy (verdict source `working_dirs`, see [Paths outside the working directories](#paths-outside-the-working-directories)) instead of refused by the tool. |
| `tool_read_before_write` | `edit_file` and `write_file` refuse an existing file the session has not read with `read_file`, or that changed on disk since, before any permission prompt, with Claude Code's texts ([edit-grep](../cc-parity/edit-grep.md)). |
| `tool_grep` | `search_text` takes Claude Code Grep's input (`pattern`, `output_mode`, `-A`/`-B`/`-C`, `-n`, `-i`, `-o`, `type`, `multiline`, `head_limit`, `offset`) and gives its output; `query`, `regex` and `max_hits` still work. |
| `tool_read` | `read_file` is Claude Code's Read: `cat -n` numbered lines (`N\t<line>`), `offset`/`limit`, 256 KiB and 25000-token limits with its texts, `allow_large`, empty-file and offset-past-end reminders, images (as image blocks), PDFs (`pages`), notebooks (cells with outputs) ([read-glob-notebook](../cc-parity/read-glob-notebook.md)). |
| `tool_glob` | `search_files` is Claude Code's Glob: matches sorted by modification time, at most 100 with its truncation note, `No files found`, an absolute pattern searches below its folder. |
| `tool_notebook_edit` | `notebook_edit` (Claude Code's NotebookEdit: `replace`, `insert`, `delete` one cell) exists; like `edit_file` it needs a prior `read_file` of the notebook, unchanged since. `edit_file` refuses a `.ipynb` file. |
| `workspace_trust` | `workspace.trust.get` and `workspace.trust.set` exist; `session.create` may fail with `-32006`. |
| `session_create_untrusted` | `session.create` and `session.create_worktree` take `untrusted: "allow"` from a client that cannot ask its user; `workspace.trust.get` reports `home`, and the home folder cannot be trusted permanently. |

## Configuration

```json
{
  "permissions": {
    "default_effect": "allow",
    "default_mode": "default",
    "allow_bypass": false,
    "interaction_timeout": "0s",
    "rules": [
      {"tools": ["execute_shell"], "effect": "ask"},
      {"effects": ["write"], "effect": "ask"},
      {"tools": ["execute_shell"], "resources": ["git status *", "ls *"], "effect": "allow"}
    ]
  },
  "workspace": {"require_trust": true}
}
```

| Key | Default | Meaning |
|---|---|---|
| `permissions.default_mode` | `default` | Mode of a session whose `permission_mode` is not set. `bypassPermissions` is only accepted here together with `allow_bypass: true`. When the key is not set at all, a session created with `interactive: true` starts in `auto` ([Auto mode](#auto-mode)). |
| `permissions.disable_auto_mode` | `false` | Removes the `auto` mode: no session starts in it, `session.configure` refuses it, and a session left in it is treated as `default`. Not valid together with `default_mode: "auto"`. |
| `auto_mode` | built-in rules | The auto mode classifier: its rule lists, model and options. See [Auto mode](#auto-mode). |
| `permissions.allow_bypass` | `false` | Lets a controller select `bypassPermissions`. Without it only a client attached as **admin** may. |
| `permissions.interaction_timeout` | `0s` (none) | The daemon's deadline for a question, plan approval or elicitation nobody answers in any client: it then expires unanswered. Separate from the terminal's idle timeout of a question (`askUserQuestionTimeout`), see [interactions.md](interactions.md#idle-timeout-of-a-question). |
| `permissions.rules[].tools` | none | Tool-name globs. |
| `permissions.rules[].effects` | none | Tool effect classes (`read`, `write`, `shell`, `network`, `agent`). A rule with effects matches only tools declaring one of them. A rule needs `tools`, `effects` or both. |
| `permissions.rules[].resources` | none | Optional resource patterns. A rule with resources matches only calls whose resource matches one of them. |
| `workspace.require_trust` | `true` | `session.create` on an untrusted workspace fails with `-32006`, so the client asks its trust question first (as Claude Code always does). `false` creates sessions anywhere; project configuration still loads only in a trusted workspace. Env `SXH_REQUIRE_TRUST`. See [Enforcement](#enforcement). |

**Shipped default rules.** `default_effect` is `allow`, and two rules ask:
`execute_shell` (every shell command) and every tool declaring the `write`
effect (`write_file`, `edit_file`, `git_commit`, `create_worktree`,
`remove_worktree`, and area tools that write). In `default` mode a file edit
therefore shows an "Edit file" / "Create file" prompt; `acceptEdits` allows
file edits without asking. Reads (`read_file`, `list_directory`, the search
tools, `git_status`, `git_diff`) are allowed. A configuration that sets
`permissions.rules` replaces the shipped rules.

## Permission modes

The mode is session configuration (`Session.config.permission_mode`), set with
`session.configure {session_id, permission_mode}` (role: controller) and
reported by the durable event `session.config_changed {session_id, changed:
{permission_mode}, by}`. An empty value clears it back to
`permissions.default_mode`. The mode is read for every tool call, so a change
applies to the next tool call of a running turn.

| Mode | Behaviour |
|---|---|
| `default` | Rules decide. This is the manual mode. |
| `acceptEdits` | File edit tools (`write_file`, `edit_file`) on paths inside the working directories and common file commands inside the workspace (`mkdir`, `touch`, `mv`, `cp`, `rm`, `rmdir` with every path inside the workspace) are allowed without asking. Everything else follows the rules. |
| `plan` | Tools that write or execute are **denied**; the denial names `exit_plan_mode`. A shell command on the read-only allow-list is not denied and follows the rules. Read, network and agent tools follow the rules. |
| `dontAsk` | Whatever would ask is denied. Nothing prompts. |
| `bypassPermissions` | Everything is allowed except explicit deny rules; protected and critical paths still ask. Needs an admin attachment or `permissions.allow_bypass`. |
| `auto` | Nothing routine prompts: read-only calls, edits inside the working directories and calls an allow rule covers run; every other call that would ask is decided by a classifier (a side request to a model), which allows or denies it. See [Auto mode](#auto-mode). |

With the command sandbox on (`sandbox.enabled`, [sandbox](sandbox.md)),
`sandbox.auto_allow` turns the *ask* of a shell command that runs sandboxed
into *allow* (verdict source `sandbox`), and `dangerously_disable_sandbox`
makes a shell call ask in every mode. Deny rules, plan mode and `dontAsk`
are never relaxed.

Errors of `session.configure` for this key: `-32602` for an unknown mode,
and `-32004` (`message: "denied"`) when `bypassPermissions` is requested by
a client whose attachment on the session is not **admin** and
`permissions.allow_bypass` is off, or when `auto` is requested where auto
mode is turned off (`data.message`: `auto mode is disabled by <source>`).
Nothing in the call is applied then.

A session whose parent session (subagent lineage) is in plan mode is treated as
being in plan mode, whatever its own setting.

While a session is in plan mode the daemon appends a plan-mode section to the
system prompt of every model call. It tells the model to explore, to write
nothing, and to present its plan with `exit_plan_mode`.

### Read-only shell allow-list (plan mode)

A command is read-only when every simple command in it (split on `;`, `&&`,
`||`, `|` and newlines; `timeout`, `nohup`, `time` and `nice` wrappers
stripped) is one of:

`ls cat head tail wc pwd grep egrep fgrep rg find echo printf which type whoami
id hostname uname stat du df cut tr diff cmp basename dirname realpath readlink
env printenv true false test [ nl od hexdump column jq sha256sum sha1sum md5sum
cksum ps cd tac rev comm fold expand sort uniq tree date file`, or `git` with
`status log diff show shortlog blame describe rev-parse rev-list ls-files
ls-tree cat-file merge-base grep whatchanged name-rev cherry count-objects
show-ref for-each-ref diff-tree diff-files diff-index check-ignore version
help`, `git branch` in its listing forms, `git remote [-v|get-url]`, `git tag
[-l|-n]`, `git stash list|show`, `git config --get*|--list`, `git reflog
[show]` and `git worktree list`.

The command is **not** read-only when it has any of these: an output
redirection other than to `/dev/null` or a descriptor (`2>&1`); variable or
command substitution; a subshell; a here-document; a background job; an
environment assignment; an unbalanced quote; a command given by path; a writing
flag of a listed command (`find -delete/-exec`, `sort -o`, `git -c`, `git …
--output`, `rg --pre`, `date -s`, …). A pipe into a writer fails because the
writer is not on the list.

This is text matching, not a sandbox. It decides only whether plan mode denies
the command outright; a read-only command still goes through the rules (with
the shipped configuration it asks).

## Evaluation order

For every tool call the daemon evaluates, in this order:

1. **Explicit deny.** A deny rule from any source (session grant, workspace
   grant, settings file, configuration) denies. Nothing overrides it.
2. **Plan mode** denies writers.
3. **Settings `ask` rules** (`permissions.ask` of the
   [settings files](../config.md)) ask, in every mode; no grant or allow
   rule silences them.
4. **The other modes.** `bypassPermissions` allows; `acceptEdits` allows
   file edits inside the working directories and workspace file commands.
5. **Session grants.**
6. **Workspace grants.**
7. **Settings `allow` rules** (`permissions.allow`).
8. **Configuration rules** (the daemon configuration file).
9. **`permissions.default_effect`.**

Within a grant layer or the configuration rules the most specific matching
rule wins: an exact tool name beats a glob, more literal characters beat
fewer, then the more specific resource pattern; ties go to the most
restrictive effect (deny, ask, allow). Rule order in the configuration file
does not matter. Settings rules have no specificity: deny beats ask beats
allow, as in Claude Code. Their syntax (`Tool(specifier)`, Claude Code tool
names as aliases, gitignore-style file rules, `domain:` rules) is described
in [../config.md](../config.md#permission-rules).

Three adjustments apply to the result:

- **Paths outside the working directories** (below) ask unless an allow
  rule that names the path, or a settings or configuration rule on the
  tool, allowed the call (steps 5 to 9).
- **Protected and critical paths** (below) are never allowed without asking,
  in any mode, unless an allow rule names exactly that resource.
- In `dontAsk`, a remaining "ask" becomes a denial.
- In `auto`, a remaining "ask" goes to the classifier, with the exceptions
  listed under [Auto mode](#auto-mode).

`ask_user_question` and `exit_plan_mode` never need an approval of their own
(only an explicit deny rule blocks them).

### Rule patterns

A rule is `{tool_pattern, resource_pattern?, effect}`.

- `tool_pattern` is a glob over the tool name (`*`, `?`, `[...]`).
- `resource_pattern` is matched against the call's resource: the path of a
  file tool, the command of `execute_shell`. `*` matches any run of characters
  (including `/`), `?` one character, `\` escapes the next character. Empty
  matches everything.
- Paths are also matched cleaned and relative to the workspace root, so
  `src/*` matches `/work/proj/src/a.go` in workspace `/work/proj`.
- Shell commands are matched per simple command, wrappers stripped. An
  **allow** rule covers a compound command only when every part matches it and
  nothing in the command is unreadable or redirected to a file. An **ask** or
  **deny** rule applies when the whole command or any part matches. A pattern
  ending in ` *` also matches the bare command (`npm test *` matches `npm
  test`). A pattern without wildcards matches only that exact command.
- An allow grant must name a tool with at least one literal character.

### Paths outside the working directories

The working directories of a session are its workspace root and its
additional roots (`session.add_dir`, `sxh --add-dir`, `/add-dir`,
`permissions.additionalDirectories` of the settings files). As in Claude
Code, the file tools (`read_file`, `write_file`, `edit_file`,
`list_directory`, and `search_files`/`search_text` through their `path`
parameter) accept any path: relative to the workspace root, absolute, or
`~/…`. The tool does not refuse a path outside the working directories; the
policy decides it. A path is outside when, as written or with its symbolic
links resolved (the longest existing prefix), it is not below a working
directory: a link inside the workspace that leads out is outside.

| Mode | Read outside | Write outside |
|---|---|---|
| `default` | asks | asks |
| `acceptEdits` | asks | asks (only edits inside are auto-allowed) |
| `plan` | asks | denied (plan mode) |
| `dontAsk` | denied | denied |
| `bypassPermissions` | allowed | allowed |
| `auto` | asks | the classifier decides |

Unchanged for such a call: deny rules (matched on the path as written and on
where its links land; `Read(//etc/**)` also covers a search below `/etc`),
settings ask rules, protected and critical paths (a write to `~/.bashrc` or
to a `.git` directory asks in every mode), and the daemon's own state
(denied). In the other modes the call asks unless an allow rule lifts it:

- a grant or rule whose resource pattern covers the path (an allow rule
  must cover where its links land too), such as the grant the prompt offers
  for the file's directory, or a settings rule `Read(//srv/data/**)`;
- a settings or configuration rule on the tool (`Read`, `Edit`).

`permissions.default_effect` and a tool-wide grant (`Yes, allow all
edit_file calls during this session`, given for a call inside) do not lift
it.

The verdict of such an ask has `source: "working_dirs"` and the reason

```
sxh requested permissions to read from /etc/hosts, but you haven't granted it yet. It is outside the working directories (/work/proj, /srv/shared).
```

(`write to` for a write; for a link: `… /work/proj/notes leads to
/home/u/secret, which is outside the working directories (…).`). The prompt
title is the tool's (`Read file`, `Edit file`, …); a write has `risk:
"medium"` and no `then_modes`. `grant_options` offers,
besides `once`, a `session` and a `workspace` grant for the directory
(`{tool_pattern: "read_file", resource_pattern: "/srv/data/*"}`), labelled as
Claude Code labels them: `Yes, allow reading from /srv/data during this
session` / `Yes, and always allow reading from /srv/data in this workspace`,
and for a write `Yes, and always allow access to /srv/data for this session`
/ `… in this workspace`. A search outside, or a path whose links lead elsewhere, is
approved once only. A preview (`tool.preview`, edit hunks) is not computed for
a file outside before the decision.

A file the daemon keeps for the calling session (a background command's log,
a saved command output) is not outside: `read_file` reads it without asking.

**Shell commands** may touch any path, as in Claude Code; only the working
directory is kept inside (a `cd` that leaves the working directories is reset,
see [shell.md](shell.md)). An allow rule or grant (`cat *`) does not cover a
command that names an absolute or `~` path outside the working directories as
an argument of a path command (`cat`, `ls`, `cp`, `rm`, `grep`, `find`, …) or
as an output redirection: the command asks, with the reason

```
cat in '/etc/passwd' needs approval. The path is outside the working directories for this session (/work/proj). Allowing runs the command as written.
```

and `acceptEdits` does not auto-allow it. A rule on the whole tool
(`execute_shell` or `Bash` without a specifier, like Claude Code's bare
`Bash` allow rule), `bypassPermissions` and the sandbox (`sandbox.auto_allow`)
apply as usual. Relative paths (`../x`) are not checked: the gate does not
know the shell's working directory at run time.

A tool called without the permission gate (a direct call in tests) keeps to
the workspace and reports `path … escapes workspace root …`.

### Protected and critical paths

Writes to these always ask (deny in `plan` and `dontAsk`), also in
`acceptEdits` and `bypassPermissions`:

- directories `.git`, `.sxh`, `.vscode`, `.idea`, `.husky`, `.ssh`
  (any path with such a component below the working directory that holds it;
  every component of a path outside the working directories; a file tool's
  path is checked as written and where its links land);
- files `.gitconfig`, `.gitmodules`, `.bashrc`, `.bash_profile`, `.bash_login`,
  `.bash_logout`, `.zshrc`, `.zprofile`, `.zshenv`, `.zlogin`, `.profile`,
  `.envrc`, `.mcp.json`, `.npmrc`, `.ripgreprc`.

For `execute_shell` the check covers output redirections and the arguments of
file commands (`cp`, `mv`, `rm`, `tee`, `sed`, `ln`, `chmod`, …).

`rm` and `rmdir` on a critical path always ask: the filesystem root, a
top-level system directory, the home directory, the workspace root or one of
its ancestors, or a bare wildcard over one of them.

Such requests have `risk: "high"` and can only be approved once (no grant is
offered). `permission.rules.list` returns the protected names in `protected`.

## Approvals

`permission.requested` (durable) and the approval objects returned by
`permission.list {session_id?, state?}`, `permission.get {approval_id}`,
`permission.approve` and `permission.deny` carry, besides the Phase 0 fields (`id`/`approval_id`,
`session_id`, `turn_id`, `tool`, `operation`, `resource`, `state`, `call_id`,
`input`, `summary`, `requested_by`, `expires_at`, …):

| Field | Type | Meaning |
|---|---|---|
| `title` | string | `Bash command`, `Edit file`, `Create file`, `Overwrite file`, `Read file`, `Fetch` or `Tool use`. |
| `risk` | `low`\|`medium`\|`high` | High risk: protected or critical path, `sudo`, `rm -r/-f`, `git push --force`, `git reset --hard`, `git clean`, `chmod -R`, a download piped into a shell. A high-risk prompt should focus `No`. |
| `reason` | string | Why the request asks (the rule, the default policy, or the protected path). |
| `effects` | string[] | The tool's declared effects (`read`, `write`, `shell`, `network`, `agent`). |
| `grant_options` | object[] | The scopes the daemon offers: `{scope, rule?: {tool_pattern, resource_pattern?}, label}`. Always contains `once`. Clients offer these and do not invent patterns. |
| `then_modes` | string[] | The "approve and switch" option to show: `["acceptEdits"]` for a low-risk file edit, else empty (not for a protected path or a path outside the working directories, which acceptEdits would still ask for). |
| `applied` | object | After a decision: `{scope, grant_id?, rule?, then_mode?}`. `{}` before. |

### `permission.approve`

Role: **approver** on the approval's session.

Params:

| Field | Type | Meaning |
|---|---|---|
| `approval_id` | string | Required. |
| `note` | string | Optional comment passed to the model. |
| `scope` | `once`\|`session`\|`workspace` | Default `once`. `session` and `workspace` also create a grant. |
| `rule` | `{tool_pattern, resource_pattern?}` | The grant's rule (`session` and `workspace` only). Omitted: the rule the daemon offered for that scope in `grant_options`. A given rule must match the approved call. |
| `then_mode` | `acceptEdits`\|`default` | Approve and switch the session's permission mode. Any other value (including `bypassPermissions`) is `-32602`. |

The decision, the grant (with `permission.grant_added`) and the mode change
(with `session.config_changed {changed: {permission_mode}, by}`) are committed
in one transaction, serialized with the session's other updates. Result: the
approval with `applied`. A `session` grant's rule lasts as long as the
session (`session.delete` removes it); a `workspace` grant applies to every
session with the same workspace path and survives restarts and the deletion
of the session it was created through. A request on a protected or critical path, or a
high-risk command, offers `once` only.

Errors: `-32602` invalid `scope`, `rule` or `then_mode`, or a scope the request
does not offer (a high-risk request is `once` only); `-32002` the approval is
already resolved (the first decision wins); `-32001` unknown approval;
`-32000`/`-32004` not attached or not an approver.

### `permission.deny`

Role: approver. Params `{approval_id, note?}`. The tool call fails with the
note as the reason the model sees.

### Approval events

| Event | Durable | Payload additions |
|---|---|---|
| `permission.requested` | yes | all fields above |
| `permission.approved` | yes | `resolved_by`, `note`, `applied` |
| `permission.denied` | yes | `resolved_by`, `note` |
| `permission.expired` | yes | the approval timed out; expiry never approves |
| `permission.cancelled` | yes | `reason`: the requesting execution went away (turn cancelled, daemon restart) |
| `permission.grant_added` | yes | `{grant_id, scope, session_id, workspace_path, tool_pattern, resource_pattern, effect, created_by, source_approval_id, created_at}` |
| `permission.grant_removed` | yes | the same plus `removed_by` |
| `permission.blocked` | yes | a call denied without asking (deny rule, `plan`, `dontAsk`, the auto mode classifier): `{session_id, turn_id, call_id, tool, resource, summary, title, reason, source, rule_id, mode, risk, effects}`. A classifier block has `source: "classifier"`, the classifier's reason in `reason`, and `classifier: {category, stage, model}`. |

While an approval waits, the owning turn is `WAITING_FOR_APPROVAL`
(`turn.status_changed {reason: "approval"}`), and an ephemeral
`agent.progress {phase: "awaiting_approval", approval_id, tool, call_id,
summary, title, risk}` is published.

## Rules

### `permission.rules.list`

Role: read (no attachment). Params `{session_id}`. Result:

```json
{
  "session_id": "ses_…",
  "mode": "default",
  "mode_source": "session",
  "modes": ["default", "acceptEdits", "plan", "dontAsk", "bypassPermissions", "auto"],
  "bypass_allowed": true,
  "default_effect": "allow",
  "rules": [
    {"id": "grt_…", "source": "session", "tool_pattern": "execute_shell",
     "resource_pattern": "npm test *", "effect": "allow", "removable": true,
     "created_by": "cli-1", "source_approval_id": "apr_…", "created_at": "…"},
    {"id": "grt_…", "source": "workspace", "tool_pattern": "edit_file",
     "resource_pattern": "src/*", "effect": "allow", "removable": true,
     "workspace_path": "/work/proj"},
    {"id": "config:0", "source": "config", "tool_pattern": "execute_shell",
     "effect": "ask", "removable": false}
  ],
  "protected": {"dirs": [".git", "…"], "files": [".bashrc", "…"]}
}
```

`mode_source` is `session`, `parent` (plan mode inherited from the parent
session), `settings` (`permissions.defaultMode` of a settings file, or
`bypassPermissions` forced back to `default` by
`permissions.disableBypassPermissionsMode`) or `default`. Rules of the
settings files are listed with `source: "settings"` and the extra fields
`rule` (as written), `scope`, `file` and `match`
([settings.md](settings.md#effect-on-other-methods)); they are changed
with `settings.update`. `bypass_allowed` says whether the calling client (by its
attachment on the session) may select `bypassPermissions`. Rules are listed in
evaluation order. Configuration rules have ids `config:<n>`, are not removable,
and carry `tool_effects` when they select tools by effect (the shipped write
rule is `{"tool_pattern": "*", "tool_effects": ["write"], "effect": "ask"}`).
With the feature `auto_mode` the result also has `auto_mode`
([Auto mode](#auto-mode)).
Errors: `-32602` without `session_id`; `-32001` unknown session.

### `permission.rules.add`

Role: **approver**. Params `{session_id, scope: session|workspace,
tool_pattern, resource_pattern?, effect: allow|ask|deny}`. Result `{rule}`
and the durable event `permission.grant_added` on the session.
Adding a rule identical to an existing one returns the existing rule. A
workspace rule applies to every session with the same workspace path and
survives restarts; a session rule lasts as long as the session.

Errors: `-32602` invalid scope, pattern or effect, or an allow rule whose
tool pattern has no literal character (use `bypassPermissions` instead).

### `permission.blocked.list`

Role: read. Params `{session_id, limit?}` (default 50, at most 200). Result
`{blocked: [...]}`, newest first: each entry is a `permission.blocked`
payload plus `sequence` and `occurred_at` (Unix nanoseconds). A client uses it
for a "Recently blocked" view and offers a rule (`permission.rules.add`) or a
retry.

### `permission.rules.remove`

Role: **approver**. Params `{session_id, rule_id}`. Only a session grant of
that session or a workspace grant of its workspace can be removed. Result
`{removed: true, rule}`. Errors: `-32001` unknown rule (including a
configuration rule or a rule of another session).

## Auto mode

Feature `auto_mode`. The mode follows Claude Code 2.1.337's auto mode
([study](../cc-parity/permission-modes.md)): routine calls run without a
prompt, and a classifier (a side request to a model) decides the calls
that would otherwise ask.

### Where it applies

- **Start mode.** `session.create {…, interactive: true}` marks a session
  created by a person's terminal. Such a session starts with
  `permission_mode: "auto"` unless `permissions.default_mode` is set in
  the daemon configuration, a settings file sets
  `permissions.defaultMode`, auto mode is turned off, the session has a
  parent, or the call names a mode. Without `interactive` a session
  starts as before (`permissions.default_mode`, else `default`).
- **Turning it off.** `permissions.disable_auto_mode: true` (daemon
  configuration) or `permissions.disableAutoMode: "disable"` (any settings
  file). `session.configure {permission_mode: "auto"}` then fails with
  `-32004`, and a session whose stored mode is `auto` is evaluated as
  `default` (`mode_source: "settings"`).
- **Subagents** inherit the mode of their parent session.

### What decides a call

| Call | Verdict |
|---|---|
| Matches a deny rule; protected or critical path; a floor of the managed settings | as in every mode |
| Matches an ask rule somebody wrote for it: a settings `ask` rule, an ask grant, or a configuration ask rule that names resources | asks. For a settings rule the `reason` is `Rule <rule> from <scope> settings overrides auto mode.` and, on a second line, `/permissions to let auto mode decide`. The broad configuration rules (the shipped "shell and writes ask") are what the classifier replaces |
| Read-only tool; shell command on the [read-only allow-list](#read-only-shell-allow-list-plan-mode) that names no path outside the working directories | allowed, no classifier |
| File edit inside the working directories, and the file commands `acceptEdits` allows | allowed, no classifier |
| Matches an allow rule or grant | allowed, no classifier. Ignored for a shell call in auto mode: an allow rule on the whole tool or on any command, and a wildcard rule whose prefix is an interpreter or a command runner (`python`, `python3`, `node`, `deno`, `tsx`, `ruby`, `perl`, `php`, `lua`, `npx`, `bunx`, `npm run`, `yarn run`, `pnpm run`, `bun run`, `npm exec`, `pnpm dlx`, `bash`, `sh`, `zsh`, `fish`, `ssh`, `eval`, `exec`, `env`, `xargs`, `sudo`; also `npm *` and `pyth*`). A rule that names one exact command is kept |
| Read outside the working directories | asks |
| Anything else that would ask | the classifier |

`auto_mode.classify_all_shell` (or `autoMode.classifyAllShell: true` in any
settings file) sends every shell command that is not read-only to the
classifier, whatever the allow rules say. The [sandbox](sandbox.md) applies
as in the other modes.

### The classifier

For each such call the daemon sends up to two requests to the session's
provider and model (`auto_mode.provider` and `auto_mode.model` name another
one). No tools are offered.

- **System prompt**: the monitor's instructions, the rules inside
  `<permissions>` (Environment, HARD BLOCK, SOFT BLOCK, ALLOW, the user's
  deny rules), the classification process, the output format and the
  session context (working directories).
- **User message**: `<transcript>`, one JSON object per line,
  `</transcript>`, then the stage's instruction. The transcript has the
  user's messages (`{"user": "…"}`), the messages of a delegating agent in
  a subagent session (`{"delegating_agent": "…"}`), the session's earlier
  tool calls (`{"<tool>": <input>}`; a shell call as its command text) and
  the call under review, last. Assistant text and tool results are not
  sent. At most 200 entries, each cut at 8 KiB.
- **Stage 1** (`max_tokens` 2112) screens without the allow rules and
  without user intent; `<block>no</block>` allows the call. Otherwise
  **stage 2** (`max_tokens` 10240) decides with the full process.
- **Answer**: `<block>yes|no</block>`, and for a block
  `<category>…</category><reason>…</reason>`.
- A request that fails or cannot be read is retried once. `auto_mode.timeout`
  (default `60s`) bounds the whole decision.

Outcomes:

| Outcome | Effect |
|---|---|
| allow | The call runs. Its `tool_result` item has `auto_mode: {"decision": "allowed"}`. |
| block | The call does not run. The model gets `Permission for this action was denied by the auto mode classifier. Reason: <reason>` and guidance on going on without it; the `tool_result` item (`is_error: true`) has `auto_mode: {"decision": "blocked", "reason": "<reason>"}`; `permission.blocked` is recorded with `source: "classifier"`. |
| block, over the limit | After 3 consecutive blocks or 20 in the session (`max_consecutive_denials`, `max_total_denials`) the blocked call asks instead. `reason`: `Auto mode needs your confirmation for this command.` (`tool` for another tool), `<N> consecutive actions were blocked. Please review the transcript before continuing.`, an empty line, `Latest blocked action: <reason>`. An allowed call or an approval of this prompt resets the consecutive count. |
| no answer (no provider, error, timeout, unreadable) | The call **asks**, as in `default` mode. `reason` starts with `Auto mode could not check this action (<why>), so it asks you instead.`, then the reason the call would ask for. Nothing runs without a decision. |

A classifier decision has verdict source `classifier`. Clients render
`auto_mode.decision`: `Allowed by auto mode` under the call's result, and
for a block `Blocked by auto mode · /permissions to review` with the
reason.

While a session is in auto mode the daemon appends a short section to the
system prompt of every model call: start working without waiting for
approvals, destructive or hard-to-undo actions still need the user's
explicit request, send nothing to places the user did not name, and do not
work around a block.

### Plan mode

With auto mode available, plan mode uses the same checks for the calls it
does not deny, for an interactive session whose default mode is `auto` or
`plan`, or that has no configured default (`auto_mode.use_during_plan`,
default true; `useAutoModeDuringPlan: false` in any settings file turns it
off). The payload of a plan interaction then has `auto_mode: true`, and
its answer may carry `next_mode: "auto"`
([interactions.md](interactions.md)); where auto mode is off that value is
`-32602`.

### Configuration

```json
{
  "auto_mode": {
    "allow": ["$defaults", "Running the project's own deploy script against staging is allowed."],
    "soft_deny": ["$defaults"],
    "hard_deny": ["$defaults"],
    "environment": ["$defaults", "Trusted internal hosts: *.corp.example"],
    "classify_all_shell": false,
    "use_during_plan": true,
    "provider": "",
    "model": "",
    "timeout": "60s"
  }
}
```

A rule is a plain sentence. A list that is set replaces the built-in one;
the entry `"$defaults"` stands for the built-in rules at that place. The
settings keys `autoMode.allow`, `autoMode.soft_deny`, `autoMode.hard_deny`
and `autoMode.environment` replace the configuration's list of the same
name; they are read from the user and managed settings only, never from a
project's or a local settings file (a repository cannot loosen the rules
that review it).

### `permission.rules.list` → `auto_mode`

```json
{
  "available": true,
  "disabled_by": "",
  "classify_all_shell": false,
  "plan_uses_auto": true,
  "custom": false,
  "provider": "local",
  "model": "gpt-6-luna",
  "max_consecutive_denials": 3,
  "max_total_denials": 20,
  "rules": {"allow": ["…"], "soft_deny": ["…"], "hard_deny": ["…"], "environment": ["…"]}
}
```

`rules` are the resolved lists for the session; `custom` says whether any
of them is configured; `disabled_by` names, in words, what turned the mode
off (`the daemon configuration (permissions.disable_auto_mode)`,
`the user settings (permissions.disableAutoMode)`).

## Workspace trust

A trust decision is a durable, daemon-owned record per directory, shared by
every client. The nearest decision among a path and its ancestors applies:
trusting a directory covers its subdirectories, and an explicit decision on a
subdirectory overrides it. Paths are canonical (absolute, symbolic links
resolved).

### `workspace.trust.get`

Role: read. Params `{path}` (absolute). Result:

```json
{
  "path": "/work/proj",
  "trusted": false,
  "decided": false,
  "inherited": false,
  "required": true,
  "loads": [
    {"kind": "instructions", "path": "/work/proj/AGENTS.md"},
    {"kind": "hooks", "path": "/work/proj/.sxh/hooks.json", "detail": "2 hook events"},
    {"kind": "mcp", "path": "/work/proj/.mcp.json", "detail": "1 server"},
    {"kind": "permissions", "path": "/work/proj/.sxh/permissions.json", "detail": "3 rules"}
  ]
}
```

`decided_path`, `decided_by` and `decided_at` are present when a decision
covers the path. `required` mirrors `workspace.require_trust`. `home: true`
is present when the path is the home folder of the daemon's user or contains
it (see [The home folder](#the-home-folder)).

`loads` is a read-only listing of what trusting would load. Files are
detected, never executed. Kinds: `instructions` (`AGENTS.md`, `CLAUDE.md`,
`CLAUDE.local.md`, `.sxh/AGENTS.md`, from the workspace up to its git root),
`permissions` (`.sxh/permissions.json`, a `permissions` block in a settings
file), `hooks` (`hooks.json`, files under `hooks/`, a `hooks` block in a
settings file), `mcp` (`.mcp.json`, `mcp.json`), `commands` (`commands/**/*.md`),
`skills` (`skills/**/SKILL.md`), `settings` (`settings.json`,
`settings.local.json`). Configuration directories are `.sxh` and `.claude`.

### `workspace.trust.set`

Transport role: **admin** (the connection's role: local connections without
`auth.tokens` are admin; with tokens, `runtime.auth` with an admin token).
Params `{path, trusted}`; the path must be an existing directory. Result: the
same object as `get`. Errors: `-32602` relative path, not a directory, or
`trusted: true` for the home folder (or a folder containing it); `-32000` not
an admin connection.

### Enforcement

With `workspace.require_trust` (the default), `session.create` and
`session.create_worktree` on a workspace that no trusting decision covers
fail with error code **`-32006`**, message `untrusted_workspace` and
`data: {"path": "<canonical path>"}`. The client shows its trust dialog (with
the `loads` listing), calls `workspace.trust.set`, and retries. A workspace
explicitly set to `trusted: false` is refused the same way.

- A session in a new git worktree is decided by the folder the worktree
  stands for (the `workspace_path` of the request), not by the worktree's own
  path, and the check runs before git creates the worktree.
- A fork (`session.fork`) or a subagent of a session that exists is not asked
  again.
- `workspace.require_trust: false` switches the refusal off. Trust still
  decides whether project configuration is loaded.

**A client that cannot ask.** `session.create` and `session.create_worktree`
accept `untrusted: "allow"` (feature `session_create_untrusted`): a workspace
nobody has decided about is accepted, **and stays untrusted**, so no project
hooks, MCP servers, commands, skills or permission rules are loaded for the
session. A workspace somebody set to `trusted: false` is still refused. The
parameter counts only on an **admin** connection, the role that may call
`workspace.trust.set`; on any other connection it is ignored and the call
fails with `-32006` as without it. Any other value is `-32602`.

`sxh -p`, and `sxh` with its output piped or redirected, use it: they show no
trust dialog, as Claude Code ("The workspace trust dialog is skipped when
Claude is run in non-interactive mode (via -p, or when stdout is not a TTY)").
The difference: Claude Code then runs the folder's project hooks and
settings without a decision (2.1.337, live 2026-12-07); sxh works in the
folder with user-scope configuration only, until somebody trusts it in an
interactive `sxh`. The linear interface on a terminal (`--linear`, a screen
reader) is not a non-interactive run and has no dialogs: it prints the same
text and asks on a line, `Trust this folder? Type yes to trust it, or press
Enter to exit:`; only `y` or `yes` trusts. When nobody can answer (standard
input is not a terminal) it stops with
`sxh: <path> is not trusted yet; run sxh there once to review and trust it`.

`sxh` asks at every interactive launch in a workspace that needs the
decision, also when it continues a session there (`-c`, the `-r` picker,
`sxh agents`), as Claude Code does; `-r <id>` does not ask, because that
session may live in another folder. "No, exit" and Esc record nothing and
exit with status 0. The dialog is Claude Code's (2.1.337): `No, exit` first
and focused, then `Yes, I trust this folder`, no numbers, `Enter to confirm ·
Esc to cancel`, with "sxh" in place of "Claude Code".

#### The home folder

Trusting a folder covers everything below it, so a recorded Yes for the home
folder would trust every project of the user. As in Claude Code (whose dialog
there says "This is your home folder, so Yes lasts for this session only." and
saves nothing), the daemon refuses `workspace.trust.set` with `trusted: true`
for the home folder of its user and for any folder containing it (`-32602`),
and `workspace.trust.get` marks such a path with `home: true`. The sxh dialog
shows the same sentence there; Yes records nothing, and the sessions that run
of `sxh` creates in the home folder use `untrusted: "allow"`. The next `sxh`
in the home folder asks again. Unlike Claude Code, the home folder stays
untrusted during that run: project-scope files directly in it are not loaded
(user-scope configuration is). `trusted: false` can be recorded for the home
folder. A Yes recorded there by a daemon before this rule keeps applying
until it is replaced.

Other daemon modules (hooks, MCP, project commands) ask the `trust` application
module whether a workspace is trusted before loading project configuration:

```go
t, ok := app.Module("trust").(interface {
    Trusted(ctx context.Context, path string) (bool, error)
})
```

## Authorization summary

| Method | Transport | Attachment on the session |
|---|---|---|
| `permission.list`, `permission.get`, `permission.rules.list`, `permission.blocked.list`, `workspace.trust.get` | — | — (reads) |
| `permission.approve`, `permission.deny` | — | approver (session of `approval_id`) |
| `permission.rules.add`, `permission.rules.remove` | — | approver (`session_id`) |
| `session.configure {permission_mode: bypassPermissions}` | — | controller, and admin unless `permissions.allow_bypass` |
| `workspace.trust.set` | admin | — |

## Not implemented

- Editing a request before approving it (amend the command, PERM-05).
- OS-level sandboxing of shell commands (PERM-17). Shell rules match text
  and are not a security boundary. (Working-directory roots are the
  workspace area's `session.add_dir`.)
- Project permission files (`.sxh/permissions.json`) are listed by
  `workspace.trust.get` but not loaded. Project rules live in
  `.sxh/settings.json` (`permissions.allow/ask/deny`,
  [../config.md](../config.md)) and load for trusted workspaces.
