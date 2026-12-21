# claude plugin validate: schema, unknown fields, per-file sections, Provides/Runs/Hosts, advice (D353-50)

How made: Claude Code 2.1.353 (linux-x64), offline and never signed in:
`env -i` with a fresh HOME and CLAUDE_CONFIG_DIR under the scratch folder
/var/tmp/cc353/r3p, dummy ANTHROPIC_API_KEY, ANTHROPIC_BASE_URL and
HTTPS_PROXY on a closed local port, CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1.
Date 2026-12-21. Paths are scratch folders.

Each `<name>.txt` is `claude plugin validate <dir>` of a folder whose
`.claude-plugin/plugin.json` is `<name>.plugin.json`:

- dym2..dym6: unknown fields: "did you mean" (lowercase compare, at most
  2 edits and at most half the name's length: `nme`→name, `nm`/`nma`
  none, `hosts`→hooks, `mcp_servers`→mcpServers), `(commonly seen in an
  npm package.json / a VS Code/Cursor extension manifest / an MCP server
  manifest / an MCPB/DXT manifest / manifests across many tools)`,
  `user_config` (cross-tool spelling), `capabilities` (no longer read),
  fields known and not named (`bugs`, `support`, `screenshots`, `docs`,
  `documentationUrl`, `supportUrl`, `termsOfServiceUrl`,
  `privacyPolicy`), `id` (belongs in marketplace.json); `icon` and
  `privacyPolicyUrl` are no "did you mean" target.
- se1..se9: schema errors in zod's words and the schema's order
  (name, version, defaultEnabled, dependencies, hooks, commands, agents,
  skills, outputStyles, themes, workflows, channels, mcpServers,
  lspServers, monitors, settings, types, userConfig, $schema,
  displayName, description, author, homepage, repository, license,
  keywords); a schema error drops the version/description/author
  warnings; `Plugin name cannot contain spaces…` (error), `not
  kebab-case` (warning, and the plugin loads).
- pn: `Path not found` in the order commands, hooks (always indexed),
  agents, skills, outputStyles, experimental.themes,
  experimental.monitors, lspServers, workflows, types, mcpServers (its
  own sentence).
- json-syntax.txt: the JavaScript engine's JSON messages.
- ic1, ic5..ic9: icon checks: no size check is applied; PNG, JPEG,
  WebP and SVG pass; an https icon URL passes; `../i.png` is
  PATH_TRAVERSAL (with a Fix line) and ICON_INVALID.
- prov.txt, prov.json: Provides (hooks `<event> [<matcher>] <type>
  <value>`, mcpServers sorted, lspServers, monitors, skills, commands,
  agents, outputStyles, themes, bin), Runs (mcpServerEnv,
  mcpHeadersHelpers, lspServerEnv, skillHooks, inlineShell,
  optionDefaults), Hosts (declared `network.hosts`, HTTP hooks, remote
  MCP servers only; no file is scanned), `Hosts not read for` per kind,
  the README install-line advice; values with a space are JSON-quoted.

The full fixtures and Claude Code's text and --json for each are the
test data of internal/plugins/plugincli (testdata/validate353/cases and
want, made the same way): TestPluginValidateMatchesClaudeCode353,
TestPluginValidateJSONMatchesClaudeCode353.
