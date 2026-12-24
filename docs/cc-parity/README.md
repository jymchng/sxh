# Claude Code parity: copied documents

Copied from the sxh repository (/root/rust_projects/sxh) on 2026-12-02. Source revision: main 8398e6a. The messaging and memory studies come from their unmerged branches.

**Start with [KNOWLEDGE.md](KNOWLEDGE.md)**: everything learned about Claude Code, by area, with sxh's status for each fact and how to research it. The facts were gathered on 2.1.337 and later versions up to 2.1.355; KNOWLEDGE.md says which.

The documents listed under Contents are the copied ones, and they describe the earlier Rust project: their "sxh today" columns do not describe this Go repository (see the note at the top of claude-code-parity.md). The other files in this folder were written for this repository; [remaining.md](remaining.md) is a snapshot of 2026-12-09 (note of 2026-12-24).

**Mods (2.1.339)**: the studies of Claude Code's Mod API (official docs, the code, live tmux) are in [../mods/](../mods/README.md); start with its README.

## Contents

- claude-code-parity.md: the parity matrix (rows, priorities P0–P3, work packages WP1–WP12, counts).
- claude-code-hands-on-journal.md: the hands-on trials of Claude Code.
- agent-hub-research.md: the Agent Hub study and the sxh hub design.
- ux-research.md and animation-research.md: Claude Code TUI layout, interaction and motion.
- research/
  - claude-code-tui-features.md: the full feature inventory.
  - claude-code-subagents.md: subagent spawning and display.
  - claude-code-messaging.md: agent-to-agent and session-to-session messaging (WP11).
  - claude-code-memory.md: instruction memory and agentic memory (WP12).
- captures/: trimmed, scrubbed terminal captures.
  - tui/: TUI, hub, subagents, messaging and memory captures.
  - claude-code/: survey round-2 captures.
- handoff/: survey sources (110), documentation digests, and the hub handoff.
- source-notes/: sxh status facts, configuration hashes, trial notes, and the tmux harness scripts.
- 07-tui-implementation.md: the PRD that started the Claude Code TUI work.
- lessons-learned.md: process lessons and a summary of the findings.

Links inside these files point at paths in the sxh repository.
