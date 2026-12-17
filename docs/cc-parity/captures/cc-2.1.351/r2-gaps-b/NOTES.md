# r2-gaps-b captures (Claude Code 2.1.351, 2026-12-17)

All taken offline: scratch HOME and CLAUDE_CONFIG_DIR, key `dummy`, the
parity stub as ANTHROPIC_BASE_URL, HTTPS_PROXY on a dead port,
CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1; terminal captures in tmux
(`-S` socket). Home paths are replaced by `/home/dev-user1` (same
length); no host names or keys appear.

| File | Row | What it shows |
|---|---|---|
| plugin-validate-market-hooks.txt, plugin-validate-market-hooks-2.txt | D349-29 | `claude plugin validate` on a marketplace whose entries have `hooks` as a path, an array and an object: errors `plugins.N.hooks: Invalid input`, warnings `plugins[i].hooks: …`, the description warning only without errors, `--json` shape |
| marketplace-remove-data-kept.txt | D347-09 | `claude plugin marketplace remove` text: the removal also deletes saved options, secrets and data where it can; nothing more when it cannot |
| mcptaskcheck-tooldef.json | W-08 | McpTaskCheck's description, input schema and deferred hint (ToolSearch `select:McpTaskCheck` in a terminal session) |
| mcptaskcheck-unknown-id.json, .ansi | W-08 | McpTaskCheck on an id the conversation does not hold |
| p-moved-to-background-late-notice-2.1.351.txt | W-14 | `-p` with a command moved to the background that ends after the reply: four messages (assistant tool_use, user tool_result, assistant text, user notice), also with the 7 s race; the first capture's merged layout came from the stub reusing a message id |
| pdf-read-2.1.351.txt | D347-51 | Read of a 15-page PDF without `pages` (pages 1-10 as JPEGs and the "This PDF has 15 pages…" text), of a 2-page PDF (document block), the @-mention notes of a long and a short PDF |
| pdf-mention-interactive.ansi | D347-51 | the terminal row `Read short2.pdf (69.6KB)` of an @-mentioned short PDF; the request has only the "not shown here" note |
| mcpb-plugin-no-args.txt | D349-27 | a `--plugin-dir` plugin whose `mcpServers` is a `.mcpb` without `args`: debug lines, cache layout, the tool name, env from the default and from `pluginConfigs`, a required option without a value, `CLAUDE_CODE_PLUGIN_MCPB_DIR` |

Not observable offline: D348-04 (managed hooks need /etc/claude-code;
`--managed-settings` keeps only restrictions), D348-65 (`ui.offer` before
a prompt suggestion: changelog only; the hooks-module typings are not in
the binary's strings), Glob's 500-path limit (Glob is not in 2.1.351's
tool list).
