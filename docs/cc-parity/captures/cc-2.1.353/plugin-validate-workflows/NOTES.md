# plugin validate: `provides.workflows` (OWN-098)

Question: one probe of the 2.1.353 study showed `"workflows": []` under
`provides` in `claude plugin validate --json`; when does Claude Code fill it?

How made (2026-12-21): Claude Code 2.1.353 (linux-x64), offline and never
signed in: `env -i` with a fresh HOME and CLAUDE_CONFIG_DIR under the scratch
folder /var/tmp/cc353left, a dummy ANTHROPIC_API_KEY, ANTHROPIC_BASE_URL and
HTTPS_PROXY on a closed local port, CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1.
`claude plugin validate [--json] /var/tmp/cc353left/p/<name>`.

- `wfp/`: no `workflows` key, one script in the default `workflows/` folder
  with `meta.name` `defwf`. `wfp.json`: `"workflows": ["wfp:defwf"]`.
- `wfl/`: `"workflows": ["./wfx/alpha.js", "./workflows"]` (meta names
  `alpha-meta`, `defwf`). `wfl.json`: `["wfl:alpha-meta", "wfl:defwf"]`;
  `wfl.txt` (text form): `Provides:` rows `  ❯ workflows: wfl:alpha-meta`,
  `  ❯ workflows: wfl:defwf`.

Finding: `provides.workflows` lists the plugin's loaded workflows by their
session names (`<plugin>:<meta.name>`, load order); the earlier `[]` probes
(plugin-validate/pv.json, plugin-validate-more/prov.json) had no loadable
script (pv's only entry ends in `.txt`, prov has none). The array is always
present, empty when nothing loads.

sxh already matched (both JSON reports identical to Claude Code's;
internal/plugins/validate_provides.go). Test: the `wfl` case of
internal/plugins/plugincli TestPluginValidateMatchesClaudeCode353 and
TestPluginValidateJSONMatchesClaudeCode353 (testdata/validate353/cases/wfl,
want/wfl.txt, want/wfl.json, the paths there as `<CASES>`).
