# How a session's agent and its background start are marked (OWN-129)

Claude Code 2.1.358, 2026-12-29, in tmux (private socket), offline: an
isolated home and `CLAUDE_CONFIG_DIR`, a dummy API key,
`ANTHROPIC_BASE_URL` on the parity stub (`tests/parity/cmd/parity-stub`)
and `HTTPS_PROXY` on a closed port. Screens are `tmux capture-pane -p`,
trailing spaces removed, empty rows squeezed, the scratch path replaced
by a placeholder of the same length. 80×34 unless the name says
otherwise. sxh ran beside it with the same keys; the facts are in
`docs/cc-parity/knowledge/14-tui.md`, "Session marks (OWN-129)".

The stub answers `OK.` at once, except a request with tools whose last
message has `zwait`, answered `Waited.` after 45 s (a session that
stays at work). The home has one own agent, `~/.claude/agents/rev.md`
(`name: rev`, `description: Reviews things.`).

| File | What |
|---|---|
| `moved-reopened.txt` | A session started with `--permission-mode default`, `hello`, ← (the agents view), Enter on its own row: no mark, a plain rule, `⏸ manual mode on · ← for agents`. |
| `view-after-dispatch.txt` | `hello again` typed in the view: the new row, named `ok.` (the label the stub's `OK.` gave it). |
| `agents-opened-80.txt`, `-50.txt`, `-30.txt` | Enter on that row: `@claude · ~/ws/proj`, the recap, `──── ok. ─`; then the window made 50 and 30 columns wide. |
| `agents-opened-working.txt`, `-working-10s.txt`, `-done.txt` | Another run: `zwait one` typed in the view and opened at once: `──── claude ─` while it works (`⏸ manual mode on · ← for agents · esc to interrupt`, the hint gone 10 s later), `──── ok. ─` when the turn has ended. |
| `view-with-bg.txt`, `bg-opened-working.txt`, `bg-opened-done.txt`, `bg-opened-second-turn.txt` | `claude --bg "zwait five"` from a shell: its row, then opened: no mark and a plain rule, also after its turn and after a second turn (its job has no name). |
| `background-cmd.txt`, `background-attached.txt` | `/background` in a session started in the terminal (the program ends and prints the job's commands), then `claude attach <id>`: no mark, a plain rule. |
| `agent-start.txt`, `agent-turn.txt` | `claude --agent rev`: `@rev · ~/ws/proj` and `──── rev ─`, before and after a turn. |
| `agent-view.txt`, `view-at.txt`, `agent-view-rows.txt` | ← from that session after `claude --bg --agent rev "zwait seven"`: its own row is named `rev`; `@` in the view's prompt lists the own agent (`@rev  background · Reviews things.`) and the folder; `@rev zwait eight` starts a second job. |
| `agent-view-task-opened.txt`, `agent-bg-opened.txt`, `agent-bg-done.txt` | Both jobs opened while at work (`@rev`, `──── rev ─`), and the `--bg` one after its turn (`──── ok. ─`). |
| `resume-agent-job.txt`, `resume-agent-session.txt` | `claude --resume <session id>` of the `--bg --agent rev` job (`@rev`, `ok.`) and of the session moved with ← (its job was started again without `--agent`: no mark, the rule still `rev`, the session's name). |
| `continue-after-agent.txt`, `continue-with-agent.txt` | Another home: `claude --agent rev`, a turn, `/exit` (it prints `claude --agent rev --permission-mode default --resume <id>`), then `claude -c` (the mark and the rule are back without `--agent`) and `claude -c --agent rev`. |
| `agent-renamed.txt` | `/rename my name` under `--agent rev`: `──── my name ─`. |
| `agent-claude-turn.txt`, `agent-explore.txt` | `claude --agent claude` after a turn (`@claude`, `──── claude ─`: a session in the terminal gets no label) and `claude --agent Explore` at its start. |
| `agent-unknown.txt` | `claude --agent nosuch`: the end of its error (the list of agents; the start of the line had left the screen), exit 1. |
| `agent-long-narrow.txt` | `claude --agent claude-code-guide` at 40, 34, 30, 28, 26, 24 and 22 columns (the header's first eight rows): the mark and the folder are one text, wrapped at its words and inside a word too long. |

Job files read during the runs (`~/.claude/jobs/<short>/state.json`): the
view's task `template: claude`, `respawnFlags: --agent claude
--permission-mode default`, `name: ok.`, `nameSource: auto`; `@rev …`
typed in the view `template: rev`, `--agent rev --permission-mode
default`; `--bg --agent rev` `template: rev`, `--agent rev`, named `ok.`
after its turn; `--bg` without an agent `template: bg`, no name after
two turns; the session moved with ← `template: bg`, `--permission-mode
default` (no `--agent`), `name: rev` when it ran as rev.
