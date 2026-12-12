# Configuration and command line: Claude Code 2.1.337 and sxh

What Claude Code does for command-line arguments and configuration, and
the sxh counterpart of each piece. The raw study (verbatim help texts,
all 335 settings rows, captures, 1256 environment variable names) is in
[source-notes/configuration-2.1.337.md](source-notes/configuration-2.1.337.md);
section numbers below (§) point into it. Evidence there is labelled
*live* (run against a throwaway `CLAUDE_CONFIG_DIR` and the local
gateway), *bundle* (read from the program) or *unverified*.

User-facing documentation: [../configuration.md](../configuration.md)
(guide), [../config.md](../config.md) (settings keys),
[../daemon-settings.md](../daemon-settings.md) (daemon keys),
[../cli.md](../cli.md) (command line),
[../differences-from-cc.md](../differences-from-cc.md) (deliberate
differences).

## 1. How Claude Code manages configuration

### 1.1 Files and precedence (§3)

Five sources, merged low to high:

| Source (internal name) | File | Notes |
|---|---|---|
| user (`userSettings`) | `~/.claude/settings.json` (`$CLAUDE_CONFIG_DIR/settings.json`) | |
| project (`projectSettings`) | `<project>/.claude/settings.json` | checked in |
| local (`localSettings`) | `<project>/.claude/settings.local.json` | git-ignored |
| flag (`flagSettings`) | `--settings <file-or-json>` | inline JSON only when the trimmed value starts with `{` and ends with `}`; malformed inline JSON is a hard error |
| managed (`policySettings`) | `/etc/claude-code/managed-settings.json` + `managed-settings.d/*.json` (sorted), MDM, server-managed | cannot be turned off |

`--setting-sources` takes a subset of `user,project,local` (empty: none
of the three); flag and managed always load. Verified live with `model`
and `permissions.defaultMode` set at each level.

Merge (§3.2): objects merge key by key at every depth; arrays are
concatenated lower-then-higher and de-duplicated (hooks of user and
project both ran, live); single values come from the highest source.
Exceptions: `fallbackModel` and `modelPicker` are replaced whole;
`extraKnownMarketplaces` and `managedMcpServers` merge one level deep;
the managed tier re-asserts `availableModels`,
`enforceAvailableModels`, `modelPicker` and `deniedModels` after the
merge; a few keys have their own rule (`maxEffortLevel`: lowest wins).

Validation (§6): a file with invalid JSON or a schema error (wrong
type, bad enum) is skipped **whole**; unknown keys are tolerated; a
malformed permission rule drops only that rule; 57 keys are lenient (a
bad value counts as unset). Interactive start shows a `Settings Error`
dialog; `claude doctor` lists `Invalid settings`; `-p` is silent.

### 1.2 The global state file (§4)

`~/.claude.json` holds state and a shrinking set of preferences: MCP
servers of the user scope (top-level `mcpServers`) and of the local
scope (`projects["<path>"].mcpServers`), per-project trust and allowed
tools, onboarding flags, and preferences such as `respectGitignore`,
`copyOnSelect`, `diffTool`. Display preferences that older versions
kept there (`theme`, `editorMode`, `verbose`, `preferredNotifChannel`,
`autoCompactEnabled`, `spinnerTipsEnabled`) are now settings keys that
`/config` writes to the **user `settings.json`** (live, §9).

`claude config` no longer exists as a command (§1.3): the word is read
as a prompt and a removal notice is printed. sxh departs from this on
purpose: `sxh config` is a command (an sxh addition by owner decision,
2026-12-12; [../differences-from-cc.md](../differences-from-cc.md#4d-sxh-config-owner-decision-2026-12-12)).

### 1.3 The `env` block (§7)

`env` of every source is merged per variable (project beats user) and
its values **override** the environment the program was started with
(live). Project and local files may not set 284 variables (the
configuration directory, `HOME`, telemetry endpoints, credentials: the
list is in §7.2).

### 1.4 Model selection (§8)

Precedence (live): `--model` or a pick in `/model` > `ANTHROPIC_MODEL` >
`model` of the highest settings source > the built-in default. Aliases:
`sonnet`, `opus`, `haiku`, `fable`, `best`, `opusplan`, the `[1m]`
forms. `/model` with Enter saves the alias to the user settings
(`"model": "sonnet"`; Default removes the key) and the effort to
`modelSettings.<model id>.effortLevel`; `s` applies to the session
only. An unknown model name is sent as it is, with a warning.
`availableModels` hides rows of the picker and refuses other names
(`Model 'opus' is not available. Your organization restricts model
selection.`). One endpoint per process, selected by environment
variables (`ANTHROPIC_BASE_URL`, the Bedrock/Vertex/Foundry switches);
one extra model through `ANTHROPIC_CUSTOM_MODEL_OPTION`.

### 1.5 Credentials (§10)

`ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, OAuth, or `apiKeyHelper`:
a settings key holding a shell command that prints the key, kept for
`CLAUDE_CODE_API_KEY_HELPER_TTL_MS` (default 5 minutes), failure
message `apiKeyHelper failed: <msg>`, not run from a project nobody
trusted.

### 1.6 MCP servers (§10b)

`claude mcp add -s <scope>`: `local` (default) and `user` are stored in
`~/.claude.json`, `project` in `<project>/.mcp.json`; read-only origins
are `enterprise` (`managed-mcp.json`), `managed` (`managedMcpServers`),
`dynamic` (`--mcp-config`), `claudeai`, `agent`.

## 2. sxh before this work

| Piece | sxh up to 0.1.27 |
|---|---|
| Daemon | one `config.json` (snake_case keys), found by `--config`, `$SXH_CONFIG`, `~/.config/sxh/config.json`; `SXH_*` environment over it |
| Providers | `providers.registry.<name>` with one `model` each, `providers.default`; optional `models`, `discover_models` |
| Sessions | settings files in Claude Code's places (`internal/settings`) with about 18 keys, per-key validation, an extra `system` layer taken from `config.json` |
| Client | `tui.json` for interface preferences |
| MCP | user servers in `config.json`, local servers in `mcp-local.json`, project servers in `.mcp.json` with approvals in the database; no `sxh mcp` |
| Command line | `--config`; `sxh config validate`; part of Claude Code's flags |

## 3. Mapping: configuration

| Claude Code | sxh | Where |
|---|---|---|
| `~/.claude/settings.json` | `~/.sxh/settings.json`; also read by the daemon for its own keys | `internal/settings`, `internal/config/settingsfile.go` |
| `<project>/.claude/settings.json`, `settings.local.json` | `<project>/.sxh/settings.json`, `settings.local.json` (trusted projects) | `internal/settings` |
| `--settings <file-or-json>` | `--settings <file-or-json>` (session); `sxh-daemon --settings`, `sxh --daemon-settings`, `$SXH_DAEMON_SETTINGS` (daemon) | `cmd/sxh`, `cmd/sxh-daemon` |
| `--setting-sources` | the same | `cmd/sxh` |
| `/etc/claude-code/managed-settings.json`, `managed-settings.d/*.json` | `/etc/sxh/managed-settings.json`, `managed-settings.d/*.json` (sessions and daemon) | `internal/settings/paths.go`, `internal/config/settingsfile.go` |
| precedence user < project < local < flag < managed | the same; the daemon's own keys: user < daemon flag settings < managed < `SXH_*` environment < flags | |
| merge: objects deep, arrays joined without duplicates, scalars last | the same | `internal/config/jsonmerge.go`, `internal/settings/merge.go` |
| settings keys (211 top level) | the same names; each is applied or stored with the reason | [../config.md](../config.md) |
| a file with a schema error is skipped whole; unknown keys tolerated | the same for sessions; under `daemon`, `providers`, `sandbox` an unknown key is an error at daemon start | [../differences-from-cc.md](../differences-from-cc.md) §2 |
| `env` block overrides the process environment | the same | `internal/settings`, `internal/application` |
| `~/.claude.json` | `~/.sxh.json` | `internal/sxhhome/global.go` |
| `claude config` (removed; the word is a prompt) | **differs (sxh addition, owner decision 2026-12-12)**: `sxh config path\|init\|get\|set\|unset\|add\|remove\|list\|keys\|describe\|edit\|validate` reads and writes the settings files with the loader's validation; `sxh doctor` validates too | [../cli.md](../cli.md#sxh-config-sxh-only), `internal/settings/configcli` |
| `model` setting, `--model`, `/model`, `ANTHROPIC_MODEL`, precedence | the same, and every one takes `provider/model` | `internal/usage`, `internal/application/execution.go` |
| one endpoint from environment variables | `providers.<name>` (extension): any number, models from `/models` and/or a whitelist, `allowedModels`, aliases | [../daemon-settings.md](../daemon-settings.md#providers) |
| `ANTHROPIC_API_KEY`, `OPENAI_API_KEY` in the environment, no file | one provider detected from the environment, as before | `internal/config/discovery.go` |
| `apiKeyHelper`, TTL 5 minutes | `apiKeyHelper` per provider (`apiKeyHelperTtl`), run again after a 401; the top-level key serves the default provider | `internal/config/keyhelper.go`, `internal/providers/keyfunc.go` |
| `availableModels`, `enforceAvailableModels`, `deniedModels`, `modelSettings`, `fallbackModel` | the same keys; a provider's `allowedModels` and `fallbackModel` beside them | [../config.md](../config.md) |
| `sandbox` settings | `sandbox` (same key names) | `internal/config/sandboxsettings.go` |
| MCP scopes local/user in `~/.claude.json`, project in `.mcp.json` | the same in `~/.sxh.json` and `.mcp.json` | `internal/mcp` |
| no daemon | the `daemon` section (extension) | [../daemon-settings.md](../daemon-settings.md) |

`config.json` → settings: the key table is in
[../configuration.md](../configuration.md#coming-from-configjson).

## 4. Mapping: command line, `/config`, `/model`, MCP

The flag-by-flag and command-by-command table is in
[../cli.md](../cli.md); the settings key table in
[../config.md](../config.md).
