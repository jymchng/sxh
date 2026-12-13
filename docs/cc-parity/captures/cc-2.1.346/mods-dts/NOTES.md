# The plugin type files as Claude Code 2.1.346 writes them

Taken 2026-12-13 with the 2.1.346 binary, a throw-away HOME (`env -i
HOME=<copy> CLAUDE_CONFIG_DIR=<copy>/.claude`), a dummy API key and a
local stub for the API.

## How the files were got

- The engine lays the type files beside a mod it loads, in
  `<plugin>/.claude-plugin/types/{claude-code,claude-code-tools,claude-code-mcp}/index.d.ts`.
- It does so only in an **interactive** session. Headless runs (`-p`) with
  `--plugin-dir`, or with the mod under `~/.claude/skills/`, write nothing.
- Inside the binary the same texts are zstd blobs
  (`$bunfs/root/claude-code.d.ts-….txt.zst`); the files the session laid
  were used.

## What is here

- `dts-claude-code.diff`: `claude-code/index.d.ts`, 2.1.339 → 2.1.346
  (25,894 lines in 2.1.346).
- `dts-claude-code-tools.diff`: `claude-code-tools/index.d.ts`, 2.1.339 →
  2.1.346 (6,148 lines).
- The full 2.1.346 text is the shipped
  `internal/bundledskills/skills/plugin-authoring/files/types/claude-code.d.ts`
  (the two files, one after the other; first line `// Written by Claude
  Code 2.1.346.`).

## Findings

- No `$` member, engine event, op event, `classic.*` event, render site or
  element is added or removed against 2.1.339 and 2.1.341.
- Data fields added:
  - the classic hook input gains `model?` and
    `context_window?: { context_window_size }`;
  - `cellPixels: { width, height } | undefined` beside `focus`;
  - `PromptHint.isShellMode?: true`.
- `attribution.text` no longer raises the kinds `exemption` and `remedy`.
- The rest is wording (the `managedTiers` / administrator policy note, the
  scroll list, examples).
