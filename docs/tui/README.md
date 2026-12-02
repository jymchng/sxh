# sxh-tui

`sxh-tui` is the terminal client for `sxhd`. It follows Claude Code's screen
grammar (`❯` prompt between rules, `●` bullets, `⎿` gutters, the spinner row,
the `╌` permission pane) over the public protocol. The daemon owns all
session state; the TUI mirrors it.

Decisions, ownership and sequencing are in [plan.md](plan.md). The design
spec is [research/tui-design.md](research/tui-design.md), and requirement
coverage is in [traceability.md](traceability.md).

## Build and run

```sh
make build                # bin/sxh, bin/sxhd, bin/sxh-tui
bin/sxh-tui               # new session in this directory (starts sxhd if needed)
bin/sxh-tui -c            # continue the newest session for this directory
bin/sxh-tui -r [id|name]  # resume a session (numbered picker without an argument)
bin/sxh-tui -p "prompt"   # headless: print the reply, exit 11 on a pending approval
bin/sxh-tui --linear      # plain append-only output for screen readers and pipes
```

Exit codes: 0 ok, 1 error (including sxhd unreachable), 2 bad flags,
5 session not found, 10 turn failed, 11 approval pending (headless),
129 SIGHUP, 130 interrupted.

The socket comes from the first of these that is set:
1. `--socket`;
2. `tui.json`;
3. the daemon config (`SXH_SOCKET_PATH`, `socket.path`).

If none is set and only the data dir was moved, it is `<data_dir>/sxh.sock`. Client settings live in
`$XDG_CONFIG_HOME/sxh/tui.json` (`theme`, `motion`, `clock`,
`spinnerVerbs`, `screenReader`, `autostart`, `mouse`, `title`, `socket`, `verbose`,
`footerStatus`, `statusLine`). `/config`, `/theme` and `/statusline` edit it in place
(atomic writes, unknown keys kept); `/doctor` reports invalid keys. Custom themes are
`$XDG_CONFIG_HOME/sxh/themes/<name>.json`. `statusLine {type: "command", command, padding,
refreshInterval}` runs a shell command with the session as JSON on stdin; its first output
line replaces the right side of the footer. Key overrides go in
`$XDG_CONFIG_HOME/sxh/keybindings.json`.

## Packages

All of them are under `internal/tui/`.

| Package | Role | May import |
|---|---|---|
| `term` | capability probe, glyph sets, sanitising untrusted text, cell widths, wrapping | leaf |
| `theme` | colour tokens and built-in themes, `tui.json` overrides | leaf |
| `layout` | row allocation, rules, fitting | leaf |
| `anim` | clock, ticker, spinner, verbs, duration and token formats | leaf |
| `keymap` | contexts, actions, chords, defaults, `keybindings.json` | leaf |
| `state` | pure, sequence-idempotent reducer: daemon events to a session mirror | `internal/events` |
| `daemonlink` | `Link` over `pkg/client`: attach snapshot, stream, backfill, reconnect, capability gates, autostart, `FakeLink` | `state` |
| `transcript` | item and tool renderers, markdown, diffs, viewport | `state`, leaves |
| `composer` | multiline editor, history, paste collapse, slash menu | leaves |
| `dialogs` | the `Dialog` contract and stack, permission pane, help, shortcuts | `state`, leaves |
| `statusline` | footer segments, warning row, toasts | `state`, leaves |
| `commands` | slash-command registry | `dialogs`, `state` |
| `linear` | append-only labelled output | `state`, leaves |
| `app` | the bubbletea model that wires everything together | everything |

Only `app` and `cmd/sxh-tui` import `daemonlink`. Feature packages never
import each other.

## Extension seams

Each feature registers itself from `init()` in its own file, so features can
be added in parallel without editing a shared file.

- **Slash command:** `commands.Register(&commands.Command{Name, Aliases, ArgHint, Description, Gate, Run})`
  in `internal/tui/app/cmd_<name>.go`. `Run(h commands.Host, args)` gets the
  session, gates, toasts, `Push(dialog)` and `Submit`. Replace the matching
  placeholder in `cmd_planned.go`.
- **Dialog:** implement `dialogs.Dialog`: `Placement` (Pane, Panel, Below or
  Screen), `Contexts()` for key resolution, `HandleAction`, `HandleKey`,
  `Sync` (return `dialogs.Close(id, toast)` when daemon state ends the
  dialog) and `View`. Open it with `host.Push(d)`.
- **Key action:** `keymap.RegisterAction`, `RegisterBinding` (and
  `RegisterContext` for a new context), then
  `app.RegisterActionHandler(action, func(m *app.Model, key string) tea.Cmd)`.
- **Event reducer:** `state.Register(eventType, func(*Session, Event) Change)`.
  Keep extension data in `Session.SetExt`. Use `state.RegisterLoadHook` to
  seed it from a snapshot. Unknown event types are ignored.
- **App message:** `app.RegisterMsgHandler(match)` for messages that a
  feature's own commands return.
- **Status segment:** `statusline.RegisterSegment(Segment{Name, Priority, Right, Render})`
  and `RegisterWarning`. Lower priorities are dropped first when the row is
  narrow. `statusline.RegisterRightOverride` replaces the whole right side
  (the status line command).
- **Session change:** `app.RegisterChangeHook(func(m *Model, ch state.Change) tea.Cmd)`
  runs after daemon events changed the mirror.
- **Settings tab:** `app.RegisterConfigTab(name, order, build)` adds a tab to
  `/config` (the Config tab has order 20); `Model.OpenConfig(tab)` opens one.
- **Transcript:** `transcript.RegisterItemRenderer(itemType, fn)` and
  `transcript.RegisterTool(name, ToolRenderer{Title, Arg, Body})`, with one
  file per tool.

## Feature gates

Features the daemon does not support yet stay hidden or are marked "needs sxhd
<gate> support". A gate opens when `runtime.capabilities` lists its feature
string, or when the method appears in `runtime.methods`. See
`daemonlink/caps.go`:

```
turn_queue/turn.queue.list  turn_steer/turn.steer  session_configure/session.configure
permission_modes  permission_grants/permission.rules.list  interactions/interaction.answer
usage/session.usage  model_switch/model.list  compaction/session.compact
context/session.context  rewind/session.rewind  fork/session.fork  export/session.export
todos/session.todos  subagents/session.tree  processes/process.list  user_shell/session.shell
workspace_files/workspace.files  workspace_git/workspace.git_diff  instructions/instructions.list
memory/memory.list  commands/commands.list  mcp/mcp.list  hooks/hooks.list
session_snapshot/session.snapshot  tool_output  thinking  schedules/schedule.list
messaging/session.send_message
```

## Tests

```sh
go test ./internal/tui/... ./cmd/sxh-tui/...
go test ./internal/tui/app/ -run TestGolden -update      # rewrite app goldens
go test ./internal/tui/transcript/ -run TestGolden -update
```

- Unit tests cover each package. `term` also has a fuzz test:
  `go test ./internal/tui/term -fuzz FuzzSanitize`.
- Goldens use a fixed clock, `time.Local = UTC` and four sizes (120x40,
  80x24, 60x20, 40x12), as plain text and with styles.
- `app/l2_test.go` runs the real `tea.Program` against an `x/vt` emulator:
  - submit, stream, tool call, then approval;
  - resize in the middle of a stream;
  - Esc interrupt;
  - double Ctrl+C restoring the terminal.
- `daemonlink/integration_test.go` runs against an in-process sxhd with a
  scripted provider. It covers approval, a duplicate decision, and reconnect
  with backfill.
