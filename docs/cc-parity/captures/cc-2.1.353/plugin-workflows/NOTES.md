# Plugin workflows and single-file commands entries (Claude Code 2.1.353)

How made: helper "w" of implementer c2 (round 2, 2026-12-21), kept by
finisher r3p. Scripted-model runs with the side-by-side harness
(`parity-run -cc <2.1.353 binary> -sxh <sxh build> -scenarios scn|scn2`),
offline: `env -i`, scratch HOME under /var/tmp/cc353/c2/w, dummy key, a
local stub as ANTHROPIC_BASE_URL. The per-run home folders and daemon
logs were removed; the git attribution e-mail address in the system
prompt was replaced with a same-length placeholder.

- `scn/pwbare.json`, `pwcmd.json`, `pwslash.json`: a `--plugin-dir`
  plugin "probe" whose manifest lists `commands` (`.md` files, a `.MD`
  and a `.txt` file, a folder) and `workflows` (`.js`, `.JS`, `.mjs`
  files and a folder). The model calls the Workflow tool by name,
  through a command and as a slash command.
- `scn2/pworder.json`: several plugins and saved project workflows; the
  `Workflow "nosuch" not found. Available: …` line gives the order:
  built-in, then plugin workflows (plugin load order, then each
  plugin's own), then saved ones.
- `runs*/claude-code/*/result.json`, `requests.jsonl`, `shape.json`:
  what Claude Code sent and answered; `runs*/sxh/…`: sxh then.
- `pA/`, `pC/`: plugin folders of the init-line probe (`init.sh`: the
  plugin commands and skills of the stream-json init message).
- `parity1.out`, `parity2.out`: the harness summaries.

Facts: a plugin workflow is named `<plugin>:<meta.name>`; only `.js`
(lowercase) files load, from a listed folder (not its subfolders) or as
a listed file; a script with no meta name is left out; the first script
to give a name keeps it; a `.md` file listed in `commands` is one
command named after the file (frontmatter `name` aside). sxh tests:
internal/plugins TestLoadPluginWorkflowsAndSingleFileCommands,
TestMergeWorkflowsOrder; internal/extensions/module
TestPluginWorkflowsInTheSession.
