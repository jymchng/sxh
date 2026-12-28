# Sessions and background work, Claude Code 2.1.358 (OWN-122)

Screens of Claude Code 2.1.358 taken on 2026-12-28 with `tmux -S <private
socket>` (`capture-pane -p`), 120×40. Each run had `env -i`, a new `HOME`
and `CLAUDE_CONFIG_DIR`, a dummy `ANTHROPIC_API_KEY`, `ANTHROPIC_BASE_URL`
on the parity stub (`tests/parity/cmd/parity-stub`), `HTTPS_PROXY` on a
dead port, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1` and
`DISABLE_AUTOUPDATER=1`. The home path is replaced by `/home/uuuuuuuuu`
(same length). Trailing blank lines are cut.

| file | how it was made |
|---|---|
| `ctrl-c-twice-moved-session.txt` | A session with three answered prompts; ← (agents view, `Your session moved to the background`), Esc back, then Ctrl+C twice within 800 ms. The agents view opens with `session still running · ctrl+x to stop · enter to return · ? for shortcuts`. Ctrl+C twice again left with status 0 and no output; `claude agents --json` then listed the session as `kind` background, `state` blocked. |
| `resume-preview.txt` | `/resume`, then Space on the first row: the preview pane. |
| `agents-unapproved-key-attached.txt` | `.claude.json` without the key in `customApiKeyResponses.approved`; `claude agents`, a prompt typed and sent, then Enter on its row (which read `login required — run /login`). The agents view opened without the `Do you want to use this API key?` question that plain `claude` asks. |
| `auto-compact.txt` | The stub answered `fill it` with `usage.input_tokens` 395000. The `∷ This session is on auto, which now autocompacts near 400k tokens…` notice shows above the answer; the next prompt (`hello three`) was sent after a compaction request (the stub saw the summary request first) and the screen has no row for the compaction. |
| `resume-preview-long-top.txt`, `resume-preview-long-end.txt` | Second round. A session of 32 messages (two prompts, a cancelled `/resume`, `/effort medium`, one prompt, then twelve `claude -p "prompt number N" --resume <id>`); `/resume`, Space: the pane at its top; then End. Home path replaced by `/uuuu` (same length). |
| `rewind-local-commands.txt` | Second round. A session started by `/clear`, then `hello three`, `/export x.txt`, `/rename foo`, `/color red`, `/effort low`, `/status`, `hello four`; Claude Code restarted with `--resume <id>`, `/rewind`. Before the restart the list had a first row `/resume <id> (previous session)`. |
| `peer-messages-sender.txt`, `peer-messages-receiver.txt` | Second round. Two sessions sharing one config directory, each in its own folder: `claude -n alice --permission-mode default --allowedTools SendMessage,ListAgents,ToolSearch` and `claude -n bob`. The stub answered alice's prompts with tool calls: `ToolSearch({query:"select:SendMessage"})`, `ListAgents({})`, `SendMessage({to:"bob",message:"hello from alice",summary:"greeting"})`; `SendMessage` with a two-line message and no summary; `SendMessage({to:"bob",notify_when_idle:true})`. Then bob left with `/exit`, and a new `claude -n bob` was interrupted with Esc after alice subscribed. Parts of both screens, joined; the notes in parentheses are not on the screen. |
