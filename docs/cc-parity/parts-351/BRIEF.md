# Common brief for the 2.1.346 -> 2.1.351 diff agents (coordinator: agent-cc351-diff)

Repository worktree: /root/golang_projects/sxh/.claude/worktrees/agent-cc351-diff (branch worktree-agent-cc351-diff, from dev). sxh is a Go re-implementation of Claude Code (daemon + Bubble Tea TUI). The owner asked to record every change in Claude Code from 2.1.346 to 2.1.351 and classify sxh's state; fixes come later. You RECORD and CLASSIFY; you change no Go code.

## Inputs
- Official changelog, verbatim: docs/cc-parity/changelog/2.1.347-2.1.351.md (2.1.350/351: "Bug fixes and reliability improvements" only).
- Bundle text extracts (one printable run per line, 220 MB each, local only, never commit): /root/golang_projects/sxh/.cc-bundles/bundle-2.1.346.js, bundle-2.1.347.js, bundle-2.1.348.js, bundle-2.1.349.js, bundle-2.1.351.js (the last four may still be being written for the first ~15 minutes; check `ls -la` and wait if missing). README there explains the method.
- Binaries: /root/.local/share/claude/versions/{2.1.346,2.1.347,2.1.348}, /home/ai-slave2/.local/share/claude/versions/{2.1.348,2.1.349,2.1.351}.
- Templates to follow in method and format: docs/cc-parity/diff-2.1.341-2.1.346.md (changelog rows), docs/cc-parity/strings-2.1.341-2.1.346.md (string-table diff), docs/cc-parity/knowledge/*.md (one fact per line, `<br>bundle: …<br>source: …<br>sxh: <status> (…files, tests)`), docs/cc-parity/KNOWLEDGE.md (method), and the "n.a. as a group" list at the top of diff-2.1.341-2.1.346.md (VS Code, web/cloud, Remote Control, Desktop, self-hosted runner, Bedrock/Vertex/Foundry, Windows/PowerShell, macOS keychain, npm, OpenTelemetry, subscriber credits, safeguards, startup speed).
- sxh code to measure against: this worktree (dev at 1eadb1b8). Also docs/differences-from-cc.md (owner-decided differences), docs/cc-parity/knowledge/20-owner-decisions.md.

## Evidence rules
- Searching bundles: prefer `grep -F -c`, `grep -F -o -m1 -b`, `LC_ALL=C grep -F` (streaming). To read around a hit use `dd`/`tail -c +OFFSET | head -c N` from the byte offset, NOT a python full-file load. The machine is short of memory (several agents share it; /tmp is a RAM disk): never hold more than one bundle in memory at a time, keep scratch under /tmp/cc351-<yourname>/ small and delete it when done.
- For each changelog item, find the distinctive new string(s) in the bundle of the version that added it and confirm absent in the previous version ("346=0"). If nothing identifiable, say "changelog only".
- Live probes are optional and must be offline-safe: `--version`, `--help`, or `-p` with a dummy key against a local recording stub (method: docs/cc-parity/captures/cc-2.1.346/NOTES-p3.md, scripts/cc-capture-proxy.py; env -i, HOME/CLAUDE_CONFIG_DIR on a scratch copy, ANTHROPIC_BASE_URL=http://127.0.0.1:<port>, ANTHROPIC_API_KEY=dummy, CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1, HTTPS_PROXY=http://127.0.0.1:9 dead). Never use real credentials, never contact api.anthropic.com. tmux only with `tmux -S <short private socket>`.
- sxh status per row: **matching** / **gap** / **partial** / **adapted** / **n.a.** (with reason) / **unknown** (name the probe that would settle it). Always cite the sxh file (and function/test when known). Check against the code, not only against earlier docs.

## Output (write ONLY your own part file; do not edit other files; do not run git — the coordinator commits and pushes your part file every few minutes)
Your part file: docs/cc-parity/parts-351/<yourname>.md, written early and updated as you go (so partial work is saved). Sections:
1. `## Rows` — markdown table rows in the template format: `| ID | Item (shortened) | Area | Triage | Claude Code evidence | sxh (dev 1eadb1b8) |`, IDs as assigned in your task.
2. `## Knowledge` — one line per fact, each line prefixed with the target area file name and a tab, e.g. `05-hooks.md\t- 2.1.348: UserPromptSubmit hooks receive attachments …<br>bundle: \`…\`<br>source: [changelog 2.1.348](../changelog/2.1.347-2.1.351.md), D348-01<br>sxh: gap (internal/hooks/hooks.go Payload has no attachments)`.
3. `## Gaps` — prioritised list (P1 = visible to the model/wire or a common user path; P2 = visible UI/CLI; P3 = rare/edge): what to implement, the files likely touched, visible or wire impact, row IDs.
4. `## Notes` — method notes, counts, anything unsettled.

No Go code changes, no Go test runs. Keep scratch small. Report back a short summary (counts by status, top gaps) when done.
