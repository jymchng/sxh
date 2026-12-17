# Claude Code 2.1.351 behaviour probes (cc351-behav)

Offline probes of the 2.1.351 binary: a scratch HOME under /var/tmp, a
dummy API key, a local SSE stub, and a dead HTTPS proxy with
NO_PROXY=127.0.0.1,localhost.

## Trust dialog (D348-49)

`trust-dialog.txt` is the first screen in a new folder (tmux,
a wide window). New since 2.1.347: the line "Files here can run code and
change settings without asking. Security guide:
https://code.claude.com/docs/en/security", and "No, exit" is the default
choice. Not implemented in sxh (visual TUI list).

## mcp list --json (O-04, O-05)

Project servers in ~/.claude.json, folder trusted:

```
{"name":"okl","type":"stdio","state":"connected"}
{"name":"bad","type":"stdio","state":"failed"}
{"name":"h","type":"http","displayUrl":"http://127.0.0.1:9/mcp","state":"failed"}
{"name":"s","type":"sse","displayUrl":"http://127.0.0.1:9/sse","state":"failed"}
{"name":"tf","type":"stdio","state":"tools-failed"}
{"name":"dis","type":"stdio","state":"disabled"}
```

No "Checking MCP server health…" line. The text list shows the
tools/list error as `tf: <command> - ! Connected · tools fetch failed —
nope` (the server answered tools/list with a JSON-RPC error, message
"nope"). An HTTP server that answers 401 came out as `failed` (Dynamic
Client Registration rejected), so the state name of "Needs
authentication" was not seen; sxh uses `needs-auth`, and `blocked` for
the managed-policy status (both guessed). `claude mcp --help` reads
`list [options]`; `claude mcp list --help` does not show `--json`.

## CLAUDE_CODE_RESTORE_CONFIG_FROM_BACKUP (D348-03)

With a damaged ~/.claude.json, `claude -p hi` exits 1:

```
Claude configuration file at <home>/.claude/.claude.json is corrupted: JSON Parse error: Unexpected EOF
The corrupted file has been backed up to: <home>/.claude/backups/.claude.json.corrupted.<ms>
A backup file exists at: <home>/.claude/backups/.claude.json.backup.<ms>
You can manually restore it by running: cp -f "<backup>" "<file>"

Configuration error in <home>/.claude/.claude.json: JSON Parse error: Unexpected EOF
```

With CLAUDE_CODE_RESTORE_CONFIG_FROM_BACKUP=1 it answers (exit 0) after:

```
Claude configuration file at <file> is corrupted: JSON Parse error: Unexpected EOF
The corrupted file has already been backed up.

Restored <file> from <home>/.claude/backups/.claude.json.backup.<ms>. Changes made since that backup are lost.
```

sxh: without the variable `-p` carries on (owner-approved adaptation:
readers ignore a damaged ~/.sxh.json); with it, the file is restored the
same way (internal/sxhhome/restore.go).

## enabledPlugins (D347-26, D349-47/48)

User settings with `extraKnownMarketplaces.loc` (a directory
marketplace) and `enabledPlugins: {"p1@loc": true}`, nothing installed:
`-p` lists the skill `p1:hello` in the request, installed_plugins.json
stays empty (the plugin loads in place) and known_marketplaces.json gains
`loc`. sxh loads such a plugin in place from a marketplace the user
declares; a marketplace only the project declares does not count.
