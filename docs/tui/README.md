# sxh

`sxh` is the terminal client for `sxh-daemon`. It follows Claude Code's screen
grammar (`❯` prompt between rules, `●` bullets, `⎿` gutters, the spinner row,
the `╌` permission pane) over the public protocol. The daemon owns all
session state; the TUI mirrors it.

Decisions, ownership and sequencing are in [plan.md](plan.md). The design
spec is [research/tui-design.md](research/tui-design.md), and requirement
coverage is in [traceability.md](traceability.md).

## Install and run

```sh
curl -fsSL https://raw.githubusercontent.com/jymchng/sxh/main/install.sh | sh
```

installs `sxh` and `sxh-daemon` into `~/.local/bin` (the root
[README](../../README.md#1-install) covers options, upgrading and
uninstalling). From a checkout, `make build` writes `bin/sxh` and
`bin/sxh-daemon`.

```sh
sxh                   # new session in this directory (starts sxh-daemon if needed)
sxh "fix the tests"   # ...and submit a first prompt
sxh -c                # continue the newest session for this directory
sxh -r [id|name]      # resume a session (numbered picker without an argument)
sxh -p "prompt"       # headless: print the reply, exit 11 on a pending approval
sxh --linear          # plain append-only output for screen readers and pipes
sxh --help            # the subcommands and these flags
```

The same binary is the command-line client: when the first argument is a
command (`daemon`, `doctor`, `agents`, `attach`, `logs`, `stop`, `mcp`,
`plugin`, `update`, `session`, `turn`, … — `sxh --help` lists them), that
command runs instead of the UI. A first word one letter away from a
command is refused (`× unknown command "mcpp"`). A prompt equal to
one of those names goes after `--` (`sxh -- session`) or after a flag.
Until 0.1 the UI was a separate `sxh-tui` binary and the daemon was
`sxhd`; they are now `sxh` and `sxh-daemon`.

### First run and the model provider

`sxh` finds `sxh-daemon` next to its own executable, then on `PATH`, and
starts it detached with the flag settings (`--daemon-settings`, else
`$SXH_DAEMON_SETTINGS`; the daemon also reads `~/.sxh/settings.json` and
the managed settings) and the socket. The daemon's
log is `<data_dir>/daemon.log`.

The daemon chooses the provider (docs/configuration.md): the configured
one, else `ANTHROPIC_API_KEY`, else `OPENAI_API_KEY` from its
environment. When there is none, `model.list` reports the default
provider with type `unconfigured` and the UI shows this under the welcome
header instead of running prompts on a fake model:

```
No model provider is configured, so sxh cannot answer prompts yet.

Set an API key, then restart the daemon:
  export ANTHROPIC_API_KEY=...    (or OPENAI_API_KEY=...)
  sxh daemon stop && sxh

Or run `sxh config init`, or describe a provider in ~/.sxh/settings.json,
for example an OpenAI-compatible endpoint:
  {"model": "main/your-model",
   "providers": {"main": {
     "type": "openai",
     "baseUrl": "http://localhost:4000/v1",
     "model": "your-model",
     "apiKeyEnv": "OPENAI_API_KEY"}}}

"type" is "anthropic" or "openai"; a provider names its "model" (or
lists "models", or sets "discoverModels": true). The key is read
from the variable named by "apiKeyEnv" and is never written to disk.
```

(See [configuration](../configuration.md#providers) for the provider
keys.)

A prompt sent in that state is refused by the daemon and put back into
the composer; `sxh -p` prints the notice and exits 1. The daemon
chooses its provider when it starts, which is why a daemon that runs
without one has to be started again to find a new key (`sxh daemon
stop`, or `sxh daemon restart` from the shell that has the key; sessions
are kept). With a provider configured, no restart is needed for a key:
a session uses the key variables of the shell that starts it
([API keys and the daemon](../configuration.md#api-keys-and-the-daemon)).

Exit codes: 0 ok, 1 error (including sxh-daemon unreachable and unknown
options; the scripting commands `session`, `turn` and `events` exit 2 on
their own bad flags; session not found; a failed `-p` turn), 11 approval
pending (headless), 129 SIGHUP, 143 `-p` terminated; an interrupted `-p`
exits 0, as Claude Code.

The socket comes from the first of these that is set:
1. `--socket`;
2. the daemon settings (`SXH_SOCKET_PATH`, `daemon.socket.path`, also from
   `--daemon-settings`).

If none is set, it is `sxh.sock` in the runtime directory (for example `$XDG_RUNTIME_DIR/sxh/<id>/`; see [daemon settings](../daemon-settings.md#runtime-directory)). Client preferences
live where Claude Code keeps them, and the TUI reads and writes them
through sxh-daemon (`settings.get`, `settings.update`): Claude Code's keys
(`theme`, `editorMode`, `verbose`, `statusLine`, `preferredNotifChannel`,
`askUserQuestionTimeout`, `model`, `modelSettings`, ...) in the user
settings `~/.sxh/settings.json`, its global state keys (`copyOnSelect`,
`copyFullResponse`, `autoConnectIde`, ...) in `~/.sxh.json`, and sxh-only
preferences in the `sxhTui` object of the user settings (`motion`,
`mouse`, `title`, `footerStatus`, `spinnerVerbs`, `screenReader`,
`autostart`, `hyperlinks`, `synchronizedOutput`, `focusView`, ...).
`/config`, `/model`, `/theme`, `/vim` and `/statusline` write there;
`sxh doctor` reports invalid settings. A `tui.json` left by sxh up to 0.1.28
is not read: sxh warns at start until it is deleted. Custom themes are
`~/.sxh/themes/<name>.json`. `statusLine {type: "command", command, padding,
refreshInterval}` runs a shell command with the session as JSON on stdin; its first output
line replaces the right side of the footer. Key overrides go in
`~/.sxh/keybindings.json`. `SXH_CONFIG_DIR` replaces `~/.sxh` for all of these. Versions up to
0.1.27 used the XDG directories; sxh does not read or move them: move the
files by hand once ([details](../cc-parity/claude-storage.md#7-moving-from-the-xdg-directories-by-hand)).

## Packages

All of them are under `internal/tui/`.

| Package | Role | May import |
|---|---|---|
| `term` | capability probe, glyph sets, sanitising untrusted text, cell widths, wrapping | leaf |
| `theme` | colour tokens and built-in themes, custom theme overrides | leaf |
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
| `prefs` | where each client preference is kept (user settings, local settings, `~/.sxh.json`) | none of the above |
| `hub` | the agent hub screen, the agent panel under the footer (subagents and the teammates of an agent team), the footer pills | `state`, `dialogs`, `transcript`, `composer`, `statusline`, leaves |
| `mods` | what Claude Code mods draw: element trees, toasts, panes | `dialogs`, `transcript`, leaves |
| `app` | the bubbletea model that wires everything together | everything |

Only `app`, `cmd/sxh` and `internal/cli` import `daemonlink`. Feature
packages do not import each other, except as the table says (`hub` and
`mods` draw with `transcript` and `dialogs`).

Agent teams on the terminal side (the teammate rows of the panel, the
`N teammates started` notice, tmux and iTerm2 panes by `teammateMode`)
are in `hub/panel.go` and `app/teammate_*.go`; the user guide is
[Getting started, Agent teams](../getting-started.md#agent-teams).

## Extension seams

Each feature registers itself from `init()` in its own file, so features can
be added in parallel without editing a shared file.

- **Slash command:** `commands.Register(&commands.Command{Name, Aliases, ArgHint, Description, Gate, Run})`
  in `internal/tui/app/cmd_<name>.go`. `Run(h commands.Host, args)` gets the
  session, gates, toasts, `Push(dialog)` and `Submit`. `cmd_planned.go`
  lists commands registered ahead of their implementation; none is left
  there today.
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

Features the daemon does not support yet stay hidden or are marked "needs sxh-daemon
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
go test ./internal/tui/... ./cmd/sxh/...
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
- `daemonlink/integration_test.go` runs against an in-process sxh-daemon with a
  scripted provider. It covers approval, a duplicate decision, and reconnect
  with backfill.
