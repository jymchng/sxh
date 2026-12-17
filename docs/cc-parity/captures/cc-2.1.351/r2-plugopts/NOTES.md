# r2-plugopts: plugin options, secrets and plugin.json mcpServers with .mcp.json (Claude Code 2.1.351, 2026-12-17)

Offline probes: scratch HOME and CLAUDE_CONFIG_DIR (`<scratch>/cfg`), dummy
ANTHROPIC_API_KEY, the parity stub as ANTHROPIC_BASE_URL, HTTPS_PROXY on a dead
port; interactive screens in tmux (`-S` socket), 120x40. Values such as
`sekret1` and `tokA` are test values typed for the probe.

Fixture: a directory marketplace `optm` (git repo) with two plugins.

- `optp`: plugin.json `userConfig` = api_token (string, sensitive, required),
  region (string, required), level (number, default 3, min 1, max 9), verbose
  (boolean); plugin.json `mcpServers` {both (env TOK=${user_config.api_token},
  REG=${user_config.region}), pj}; `.mcp.json` {both, mj}.
- `mbp`: plugin.json `mcpServers: "./srv.mcpb"`; manifest user_config =
  greeting (required), secret (sensitive, required), opt (default "dflt").

## Findings

| Capture | What it shows |
|---|---|
| install-optp.txt | `plugin install --config`: the install succeeds and a bad --config only warns (`‼ Installed, but --config not applied: …`, exit 0): unknown key (lists known keys), not a number, over max (`--config validation failed: Level must be at most 9`), not a boolean (`use true/false, 1/0, yes/no, on/off`), no `=`. Valid values: non-sensitive in settings.json `pluginConfigs["optp@optm"].options` (typed: true, 5), sensitive in `.credentials.json` `{"pluginSecrets":{"optp@optm":{"api_token":…}}}` (mode 0600). Then `N userConfig option(s) not yet set[ (M required)] — run /plugin configure <id> in Claude Code, or pass --config KEY=VALUE.` |
| uninstall-reinstall-optp.txt | uninstall deletes the plugin's pluginConfigs entry and its pluginSecrets; install --config saves a partial set (no required check); an empty value is refused: `--config region: value is empty. Omit the flag to leave "region" unset.` |
| configure-optp.txt | `plugin configure <id>` text and `--json` (schema, inputs with secrets as "", choices for booleans, configured/unconfigured), unknown id (exit 1), `--values-stdin` (strings only; unknown option, required emptied → `Failed to save configuration: Region is required but not provided`; saved → `Configuration saved. Restart Claude Code to apply it.`; numbers stored as numbers) |
| install-mbp.txt | MCPB server fields: `--config <server>.<key>=v`, a bare key when one server declares it; saved in `pluginConfigs[id].mcpServers[server]`, sensitive in pluginSecrets["<id>/<server>"]; unknown key lists `bunsrv.greeting, bunsrv.secret, bunsrv.opt`; a required field still unset: `MCP server "bunsrv" needs configuration before it can start: set bunsrv.secret with --config KEY=VALUE, or in Claude Code run /plugin, select "mbp" in the Installed tab, and choose Configure.`; `plugin configure mbp@optm` → `has no options to set.` (bundle fields are not plugin options) |
| mcp-list-optp-*.txt | plugin.json `mcpServers` and `.mcp.json` are both read (both, pj, mj); on a name clash plugin.json wins (`from-plugin-json`); a server whose `${user_config.X}` is unset is not loaded (debug: `Plugin option "api_token" isn't set. Open /plugin manage to configure it, or check that the plugin's userConfig schema declares "api_token".`); sensitive values are substituted into env (srvlog: `from-plugin-json tok=tok1 reg=ap`) |
| tui-plugin-optp-detail, tui-mbp-detail | plugin detail menu: `Configure options` (after Uninstall) for a plugin with userConfig; `Configure` (after Mark for update) for a plugin whose MCPB server declares user_config |
| tui-configure-optp-1..12 | the Configure dialog: title `Configure <plugin>` / `Plugin options` (MCPB: `Configure <server>` / `Plugin: <plugin>`), one row per field (label padded, value), a saved secret shows `(unchanged)`, a sensitive value is shown while focused and masked `*` per char otherwise, a required empty field is `Title*`, booleans are `◀ false ▶` pickers (←/→), the focused field's description below, `Save` with the first problem (`Save · It takes a number between 1 and 9.`, `Save · API token is required`); Enter moves on, Enter on Save saves; transcript `Saved plugin options` then `/reload-plugins`; Esc → `Kept plugin options` (from /plugin configure) |
| tui-optp-enable-* | Enable plugin (detail menu) of a plugin with unset required options: enabled at once, the dialog opens; Save → `✔ Turned on and configured optp. Applies when you close this menu.`; Esc → `Turned on the plugin, skipped its options. Applies when you close this menu.`; Space on the list toggles without the dialog |
| tui-slash-* | `/plugin configure <id or name>` opens the dialog; for mbp: `Plugin "mbp@optm" has no options.`; unknown: `Plugin "nope@x" isn't installed in this project` |
| marketplace-remove.txt | marketplace remove uninstalls the plugins and deletes their pluginConfigs (leaves `{}`) and pluginSecrets (`.credentials.json` = `{}`) |
| eval-mbp.txt | `plugin eval` does not mock MCPB servers: `mocks: plugin mbp declares MCP servers through an MCPB bundle (./srv.mcpb); mocks can only shadow servers declared inline or in .mcp.json, and record mode cannot withhold a server it cannot enumerate — pass --allow-real-servers to run this plugin's real servers` (case scored 0, exit 1) |
| probe2.txt | second CLI batch: install with no --config prints the unset count; `--config` on an already installed plugin still saves and merges (`{"region":"us","verbose":true}`); `--config` for a plugin with no userConfig; `plugin configure --values-stdin` errors (`No configuration changes.`, boolean, number, single line, no JSON on stdin) |
| hooks-skills.txt | `${user_config.KEY}` outside MCP servers: plugin hooks get `$CLAUDE_PLUGIN_OPTION_<KEY>` (saved values, sensitive included, no defaults); exec-form hook args are substituted, an unsaved key fails the hook (`Failed to run: Plugin option "level" isn't set. …`, status 1); a shell-form hook naming one fails (`Hook from plugin <id> references ${user_config.*} in a shell-form command. …`); skill and agent content get plain values and defaults, a sensitive one reads `[sensitive option 'api_token' not available in skill content]`, an unknown/unset key stays as written; a monitor naming one is not started (`Monitor "regmon" from plugin optp references ${user_config.*} in its command. …`); MCP servers use defaults |
