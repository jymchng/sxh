# Claude Code 2.1.337: CLI arguments and configuration (study notes)

Subject: `/root/.local/bin/claude` → `/root/.local/share/claude/versions/2.1.337` (`claude --version` prints `2.1.337 (Claude Code)`), Linux x64, studied 2026-12-07.

Evidence labels used throughout:

- **[live]** observed by running the binary, always with a throwaway `CLAUDE_CONFIG_DIR` and a throwaway project directory, and with `ANTHROPIC_BASE_URL=http://127.0.0.1:4000 ANTHROPIC_API_KEY=dummy`.
- **[bundle]** read from the JavaScript embedded in the executable (`strings -n 6`). Identifiers are minified, so function names quoted here (`yj`, `nFi`, `R5n`, ...) are the minified names of this build only.
- **[unverified]** inferred, or named in the bundle without the behaviour being confirmed.

Sidecar files in the same scratchpad directory (evidence, not part of the notes): `/tmp/claude-0/s/246201887044/scratchpad/schema_keys.txt` (the raw settings schema source, one key per paragraph, 88 KB, every description in full), `/tmp/claude-0/s/246201887044/scratchpad/out/` (raw captures), `/tmp/claude-0/s/246201887044/scratchpad/strings.txt` (the strings dump, 98 MB).

Section index (line numbers in this file, after this index was inserted):

| Section | Line |
|---|---|
| 1. CLI | 43 |
| 2. Flag behaviour | 1581 |
| 3. Settings files and precedence | 1648 |
| 4. Global state file `.claude.json` | 1764 |
| 5. Every settings key [bundle] | 1876 |
| 6. Validation of settings files | 2255 |
| 7. The `env` block | 2369 |
| 8. Model selection | 2588 |
| 9. `/config` UI | 2723 |
| 10. Auth settings | 2869 |
| 10b. MCP server scopes and storage [live] | 2920 |
| 11. Environment variables | 2940 |
| 12. Open points | 4257 |

Sections 10b (MCP scopes) and 12 (open points) are additions to the requested outline.

Things that differ from older Claude Code versions and are easy to get wrong:

1. `claude config` no longer exists as a command (section 1.3).
2. Display preferences (`theme`, `editorMode`, `verbose`, `preferredNotifChannel`, `autoCompactEnabled`, `spinnerTipsEnabled`, ...) are now keys of the settings schema and `/config` writes them to the **user `settings.json`**, not to `.claude.json` (sections 4, 9; verified live).
3. A settings file with a schema error is **skipped entirely**, not just the bad key; unknown keys are tolerated (section 6; verified live).
4. `ANTHROPIC_MODEL` beats the `model` setting; `--model` beats both (section 8; verified live).
5. Values in a settings `env` block **override** the real process environment (section 7; verified live).
6. In `-p` mode in a folder never trusted interactively, `permissions.allow` from the project settings file is ignored with a warning, while the project's `model`, `permissions.defaultMode`, hooks and `env` still applied in the test (section 3.5; verified live).


## 1. CLI

### 1.1 `claude --help` (verbatim) [live]

Exit code 0. Options are listed alphabetically by long name.

```text
Usage: claude [options] [command] [prompt]

Claude Code - starts an interactive session by default, use -p/--print for
non-interactive output

Arguments:
  prompt                                Your prompt

Options:
  --add-dir <directories...>            More directories Claude can access
  --agent <agent>                       Agent for the current session. Overrides
                                        the 'agent' setting.
  --agents <json-or-file>               JSON object defining custom agents, or
                                        with --print the path to a file that
                                        holds one (e.g. '{"reviewer":
                                        {"description": "Reviews code",
                                        "prompt": "You are a code reviewer"}}')
  --allow-dangerously-skip-permissions  Enable bypassing all permission checks
                                        as an option, without it being enabled
                                        by default. Recommended only for
                                        sandboxes with no internet access.
  --allowedTools, --allowed-tools <tools...>
      Comma or space-separated list of tool names to allow (e.g. "Bash(git *)
      Edit")
  --append-system-prompt <prompt>       Add text to the end of the default
                                        system prompt
  --autocompact <auto|tokens>           Auto-compact window size (auto, or at
                                        least 100k tokens)
  --ax-screen-reader                    Render screen-reader friendly output
                                        (flat text, no decorative borders or
                                        animations).
  --bg, --background                    Start the session in the background and
                                        return immediately. Prints the id that
                                        `claude attach`, `logs`, `stop` and `rm`
                                        take; `claude agents` lists them. With
                                        --resume <session-id>, continues that
                                        session in the background under the same
                                        ID, or starts a copy and says so when
                                        the session is already running
  --bare                                Minimal mode: skip hooks (those defined
                                        in settings and by installed plugins;
                                        features built into Claude Code and the
                                        hooks of your organization's managed
                                        plugins are unaffected), LSP, plugin
                                        sync, attribution, auto-memory,
                                        background prefetches, keychain reads,
                                        and CLAUDE.md auto-discovery. Sets
                                        CLAUDE_CODE_SIMPLE=1. Anthropic auth is
                                        strictly ANTHROPIC_API_KEY or
                                        apiKeyHelper via --settings (OAuth and
                                        keychain are never read). Third-party
                                        providers (Bedrock/Vertex/Foundry) use
                                        their own credentials. Skills still
                                        resolve via /skill-name. Explicitly
                                        provide context via:
                                        --system-prompt[-file],
                                        --append-system-prompt[-file], --add-dir
                                        (CLAUDE.md dirs), --mcp-config,
                                        --settings, --agents, --plugin-dir.
  --betas <betas...>                    Beta headers to include in API requests
                                        (API key users only)
  --brief                               Turn on the SendUserMessage tool, which
                                        Claude uses to message you
  --chrome                              Turn on Claude in Chrome
  --cloud [description|session_id|url]  Create a cloud session with the given
                                        description, or attach to an existing
                                        one by session ID or claude.ai/code URL
  -c, --continue                        Continue the most recent conversation in
                                        the current directory
  --dangerously-skip-permissions        Bypass all permission checks.
                                        Recommended only for sandboxes with no
                                        internet access.
  -d, --debug [filter]                  Enable debug mode with optional category
                                        filtering (e.g., --debug=hooks,mcp or
                                        --debug='!hooks,!mcp')
  --debug-file <path>                   Write debug logs to a specific file path
                                        (implicitly enables debug mode)
  --desktop                             Open in the Claude Desktop app instead
                                        of the terminal (with --continue or
                                        --resume <id> to pick the session)
  --disable-slash-commands              Disable all skills and commands
  --disallowedTools, --disallowed-tools <tools...>
      Comma or space-separated list of tool names to deny (e.g. "Bash(git *)
      Edit")
  --effort <level>                      Effort level for the current session
                                        (low, medium, high, xhigh, max)
  --environment <environment_id>        Create a new cloud session that runs on
                                        the given self-hosted environment
                                        (ccpool_...).
  --exclude-dynamic-system-prompt-sections
      Move per-machine sections (cwd, env info, memory paths, git status) from
      the system prompt into the first user message. Improves cross-user
      prompt-cache reuse. Only applies with the default system prompt (ignored
      with --system-prompt). (default: false)
  --fallback-model <model>              Models to fall back to when the main
                                        model is busy or unavailable
                                        (comma-separated, in order). The main
                                        model is tried again at the start of
                                        each turn.
  --file <specs...>                     Files to download at startup. Format:
                                        file_id:relative_path (e.g., --file
                                        file_abc:doc.txt file_def:img.png)
  --fork-session                        When resuming, create a new session ID
                                        instead of reusing the original (use
                                        with --resume or --continue)
  --forward-subagent-text               Forward subagent text and thinking
                                        blocks as assistant/user messages with
                                        parent_tool_use_id set (only works with
                                        --print and --output-format=stream-json)
  --from-pr [value]                     Resume a session linked to a PR by
                                        number or URL, or pick from a list
                                        (optionally with a search term)
  -h, --help                            Display help for command
  --ide                                 Automatically connect to IDE on startup
                                        if exactly one valid IDE is available
  --include-hook-events                 Include all hook lifecycle events in the
                                        output stream (only works with
                                        --output-format=stream-json)
  --include-partial-messages            Include partial message chunks as they
                                        arrive (only works with --print and
                                        --output-format=stream-json)
  --input-format <format>               Input format (only works with --print):
                                        "text" (default), or "stream-json"
                                        (realtime streaming input) (choices:
                                        "text", "stream-json")
  --json-schema <schema>                JSON Schema for structured output
                                        validation (only works with --print).
                                        Example:
                                        {"type":"object","properties":{"name":{"type":"string"}},"required":["name"]}
  --max-budget-usd <amount>             Maximum dollar amount to spend on API
                                        calls (only works with --print)
  --mcp-config <configs...>             Load MCP servers from JSON files or
                                        strings (space-separated)
  --model <model>                       Model for the current session. Use an
                                        alias for the latest model (e.g.
                                        'fable', 'opus', or 'sonnet') or a
                                        model's full name.
  -n, --name <name>                     Set a display name for this session
                                        (shown in the prompt box, /resume
                                        picker, and terminal title). Also names
                                        a new cloud session.
  --no-chrome                           Turn off Claude in Chrome
  --no-session-persistence              Don't save sessions to disk; they can't
                                        be resumed (only works with --print)
  --output-format <format>              Output format (only works with --print):
                                        "text" (default), "json" (single
                                        result), or "stream-json" (realtime
                                        streaming) (choices: "text", "json",
                                        "stream-json")
  --permission-mode <mode>              Permission mode to use for the session
                                        (choices: "acceptEdits", "auto",
                                        "bypassPermissions", "manual",
                                        "dontAsk", "plan")
  --permission-prompts <target>         Who answers permission prompts with
                                        --print: "host" (the SDK host or
                                        --permission-prompt-tool) or "none"
                                        (nobody: anything that would prompt is
                                        denied automatically; the permission
                                        mode still decides everything else)
                                        (choices: "host", "none", default:
                                        "host")
  --plugin-dir <path>                   Load a plugin from a directory or .zip
                                        for this session only; a folder of
                                        plugins loads each child (repeatable:
                                        --plugin-dir A --plugin-dir B.zip)
                                        (default: [])
  --plugin-url <url>                    Fetch a plugin .zip from a URL for this
                                        session only (repeatable: --plugin-url A
                                        --plugin-url B) (default: [])
  -p, --print                           Print response and exit (useful for
                                        pipes). Note: The workspace trust dialog
                                        is skipped when Claude is run in
                                        non-interactive mode (via -p, or when
                                        stdout is not a TTY, e.g. piped or
                                        redirected output). Only use this in
                                        directories you trust. Settings files
                                        that fail validation are silently
                                        ignored in this mode (no error dialog is
                                        shown).
  --prompt-suggestions [value]          Turn on prompt suggestions. In print/SDK
                                        mode, sends a prompt_suggestion message
                                        after each turn with a predicted next
                                        user prompt (choices: "true", "false",
                                        "1", "0", "yes", "no", "on", "off",
                                        preset: "true")
  --remote-control [name]               Start an interactive session with Remote
                                        Control enabled (optionally named)
  --remote-control-session-name-prefix <prefix>
      Prefix for auto-generated Remote Control session names (default: hostname)
  --replay-user-messages                Re-emit user messages from stdin back on
                                        stdout for acknowledgment (only works
                                        with --input-format=stream-json and
                                        --output-format=stream-json)
  --restricted                          Restricted mode: removes the built-in
                                        tools that run commands or code (Bash,
                                        PowerShell and the other code-running
                                        tools) and WebFetch unless --tools names
                                        them, and ignores user, project and
                                        local settings files (managed settings
                                        and --settings still apply; add
                                        --strict-mcp-config to skip MCP servers
                                        too). Also starts no plugin language
                                        servers, confines the file tools to the
                                        working directories (--add-dir
                                        included), refuses bypassPermissions,
                                        and lets only a person or the configured
                                        permission handler approve writes to
                                        settings, git and tool-configuration
                                        files.
  -r, --resume [value]                  Resume a conversation by session ID or
                                        name, or pick from a list (optionally
                                        with a search term)
  --safe-mode                           Start with all customizations
                                        (CLAUDE.md, skills, installed plugins,
                                        hooks, MCP servers, custom commands and
                                        agents, output styles, workflows, custom
                                        themes, keybindings, and more) disabled
                                        — useful for troubleshooting a broken
                                        configuration. Admin-managed (policy)
                                        settings and the hooks of managed
                                        plugins still apply. Auth, model
                                        selection, built-in tools and plugins,
                                        and permissions work normally. Sets
                                        CLAUDE_CODE_SAFE_MODE=1.
  --session-id <uuid>                   Use a specific session ID for the
                                        conversation (must be a valid UUID)
  --setting-sources <sources>           Comma-separated list of setting sources
                                        to load (user, project, local).
  --settings <file-or-json>             Settings file or JSON string to load
                                        more settings from
  --strict-mcp-config                   Only use MCP servers from --mcp-config,
                                        ignoring all other MCP configurations
  --system-prompt <prompt>              System prompt to use for the session
  --system-prompt-snapshot <on|off>     Record the system prompt once per
                                        conversation and reuse it verbatim on
                                        every request and resume. on (the
                                        default, except under --bare outside
                                        cloud and background sessions): the
                                        prompt is rendered on the conversation's
                                        first request — a --system-prompt or
                                        --append-system-prompt included — sent,
                                        and recorded; every later request and
                                        resume sends the record as-is, even when
                                        a later launch passes different text,
                                        until the conversation is compacted.
                                        off: never record; the prompt is
                                        rendered fresh every request (for
                                        iterating on prompt text). (choices:
                                        "on", "off")
  --teleport [session]                  Resume a teleport session, optionally
                                        specify session ID
  --tmux                                Create a tmux session for the worktree
                                        (requires --worktree). Uses iTerm2
                                        native panes when available; use
                                        --tmux=classic for traditional tmux.
  --tools <tools...>                    Built-in tools to make available: "" for
                                        none, "default" for the default set, or
                                        tool names (e.g. "Bash,Edit,Read")
  --verbose                             Override the verbose setting
  -v, --version                         Output the version number
  -w, --worktree [name]                 Create a git worktree for this session
                                        (optionally named)

Commands:
  accept-program [path]                 Let Claude Code run a moved or newly
                                        installed program, such as git or bwrap.
                                        With no path, list what changed.
  agents [options]                      Manage background agents
  attach <id|name>                      Open a background session in this
                                        terminal. <id> is the short id that
                                        `claude --bg` prints and `claude agents`
                                        lists. Part of the session name works
                                        too
  auth                                  Manage authentication
  auto-mode                             Inspect or reset auto mode configuration
  doctor                                Check the health of your Claude Code
                                        installation. Reads settings files in
                                        the current directory without a trust
                                        prompt.
  gateway [options]                     Run the enterprise auth/telemetry
                                        gateway
  import [options] [source]             Import config from another AI coding
                                        agent into Claude Code
  install [options] [target]            Install the Claude Code native build.
                                        Use [target] to pick a version (stable,
                                        latest, or a version number)
  logs <id|name>                        Print a background session's recent
                                        terminal output
  mcp                                   Configure and manage MCP servers
  plugin|plugins                        Manage Claude Code plugins
  purge [options] [path]                Delete a project's Claude Code data
                                        (transcripts, tasks, file history, and
                                        its entry in ~/.claude.json) from this
                                        computer only
  respawn [options] [id]                Restart a background session, or all of
                                        them with --all, so it runs the current
                                        Claude Code version
  rm <id>                               If it's safe, remove a background
                                        session from the list and delete its
                                        worktree. Its conversation is kept:
                                        `claude --resume` lists it. Works on
                                        sessions that have already exited
  setup-token                           Set up a long-lived authentication token
                                        (requires Claude subscription)
  stop|kill <id>                        Stop a background session. Its
                                        conversation is kept: `claude attach
                                        <id>` opens it again, `claude --resume`
                                        works once it is stopped
  ultrareview [options] [target]        Run a cloud-hosted multi-agent code
                                        review of the current branch (or a PR
                                        number / base branch) and print the
                                        findings
  update|upgrade                        Check for updates and install if
                                        available; package-manager installs
                                        update through the package manager
```

### 1.2 Subcommand help (verbatim) [live]

All of these exit 0. `claude attach|logs|respawn|rm|stop --help` print a hand-written usage block, not a commander help page.

```text
===== claude accept-program --help =====
Usage: claude accept-program [options] [path]

Let Claude Code run a moved or newly installed program, such as git or bwrap.
With no path, list what changed.

Options:
  -h, --help  Display help for command
[exit=0]

===== claude agents --help =====
Usage: claude agents [options]

Manage background agents

Options:
  --add-dir <directory>                 Another directory Claude can access in
                                        dispatched sessions (repeatable)
  --agent <agent>                       Default agent for sessions dispatched
                                        from agent view. Overrides the 'agent'
                                        setting.
  --all                                 With --json: also include completed
                                        background sessions
  --allow-dangerously-skip-permissions  Make bypass-permissions mode available
                                        to dispatched sessions without
                                        defaulting to it
  --cwd <path>                          Show only background sessions started
                                        under <path>
  --dangerously-skip-permissions        Alias for --permission-mode
                                        bypassPermissions
  --effort <level>                      Default effort level for sessions
                                        dispatched from agent view
  -h, --help                            Display help for command
  --json                                Print active sessions (interactive and
                                        background) as a JSON array and exit
                                        (for scripts; works without a terminal)
  --mcp-config <config>                 MCP server configuration to apply to
                                        dispatched sessions (repeatable)
  --model <model>                       Default model for sessions dispatched
                                        from agent view
  --permission-mode <mode>              Default permission mode for sessions
                                        dispatched from agent view
  --plugin-dir <path>                   Load plugins from this directory for the
                                        agent view and dispatched sessions; a
                                        folder of plugins loads each child
                                        (repeatable)
  --restricted                          Start dispatched sessions in restricted
                                        mode
  --setting-sources <sources>           Comma-separated list of setting sources
                                        to load (user, project, local).
  --settings <file-or-json>             Settings file or JSON string to apply to
                                        the agent view and dispatched sessions
  --strict-mcp-config                   Only use MCP servers from --mcp-config
                                        in dispatched sessions
[exit=0]

===== claude attach --help =====
Usage: claude attach <id|name>

  Open the background session in this terminal. ← returns to agent view, Ctrl+Z drops back to your shell. The session keeps running either way. Part of the session name works in place of the id. Put a name with spaces in quotes.
[exit=0]

===== claude auth --help =====
Usage: claude auth [options] [command]

Manage authentication

Options:
  -h, --help        Display help for command

Commands:
  help [command]    display help for command
  login [options]   Sign in to your Anthropic account
  logout [options]  Log out from your Anthropic account
  status [options]  Show authentication status
[exit=0]

===== claude auto-mode --help =====
Usage: claude auto-mode [options] [command]

Inspect or reset auto mode configuration

Options:
  -h, --help          Display help for command

Commands:
  config              Print the auto mode config in use as JSON: your settings
                      where set, defaults otherwise
  critique [options]  Get AI feedback on your custom auto mode rules
  defaults [options]  Print the default auto mode environment, allow, soft_deny,
                      and hard_deny rules as JSON
  help [command]      display help for command
  reset [options]     Reset auto mode to its defaults by removing the autoMode
                      section from your user settings file
[exit=0]

===== claude doctor --help =====
Usage: claude doctor [options]

Check the health of your Claude Code installation. Reads settings files in the
current directory without a trust prompt.

Options:
  -h, --help  Display help for command
[exit=0]

===== claude gateway --help =====
Usage: claude gateway [options]

Run the enterprise auth/telemetry gateway

Options:
  --check <checks...>  Run these checks (comma or space-separated) and exit
                       without starting. Available: config
  --config <path>      Path to gateway YAML config
  -h, --help           Display help for command
[exit=0]

===== claude import --help =====
Usage: claude import [options] [source]

Import config from another AI coding agent into Claude Code

Arguments:
  source      Which agent to import from (codex, gemini, cursor)

Options:
  --dry-run   Show what would be imported without writing anything
  -h, --help  Display help for command
  --yes       Skip the interactive picker. In non-interactive mode, pass
              --yes=<digest> from the `/import` preview.
[exit=0]

===== claude install --help =====
Usage: claude install [options] [target]

Install the Claude Code native build. Use [target] to pick a version (stable,
latest, or a version number)

Options:
  --force     Install even if already installed
  -h, --help  Display help for command
[exit=0]

===== claude logs --help =====
Usage: claude logs <id|name>

  Print the background session's recent terminal output. Part of the session name works in place of the id. Put a name with spaces in quotes.
[exit=0]

===== claude mcp --help =====
Usage: claude mcp [options] [command]

Configure and manage MCP servers

Options:
  -h, --help                            Display help for command

Commands:
  add [options] <name> <commandOrUrl> [args...]
      Add an MCP server
  add-from-claude-desktop [options]     Import MCP servers from Claude Desktop
                                        (Mac and WSL only)
  add-json [options] <name> <json>      Add an MCP server (stdio, SSE, HTTP, or
                                        WebSocket) with a JSON string, or - to
                                        read it from stdin
  get <name>                            Get details about an MCP server.
                                        Unapproved .mcp.json servers are shown
                                        as ⏸ Pending approval and not connected
                                        to; approved servers are health-checked
                                        unless disabled for this project. In a
                                        folder you have not trusted, user,
                                        plugin, and managed stdio servers are
                                        not started and show Not checked.
  help [command]                        display help for command
  list                                  List configured MCP servers. Unapproved
                                        .mcp.json servers are shown as ⏸ Pending
                                        approval and not connected to; approved
                                        servers are health-checked unless
                                        disabled for this project. In a folder
                                        you have not trusted, user, plugin, and
                                        managed stdio servers are not started
                                        and show Not checked.
  login [options] <name>                Authenticate with an MCP server (HTTP,
                                        SSE, or claude.ai connector)
  logout <name>                         Clear stored OAuth credentials for an
                                        MCP server
  remove [options] <name>               Remove an MCP server
  reset-project-choices                 Reset all approved and rejected
                                        project-scoped (.mcp.json) servers
                                        within this project
  serve [options]                       Start the Claude Code MCP server
[exit=0]

===== claude plugin --help =====
Usage: claude plugin|plugins [options] [command]

Manage Claude Code plugins

Options:
  -h, --help                            Display help for command

Commands:
  configure [options] <plugin>          Show a plugin's options and which are
                                        unset, or save values from stdin with
                                        --values-stdin
  details [options] <name>              Show a plugin's component inventory and
                                        projected token cost
  disable [options] [plugin]            Disable an enabled plugin
  enable [options] <plugin>             Enable a disabled plugin
  eval [options] [target]               Run eval cases (<eval dir>/**/case.yaml
                                        or prompt.md + graders/*.md; the eval
                                        dir is evals/ unless --eval-dir or the
                                        manifest says otherwise) against a
                                        plugin and report scored results. Target
                                        is a path, a plugin name, or a
                                        `plugin@marketplace` id — installed and
                                        skills-dir plugins both resolve (and add
                                        a no-plugin baseline arm). It loads the
                                        plugin and runs its eval suite (prompts,
                                        graders; scaffold scripts and real MCP
                                        servers only when you opt in) on your
                                        machine, as you: only evaluate plugins
                                        you trust — the run's sandboxing limits
                                        what a malicious plugin can reach but is
                                        not a guarantee, and a bundled suite
                                        passing is not a security vetting. The
                                        first run in an untrusted plugin
                                        directory asks you to confirm
                                        (--trust-plugin answers for CI)
  help [command]                        display help for command
  init|new [options] <name>             Scaffold a new plugin at
                                        ~/.claude/skills/<name>/ (auto-loads
                                        next session as <name>@skills-dir)
  install|i [options] <plugin>          Install a plugin from available
                                        marketplaces (use plugin@marketplace for
                                        specific marketplace)
  list [options]                        List installed plugins
  marketplace                           Manage Claude Code marketplaces
  prune|autoremove [options]            Remove auto-installed dependencies that
                                        are no longer needed
  restore-set-aside [options] <plugin>  Give a plugin id back the options and
                                        secrets set aside when a marketplace
                                        your organization declares replaced
                                        another source
  tag [options] [path]                  Create a {name}--v{version} git tag for
                                        a plugin release, validating that
                                        plugin.json and any enclosing
                                        marketplace entry agree
  test [dir]                            Run a mod's tests
  uninstall|remove [options] <plugin>   Uninstall an installed plugin
  update [options] <plugin>             Update a plugin to the latest version
                                        (restart required to apply)
  validate [options] <path>             Validate a plugin or marketplace
                                        manifest, or the skills, agents, and
                                        commands in a directory
[exit=0]

===== claude purge --help =====
Usage: claude purge [options] [path]

Delete a project's Claude Code data (transcripts, tasks, file history, and its
entry in ~/.claude.json) from this computer only

Options:
  --all              Delete data for every project (can't be used with [path])
  --dry-run          List what would be deleted without deleting anything
  -h, --help         Display help for command
  -i, --interactive  Ask before deleting each item
  -y, --yes          Skip confirmation prompt
[exit=0]

===== claude respawn --help =====
Usage: claude respawn <id>|--all

  Restart a background session (or all of them) so it picks up the current Claude binary.
[exit=0]

===== claude rm --help =====
Usage: claude rm <id> [--discard-unpushed <commit>@<worktree-id>] [--force-remove-worktree <worktree-id>]

  If it's safe, remove a background session from the list and delete its worktree. Its conversation is kept: `claude --resume` lists it. Unlike `stop`, works on already-exited sessions.
  --discard-unpushed <commit>@<worktree-id>  also discard the worktree's unpushed commits (and any uncommitted changes) while it is still the same worktree at that commit — pass the value a previous 'claude rm <id>' reported
  --force-remove-worktree <worktree-id>      delete the worktree directory even though the WorktreeRemove hook or git couldn't remove it (its repository must list it as a worktree, or have dropped it in a removal that couldn't delete it; no uncommitted changes to tracked files, submodules included; the branch is kept) — pass the value a previous 'claude rm <id>' reported
[exit=0]

===== claude setup-token --help =====
Usage: claude setup-token [options]

Set up a long-lived authentication token (requires Claude subscription)

Options:
  -h, --help  Display help for command
[exit=0]

===== claude stop --help =====
Usage: claude stop <id>

  Stop a background session. Its conversation is kept; resume it later with `claude attach <id>`.
[exit=0]

===== claude ultrareview --help =====
Usage: claude ultrareview [target] [options]

Run a cloud-hosted multi-agent code review of the current branch (or a PR number
/ base branch) and print the findings

Options:
  -h, --help           Display help for command
  --json               Print the raw bugs.json payload instead of formatted
                       findings
  --no-post            Don't post the findings to the PR (the default)
  --post               Post the finished review's findings to the PR as you (PR
                       targets only; one plain comment, not a review)
  --timeout <minutes>  Maximum minutes to wait for the review to finish
                       (default: 45)
  --trust-workspace    Trust the current folder for this run only, without
                       asking (for scripts and CI). Takes no value: put a PR
                       number or base branch before it. Use it only on folders
                       you trust: the folder's git configuration and Claude Code
                       project settings can run programs
[exit=0]

===== claude update --help =====
Usage: claude update|upgrade [options]

Check for updates and install if available; package-manager installs update
through the package manager

Options:
  -h, --help  Display help for command
[exit=0]

===== claude config --help =====
(prints the top-level `claude --help` text shown in 1.1, exit 0: "config" is taken as the prompt argument)
```

Nested subcommands (`claude mcp *`, `claude auth *`, `claude auto-mode *`, `claude plugin *`):

```text
===== claude mcp add --help =====
Usage: claude mcp add [options] <name> <commandOrUrl> [args...]

Add an MCP server to Claude Code.

Examples:
  # Add HTTP server:
  claude mcp add --transport http sentry https://mcp.sentry.dev/mcp

  # Add HTTP server with headers:
  claude mcp add --transport http corridor https://app.corridor.dev/api/mcp --header "Authorization: Bearer ..."

  # Add stdio server with environment variables:
  claude mcp add my-server -e API_KEY=xxx -- node ./my-server.js

  # Add stdio server with subprocess flags:
  claude mcp add my-server -- my-command --some-flag arg1

  # Add HTTP server as a claude.ai connector:
  claude mcp add --web notion https://mcp.notion.com/mcp

Options:
  --callback-port <port>       Fixed port for OAuth callback (for servers
                               requiring pre-registered redirect URIs)
  --client-id <clientId>       OAuth client ID for HTTP/SSE servers
  --client-secret              Prompt for OAuth client secret (or set
                               MCP_CLIENT_SECRET env var)
  -e, --env <env...>           Set environment variables (e.g. -e KEY=value)
  -H, --header <header...>     Set headers for HTTP/SSE servers, repeat for more
                               (e.g. -H "X-Api-Key: abc123")
  -h, --help                   Display help for command
  -s, --scope <scope>          Configuration scope (local, user, or project)
                               (default: "local")
  -t, --transport <transport>  Transport type (stdio, sse, http). Defaults to
                               stdio.
  --web                        Add the server to claude.ai as a connector, not
                               to your Claude Code config (needs a claude.ai
                               sign-in on a paid plan)
[exit=0]

===== claude mcp add-from-claude-desktop --help =====
Usage: claude mcp add-from-claude-desktop [options]

Import MCP servers from Claude Desktop (Mac and WSL only)

Options:
  -h, --help           Display help for command
  -s, --scope <scope>  Configuration scope (local, user, or project) (default:
                       "local")
[exit=0]

===== claude mcp add-json --help =====
Usage: claude mcp add-json [options] <name> <json>

Add an MCP server (stdio, SSE, HTTP, or WebSocket) with a JSON string, or - to
read it from stdin

Options:
  --client-secret      Prompt for OAuth client secret (or set MCP_CLIENT_SECRET
                       env var)
  -h, --help           Display help for command
  -s, --scope <scope>  Configuration scope (local, user, or project) (default:
                       "local")
[exit=0]

===== claude mcp get --help =====
Usage: claude mcp get [options] <name>

Get details about an MCP server. Unapproved .mcp.json servers are shown as ⏸
Pending approval and not connected to; approved servers are health-checked
unless disabled for this project. In a folder you have not trusted, user,
plugin, and managed stdio servers are not started and show Not checked.

Options:
  -h, --help  Display help for command
[exit=0]

===== claude mcp list --help =====
Usage: claude mcp list [options]

List configured MCP servers. Unapproved .mcp.json servers are shown as ⏸ Pending
approval and not connected to; approved servers are health-checked unless
disabled for this project. In a folder you have not trusted, user, plugin, and
managed stdio servers are not started and show Not checked.

Options:
  -h, --help  Display help for command
[exit=0]

===== claude mcp login --help =====
Usage: claude mcp login [options] <name>

Authenticate with an MCP server (HTTP, SSE, or claude.ai connector)

Options:
  -h, --help    Display help for command
  --no-browser  Print the authorization URL instead of opening a browser (for
                SSH or no-browser sessions — paste the redirect URL back when
                prompted)
[exit=0]

===== claude mcp logout --help =====
Usage: claude mcp logout [options] <name>

Clear stored OAuth credentials for an MCP server

Options:
  -h, --help  Display help for command
[exit=0]

===== claude mcp remove --help =====
Usage: claude mcp remove [options] <name>

Remove an MCP server

Options:
  -h, --help           Display help for command
  -s, --scope <scope>  Configuration scope (local, user, or project); if not
                       set, removes it from whichever scope has it
[exit=0]

===== claude mcp reset-project-choices --help =====
Usage: claude mcp reset-project-choices [options]

Reset all approved and rejected project-scoped (.mcp.json) servers within this
project

Options:
  -h, --help  Display help for command
[exit=0]

===== claude mcp serve --help =====
Usage: claude mcp serve [options]

Start the Claude Code MCP server

Options:
  -d, --debug  Enable debug mode
  -h, --help   Display help for command
  --verbose    Override the verbose setting
[exit=0]

===== claude auth login --help =====
Usage: claude auth login [options]

Sign in to your Anthropic account

Options:
  --claudeai       Use Claude subscription (default)
  --console        Use Anthropic Console (API usage billing) instead of Claude
                   subscription
  --email <email>  Fill in the email address on the login page
  -h, --help       Display help for command
  --sso            Log in with SSO
[exit=0]

===== claude auth logout --help =====
Usage: claude auth logout [options]

Log out from your Anthropic account

Options:
  -h, --help  Display help for command
[exit=0]

===== claude auth status --help =====
Usage: claude auth status [options]

Show authentication status

Options:
  -h, --help  Display help for command
  --json      Output as JSON (default)
  --text      Output as plain text
[exit=0]

===== claude auto-mode config --help =====
Usage: claude auto-mode config [options]

Print the auto mode config in use as JSON: your settings where set, defaults
otherwise

Options:
  -h, --help  Display help for command
[exit=0]

===== claude auto-mode critique --help =====
Usage: claude auto-mode critique [options]

Get AI feedback on your custom auto mode rules

Options:
  -h, --help       Display help for command
  --model <model>  Model to use
[exit=0]

===== claude auto-mode defaults --help =====
Usage: claude auto-mode defaults [options]

Print the default auto mode environment, allow, soft_deny, and hard_deny rules
as JSON

Options:
  -h, --help        Display help for command
  --label <prefix>  Show only rules whose label starts with this prefix
                    (case-insensitive)
[exit=0]

===== claude auto-mode reset --help =====
Usage: claude auto-mode reset [options]

Reset auto mode to its defaults by removing the autoMode section from your user
settings file

Options:
  -h, --help  Display help for command
  -y, --yes   Skip the confirmation prompt
[exit=0]

===== claude plugin configure --help =====
Usage: claude plugin configure [options] <plugin>

Show a plugin's options and which are unset, or save values from stdin with
--values-stdin

Options:
  -h, --help      Display help for command
  --json          Output as JSON
  --values-stdin  Read option values from stdin as a JSON object of single-line
                  strings; options left out keep their values
[exit=0]

===== claude plugin details --help =====
Usage: claude plugin details [options] <name>

Show a plugin's component inventory and projected token cost

Options:
  -h, --help  Display help for command
[exit=0]

===== claude plugin disable --help =====
Usage: claude plugin disable [options] [plugin]

Disable an enabled plugin

Options:
  -a, --all            Disable all enabled plugins
  -h, --help           Display help for command
  --json               Print one machine-readable result line on stdout instead
                       of the human message (same exit codes)
  -s, --scope <scope>  Installation scope: user, project, local (default:
                       auto-detect)
[exit=0]

===== claude plugin enable --help =====
Usage: claude plugin enable [options] <plugin>

Enable a disabled plugin

Options:
  -h, --help           Display help for command
  --json               Print one machine-readable result line on stdout instead
                       of the human message (same exit codes)
  -s, --scope <scope>  Installation scope: user, project, local (default:
                       auto-detect)
[exit=0]

===== claude plugin eval --help =====
Usage: claude plugin eval [options] [command] [target]

Run eval cases (<eval dir>/**/case.yaml or prompt.md + graders/*.md; the eval
dir is evals/ unless --eval-dir or the manifest says otherwise) against a plugin
and report scored results. Target is a path, a plugin name, or a
`plugin@marketplace` id — installed and skills-dir plugins both resolve (and add
a no-plugin baseline arm). It loads the plugin and runs its eval suite (prompts,
graders; scaffold scripts and real MCP servers only when you opt in) on your
machine, as you: only evaluate plugins you trust — the run's sandboxing limits
what a malicious plugin can reach but is not a guarantee, and a bundled suite
passing is not a security vetting. The first run in an untrusted plugin
directory asks you to confirm (--trust-plugin answers for CI)

Options:
  --ablation <mode>            Run a no-plugin baseline arm and report the score
                               delta (none | with-without; default: with-without
                               whenever a plugin resolves — by name, or from the
                               target path — and none when nothing does; under
                               with-without, graders marked with-only, incl.
                               `tool_used: Skill`, are a plugin-fired indicator
                               rather than part of the score)
  --allow-real-servers         With --mocks record: also start the plugin's REAL
                               MCP server processes for servers that have no
                               mock (they run as you, outside the OS sandbox
                               that confines shell tools; use only on plugins
                               you trust)
  --allow-tools <tools...>     Operator grant for gated tools (Bash, Write,
                               Edit, WebFetch, mcp__*). Supports Tool(pattern:*)
                               syntax
  --case <glob>                Filter cases by name glob
  -j, --concurrency <n>        Run up to <n> agent runs at once (1-8; default
                               1). Each run is a full claude child on your own
                               credential, so they share one rate limit; results
                               and the report keep case order
  --disallow-tools <tools...>  Built-in tools to keep from Claude in every case,
                               even if granted (e.g. Agent TaskStop)
  --eval-dir <dir>             Directory name (below the plugin) that holds the
                               eval cases; results go to <plugin>/<dir>/results/
                               — for an installed-plugin target,
                               ./<dir>/results/ with this flag, else
                               ./evals/results/ (default dir: the manifest's
                               experimental.evals value, else evals/)
  -h, --help                   Display help for command
  --json [path]                Print the full run result (prompts, graders,
                               per-run scores) as JSON to stdout, or write it to
                               this .json file
  --judge-model <model>        Override LLM-grader model (default: haiku)
  --keep-temp                  Keep scaffold directories for debugging
  --max-cost-usd <usd>         Optional hard cost ceiling; abort and report
                               partial results if hit (exit 2). The ceiling is
                               checked before each run launches, so overrun is
                               bounded to the runs in flight (one, or up to
                               --concurrency) — when a run breaches, paid
                               graders (llm/baseline) are skipped while free
                               graders still score it. Runs are already bounded
                               by max_turns and timeout_seconds — only set this
                               when you need a strict budget
  --mocks <mode>               Mock stand-ins for MCP servers, from <eval
                               dir>/mocks/ (record | off; default: record).
                               record: a plugin server with no mock is NOT
                               started (see --allow-real-servers); off: no
                               stand-ins, every real server starts (as you,
                               outside the OS sandbox), its tools gated by
                               --allow-tools
  --model <model>              Override model for all cases
  --no-publish                 Keep the HTML report local only; skip publishing
                               it to claude.ai
  --no-scaffold                Explicitly skip scaffold_script
  --output-dir <dir>           Directory for aggregate-result.json (default:
                               ./<eval dir>/results/<timestamp>/)
  --publish-report             Also require publishing the report to claude.ai
                               (already the default when your account supports
                               it); explains why if unavailable
  --report <path>              Write the self-contained HTML report (scores,
                               prompts, grader verdicts) to <path> instead of
                               the results dir
  --runs <n>                   Override per-case runs (default: case.runs ?? 3)
  --scaffold                   Run each case's scaffold_script (runs
                               author-supplied bash as you; off by default —
                               only use on case files you authored)
  --tag <tag...>               Filter cases by tag (repeatable)
  --threshold <0..1>           Exit 1 if any case score is below this threshold
                               (default: 1.0)
  --trust-plugin               Assert that you trust this plugin's code and eval
                               suite, and skip the first-run trust prompt (for
                               CI; like --dangerously-skip-permissions, only
                               pass it for plugins you would run yourself). Does
                               not imply --scaffold, --allow-tools or --mocks
                               off
  --verbose                    Log per-message trace events to the debug log
                               (use --debug-file to read them)

Commands:
  init [options] [name]        Author an eval suite under the eval dir (evals/
                               unless --eval-dir or the manifest says otherwise)
                               via an interview that sources inputs and designs
                               graders. Use --bare <name> for a blank
                               single-case template.
[exit=0]

===== claude plugin init --help =====
Usage: claude plugin init|new [options] <name>

Scaffold a new plugin at ~/.claude/skills/<name>/ (auto-loads next session as
<name>@skills-dir)

Options:
  --author <name>         Author name (default: git config user.name)
  --author-email <email>  Author email (default: git config user.email)
  --description <text>    Manifest description
  -f, --force             Overwrite an existing .claude-plugin/ at the target
  -h, --help              Display help for command
  --with <components...>  Also scaffold: skills, agents, hooks, mcp, lsp,
                          output-style, channel
[exit=0]

===== claude plugin install --help =====
Usage: claude plugin install|i [options] <plugin>

Install a plugin from available marketplaces (use plugin@marketplace for
specific marketplace)

Options:
  --accept-command <sha256>  Accept the marketplace-declared command (a
                             command-source install, or the headersHelper that
                             fetches the archive) whose sha256 a previous --json
                             run reported as shownCommand.sha256; counts as -y
                             for exactly that command, for that plugin and
                             marketplace catalog, and nothing else. If either
                             changed (a refresh that moved the catalog counts),
                             the run refuses and reports the command again, to
                             be shown to a person again
  --config <key=value>       Set a userConfig option declared in the plugin's
                             manifest, or a bundled .mcpb server's own
                             user_config field as <server>.<key>=<value> (a bare
                             key works when only one bundled server declares
                             it). Repeatable. Values are validated against the
                             schema and stored via the same path as the
                             interactive /plugin configure flow.
  -h, --help                 Display help for command
  --json                     Print one machine-readable result line on stdout
                             instead of the human message (same exit codes; a
                             marketplace-declared command is still shown and
                             must be confirmed — pass -y when not interactive)
  --marketplace <source>     Install <plugin> (its bare name) from the
                             marketplace at this source: owner/repo, a git or
                             https URL, or a path. A marketplace not added yet
                             is added first, in user settings, under the same
                             checks as 'plugin marketplace add'
  -s, --scope <scope>        Installation scope: user, project, or local
                             (default: "user")
  -y, --yes                  Accept the displayed marketplace-declared command
                             without the confirmation prompt — a plugin
                             installed by running a command, or one whose
                             archive is fetched through a headersHelper command
                             (required when stdin or stdout is not a TTY)
[exit=0]

===== claude plugin list --help =====
Usage: claude plugin list [options]

List installed plugins

Options:
  --available           Include available plugins from marketplaces (requires
                        --json)
  --data-size [plugin]  Measure each installed plugin's saved data directory, or
                        only the named plugin's (requires --json)
  -h, --help            Display help for command
  --json                Output as JSON
[exit=0]

===== claude plugin marketplace --help =====
Usage: claude plugin marketplace [options] [command]

Manage Claude Code marketplaces

Options:
  -h, --help                  Display help for command

Commands:
  add [options] <source>      Add a marketplace from a URL, path, or GitHub repo
  help [command]              display help for command
  list [options]              List all configured marketplaces
  remove|rm [options] <name>  Remove a configured marketplace
  update [options] [name]     Update marketplace(s) from their source - updates
                              all if no name specified
[exit=0]

===== claude plugin prune --help =====
Usage: claude plugin prune|autoremove [options]

Remove auto-installed dependencies that are no longer needed

Options:
  --dry-run            List what would be removed without removing
  -h, --help           Display help for command
  -s, --scope <scope>  Prune at scope: user, project, or local (default: "user")
  -y, --yes            Skip the confirmation prompt (required when input or
                       output is piped or redirected)
[exit=0]

===== claude plugin restore-set-aside --help =====
Usage: claude plugin restore-set-aside [options] <plugin>

Give a plugin id back the options and secrets set aside when a marketplace your
organization declares replaced another source

Options:
  --discard   Delete what is set aside instead of restoring it
  -h, --help  Display help for command
[exit=0]

===== claude plugin tag --help =====
Usage: claude plugin tag [options] [path]

Create a {name}--v{version} git tag for a plugin release, validating that
plugin.json and any enclosing marketplace entry agree

Options:
  --dry-run            Print what would be tagged without creating it
  -f, --force          Skip the dirty-working-tree and tag-already-exists checks
  -h, --help           Display help for command
  -m, --message <msg>  Tag annotation message (use %s for the version)
  --push               Push the tag to --remote after creating it
  --remote <name>      Remote to push to with --push (default: "origin")
[exit=0]

===== claude plugin test --help =====
Usage: claude plugin test [dir]

Run a mod's tests

Arguments:
  dir         The mod's folder (default: the current folder)

Options:
  -h, --help  Display help for command

Runs every *.test.ts and *.test.tsx under dir, each file in a child of this
binary, in an environment like the one the mod's hooks run in. A test file
imports its kit from 'claude-code/testing'. Exits 1 when a test fails.

To test a folder whose name starts with a dash, put -- first, or ./ in front
of it.
[exit=0]

===== claude plugin uninstall --help =====
Usage: claude plugin uninstall|remove [options] <plugin>

Uninstall an installed plugin

Options:
  -h, --help           Display help for command
  --json               Print one machine-readable result line on stdout instead
                       of the human message (same exit codes; not with --prune)
  --keep-data          Preserve the plugin's persistent data directory
                       (~/.claude/plugins/data/{id}/)
  --prune              Also remove auto-installed dependencies that are no
                       longer needed (requires -y in non-interactive contexts)
  -s, --scope <scope>  Uninstall from scope: user, project, or local (default:
                       "user")
  -y, --yes            Skip the --prune confirmation prompt (required when input
                       or output is piped or redirected)
[exit=0]

===== claude plugin update --help =====
Usage: claude plugin update [options] <plugin>

Update a plugin to the latest version (restart required to apply)

Options:
  --accept-command <sha256>  Accept the marketplace-declared command (a
                             command-source install, or the headersHelper that
                             fetches the archive) whose sha256 a previous --json
                             run reported as shownCommand.sha256; counts as -y
                             for exactly that command, for that plugin and
                             marketplace catalog, and nothing else. If either
                             changed (a refresh that moved the catalog counts),
                             the run refuses and reports the command again, to
                             be shown to a person again
  -h, --help                 Display help for command
  --json                     Print one machine-readable result line on stdout
                             instead of the human message (same exit codes; a
                             marketplace-declared command is still shown and
                             must be confirmed — pass -y when not interactive)
  -s, --scope <scope>        Installation scope: user, project, local, managed
                             (default: auto-detect)
  -y, --yes                  Accept the displayed marketplace-declared command
                             without the confirmation prompt — a changed install
                             command, or the headersHelper command that fetches
                             its archive (required when stdin or stdout is not a
                             TTY)
[exit=0]

===== claude plugin validate --help =====
Usage: claude plugin validate [options] <path>

Validate a plugin or marketplace manifest, or the skills, agents, and commands
in a directory

Options:
  -h, --help        Display help for command
  --json            Output the validation report as JSON (same exit codes)
  --profile <name>  Also exit 1 when the plugin directory (the catalog that
                    plugins are submitted to) would refuse a submission of the
                    plugin on a check this command runs, such as a missing
                    README, or when such a check could not be made: plugin.json
                    lists more than 16 files for MCP servers or for hooks (16 of
                    each are checked), or an MCP or hooks file is one these
                    checks cannot use, such as one that is not valid JSON. With
                    --strict, also fail on its warnings. The directory runs more
                    checks. (choices: "directory")
  --strict          Treat warnings as errors (exit 1). Use in CI to fail on
                    unrecognized fields, missing metadata, and other issues that
                    the runtime tolerates.
[exit=0]
```

`claude plugin marketplace *`:

```text
===== claude plugin marketplace add --help =====
Usage: claude plugin marketplace add [options] <source>

Add a marketplace from a URL, path, or GitHub repo

Options:
  --claudeai           Add the marketplace of this name that claude.ai hosts for
                       you, by its listed name or its local name (see: claude
                       plugin marketplace list)
  -h, --help           Display help for command
  --json               Print one machine-readable result line as the last line
                       on stdout (same exit codes)
  --scope <scope>      Where to declare the marketplace: user (default),
                       project, or local
  --sparse <paths...>  Limit checkout to specific directories via git
                       sparse-checkout (for monorepos). Example: --sparse
                       .claude-plugin plugins
[exit=0]

===== claude plugin marketplace list --help =====
Usage: claude plugin marketplace list [options]

List all configured marketplaces

Options:
  -h, --help  Display help for command
  --json      Output as JSON
[exit=0]

===== claude plugin marketplace remove --help =====
Usage: claude plugin marketplace remove|rm [options] <name>

Remove a configured marketplace

Options:
  -h, --help       Display help for command
  --json           Print one machine-readable result line as the last line on
                   stdout (same exit codes)
  --scope <scope>  Remove the marketplace declaration from a specific settings
                   scope: user, project, or local. Omit to remove it from every
                   scope.
[exit=0]

===== claude plugin marketplace update --help =====
Usage: claude plugin marketplace update [options] [name]

Update marketplace(s) from their source - updates all if no name specified

Options:
  -h, --help  Display help for command
  --json      With a marketplace name: print one machine-readable result line as
              the last line on stdout (same exit codes)
[exit=0]
```

### 1.3 `claude config` is gone [live + bundle]

`config` is not a registered command. Commander therefore reads the word as the `[prompt]` argument.

| Invocation (stdin `/dev/null`, stdout not a TTY, folder not trusted) | stdout | stderr | exit |
|---|---|---|---|
| `claude config` | empty | message A | **0** |
| `claude config list` | empty | message A | **0** |
| `claude config get x` | empty | message A | **0** |
| `claude config set theme dark` | empty | message A | **0** |
| `claude config --help` | the top-level `claude --help` text | empty | 0 |
| `claude bogus-cmd` (same conditions, no API key in the environment, for contrast) | `Not logged in · Please run /login` | empty | 1 |

Message A, verbatim (two lines on stderr):

```text
"config" isn't a Claude Code command, so this would have started a session. Claude Code stopped because output isn't going to a terminal and this folder isn't trusted, so no prompt could ask you to trust it. Nothing from this folder ran.
To see or change settings, run claude at a terminal and type /config, or open your settings files. To start a session, run this at a terminal. If you trust this folder, add -p and a prompt instead: -p runs the folder's hooks and settings.
```

[bundle] The words handled this way and the replacement advice each gets:

| Word | Advice text |
|---|---|
| `help` | `For help, run claude --help` |
| `version` | `For the version, run claude --version` |
| `login` | `To log in, run claude auth login` |
| `logout` | `To log out, run claude auth logout` |
| `status` | `To see whether you are logged in, run claude auth status` |
| `config` | `To see or change settings, run claude at a terminal and type /config, or open your settings files` |
| `migrate-installer` | `To move to the native installer, run claude install` |
| `code` (as in `claude code mcp list`) | `To run a command, put it right after claude, without "code", as in claude mcp list` |

Exit code is 0 for `config` and `migrate-installer`, 1 for the other words (`exitCode = b.has(word) ? 0 : 1` with `b = {"config","migrate-installer"}`). The message is only printed when output is not a terminal and the folder is not trusted; at a terminal the word is simply sent as the first prompt [unverified at a terminal].

### 1.4 Other CLI error shapes [live]

| Invocation | stderr (verbatim) | exit |
|---|---|---|
| `claude --bogus` / `claude -p --bogus hi` | `error: unknown option '--bogus'` | 1 |
| `claude mcp bogus` | `error: unknown command 'bogus'` then `(Did you mean logout?)` | 1 |

Unknown options and bad choice values are commander errors (lower-case `error:` prefix). Claude Code's own validation errors use `Error:` with a capital E.

### 1.5 Hidden options [bundle]

Options declared with `.hideHelp()`. They are accepted by the parser and absent from `--help`. Descriptions are verbatim (cut at 400 characters). Some belong to subcommands (`--json`, `--locked-off`, `--replace`, `--xaa`, `--interview`), the bundle does not make the owning command obvious for each.

```text
--advisor <model>
    Turn on the advisor tool with this model (alias or full ID)
--agent-color <color>
    Teammate UI color
--agent-id <id>
    Teammate agent ID
--agent-name <name>
    Teammate display name
--agent-type <type>
    Custom agent type for this teammate
--allow-other-models
    With --client-data-url: start on a model the document has no entry for, applying none of its per-model client data, instead of exiting. CLAUDE_CODE_ALLOW_OTHER_MODELS=1 does the same
--append-subagent-system-prompt <prompt>
    Append a system prompt to every Task-tool subagent's system prompt, propagated to nested subagents (only works with --print). Implies CLAUDE_CODE_ENABLE_APPEND_SUBAGENT_PROMPT=1.
    [argParser]
--append-subagent-system-prompt-file <file>
    Read a system prompt from a file and append it to every Task-tool subagent's system prompt (only works with --print)
    [argParser]
--append-system-prompt-file <file>
    Read system prompt from a file and append to the default system prompt
    [argParser]
--attach-serve <session_id>
    Attach a serve-only helper to a bound cloud session (started by the desktop app; not for interactive use).
--await-claim
    Start as a pre-warmed spare for an SDK host: boot with host-level options in a neutral directory, skip session-scoped start-up work, and wait for a claim_session control request that binds the process to its session (SDK-internal; requires --print with stream-json input and output)
--await-initialize
    Read the initialize control request from stdin during startup so its launch-scoped fields (plugins, mcpServers) apply like their command-line flags. Pass it only from the process that writes that request as the first stdin line, at spawn or as soon as it can (only works with --input-format=stream-json)
--channels <servers...>
    MCP servers whose channel notifications (inbound push) should register this session. Space-separated server names.
--client-data-url <url>
    URL for a signed configuration document. Claude Code exits if it cannot load it, or if it has no entry for the selected model and --allow-other-models is not set. Setting CLAUDE_CODE_CLIENT_DATA_URL instead keeps the URL out of the process list
--correlation-id <id>
    Opaque id echoed back to the environment orchestrator on the work order (requires --environment).
--cowork
    Use cowork_plugins directory
--dangerously-load-development-channels <servers...>
    Load channel servers not on the approved allowlist. For local channel development only. Shows a confirmation dialog at startup.
--deep-link-cwd-b64 <b64>
    Base64url-encoded working directory (deep-link shell-safe launch paths)
    [argParser]
--deep-link-last-fetch <ms>
    FETCH_HEAD mtime in epoch ms, precomputed by the deep link trampoline
    [argParser]
--deep-link-origin
    Signal that this session was launched from a deep link
--deep-link-repo <slug>
    Repo slug the deep link ?repo= parameter resolved to the current cwd
--enable-auth-status
    Enable auth status messages in SDK mode
    [default(!1)]
--enable-auto-mode
    (deprecated) Opt in to auto mode
--forward-home-settings <true|false>
    Whether this launch sends this machine's settings (CLAUDE.md, rules, output styles, preferences, portable permission rules) into the cloud session it creates or attaches to: false = not this launch; true = yes for this launch, standing in for the machine's stored choice (not saved). Requires --cloud or --environment.
    [choices(["true","false","1","0"])]
--gateway-json
    For a program that shows the Cloud gateway sign-in to a person: writes its questions as JSON lines and reads the answers from stdin
--hold-repository-while-parked
    Sent by a host on a spare that names a --project-config-root. This build keeps that checkout's own MCP servers, the plugins made from its .claude/skills folders or enabled from a marketplace its settings declare, its main agent's servers, every stdio server, the settings hook handlers for session and tool events, and the credential helpers its settings name waiting until the claim. An older build
--host-auth-is-org-sign-in
    The ANTHROPIC_AUTH_TOKEN this host manages is an Anthropic organization sign-in that it obtained itself (desktop hosts only)
--include-unsupported-models
    Offer models your account can use that this version of Claude Code does not know
--inherit-permission-mode <mode>
    Permission mode carried from a parent session, used only when nothing else configures one
    [argParser]
--init
    Run Setup hooks with init trigger, then continue
--init-only
    Run Setup and SessionStart:startup hooks, then exit
--initialize-fields <names>
    Read these fields of the initialize control request in place of their flags, by comma: settings for --settings, disallowedTools for --disallowedTools, additionalDirectories for --add-dir. Exit if one cannot be used (SDK use only; requires --await-initialize)
    [argParser]
--instruction-dirs <json>
    Load instruction files from these added directories, given as a JSON list of absolute paths. A path that is not also an added directory loads nothing (SDK use only)
    [argParser]
--interview
    Alias for --interactive
--json
    Write the result as one JSON line
--lead-verify-key <time.key>
    When the teammate was launched, then the public key that checks the team lead's messages
--locked-off
    Include built-in plugins your organization's settings turn off (requires --json)
--maintenance
    Run Setup hooks with maintenance trigger, then continue
--managed-settings <json>
    Policy-tier settings JSON from a spawning parent process (SDK use only)
--managed-settings-in-initialize
    Read the managed settings from the managedSettings field of the initialize control request instead of --managed-settings, and exit if they cannot be used (SDK use only; requires --await-initialize)
--max-thinking-tokens <tokens>
    [DEPRECATED. Use --thinking instead for newer models] Maximum number of thinking tokens (only works with --print)
    [argParser]
--max-turns <turns>
    Stop after this many turns (only works with --print)
    [argParser]
--metadata <key=value>
    Label the session for the script that starts its machine (repeatable; requires --environment with a self-hosted environment's ID).
    [argParser]
--on-branch <branch>
    Work directly on <branch> in the session (check out and push to it). On self-hosted environments this includes pushing to the default branch when it is not protected \u2014 use GitHub branch protection to restrict. Can't be used with --ref. Requires --cloud or --environment.
--organization-gateway
    Sign in to your organization's gateway through its identity provider
--parent-session-id <id>
    Parent session ID for analytics correlation
--permission-prompt-tool <tool>
    MCP tool to use for permission prompts (only works with --print)
    [argParser]
--plan-mode-instructions <instructions>
    Custom workflow body for plan mode. Replaces the default code-implementation phases in the plan-mode system reminder; the read-only enforcement preamble and ExitPlanMode protocol footer are always kept.
    [argParser]
--plan-mode-required
    Require plan mode before implementation
--plugin-dir-no-mcp <path>
    Like --plugin-dir but doesn't read this plugin's .mcp.json (caller owns its MCP connections)
    [argParser default([])]
--pool <pool_id>
    Deprecated alias for --environment
--prefill <text>
    Pre-fill the prompt input with text without submitting it
--prefill-b64 <b64>
    Base64url-encoded --prefill value (deep-link shell-safe launch paths)
    [argParser]
--project-config-root <dir>
    Read project settings, .mcp.json and the .claude config trees (commands, agents, skills, workflows, routines, output-styles; --routine is refused with this flag) from this directory rather than the working directory (for a session a host starts in a worktree of it)
--rc [name]
    Alias for --remote-control
    [argParser]
--ref <ref>
    Branch, tag, or SHA to check out in the session; defaults to your current branch. Requires --cloud or --environment.
--remote [description|session_id|url]
    Deprecated alias for --cloud
--replace
    If this plugin is already installed from another marketplace, switch to this copy: install it, carry your plugin settings over, and uninstall the other. Only between Anthropic Directory and Anthropic's official marketplaces
--reply-on-resume
    When resuming, immediately query if the loaded transcript ends in a user-role message (set by /background mid-turn so the fork continues the in-flight turn).
--resume-drops-turn <message id>
    With --resume-session-at in print mode: declare the prompt uuid of the turn the truncating resume intends to discard; the resume is refused if the discarded range contains anything not attributable to that turn (absorbed queued messages, task notifications, content from other turns). Ignored outside print mode, like --resume-session-at.
    [argParser]
--resume-session-at <message id>
    When resuming, only messages up to and including the chain entry with <message.id> \u2014 any chain-entry UUID, typically the kept turn's last entry (use with --resume in print mode)
    [argParser]
--rewind-files <user-message-id>
    Restore files to how they were at this user message and exit (requires --resume)
--sdk-url <url>
    Use remote WebSocket endpoint for SDK I/O streaming (only with -p and stream-json format)
--session-began-as-copy <value>
    Sent by the server. 1 means that the session began as a copy of another, so --resume in print mode does not continue the last turn of the session it was copied from, and does not run a tool call that a hook deferred in it; any other value is ignored. Means the same as CLAUDE_CODE_SESSION_BEGAN_AS_COPY=1; either one is enough.
--session-mirror
    Emit transcript_mirror frames on stdout (SDK-internal; set by ProcessTransport when sessionStore is configured)
--system-prompt-file <file>
    Read system prompt from a file
    [argParser]
--team-name <name>
    Team name for teammate coordination
--thinking <mode>
    Thinking mode: enabled (equivalent to adaptive), disabled
    [choices(["enabled","adaptive","disabled"])]
--thinking-display <display>
    How thinking content appears in the response
    [choices(L_t)]
--watch-artifact <artifact>
    Watch a Claude artifact (id or URL) in this session and hear about new versions and comments
--workload <tag>
    Workload tag for billing-header attribution (cc_workload). Process-scoped; set by SDK daemon callers that spawn subprocesses for cron work. (only works with --print)
--xaa
    Enable XAA (SEP-990) for this server. Requires 'claude mcp xaa setup' first. Also requires --client-id and --client-secret (for the MCP server's AS).
```

Also present in argv-scanning code but not as commander options [bundle, behaviour unverified]: `--debug-to-stderr` and its short form `-d2e`, `--teammate-mode`, `--messaging-socket-path`, `--tree-ready-file`, `--agents-view-if-allowed`, `--hard-fail`, `--task-budget`, `--exec`, `-m`, `--handle-uri`, `--nested-model-access`, `--nested-model-call-budget`, `--routine`, `--ignore-persisted-trust`, `--trust-workspace`.

`--mcp-debug`, `--print-only` and `--dump-system-prompt` do not occur in the bundle.


## 2. Flag behaviour

All rows marked [live] were run as `claude <flags> -p hi </dev/null` unless stated. "Reaches the API" means the run got as far as the request (the gateway then rejected the default model `claude-opus-5-5`, which costs nothing).

### 2.1 Validation errors and exit codes [live]

| Flag and value | stderr (verbatim) | exit |
|---|---|---|
| `--setting-sources bogus` | `Error processing --setting-sources: Invalid setting source: bogus. Valid options are: user, project, local` | 1 |
| `--settings /nonexistent/x.json` | `Error: Settings file not found: /nonexistent/x.json` | 1 |
| `--settings '{bad'` | `Error: Settings file not found: <cwd>/{bad` (treated as a path: it does not end with `}`) | 1 |
| `--settings '{"model":}'` | `Error: Invalid JSON provided to --settings` | 1 |
| `--settings <file containing bad JSON>` | nothing; the file is silently ignored and the run continues | run continues |
| `--settings '{"model":"flag-model","cleanupPeriodDays":"x"}'` (valid JSON, schema error) | nothing; the whole flag settings object is silently ignored (`model` stays default) | run continues |
| `--permission-mode bogus` | `error: option '--permission-mode <mode>' argument 'bogus' is invalid. Allowed choices are acceptEdits, auto, bypassPermissions, manual, dontAsk, plan.` | 1 |
| `--output-format bogus` | `error: option '--output-format <format>' argument 'bogus' is invalid. Allowed choices are text, json, stream-json.` | 1 |
| `--input-format bogus` | `error: option '--input-format <format>' argument 'bogus' is invalid. Allowed choices are text, stream-json.` | 1 |
| `--session-id notuuid` | `Error: Invalid session ID. Must be a valid UUID.` | 1 |
| `--effort bogus` | `Warning: Unknown --effort value 'bogus' — ignoring it and using the default effort. Valid values: low, medium, high, xhigh, max.` (warning only; reaches the API) | run continues |
| `--max-budget-usd abc` | `error: option '--max-budget-usd <amount>' argument 'abc' is invalid. --max-budget-usd must be a number greater than 0` | 1 |
| `--max-turns abc` (hidden flag) | `error: option '--max-turns <turns>' argument 'abc' is invalid. must be a number` | 1 |
| `--tmux` without `--worktree` | `Error: --tmux requires --worktree` | 1 |
| `-p --input-format stream-json` (output format left as text) | `Error: --input-format=stream-json requires output-format=stream-json.` | 1 |
| `-p --output-format stream-json` without `--verbose` | `Error: When using --print, --output-format=stream-json requires --verbose` | 1 |
| `-p --include-partial-messages` (text output) | `Error: --include-partial-messages requires --print and --output-format=stream-json.` | 1 |
| `-p --resume not-a-session` | `Error: --resume requires a valid session ID or session title when used with --print. Usage: claude -p --resume <session-id\|title>. Provided value "not-a-session" is not a UUID and does not match any session title.` | 1 |
| `-p --resume 11111111-1111-4111-8111-111111111111` | `No conversation found with session ID: 11111111-1111-4111-8111-111111111111` | 1 |
| `-p -c` with no earlier conversation in the directory | none; a new session starts and reaches the API | run continues |
| `--fork-session` without `--resume`/`--continue` | none; ignored, reaches the API | run continues |
| `--system-prompt-snapshot maybe` | `error: option '--system-prompt-snapshot <on\|off>' argument 'maybe' is invalid. Allowed choices are on, off.` | 1 |
| `--permission-prompts x` | `error: option '--permission-prompts <target>' argument 'x' is invalid. Allowed choices are host, none.` | 1 |

### 2.2 Per-flag notes

| Flag | Behaviour | Evidence |
|---|---|---|
| `-p, --print` | Non-interactive. Skips the trust dialog. Invalid settings files are silently ignored. With an API error the process exits 1 and prints `API Error: 400 ...` on **stdout** (text format). | live |
| `--output-format text` | Default. Final text on stdout. | live |
| `--output-format json` | One JSON object. Keys seen on a successful run: `api_error_status, duration_api_ms, duration_ms, fast_mode_disabled_reason, fast_mode_state, first_content_frame_ms, is_error, modelUsage, num_turns, permission_denials, queued_turn_count, result, result_index, safety_stops, session_id, stop_reason, subagent_stats, subtype, terminal_reason, time_to_request_ms, total_cost_usd, ttft_ms, ttft_stream_ms, type, usage, uuid`. `type` is `"result"`, `subtype` `"success"`. | live |
| `--output-format stream-json` | Needs `--verbose` with `-p`. First come `system`/`hook_started` and `system`/`hook_response` lines (one pair per SessionStart hook), then `system`/`init`, then messages, then `result`. An API error still yields `subtype:"success"` with `is_error:true`, `terminal_reason:"api_error"`, `api_error_status:400`, and exit code 1. | live |
| `system`/`init` keys | `additional_directories, agents, analytics_disabled, apiKeySource, capabilities, claude_code_version, cwd, fast_mode_disabled_reason, fast_mode_state, mcp_servers, memory_paths, messaging_socket_path, model, original_cwd, output_style, per_turn_effort_active, permissionMode, plugins, product_feedback_disabled, sandbox_enabled, served_by_anthropic, session_id, skills, slash_commands, subtype, terminal_slash_commands, tools, type, ultrathink_available, ultrathink_typed_raises, uuid, view_mode, written_at`. With `ANTHROPIC_API_KEY` set, `apiKeySource` is `"ANTHROPIC_API_KEY"`. `permissionMode` reports `"default"` for manual mode. | live |
| `--input-format` | Choices `text`, `stream-json`; `stream-json` requires stream-json output. | live |
| `--include-partial-messages` | Requires `-p` and stream-json output. | live |
| `--verbose` | Help text: `Override the verbose setting`. Required for `-p` stream-json. | live (requirement), help |
| `--model <model>` | Highest precedence for the model (section 8). An unknown name is sent to the API unchanged; stderr gets `Claude Code doesn't recognize the model "gpt-6-luna", so it assumes a context window of 1m tokens. Update Claude Code, or see https://code.claude.com/docs/en/model-config#correct-the-window-for-a-gateway-or-custom-model-id to set the window.` and `[claude-code:unrecognized_model] {"model":"gpt-6-luna","query_source":"sdk"}`. | live |
| `--fallback-model <model>` | Comma-separated list, tried in order; setting `fallbackModel` is the settings equivalent and `CLI --fallback-model takes precedence`. | help + schema text; not exercised |
| `--settings <file-or-json>` | Value is JSON when, after trimming, it starts with `{` and ends with `}`; otherwise a path (resolved against cwd). Inline JSON is written to a temp file named `claude-settings-<hash>.json`. Loaded as source `flagSettings`. | live + bundle |
| `--setting-sources <sources>` | Comma-separated subset of `user`, `project`, `local`. Entries are trimmed. An empty string means none of the three. `flagSettings` and `policySettings` are always added. | live + bundle |
| `--permission-mode <mode>` | Choices as printed: `acceptEdits, auto, bypassPermissions, manual, dontAsk, plan`. The settings key `permissions.defaultMode` uses `default` where the flag says `manual` (`'manual' is accepted as an alias for 'default'`). | live + schema |
| `--add-dir <directories...>` | Variadic. | help only |
| `-c, --continue` | With `-p` and nothing to continue, silently starts a new session. | live |
| `-r, --resume [value]` | Session id or name; with `-p` a value is required and must resolve. | live |
| `--session-id <uuid>` | Must be a UUID. | live |
| `--fork-session` | Only meaningful with `--resume`/`--continue`; otherwise ignored. | live |
| `--allowedTools`, `--allowed-tools` / `--disallowedTools`, `--disallowed-tools` | Both spellings are registered for each. `Comma or space-separated list`. | help only |
| `--tools <tools...>` | `""` for none, `"default"`, or names. | help only |
| `--mcp-config <configs...>`, `--strict-mcp-config` | Files or JSON strings, space separated. | help only |
| `--system-prompt`, `--append-system-prompt` | Hidden file forms exist: `--system-prompt-file`, `--append-system-prompt-file`. | help + bundle |
| `--agents <json-or-file>` | JSON object, or with `--print` a file path. | help only |
| `-d, --debug [filter]`, `--debug-file <path>` | Optional category filter (`--debug=hooks,mcp`, `--debug='!hooks,!mcp'`). | help only |
| `--dangerously-skip-permissions`, `--allow-dangerously-skip-permissions` | See help text. | help only |
| `--max-turns <turns>` | Hidden. `Stop after this many turns (only works with --print)`. Must be a number. Accepted in a live run (`--max-turns 1`). | live + bundle |
| `--max-budget-usd <amount>` | Number greater than 0. | live |
| `--effort <level>` | `low, medium, high, xhigh, max`. Unknown value: warning, default effort used. | live |
| `--bare`, `--restricted`, `--safe-mode` | Three different reduced modes; see the help texts (they state exactly which sources each ignores). `--restricted` ignores user, project and local settings files; managed settings and `--settings` still apply. | help only |
| `-n, --name`, `--ide`, `-w, --worktree [name]`, `--tmux` | `--tmux` requires `--worktree` (verified); `--tmux=classic` is mentioned in help. | live (tmux), help |

## 3. Settings files and precedence

### 3.1 Sources, internal names, order [bundle + live]

The ordered source list is a constant: `["userSettings","projectSettings","localSettings","flagSettings","policySettings"]`. Merging walks it in that order, so later sources win. The schema text for `enabledPlugins` states it verbatim: `Settings precedence is user < project < local < flag < policy`.

| Order (low → high) | Internal name | Display names in the bundle | Where it is read from |
|---|---|---|---|
| 0a | (plugin base) | | Settings contributed by plugins; merged first, below everything [bundle] |
| 0b | (user base) | | `store.userBase`, merged after the plugin base [bundle; content unverified] |
| 1 | `userSettings` | `user`, `User`, `user settings` | `<config dir>/settings.json`. Config dir is `$CLAUDE_CONFIG_DIR` or `~/.claude` [live] |
| 2 | `projectSettings` | `project`, `Project` | `<project root>/.claude/settings.json` [live] |
| 3 | `localSettings` | `project, gitignored`, `Local` | `<project root>/.claude/settings.local.json` [live]. A second "legacy" local-settings location is also read and merged under it [bundle, unverified detail] |
| 4 | `flagSettings` | `cli flag`, `Flag` | `--settings` file or inline JSON, plus "SDK inline settings" sent by a host over the control channel (merged after the file) [bundle; file and inline JSON verified live] |
| 5 | `policySettings` | `managed`, `Managed`, `enterprise managed settings` | See 3.3 |

`--setting-sources` maps `user`→`userSettings`, `project`→`projectSettings`, `local`→`localSettings`. The enabled list is the selected names plus `flagSettings` and `policySettings`, which cannot be turned off (`R5n`: `n.add("flagSettings"), n.add("policySettings")`).

Live confirmation (stream-json `init` message, same directory, user `model:"user-model"`+`defaultMode:"plan"`, project `model:"proj-model"`+`defaultMode:"acceptEdits"`, local `model:"local-model"`):

| Run | `init.model` | `init.permissionMode` |
|---|---|---|
| no flags | `local-model` | `acceptEdits` |
| `--settings '{"model":"flag-model","permissions":{"defaultMode":"dontAsk"}}'` | `flag-model` | `dontAsk` |
| `--setting-sources user` | `user-model` | `plan` |
| `--setting-sources user,project` | `proj-model` | `acceptEdits` |
| `--setting-sources ""` | `claude-opus-5-5` (built-in default) | `default`; no hooks ran |

### 3.2 Merge rules [bundle, partly live]

Merging is lodash-style `mergeWith(target, source, customizer)` applied source by source. The customizer, de-minified (`yj(objValue, srcValue, key)`):

```js
function customizer(objValue, srcValue, key) {
  if (key === "modelPicker" && srcValue !== undefined) return clone(srcValue); // replaced whole, never merged
  if (Array.isArray(objValue) && Array.isArray(srcValue)) {
    if (key === "fallbackModel") return srcValue;                           // replaced whole
    return uniq([...objValue, ...srcValue]);                               // concatenate, then de-duplicate
  }
  if ((key === "extraKnownMarketplaces" || key === "managedMcpServers")
      && isPlainObject(objValue) && isPlainObject(srcValue))
    return { ...objValue, ...srcValue };                                   // shallow: a name's whole entry is replaced
  return undefined;                                                        // default mergeWith behaviour
}
```

So:

| Value kind | Rule |
|---|---|
| Scalar (string, number, boolean) | Last source that sets it wins. |
| Plain object | Deep-merged key by key (recursively, with the same customizer). |
| Array | Concatenated lower-then-higher and de-duplicated. Applies at every depth, so `permissions.allow`, `permissions.deny`, `hooks.<Event>`, `companyAnnouncements`, `enabledMcpjsonServers` and the rest all accumulate across sources. |
| `fallbackModel` | Highest source replaces the array. |
| `modelPicker` | Highest source replaces the object. |
| `extraKnownMarketplaces`, `managedMcpServers` | Shallow merge by name; the higher source's entry replaces a lower one whole. |

After the walk, a post-step copies `availableModels`, `enforceAvailableModels`, `modelPicker` and `deniedModels` from the policy tier over the merged result when policy sets them (`xvc`), so a user-level `availableModels` cannot widen a managed one [bundle]. `cleanupPeriodDays` also gets policy-specific handling.

Several keys are then read with their own rule instead of the merged value. The schema descriptions say which (for example `maxEffortLevel`: `across settings files the lowest value wins`; `disableClaudeAiConnectors`: `Any-source-true wins`; `enableArtifact`: `Off in any of managed, --settings, or user settings wins`). These are in the table in section 5.

Live checks:

- Scalar last-wins: table in 3.1.
- Array concatenation: a `SessionStart` hook in user settings and another in project settings **both ran** (two `hook_started` events; both wrote to the log). With `--setting-sources user` only one ran.
- Object deep merge: `env` from user (`FOO_USER`, `FOO_BOTH=user`) and project (`FOO_PROJ`, `FOO_BOTH=project`) produced `FOO_USER=1 FOO_PROJ=1 FOO_BOTH=project` in the hook's environment.
- De-duplication of arrays: not verified live. No cheap observable was found: `init` does not list permission rules and `claude config list` no longer exists.

### 3.3 Managed (policy) settings [bundle, not exercised live]

| Piece | Value |
|---|---|
| Managed directory, macOS | `/Library/Application Support/ClaudeCode` |
| Managed directory, Windows | `C:\Program Files\ClaudeCode` |
| Managed directory, everything else (Linux, WSL) | `/etc/claude-code` |
| WSL extra directory (only with `wslInheritsWindowsSettings`) | `/mnt/c/Program Files/ClaudeCode` |
| File | `<managed dir>/managed-settings.json` |
| Drop-ins | `<managed dir>/managed-settings.d/*.json`: regular files or symlinks whose name ends in `.json` and does not start with `.`, processed in sorted name order, each merged over the previous with the customizer above (the base file first, then drop-ins) |
| macOS MDM | preference domain `com.anthropic.claudecode` (managed plist) |
| Windows MDM | registry `HKLM\SOFTWARE\Policies\ClaudeCode`, value name `Settings`; per-user `HKCU\SOFTWARE\Policies\ClaudeCode` (lowest; on WSL read through `/mnt/c/Windows/System32/reg.exe`) |
| Server-managed ("remote") settings | fetched for signed-in organizations; `claude doctor` printed `Managed settings (remote): not fetched — not available with a custom ANTHROPIC_BASE_URL` [live] |
| SDK parent tier | hidden flag `--managed-settings <json>` (`Policy-tier settings JSON from a spawning parent process (SDK use only)`), governed by `parentSettingsBehavior` |
| Policy helper | `policyHelper` / `policyHelpers`: an executable that computes managed settings at startup |
| Related MCP file | `managed-mcp.json` in the managed directory (referenced by several descriptions) |

Composition inside the policy tier is controlled by `managedSourcesBehavior`. Its description, verbatim in part: `"first-wins" (default): the highest-priority source present (server-managed > MDM (managed plist / HKLM) > managed-settings.json) is the managed tier alone. "merge": every present source deep-merges with fixed precedence server-managed > MDM > managed-settings.json`. `HKCU and --managed-settings never take part in the merge.`

Managed files are also checked for who can write them; a file the current account can modify is reported and may not be honoured (many messages about `0644`/`0755` ownership in the bundle) [unverified].

`CLAUDE_CODE_MANAGED_SETTINGS_PATH` exists as an env var name and is in the list of variables a project `env` block may not set [bundle; semantics unverified].

### 3.4 Keys that only some sources may set [bundle]

Three mechanisms exist:

1. A per-source filter (`Fe(source, settings)`) strips credential-helper keys (`apiKeyHelper`, `awsAuthRefresh`, `awsCredentialExport`, `gcpAuthRefresh`, `otelHeadersHelper`, `proxyAuthHelper`) from a source in some trust situations.
2. Readers that consult specific sources directly. Recurring source sets in the bundle: `["userSettings","flagSettings","policySettings"]` ("trusted sources": used for `autoMode`, helper commands, `modelProposedGoals`, `dialogExpiry`, ...) and "policy only".
3. The post-merge policy overrides in 3.2.

The per-key restrictions are quoted in the last column of the section 5 table.

For the helper commands, when the key comes only from an untrusted project file and no trust was given, stderr gets (verbatim template): ``Claude Code did not run the ${key} command, because the folder it started in is not trusted. If you trust that folder, run `claude` there, accept the trust prompt, then try again. If you can't, name the same command in a file and start with `claude --settings <file>`.``

For `autoMode` set in project or local settings: `settings autoMode in ${source} ignored — only user/flag/managed settings may set classifier rules ...`.

### 3.5 Print mode in an untrusted folder [live]

Running `claude -p` in a directory whose `projects["<path>"].hasTrustDialogAccepted` is not true printed on stderr, verbatim:

```text
Ignoring 2 permissions.allow entries from .claude/settings.json: this workspace has not been trusted. Run Claude Code interactively here once and accept the trust dialog, or set projects["/tmp/claude-0/s/246201887044/scratchpad/proj"].hasTrustDialogAccepted: true in /tmp/claude-0/s/246201887044/scratchpad/tmp.0UzYOj9LcJ/.claude.json.
```

In the same run the project file's `model`, `permissions.defaultMode`, `hooks.SessionStart` and `env` were all applied. The message is absent with `--setting-sources user`.


## 4. Global state file `.claude.json`

Location: `<CLAUDE_CONFIG_DIR>/.claude.json` when `CLAUDE_CONFIG_DIR` is set [live]; otherwise `~/.claude.json`. Backups appear under `<config dir>/backups/` [live].

### 4.1 Keys present after first run, onboarding and one trusted project [live]

Values redacted or shortened.

```text
numStartups: 1
installMethod: "native"
autoUpdates: false
customApiKeyResponses: {approved: [...], rejected: [...]}   (records which custom API keys the user approved or rejected at the prompt; stored form not inspected)
cachedFeatureFlags: {...}            (68 KB)
cachedGrowthBookFeatures: {...}      (68 KB)
cachedExperimentFeatures: []
cachedExperimentData: {}
cachedFeatureFlagsAt, cachedFeatureFlagsWithoutPlanAt, cachedGrowthBookFeaturesAt: <epoch ms>
firstStartTime: "2026-12-07T12:24:53.008Z"
firstStartVersion: "2.1.337"
machineID: <redacted>
userID: <redacted>
opusProMigrationComplete: true
seenNotifications: {}
hasResetAutoModeOptInForDefaultOffer: true
migrationVersion: 15
pluginUsage: {"cc-plugin-agents-md@builtin": {usageCount, lastUsedAt, lastUsedNumStartups}, ...}
lowerAutoWindowAskedOf: [<hash>]
changelogLastFetched: <epoch ms>
hasCompletedOnboarding: true
lastOnboardingVersion: "2.1.337"
lastClawdEntranceVersion: "2.1.337"
lastReleaseNotesSeen: "2.1.337"
hasSeenAutoDefaultNotice: true
closedIssuesLastChecked: <epoch ms>
autoUpdatesProtectedForNative: true
officialMarketplaceAutoInstallAttempted: true
officialMarketplaceAutoInstalled: true
projects:
  "<absolute project path>":
    allowedTools: []
    mcpContextUris: []
    mcpServers: {}
    enabledMcpjsonServers: []
    disabledMcpjsonServers: []
    hasTrustDialogAccepted: true
    hasClaudeMdExternalIncludesApproved: false
    hasClaudeMdExternalIncludesWarningShown: false
    lastGracefulShutdown: false
    lastVersionBase: "2.1.337"
```

After toggling rows in `/config`, these appeared at top level: `copyOnSelect: false`, `respectGitignore: false` [live].

### 4.2 Defaults and key lists [bundle]

Default per-project object (`xPe`): `{allowedTools:[], mcpContextUris:[], mcpServers:{}, enabledMcpjsonServers:[], disabledMcpjsonServers:[], hasTrustDialogAccepted:false, hasClaudeMdExternalIncludesApproved:false, hasClaudeMdExternalIncludesWarningShown:false}`.

Default global object (`Ze()`):

```text
numStartups:0, installMethod:undefined, autoUpdates:undefined, theme:"dark", preferredNotifChannel:"auto",
verbose:false, editorMode:"normal", autoCompactEnabled:true, autoScrollEnabled:true, showTurnDuration:true,
externalEditorContext:false, showMessageTimestamps:false, hasSeenTasksHint:false, hasUsedStash:false,
hasUsedBackgroundTask:false, queuedCommandUpHintCount:0, diffTool:"auto",
customApiKeyResponses:{approved:[],rejected:[]}, env:{}, tipsHistory:{}, memoryUsageCount:0,
promptQueueUseCount:0, btwUseCount:0, todoFeatureEnabled:true, showExpandedTodos:false, briefTranscript:false,
messageIdleNotifThresholdMs:60000, autoConnectIde:false, autoInstallIdeExtension:true,
fileCheckpointingEnabled:true, terminalProgressBarEnabled:true, cachedDynamicConfigs:{}, cachedFeatureFlags:{},
respectGitignore:true, copyFullResponse:false
```

The array of user-settable global keys (`rPi`; this is the list the removed `claude config set -g` used to accept):

```text
apiKeyHelper, installMethod, autoUpdates, autoUpdatesProtectedForNative, theme, verbose, preferredNotifChannel,
shiftEnterKeyBindingInstalled, editorMode, hasUsedBackslashReturn, autoCompactEnabled, autoScrollEnabled,
showTurnDuration, externalEditorContext, showMessageTimestamps, diffTool, env, tipsHistory, todoFeatureEnabled,
showExpandedTodos, briefTranscript, diffSidebarOpen, messageIdleNotifThresholdMs, autoConnectIde,
autoInstallIdeExtension, fileCheckpointingEnabled, terminalProgressBarEnabled, showStatusInTerminalTab,
taskCompleteNotifEnabled, inputNeededNotifEnabled, agentPushNotifEnabled, respectGitignore,
claudeInChromeDefaultEnabled, hasCompletedClaudeInChromeOnboarding, lspRecommendationDisabled,
lspRecommendationNeverPlugins, lspRecommendationIgnoredCount, copyFullResponse, copyOnSelect,
leftArrowOpensAgents, defaultToAgentsView, prStatusFooterEnabled, remoteControlAtStartup, autoUploadSessions,
autoAddRemoteControlDaemonWorker, remoteDialogSeen, workflowSizeGuideline
```

The array of settable project keys (`Ikc`): `allowedTools`, `hasTrustDialogAccepted`.

### 4.3 What lives where in 2.1.337

Many names are in both the global-key list and the settings schema (`theme`, `verbose`, `editorMode`, `preferredNotifChannel`, `autoCompactEnabled`, `autoScrollEnabled`, `showTurnDuration`, `showMessageTimestamps`, `todoFeatureEnabled`, `fileCheckpointingEnabled`, `terminalProgressBarEnabled`, `respectGitignore`, `remoteControlAtStartup`, `autoUploadSessions`, `inputNeededNotifEnabled`, `agentPushNotifEnabled`). What this build actually **writes**:

| Preference | Written to | Evidence |
|---|---|---|
| `theme` | user `settings.json` (`"theme": "auto"` right after the onboarding theme screen) | live |
| `editorMode` | user `settings.json` | live |
| `verbose` | user `settings.json` | live |
| `preferredNotifChannel` | user `settings.json` | live |
| `autoCompactEnabled` | user `settings.json` | live |
| `spinnerTipsEnabled` | user `settings.json` | live |
| `model` | user `settings.json` | live |
| `respectGitignore` | `.claude.json` (although the schema also defines it) | live |
| `copyOnSelect` | `.claude.json` | live |
| `copyFullResponse`, `externalEditorContext`, `prStatusFooterEnabled`, `diffTool`, `autoConnectIde`, `autoInstallIdeExtension`, `claudeInChromeDefaultEnabled`, `showStatusInTerminalTab`, `defaultToAgentsView`, `leftArrowOpensAgents`, `workflowSizeGuideline` | `.claude.json` | bundle (the `/config` handler calls the global-config writer) |
| `autoUpdates`, `installMethod`, onboarding/trust/usage counters, feature-flag caches, `customApiKeyResponses` | `.claude.json` | live |
| `env` (global config key) | `.claude.json`; read as an env source named `globalConfig`, below user settings | bundle |
| Per-project `allowedTools`, `mcpServers` (local scope of `claude mcp add`), `enabledMcpjsonServers`, `disabledMcpjsonServers`, `hasTrustDialogAccepted` | `.claude.json` under `projects["<abs path>"]` | live (keys), help text (`-s local` default scope) |

`migrationVersion: 15` in a fresh file indicates a migration chain; the move of display preferences from `.claude.json` into `settings.json` for an existing install was not exercised [unverified].


## 5. Every settings key [bundle]

Source: the zod schema builder in the bundle (`Qi(...)` returns `{$schema: ..., apiKeyHelper: ..., ...}`), extracted whole into `/tmp/claude-0/s/246201887044/scratchpad/schema_keys.txt`. The table below is generated from it: **335 rows, 211 top-level keys**. All keys are optional. The same schema validates every source (user, project, local, flag, policy); "source restriction" is enforced by the readers, not by validation, except where noted.

How to read the table:

- Types are translated from zod. `enum:` lists every accepted value. `record<string, T>` is a JSON object with free keys.
- Descriptions are verbatim, cut at 500 characters with `…`. `@internal` at the start is part of the original text. `<sandbox-lock note>` stands for a shared sentence the bundle appends: `When managed settings or a --settings file set allowUnsandboxedCommands: false, or managed settings set network.allowManagedDomainsOnly: true, values from project settings (.claude/settings.json and .claude/settings.local.json) are ignored.` (or the `true from ... is ignored (false there still applies)` variant).
- The last column quotes the sentences of the full description that restrict sources, even when they fall after the 500-character cut.
- Rows after `agentPushNotifEnabled` come from feature blocks spread into the schema at the end (`autoMode`, `deepLink`, `voice`, `briefView`, `screenReader`); all are compiled in for this build.
- `xaaIdp` is only in the schema when env `CLAUDE_CODE_ENABLE_XAA` is set.

Validation leniency matters for section 6: keys declared with `.catch(undefined)` in the source degrade to "unset" on a bad value instead of failing the file. In this build those are (computed from the source; `policyHelper`/`policyHelpers` use a wrapper with the same effect outside strict policy parsing): `policyHelper`, `policyHelpers`, `additionalDirectoryConfigRoots`, `worktree.bgIsolation`, `worktree.location`, `bashOutputMaxChars`, `taskOutputMaxChars`, `desktopMcpServersListScope`, `strictPluginOnlyCustomization`, `statusLine.refreshInterval`, `footerLinksRegexes`, `subagentStatusLine`, `prependPlugins`, `appendPlugins`, `forceLoginMethod`, `forceLoginGatewayUrl`, `gatewayInternalNetworks`, `allowedProviders`, `viewMode`, `spinnerTipsOverride`, `spinnerTipsOverride.excludeDefault`, `spinnerTipsOverride.tipsFile`, `spinnerTipsOverride.label`, `maxProseWidth`, `spellcheck`, `spellcheck.enabled`, `spellcheck.checker`, `spellcheck.language`, `spellcheck.color`, `promptCacheTtl`, `subagentPromptCacheTtl`, `effortLevel`, `maxEffortLevel`, `modelSettings`, `modelSettings.<key>.effortLevel`, `modelSettings.<key>.maxEffortLevel`, `ultracode`, `askUserQuestionTimeout`, `dialogExpiry`, `modelProposedGoals`, `theme`, `editorMode`, `keybindingFlavor`, `vimInsertModeRemaps`, `preferredNotifChannel`, `precomputeArmTokens`, `autoCompactRaisedForLoad`, `autoCompactOfferAnswer`, `teammateMode`, `remoteControl.shareHostProfile`, `crossSessionInbound`, `remoteMessageReceipts`, `permissions.blockReadsExemptPaths`, `permissions.workingDirectoriesAsGiven`, `permissions.workingDirectoriesExclude`, `sandbox.bwrapPath`, `sandbox.socatPath`. Every other key is strict: a wrong type fails the whole file.

Objects declared `.passthrough()` keep unknown sub-keys: `spinnerTipsOverride`, `spellcheck`, `permissions`, `sandbox`, `attribution` (object form), `modelSettings.<model>`. Unknown **top-level** keys are also kept (verified live in section 6).

Enumerations referenced by name in the source, resolved:

| Used by | Values |
|---|---|
| `permissions.defaultMode` | `acceptEdits`, `auto`, `bypassPermissions`, `default`, `dontAsk`, `plan` (`manual` accepted as an alias for `default`) |
| `effortLevel`, `modelSettings.<model>.effortLevel` | `low`, `medium`, `high`, `xhigh` |
| `maxEffortLevel`, `--effort` | `low`, `medium`, `high`, `xhigh`, `max` |
| `theme` | `auto`, `dark`, `light`, `light-daltonized`, `dark-daltonized`, `light-ansi`, `dark-ansi`, or any string starting with `custom:` |
| `editorMode` | `normal`, `vim` |
| `preferredNotifChannel` | `auto`, `iterm2`, `terminal_bell`, `iterm2_with_bell`, `kitty`, `ghostty`, `notifications_disabled` |
| `teammateMode` | `auto`, `tmux`, `iterm2`, `in-process` |
| `timeFormat` | `auto`, `12-hour`, `24-hour`, `24-hour-utc`, or any string (a strftime pattern when it contains `%`) |
| `promptCacheTtl`, `subagentPromptCacheTtl` | `5m`, `1h` |
| `modelProposedGoals` | `auto`, `alwaysAsk`, `disabled` |
| `crossSessionInbound` | `accept`, `hold`, `refuse` |
| `remoteControl.shareHostProfile` | `off`, `basic`, `full` |
| `allowedProviders` | `anthropic`, `customEndpoint`, `bedrock`, `vertex`, `foundry`, `anthropicAws`, `mantle`, `gateway` |
| `spellcheck.checker` | `aspell`, `hunspell`, `ispell`, or `auto` |
| `autoCompactWindow` | integer, minimum 100000 |

`hooks` detail: the key set is the hook event list, each value an array of `{matcher?: string, hooks: [...]}`. Events (35): `PreToolUse, PostToolUse, PostToolUseFailure, PostToolBatch, Notification, UserPromptSubmit, UserPromptExpansion, SessionStart, SessionEnd, Stop, StopFailure, Interrupt, SubagentStart, SubagentStop, PreCompact, PostCompact, PreModelSwitch, PostModelSwitch, PermissionRequest, PermissionDenied, Setup, TeammateIdle, TaskCreated, TaskCompleted, Elicitation, ElicitationResult, ConfigChange, WorktreeCreate, WorktreeRemove, InstructionsLoaded, CwdChanged, FileChanged, DirectoryAdded, MessageDisplay, PreSkillShellCommand`. Hook `type` values: `command` (`Shell command hook type`), `prompt` (`LLM prompt hook type`), `agent` (`Agentic verifier hook type`), `http` (`HTTP hook type`), `mcp_tool` (`MCP tool hook type`).

`allowedMcpServers[]` / `deniedMcpServers[]` entries: exactly one of `serverName` (allow list: `/^[a-zA-Z0-9_-]+$/`), `serverCommand` (non-empty string array, matched exactly), `serverUrl` (wildcard pattern). Error text: `Entry must have exactly one of "serverName", "serverCommand", or "serverUrl"`.

| Key | Type | Description (verbatim, cut at 500 chars with …) | Source restriction (sentences quoted from the description) |
|---|---|---|---|
| `$schema` | string | JSON Schema reference for Claude Code settings |  |
| `apiKeyHelper` | string | Path to a script that outputs authentication values |  |
| `proxyAuthHelper` | string | Shell command that outputs a Proxy-Authorization header value (EAP) |  |
| `awsCredentialExport` | string | Path to a script that exports AWS credentials |  |
| `awsAuthRefresh` | string | Path to a script that refreshes AWS authentication |  |
| `gcpAuthRefresh` | string | Command to refresh GCP authentication (e.g., gcloud auth application-default login) |  |
| `processWrapper` | string | Corporate launcher argv prefix for the background-agent supervisor, the sessions and workers it hosts, and the other covered background processes listed in the Claude Code corporate-launcher documentation. Equivalent to the CLAUDE_CODE_PROCESS_WRAPPER environment variable, which takes precedence when set. Honored from managed settings, a --settings/SDK-supplied settings file, and user settings, in that precedence order; project and local settings are ignored. | Honored from managed settings, a --settings/SDK-supplied settings file, and user settings, in that precedence order; project and local settings are ignored. |
| `policyHelper` | {path: string(absolute), timeoutMs?: int>=1000, refreshIntervalMs?: 0 \| int>=60000} | Executable that computes managed settings at startup. Honored only from admin-controlled policy sources. | Honored only from admin-controlled policy sources. |
| `policyHelpers` | record<"macos"\|"linux"\|"windows"\|"wsl"\|"default", helper entry \| static settings payload> | @internal Per-OS variant of policyHelper, keyed by platform: macos, linux, windows, wsl, plus an optional "default" entry that is a STATIC settings payload (a JSON object of managed settings, not a helper). Each per-OS entry carries a helper — a "path", or an inline "script" + "interpreter" delivered to a fixed interpreter over stdin, either with timeoutMs/refreshIntervalMs — its own static "defaultSettings" payload, or both; an entry may be payload-only. Selection for a platform walks its chain… | Honored from admin-controlled policy sources, and from remote managed settings — a payload of plain policy as delivered, like any other remote key; a helper, or a payload carrying anything the managed-settings approval dialog lists, only once the settings are verified this session and approved there (policyHelper itself is never honored from remote). |
| `xaaIdp` | object | XAA (SEP-990) IdP connection. Configure once; all XAA-enabled MCP servers reuse this. | only when env CLAUDE_CODE_ENABLE_XAA is set. |
| `xaaIdp.issuer` | string (url) | IdP issuer URL for OIDC discovery | only when env CLAUDE_CODE_ENABLE_XAA is set. |
| `xaaIdp.clientId` | string | Claude Code's client_id registered at the IdP | only when env CLAUDE_CODE_ENABLE_XAA is set. |
| `xaaIdp.callbackPort` | integer positive | Fixed loopback callback port for the IdP OIDC login. Only needed if the IdP does not honor RFC 8252 port-any matching. | only when env CLAUDE_CODE_ENABLE_XAA is set. |
| `fileSuggestion` | object | Custom file suggestion configuration for @ mentions |  |
| `fileSuggestion.type` | literal "command" |  |  |
| `fileSuggestion.command` | string |  |  |
| `respectGitignore` | boolean | Whether file picker should respect .gitignore files (default: true). Note: .ignore files are always respected. |  |
| `breakReminder` | object | @internal Opt-in break reminder. When enabled, shows a dismissible nudge after sustained continuous use. Never blocks — just a friendly heads-up. |  |
| `breakReminder.enabled` | boolean | Show a friendly nudge after sustained continuous use (default false). Must be true for the reminder to fire. |  |
| `breakReminder.intervalMinutes` | integer positive | Minutes of continuous use before the reminder fires (default 30). Re-fires every interval until you take a break. |  |
| `breakReminder.breakThresholdMinutes` | integer positive | Minutes of inactivity that count as a break and reset the timer (default 10) |  |
| `breakReminder.message` | string | Custom reminder text. Leave unset for a rotating set of friendly nudges. |  |
| `quietHours` | object | @internal Opt-in quiet hours. When enabled, shows a single soft nudge per session while inside the configured local-time window. Never blocks. |  |
| `quietHours.enabled` | boolean | Show a one-time nudge when you start or keep using the CLI inside your quiet-hours window (default false). |  |
| `quietHours.start` | string regex /^([01]?\d\|2[0-3]):[0-5]\d$/ | Start of the quiet-hours window, 24-hour local time "HH:MM". |  |
| `quietHours.end` | string regex /^([01]?\d\|2[0-3]):[0-5]\d$/ | End of the quiet-hours window, 24-hour local time "HH:MM". May be earlier than start for an overnight range. |  |
| `cleanupPeriodDays` | integer positive | Number of days to retain chat transcripts before automatic cleanup (default: 30). Minimum 1. Use a large value for long retention; use --no-session-persistence to disable transcript writes entirely. Cleanup deletes data only on this computer, not anything stored by Anthropic. |  |
| `desktopSessionCleanupPeriodDays` | integer nonnegative | Retention ceiling in days for session transcripts created or last written by a desktop-host surface (Claude Desktop, Cowork), which are otherwise exempt from the cleanupPeriodDays sweep. 0 (the default) means no ceiling: such transcripts are kept until deleted another way. Unlike cleanupPeriodDays, 0 is allowed because this setting never disables writes — it only bounds an exemption from deletion. The ceiling is a hard cap: it also bounds an active archive grace, so the grace window of a release… |  |
| `syncClaudeAiSkills` | boolean | Set to false to turn off syncing of the skills you have enabled on claude.ai. In your user settings (or managed settings): nothing more is downloaded, previously synced skills (~/.claude/skills/synced) can no longer be run, are hidden from every session started afterwards, and are moved to ~/.claude/skills/.trash at the next launch (deleted after cleanupPeriodDays; re-downloaded, not restored, if you re-enable). In .claude/settings.local.json or --settings: downloads stop and synced skills are b… | Not read from project settings (. |
| `syncClaudeAiPlugins` | boolean | Set to false to turn off syncing of the plugins you have enabled on claude.ai. In your user settings (or managed settings): nothing more is downloaded, previously synced plugins (~/.claude/plugins/synced) are hidden from every session started afterwards and moved to ~/.claude/plugins/.trash at the next launch (deleted after cleanupPeriodDays; re-downloaded, not restored, if you re-enable). In .claude/settings.local.json or --settings: downloads stop and synced plugins are hidden for sessions in … | Not read from project settings (. |
| `skillListingMaxDescChars` | integer positive | Per-skill description character cap in the skill listing sent to Claude (default: 1536). Descriptions longer than this are truncated. Raise to opt in to higher per-turn context cost. |  |
| `skillListingBudgetFraction` | number gt(0) lte(1) | Fraction of the context window (in characters) reserved for the skill listing sent to Claude (default: 0.01 = 1%). When the listing exceeds this, descriptions are shortened to fit. Raise to opt in to higher per-turn context cost. |  |
| `wslInheritsWindowsSettings` | boolean | When set to true in either admin-only Windows source — the HKLM SOFTWARE/Policies/ClaudeCode registry key or C:/Program Files/ClaudeCode/managed-settings.json — WSL reads managed settings from the full Windows policy chain (HKLM, C:/Program Files/ClaudeCode via DrvFs, HKCU) in addition to /etc/claude-code. Windows sources take priority. The flag is also required in HKCU itself for HKCU policy to apply on WSL (double opt-in: admin enables the chain, user confirms HKCU). On native Windows the flag… |  |
| `env` | record<string, string> (number/boolean values coerced to string) | Environment variables to set for Claude Code sessions |  |
| `attribution` | boolean \| {commit?: string, pr?: string, sessionUrl?: boolean} | Customize attribution text for commits and PRs. Each field defaults to the standard Claude Code attribution if not set. Set to false to hide all attribution, the same as { "commit": "", "pr": "", "sessionUrl": false }. Setting it to true is the same as leaving it out. Older Claude Code versions reject true or false here, so use the object form in settings files shared across versions. |  |
| `attributionProject` | string | The claude.ai Project this session names for your organization's usage reports: the Project's ID, starting with "claude_proj_" or "chan_", or the UUID of a "claude_proj_" Project. An empty string names none and stops lower-precedence files from naming one; the organization default still applies. A Project is sent only when Claude Code uses your claude.ai login, connects directly to the Anthropic API, is not in a cloud session, and CLAUDE_CODE_ATTRIBUTION_HEADER is not 0. CLAUDE_CODE_ATTRIBUTION_… |  |
| `attributionProjectPolicy` | object | Your organization's default for attributionProject. Only honored from managed settings (server-managed, MDM / OS policy, or managed-settings.json); ignored in user, project, local and --settings sources. | Only honored from managed settings (server-managed, MDM / OS policy, or managed-settings. json); ignored in user, project, local and --settings sources. |
| `attributionProjectPolicy.default` | string | The Project used when neither CLAUDE_CODE_ATTRIBUTION_PROJECT nor attributionProject names one: its ID, starting with "claude_proj_" or "chan_", or the UUID of a "claude_proj_" Project. Behind a Claude apps gateway that reports usage by group, a group name instead. |  |
| `includeCoAuthoredBy` | boolean | Deprecated: Use attribution instead. Whether to include Claude's co-authored by attribution in commits and PRs (defaults to true) |  |
| `includeGitInstructions` | boolean | Include built-in commit and PR workflow instructions in Claude's system prompt (default: true) |  |
| `permissions` | object (see permissions.* rows) | Tool usage permissions configuration |  |
| `permissions.allow` | array<string (permission rule, validated; invalid allow rules are skipped with a warning)> | List of permission rules for allowed operations |  |
| `permissions.deny` | array<string (permission rule, validated)> | List of permission rules for denied operations |  |
| `permissions.ask` | array<string (permission rule, validated)> | List of permission rules that should always prompt for confirmation |  |
| `permissions.defaultMode` | enum: "acceptEdits" \| "auto" \| "bypassPermissions" \| "default" \| "dontAsk" \| "plan" | Default permission mode when Claude Code needs access ('manual' is accepted as an alias for 'default') |  |
| `permissions.disableBypassPermissionsMode` | enum: "disable" | Disable the ability to bypass permission prompts |  |
| `permissions.blockReadsOutsideWorkingDirectories` | boolean | Refuse file-tool reads (Read, Grep, Glob, LSP) outside the working directories in every permission mode; true in any settings source wins. No allow rule lifts it. Also binds shell commands: one that names a path outside them is asked about in every mode, and the sandbox, where it is on, denies such reads. Also set when the user picks "block" on the one-time auto-mode prompt for a read outside the working directories. |  |
| `permissions.blockFileToolReadsOutsideWorkingDirectories` | boolean | @internal For the program that starts Claude Code: read only from --settings at the launch; ignored in settings sent to a running session and in user, project, local and managed settings. Refuse reads outside the working directories, other than a shell command's, in every permission mode: reads by the file tools (Read, Grep, Glob, LSP) and by other built-in tools that send or publish a file, attachments, connectors' file inputs, Chrome uploads, memory recall, a project's CLAUDE.md includes and m… | @internal For the program that starts Claude Code: read only from --settings at the launch; ignored in settings sent to a running session and in user, project, local and managed settings. |
| `permissions.blockWritesOutsideWorkingDirectories` | boolean | Refuse file-tool writes (Write, Edit, NotebookEdit) outside the working directories in every permission mode; true in any settings source wins. No allow rule lifts it. Files that Claude Code keeps for the session are not refused: its plan files, scratchpad and background job folder, and the auto-memory of this project, unless a repository settings file points it elsewhere (a setting of the program that starts Claude Code can narrow this and the working directories). Nothing runs them unless the … |  |
| `permissions.blockReadsExemptPaths` | array<string> | For the program that starts Claude Code: read only from --settings and from settings that program sends while the session runs; ignored in user, project, local and managed settings. Absolute paths, each a folder with all below it or one file, that blockReadsOutsideWorkingDirectories lets through beside the working directories. It allows nothing: an allow rule, the permission mode or the user still decides each read, as with that setting off, and a shell command that hands such a path to a progra… | For the program that starts Claude Code: read only from --settings and from settings that program sends while the session runs; ignored in user, project, local and managed settings. |
| `permissions.workingDirectoriesAsGiven` | array<string> | For the program that starts Claude Code: read only from --settings and from settings that program sends while the session runs; ignored in user, project, local and managed settings. Absolute paths of working directories, each spelled exactly as it is passed, letter case included (the session folder, --add-dir, permissions.additionalDirectories). To decide what lies inside a listed working directory, Claude Code takes it as written and follows no link at it, so a link that later stands in its pla… | For the program that starts Claude Code: read only from --settings and from settings that program sends while the session runs; ignored in user, project, local and managed settings. |
| `permissions.workingDirectoriesExclude` | array<string> | For the program that starts Claude Code: read only from --settings and from settings that program sends while the session runs; ignored in user, project, local and managed settings. Absolute paths, each a folder with all below it or one file, that blockReadsOutsideWorkingDirectories, blockFileToolReadsOutsideWorkingDirectories and blockWritesOutsideWorkingDirectories count as outside every working directory that holds them. A path is refused if it, or where its links lead, lies in a listed path,… | For the program that starts Claude Code: read only from --settings and from settings that program sends while the session runs; ignored in user, project, local and managed settings. |
| `permissions.disableAutoMode` | enum: "disable" | Disable auto mode |  |
| `permissions.denyInsteadOfPrompting` | boolean | Never wait for a person to answer a tool permission prompt: a call that would prompt is denied at once, the model is told, and the turn carries on. This is what --permission-prompts none does for -p, in every kind of session, subagents and agent teams included. Allow rules, the permission mode, auto mode's classifier and PermissionRequest hooks decide first, as they do without it; it only ever denies, and allows nothing. Claude's questions and plan mode's tools are not offered to the model, and … | Read from user settings, --settings and managed settings; project and local settings are ignored, and true in any of those sources wins. |
| `permissions.additionalDirectories` | array<string> | Additional directories to include in the permission scope |  |
| `additionalDirectoryConfigRoots` | record<string, string> | @internal For the program that starts Claude Code only: read from --settings and from settings that program sends while the session runs; ignored in settings files. Maps an added folder (--add-dir, or a claim's additional_directories) by its absolute path, also matched by its real path, to the absolute path of the checkout whose .claude skills, commands, agents and plugin settings that folder then reads instead of its own; file access stays with the folder. Full contract, with when to send it an… | @internal For the program that starts Claude Code only: read from --settings and from settings that program sends while the session runs; ignored in settings files. |
| `model` | string | Override the default model used by Claude Code |  |
| `fallbackModel` | array<string> | Fallback model(s) tried in order when the primary model is overloaded or unavailable. Each element accepts a model name or alias; "default" expands to the default model. CLI --fallback-model takes precedence. |  |
| `availableModels` | array<string> | Allowlist of models that users can select. Accepts family aliases ("opus" allows any opus version), version prefixes ("opus-4-5" allows that version and any model ID that extends it, so "claude-opus-5" also allows "claude-opus-5-5"), and full model IDs. An entry with a path before the model ID (a gateway route such as "route/claude-opus-5") does not allow the plain ID ("claude-opus-5"): list the plain ID too if some sessions send requests directly to the Anthropic API. If undefined, all models a… | Typically set in managed settings by enterprise administrators. |
| `enforceAvailableModels` | boolean | When true and availableModels is a non-empty array, the Default model selection is also constrained: if the default model for the user tier is not in availableModels, Default resolves to the first allowed availableModels entry instead. Has no effect when availableModels is unset or an empty array. Typically set in managed settings by enterprise administrators. | Typically set in managed settings by enterprise administrators. |
| `availableModelsMatch` | enum: "prefix" \| "exact" | How availableModels entries match model IDs. "prefix" (the default) lets an entry also allow any model ID that extends it, so "claude-opus-5" allows "claude-opus-5-5". "exact" keeps that matching but stops a model ID entry from allowing other versions: "claude-opus-5" allows Opus 5 and its dated and -fast IDs, but not Opus 5.5 or a later release until it is listed, and a -latest ID needs a -latest entry. Family aliases ("opus") still allow the whole family; aliases whose model depends on the rel… | Family aliases ("opus") still allow the whole family; aliases whose model depends on the release or settings (best, opusplan, default) are ignored. Read from managed settings only. |
| `deniedModels` | array<string> | Models users cannot select, even when availableModels allows them. A family alias ("opus") blocks that family. A model ID blocks that version in every spelling: dates, -fast and provider prefixes are ignored, so "claude-opus-5-5" blocks every Opus 5.5 ID but not Opus 5. An ID with no minor version ("claude-opus-5") also blocks later minor versions, as it allows them in availableModels. Aliases whose model depends on the release or settings (best, opusplan, default) are ignored. The Default optio… | A model ID blocks that version in every spelling: dates, -fast and provider prefixes are ignored, so "claude-opus-5-5" blocks every Opus 5. Aliases whose model depends on the release or settings (best, opusplan, default) are ignored. Read from managed settings only. |
| `modelOverrides` | record<string, string> | Override mapping from Anthropic model ID (e.g. "claude-opus-4-6") to provider-specific model ID (e.g. a Bedrock inference profile ARN). Typically set in managed settings by enterprise administrators. | Typically set in managed settings by enterprise administrators. |
| `modelPicker` | object | Curate the /model picker: an ordered list of models with your own labels, independent of the built-in lineup and of Claude Code releases. availableModels still applies to these rows. Honored from managed, --settings/SDK, and user settings only (not from a project checkout); the highest-precedence of those that defines modelPicker wins outright (no merging across sources). Typically set in managed settings by enterprise administrators. | Honored from managed, --settings/SDK, and user settings only (not from a project checkout); the highest-precedence of those that defines modelPicker wins outright (no merging across sources). Typically set in managed settings by enterprise administrators. |
| `modelPicker.options` | array<{model: string, label?: string, description?: string, behavesAs?: string}> | Rows to show in the /model picker, in order. |  |
| `modelPicker.replaceBuiltInOptions` | boolean | When true, the picker shows only the Default row and these options — the built-in lineup, gateway-discovered models and ANTHROPIC_CUSTOM_MODEL_OPTION are hidden. When false or unset, these options are added after the built-in lineup. |  |
| `modelPricing` | object | Price usage at your organization's contracted rates instead of list price. Affects every spend figure Claude Code reports — /cost, the status line, the SDK total_cost_usd, --max-budget-usd, and the OpenTelemetry cost metric and events — which remain USD estimates, not an invoice (the per-Mtok price labels in /model stay at list). "overrides" maps a model ID to its USD-per-million-token rates, each 0 to 10000. A row needs input, output, cacheRead, and cacheWrite5m and cacheWrite1h; the legacy cac… | Only honored from managed settings (server-managed, MDM / OS policy, or managed-settings. json), or — when none of those sets it — when supplied by a host application that manages the model provider; ignored in user, project, local and --settings sources. |
| `modelPricing.multiplier` | number >0 and <=10 (optional) |  |  |
| `modelPricing.overrides` | record<string, {input,output,cacheRead: number 0..10000; cacheWrite5m?,cacheWrite1h?,cacheWrite?; longPrompt?: {abovePromptTokens:int>0, input,output,cacheRead,cacheWrite5m,cacheWrite1h}}> |  |  |
| `modelCatalogUrl` | string | @internal URL of the published model-catalog document Claude Code reads for sessions the model-selector service does not serve per user: first-party sessions with no claude.ai login (an API key or Console key, an apiKeyHelper, workload identity — unless the service accepts that credential directly); Bedrock, Vertex, Foundry and Mantle sessions where the release turns the document on for the provider or CLAUDE_CODE_MODEL_CATALOG=1 opts the session in; and ANTHROPIC_BASE_URL gateway sessions and C… | Only honored from managed settings (server-managed, MDM / OS policy, or managed-settings. |
| `modelCatalogPublicKey` | string | @internal PEM-encoded RSA public key (SubjectPublicKeyInfo, "-----BEGIN PUBLIC KEY-----", at least 2048 bits) that a self-hosted model-catalog document named by modelCatalogUrl must be signed with: the ".raw-sig.json" sidecar next to the document (the same format Claude Code release manifests use, RSASSA-PKCS1-v1_5 / SHA-512 over the context prefix and the exact document bytes) is verified against this key. Consulted only for a modelCatalogUrl set in the same managed settings — not for the hoste… | Only honored from managed settings. |
| `enableAllProjectMcpServers` | boolean | Whether to automatically approve all MCP servers in the project |  |
| `enabledMcpjsonServers` | array<string> | List of approved MCP servers from .mcp.json |  |
| `disabledMcpjsonServers` | array<string> | List of rejected MCP servers from .mcp.json |  |
| `disableClaudeAiConnectors` | boolean | When true in any settings source, claude.ai MCP cloud connectors are not auto-fetched or connected, and a claudeai-proxy server passed explicitly (e.g. via --mcp-config or the SDK mcpServers option) does not connect either. Where a managed or served source sets it, the connectors that the desktop app's Code tab hands to a session do not connect either, from the app version that shows them as turned off. Any-source-true wins: a project can opt out, but a project-level false cannot override a user… |  |
| `skillOverrides` | record<string, enum: "on" \| "name-only" \| "user-invocable-only" \| "off"> | Per-skill listing overrides keyed by skill name. "name-only" lists the skill without its description; "user-invocable-only" hides it from the model but keeps /name; "off" hides it from both. Absent = on. |  |
| `disableBundledSkills` | boolean | Disable the skills and workflows that ship with Claude Code: bundled skills and workflows are removed entirely; built-in slash commands stay typable but are hidden from the model. Plugins, .claude/skills/, and .claude/commands/ are unaffected. Equivalent to CLAUDE_CODE_DISABLE_BUNDLED_SKILLS=1. |  |
| `disableDirectMcpSkills` | boolean | When true in managed settings, Claude Code lists and loads no skill of an MCP server that it connects to directly, reads no listed file of a loaded one, and lists no directory of the server. On the Team and Enterprise plans these skills are off unless an administrator sets it to false. Connectors that Claude Code reaches through Anthropic keep their skills, and each server keeps its tools. In a user, project or local settings file it has no effect. |  |
| `managedMcpServers` | record<string, MCP server entry (.mcp.json shape; only type "http" or "sse")> | MCP servers the organization provides to every user, keyed by server name, each with the .mcp.json entry shape; only "http" and "sse" servers are accepted (nothing that names a program to run, no ${VAR} references). Honored from managed settings only; users cannot remove them, deniedMcpServers still applies, and they need no allowedMcpServers entry. Not read in Claude Desktop's Code tab on a third-party deployment or in Cowork sessions, where Claude Desktop supplies and locks the session's MCP s… | Honored from managed settings only; users cannot remove them, deniedMcpServers still applies, and they need no allowedMcpServers entry. |
| `allowedMcpServers` | array<array<{serverName?\|serverCommand?\|serverUrl?}> (exactly one per entry)> | Enterprise allowlist of the MCP servers users may use. Governs servers users add (user, project and local config, --mcp-config, agent frontmatter, plugins, claude.ai connectors); servers the organization itself delivers (managedMcpServers, and managed-mcp.json entries with no ${VAR} in their command, args, url or header values) are allowed without being listed; a managed-mcp.json entry with ${VAR} in any of those must match this list. An entry found only in a project's .claude/settings.json or .… |  |
| `deniedMcpServers` | array<array<{serverName?\|serverCommand?\|serverUrl?}> (exactly one per entry)> | Enterprise denylist of MCP servers that are explicitly blocked. If a server is on the denylist, it will be blocked across all scopes including enterprise. An entry found only in a project's .claude/settings.json or .claude/settings.local.json does not apply to a server the organization provides (managed-mcp.json, managedMcpServers, or a plugin that managed settings list in enabledPlugins). Denylist takes precedence over allowlist - if a server is on both lists, it is denied. In the Claude deskto… |  |
| `hooks` | record<HookEvent, array<{matcher?: string, hooks: array<HookCommand>}>> (see hooks notes) | Custom commands to run before/after tool executions |  |
| `worktree` | object | Git worktree configuration: the CLI --worktree flag, EnterWorktree and agent isolation, plus the location Claude Code Desktop uses for SSH-session worktrees on this machine. |  |
| `worktree.symlinkDirectories` | array<string> | Directories to symlink from main repository to worktrees to avoid disk bloat. Must be explicitly configured - no directories are symlinked by default. Common examples: "node_modules", ".cache", ".bin" |  |
| `worktree.sparsePaths` | array<string> | Directories to include when creating worktrees, via git sparse-checkout (cone mode). Dramatically faster in large monorepos — only the listed paths are written to disk. |  |
| `worktree.baseRef` | enum: "fresh" \| "head" | Which ref new worktrees branch from. 'fresh' (default) branches from origin/<default-branch> for a clean tree. 'head' branches from your current local HEAD so unpushed commits and feature-branch state are present. Applies to --worktree, EnterWorktree, and agent isolation. |  |
| `worktree.bgIsolation` | enum: "worktree" \| "none" | Isolation mode for background sessions in this repo. 'worktree' (default) blocks Edit/Write in the main checkout until EnterWorktree is called. 'none' lets background jobs edit the working copy directly. |  |
| `worktree.location` | string | Directory under which Claude Code Desktop creates the worktrees of SSH sessions that run on this machine (an absolute path or one starting with ~/), instead of <project>/.claude/worktrees. Read by the desktop app from the SSH host user settings; a location chosen in the desktop app's SSH connection settings takes precedence. The CLI (--worktree, EnterWorktree, agent isolation) does not read it yet. |  |
| `disableAllHooks` | boolean | Disable all hooks and statusLine execution: the hooks defined in settings files and by installed plugins. Features built into Claude Code are not hooks in this sense and keep working; each has its own switch. |  |
| `disableReplyCheck` | boolean | Disable the reply check in Claude Tag sessions on a self-hosted runner. The check re-prompts Claude, at most four times a turn, when a turn ends without a call to one of Claude Tag's reply tools. It is not a hook, so disableAllHooks does not affect it. Disabling it also stops two messages to Claude that Anthropic's service can request for such a session: a nudge after a long stretch of work with no visible update, and a reminder added to prompts. Claude Code's built-in reminder to give progress … | Everywhere else it is ignored and the check stays on. |
| `disableAgentView` | boolean | Disable agent view (`claude agents`, `--bg`, /background, the on-demand daemon). Typically set in managed settings. Equivalent to CLAUDE_CODE_DISABLE_AGENT_VIEW=1. | Typically set in managed settings. |
| `disableRemoteControl` | boolean | Disable Remote Control (claude.ai/code, `claude remote-control`, `--remote-control`/`--rc`, auto-start, and the in-session toggle). Typically set in managed settings. | Typically set in managed settings. |
| `disableWorkflows` | boolean | Disable the Workflows feature. Code Review on pull requests and /ultrareview run in Anthropic's cloud and are not stopped by this setting, except an /ultrareview that has to restart partway through. A machine that runs a review itself refuses it when that machine's own administrator set this, or CLAUDE_CODE_DISABLE_WORKFLOWS in an `env` block, in its managed settings (MDM, the managed-settings file or an administrator's policy helper). Set in the environment before Claude Code starts, CLAUDE_COD… |  |
| `disableArtifact` | boolean | Deprecated: use enableArtifact: false. Still honored — true turns Artifacts off; false is ignored. | Still honored — true turns Artifacts off; false is ignored. |
| `enableArtifact` | boolean | Turn Artifacts on or off. Off in any of managed, --settings, or user settings wins; project and local settings can only turn it off. Unset defaults to on once the feature is available. |  |
| `enableWorkflows` | boolean | Enable or disable the Workflows feature for this user. Unset = default by plan once the feature is available. |  |
| `workflowSizeGuideline` | enum: "unrestricted" \| "small" \| "medium" \| "large" | Advisory size guideline for the dynamic workflows Claude writes: "small" aims for fewer than 5 agents, "medium" fewer than 10, "large" fewer than 50, and "unrestricted" sends no guideline. Unset defaults to "medium", or "small" on Pro plans. A value here — including from managed settings — takes precedence over the "Dynamic workflow size" choice in /config, and that /config row is hidden while a settings file provides the key. This is a guideline, not an enforced limit. |  |
| `workflowKeywordTriggerEnabled` | boolean | Enable the "ultracode" keyword trigger: including the keyword in a prompt opts that turn into the Workflow tool. Set to false to disable the trigger. Default: true. |  |
| `disableSkillShellExecution` | boolean | Disable inline shell execution in skills and custom slash commands from user, project, or plugin sources. Commands are replaced with a placeholder instead of being run. |  |
| `disableWindowsBashCommandSplit` | boolean | Windows only. Set to true to keep every Bash command in a single argument to bash, so that endpoint security tools that match text in process command lines see it whole. Otherwise Claude Code may split a long command over several arguments. With true, a command of about 7,000 characters or more, or fewer if it is full of quotes, may reach bash cut short, and then usually fails with a syntax error. Only honored from managed settings; ignored in user, project, local and --settings sources. | Only honored from managed settings; ignored in user, project, local and --settings sources. |
| `defaultShell` | enum: "bash" \| "powershell" | Default shell for input-box ! commands. Defaults to 'bash' on all platforms (no Windows auto-flip). |  |
| `bashEditDiffEnabled` | boolean | Whether the Bash tool shows a diff of the files a Bash command changed (PostToolUse Bash hooks get the changed-file list in tool_response). Set to false to turn that off. Default: off, except in auto and bypassPermissions modes when the Bash tool handles file edits or the model's configuration turns it on. Only user, flag or policy settings can turn it on in other modes. |  |
| `bashOutputMaxChars` | integer positive | How many characters of a successful Bash or PowerShell command's output Claude receives inline (default 30000; values clamp to 4000-128000). Output past this is saved to a file and Claude receives a short preview plus the path. When set, this also replaces BASH_MAX_OUTPUT_LENGTH, which on its own only sizes the read-back window. |  |
| `taskOutputMaxChars` | integer positive | Deprecated: no longer has any effect (the TaskOutput tool was removed). Read a background task's output file with the Read tool instead. |  |
| `respondToBashCommands` | boolean | Whether Claude responds after an input-box ! bash command runs. Set to false to add the command output to context without a response. Default: true. |  |
| `allowManagedHooksOnly` | boolean | When true (and set in managed settings), only hooks from managed settings and from plugins that managed settings enable run. User, project, and local hooks and the hooks of plugins the user installed are ignored. Features built into Claude Code are not hooks in this sense and keep working. | When true (and set in managed settings), only hooks from managed settings and from plugins that managed settings enable run. User, project, and local hooks and the hooks of plugins the user installed are ignored. |
| `allowedHttpHookUrls` | array<string> | Allowlist of URL patterns that HTTP hooks may target. Supports * as a wildcard (e.g. "https://hooks.example.com/*"). When set, HTTP hooks with non-matching URLs are blocked. If undefined, all URLs are allowed. If empty array, no HTTP hooks are allowed. Arrays merge across settings sources (same semantics as allowedMcpServers). Where managed settings do not set this list, a list in any other settings file does not apply to hooks that managed settings define, or that come from a plugin they enable… |  |
| `httpHookAllowedEnvVars` | array<string> | Allowlist of environment variable names HTTP hooks may interpolate into headers. When set, each hook's effective allowedEnvVars is the intersection with this list. If undefined, no restriction is applied. Arrays merge across settings sources (same semantics as allowedMcpServers). Where managed settings do not set this list, a list in any other settings file does not apply to hooks that managed settings define, or that come from a plugin they enable from a local folder they name. |  |
| `allowManagedPermissionRulesOnly` | boolean | When true (and set in managed settings), permission rules from user, project, local, and --settings files and allow rules from --allowedTools are ignored; only managed settings can add allow rules through settings. The allowed-tools frontmatter of skills and custom commands from user, project, and --add-dir sources, and of plugins no managed setting vouches for, is ignored too. Plugins keep theirs only on an admin-backed channel: host-delivered --plugin-dir plugins (in Claude Desktop, only while… | When true (and set in managed settings), permission rules from user, project, local, and --settings files and allow rules from --allowedTools are ignored; only managed settings can add allow rules through settings. The allowed-tools frontmatter of skills and custom commands from user, project, and --add-dir sources, and of plugins no managed setting vouches for, is ignored too. |
| `allowManagedMcpServersOnly` | boolean | When true (and set in managed settings), allowedMcpServers is only read from managed settings. deniedMcpServers still merges from all sources, so users can deny servers for themselves, in user settings for a server the organization provides. Users can still add their own MCP servers, but only the admin-defined allowlist applies. In the Claude desktop app (v5.1231.0 or later), this key also covers local MCP servers added in the app, wherever the managed allowlist applies to them (see desktopMcpSe… | When true (and set in managed settings), allowedMcpServers is only read from managed settings. |
| `disableLocalMcpServers` | boolean | @internal When true in an administrator's managed settings (not HKCU or --managed-settings), a stdio MCP server, other than a managed-mcp.json entry with no variable in its command or arguments, loads only if the allowedMcpServers of the highest administrator source that sets one admits it. |  |
| `desktopMcpServersListScope` | string | Claude desktop app only. Where your allow list and deny list apply to MCP servers added in the Claude desktop app. "code" (default): Your allow list also governs MCP servers added in the Claude desktop app, in local Code tab sessions and the Artifact pane. "all": Same as "code". Your allow list and deny list also govern MCP servers in the app's config file (Settings > Developer > Edit config), in every tab (including Chat and Cowork) and when the app sends them to an SSH host. "off": Your allow … | Read only from managed settings. |
| `allowAllClaudeAiMcps` | boolean | When true (and set in managed settings), claude.ai cloud MCP connectors load alongside managed-mcp.json instead of being suppressed by its exclusive-control lockdown. Default off preserves the lockdown. Read from managed settings only. | When true (and set in managed settings), claude. Read from managed settings only. |
| `allowClaudeInChromeWithManagedMcp` | boolean | When true (and set in device managed settings: MDM, the managed-settings.json file, or a policy helper those configure), the built-in Claude in Chrome MCP server can run alongside managed-mcp.json instead of being blocked by its exclusive-control lockdown. deniedMcpServers and the organization's Claude in Chrome setting still block it. Default off preserves the lockdown. |  |
| `strictPluginOnlyCustomization` | boolean \| array<"skills"\|"agents"\|"hooks"\|"mcp"> | When set in managed settings, blocks non-plugin customization sources for the listed surfaces. Array form locks specific surfaces (e.g. ["skills", "hooks"]); `true` locks all four; `false` is an explicit no-op. Blocked: ~/.claude/{surface}/, .claude/{surface}/ (project), settings.json hooks, .mcp.json. NOT blocked: managed (policySettings) sources, plugin-provided customizations. Composes with strictKnownMarketplaces for end-to-end admin control — plugins gated by marketplace allowlist, everythi… | When set in managed settings, blocks non-plugin customization sources for the listed surfaces. |
| `statusLine` | object | Custom status line display configuration |  |
| `statusLine.type` | literal "command" |  |  |
| `statusLine.command` | string |  |  |
| `statusLine.padding` | number |  |  |
| `statusLine.refreshInterval` | number min(1) | Re-run the status line command every N seconds in addition to event-driven updates |  |
| `statusLine.hideVimModeIndicator` | boolean | Hide the built-in `-- INSERT --` / `-- VISUAL --` indicator below the prompt. Use this when your status line script renders `vim.mode` itself. |  |
| `prUrlTemplate` | string | URL template for PR links in the footer link badges and inline messages. The detected git PR is rendered as the first footer-link badge. Placeholders: {host} {owner} {repo} {number} {url}. Example: "https://reviews.example.com/{owner}/{repo}/pull/{number}" |  |
| `footerLinksRegexes` | array<{type:"regex", pattern, url, label?} (other variants preserved, skipped)> | Extra clickable footer badges that appear when a regex matches turn output (tool results and assistant responses). Read from user, flag, and managed settings only; ignored in project .claude/settings.json and local .claude/settings.local.json. At most 5 badges render; the oldest is displaced by newer matches and /clear removes them. Use to surface IDs printed by project CLIs as session links. | Read from user, flag, and managed settings only; ignored in project . |
| `subagentStatusLine` | object | Deprecated: still works, and will stop working in a future release. Custom per-subagent status line shown in the agent panel; receives row context as JSON on stdin |  |
| `subagentStatusLine.type` | literal "command" |  |  |
| `subagentStatusLine.command` | string |  |  |
| `enabledPlugins` | record<string, array<string> \| boolean \| undefined> | Enabled plugins using plugin-id@marketplace-id format. Example: { "formatter@anthropic-tools": true }. Only true turns on a marketplace plugin: a list of versions is accepted but leaves it off. Settings precedence is user < project < local < flag < policy, so to disable a plugin that project settings enable, set it to false in .claude/settings.local.json — setting false in ~/.claude/settings.json is overridden by the project. |  |
| `prependPlugins` | array<string> | Managed plugins (plugin@marketplace ids that managed enabledPlugins sets true) whose hooks run first, outermost, in the listed order: the first id listed sees every event before any other plugin and every result after it. Managed plugins from a local folder or a remote marketplace managed settings name, and not listed here or in appendPlugins, follow the listed ones; user, project and marketplace plugins come after those; then appendPlugins; then the built-in plugins. The bundled cc-plugin-sec-d… | Only honored from managed settings (or, on a machine with none, from user settings for your own plugins); ignored in project, local and --settings sources. |
| `appendPlugins` | array<string> | Managed plugins (plugin@marketplace ids that managed enabledPlugins sets true) whose hooks run last among plugins, innermost, in the listed order: the last id listed sits just above the built-in plugins and sees each event as every other plugin left it. Only honored from managed settings (or, on a machine with none, from user settings for your own plugins); ignored in project, local and --settings sources. | Only honored from managed settings (or, on a machine with none, from user settings for your own plugins); ignored in project, local and --settings sources. |
| `extraKnownMarketplaces` | record<string, {source: MarketplaceSource, installLocation?: string, autoUpdate?: boolean, pluginDigests?(deprecated)}> | Additional marketplaces to make available for this repository. Typically used in repository .claude/settings.json to ensure team members have required plugin sources. |  |
| `additionalMarketplaces` | record<string, {source: MarketplaceSource, installLocation?: string, autoUpdate?: boolean, pluginDigests?(deprecated)}> | Alias for extraKnownMarketplaces: this key is read exactly as if it were spelled extraKnownMarketplaces. Do not set both in one file — if both appear, this key is ignored with a warning. Claude Code may rewrite this key as extraKnownMarketplaces when it updates the file. Clients older than this alias ignore it, so prefer extraKnownMarketplaces while older Claude Code versions still share the same settings. | Do not set both in one file — if both appear, this key is ignored with a warning. |
| `strictKnownMarketplaces` | array<marketplace source (discriminated on "source": url\|github\|git\|npm\|file\|directory\|skills-dir\|settings\|hostPattern\|pathPattern...)> | Enterprise strict list of allowed marketplace sources. When set in managed settings, ONLY these sources can be added as marketplaces. Entries match exactly, except that a github entry may use the owner-wildcard form {"source":"github","repo":"owner/*"} to allow every repository under that owner. The check happens BEFORE downloading, so blocked sources never touch the filesystem. Note: this is a policy gate only — it does NOT register marketplaces. To pre-register allowed marketplaces for users, … | When set in managed settings, ONLY these sources can be added as marketplaces. |
| `allowedMarketplaces` | array<marketplace source (discriminated on "source": url\|github\|git\|npm\|file\|directory\|skills-dir\|settings\|hostPattern\|pathPattern...)> | Alias for strictKnownMarketplaces (managed settings only): this key is read exactly as if it were spelled strictKnownMarketplaces. Do not set both in one file — if both appear, this key is ignored with a warning. Clients older than this alias ignore it, so keep using strictKnownMarketplaces when the allowlist must also bind older Claude Code versions. | Alias for strictKnownMarketplaces (managed settings only): this key is read exactly as if it were spelled strictKnownMarketplaces. Do not set both in one file — if both appear, this key is ignored with a warning. |
| `blockedMarketplaces` | array<marketplace source or {source:"pluginDirectory"}> | Enterprise blocklist of marketplace sources. When set in managed settings, these sources are blocked from being added as marketplaces. Entries match exactly, except that a github entry may use the owner-wildcard form {"source":"github","repo":"owner/*"} to block every repository under that owner, and an entry naming a branch or tag in `ref` also blocks every full commit id in that repository. The check happens BEFORE downloading, so blocked sources never touch the filesystem. | When set in managed settings, these sources are blocked from being added as marketplaces. |
| `disableCommandPluginSources` | boolean | Controls the `command` plugin source, whose plugin directory is produced by running a marketplace-declared command on this machine. true: command-sourced plugins are never installed, updated, or re-resolved (the command never runs). false: explicitly allowed. Unset: follows allowManagedHooksOnly — an org that restricts hook execution to managed settings gets command sources disabled too. Only honored from managed settings. | Only honored from managed settings. |
| `disableSideloadFlags` | boolean | When true (and set in managed settings), rejects the --plugin-dir, --plugin-url, --agents, and non-sdk --mcp-config CLI flags at startup. Closes the CLI-flag bypass of strictKnownMarketplaces. Pair with allowedMcpServers for per-server MCP control; this setting does not gate other MCP entry points (SDK setMcpServers, claude mcp add, .mcp.json). Also blocks surfaces that spawn the CLI with these flags internally (see settings documentation). Only honored from managed settings; ignored in user/pro… | When true (and set in managed settings), rejects the --plugin-dir, --plugin-url, --agents, and non-sdk --mcp-config CLI flags at startup. Only honored from managed settings; ignored in user/project/local settings. |
| `pluginSuggestionMarketplaces` | array<string> | Marketplace names whose plugins may surface as contextual install suggestions (relevance-based tips). No marketplace-declared suggestions surface without this allowlist; the built-in tips for Anthropic's own plugins are unaffected. Only honored when set in managed settings (policy scope); the key is ignored in user, project, and local settings. A name only takes effect when the marketplace is registered on the machine AND its registered source is also declared in managed settings, either as the … | Only honored when set in managed settings (policy scope); the key is ignored in user, project, and local settings. A marketplace registered from a different source under an allowlisted name is ignored. |
| `forceLoginMethod` | enum: "claudeai" \| "console" \| "gateway" | Force a specific login method: "claudeai" for a Claude subscription (individual, Team, or Enterprise plans), "console" for Console billing, "gateway" for the Cloud gateway OIDC device flow |  |
| `forceLoginGatewayUrl` | string min(1) | Cloud gateway URL to pre-fill during login, alongside forceLoginMethod: "gateway". Honored from admin-controlled managed settings (MDM / managed-settings.json / policy helper) and, on a machine with none of those, from your own user settings; ignored in project, local, flag, and remote-delivered settings. | Honored from admin-controlled managed settings (MDM / managed-settings. json / policy helper) and, on a machine with none of those, from your own user settings; ignored in project, local, flag, and remote-delivered settings. |
| `gatewayInternalNetworks` | array<string> | IPv4 CIDR blocks (at most 4, each /8 to /32, not overlapping) your Cloud gateway sits in: the public block your organization numbers its internal network from, which lets /login reach a gateway there. A block must lie entirely outside private space, where /login accepts a gateway without this key. /login accepts a gateway inside a listed block over a direct connection only, and only when this machine's own address on that connection is inside the same block, so /login must happen from a machine … | Honored only from admin-controlled managed settings (MDM / managed-settings. json / policy helper); ignored in user, project, and remote-delivered settings. |
| `parentSettingsBehavior` | enum: "first-wins" \| "merge" | Controls whether the SDK parent tier (Options.managedSettings / --managed-settings) layers under this admin tier. "first-wins" (the default, except in a gateway session Claude Desktop's Code tab launched, where "merge" is): parent is dropped — admin tiers are the only policy source. "merge": parent's restrictive-only-filtered settings union under the admin winner. Has no effect when no admin tier exists (parent applies as the sole policy tier, still filtered restrictive-only). |  |
| `managedSourcesBehavior` | enum: "first-wins" \| "merge" | Controls how the managed settings sources compose. "first-wins" (default): the highest-priority source present (server-managed > MDM (managed plist / HKLM) > managed-settings.json) is the managed tier alone. "merge": every present source deep-merges with fixed precedence server-managed > MDM > managed-settings.json — scalars take the highest source's value (a restrictive boolean or enum — the allowManaged*Only locks, the disable* switches, the sandbox lock family — takes the strictest value any … | Honored only from the highest-priority source present; enable it only when every lower source is admin-controlled, since lower sources then contribute entries such as permissions. |
| `forceLoginOrgUUID` | string (UUID, normalized) \| array<string (UUID, normalized)> | Organization UUID to require for OAuth login. Accepts a single UUID string or an array of UUIDs (any one is permitted). When set in managed settings, login fails if the authenticated account does not belong to a listed organization. | When set in managed settings, login fails if the authenticated account does not belong to a listed organization. |
| `allowNestedModelAccessUnderForceLogin` | boolean | Self-hosted runner hosts only. Set to true to let a Claude Code started by a runner session's command use the runner's model access (--nested-model-access) when this machine's managed settings set forceLoginOrgUUID or forceLoginMethod. It asks the runner which organization the session owner's sign-in belongs to, and stops if the pin does not permit it or the runner does not answer. Without this key it is left signed out. Any program on the machine can pretend to be the runner, so with this key t… | Honored only from this machine's own administrator sources (MDM, the managed settings file, or a policy helper that they name); ignored in server-managed, user, project, local and --settings sources. |
| `allowedProviders` | array<enum: "anthropic" \| "customEndpoint" \| "bedrock" \| "vertex" \| "foundry" \| "anthropicAws" \| "mantle" \| "gateway"> | Managed settings only (managed-settings.json, MDM, or server-managed). The API providers Claude Code may use on this machine: "anthropic" (the Anthropic API on Anthropic's own host, via a claude.ai or Console sign-in or an API key; pair it with forceLoginMethod / forceLoginOrgUUID to require a sign-in), "bedrock", "vertex", "foundry", "anthropicAws", "mantle" (each meaning that provider's own service: its regional, FIPS, private-endpoint and sovereign-cloud hosts), "customEndpoint" (the Anthropi… | Managed settings only (managed-settings. |
| `allowedAdminConsoleOrgUUIDs` | string \| array<string> | @internal Organization UUID, or an array of UUIDs, whose admin console settings this computer takes when a person signs in to that organization. An organization sign-in to any other organization is refused, and an empty or invalid value names none. Unlike forceLoginOrgUUID, it refuses no API key, auth token or apiKeyHelper (forceLoginMethod still does) and does not limit claude.ai or Console logins. Signed server-managed settings from an organization outside the list supply no MCP servers in any… | Only honored from this computer's own managed settings (MDM or the managed-settings file, whichever has priority); ignored in server-managed, user, project and local settings. |
| `forceRemoteSettingsRefresh` | boolean | When set in managed settings, the CLI blocks startup until remote managed settings are freshly fetched, and exits if the fetch fails |  |
| `otelHeadersHelper` | string | Path to a script that outputs OpenTelemetry headers |  |
| `outputStyle` | string | Controls the output style for assistant responses |  |
| `viewMode` | enum: "default" \| "verbose" \| "focus" | Default transcript view mode on startup |  |
| `language` | string | Preferred language for Claude responses and voice dictation (e.g., "japanese", "spanish") |  |
| `skipWebFetchPreflight` | boolean | Skip the WebFetch blocklist check for enterprise environments with restrictive security policies |  |
| `sandbox` | object (see sandbox.* rows) | Sandbox configuration (no top-level describe text in the bundle) |  |
| `sandbox.enabled` | boolean | Run Bash commands inside the sandbox. Default: false. <sandbox-lock note> |  |
| `sandbox.failIfUnavailable` | boolean | Exit with an error at startup if sandbox.enabled is true but the sandbox cannot start (missing dependencies or unsupported platform). When false (default), a warning is shown and commands run unsandboxed. Intended for managed-settings deployments that require sandboxing as a hard gate. A Claude Code on the web, scheduled-task or Cowork cloud session (Anthropic's cloud container, which has no command sandbox) starts anyway with a warning: the container isolates it, and the sandbox.filesystem and … |  |
| `sandbox.autoAllowBashIfSandboxed` | boolean | macOS and Linux/WSL only: approve a Bash command that will run inside the sandbox without a permission prompt, unless a deny rule, a command-specific ask rule or a safety check stops it. Default: false, so sandboxed commands go through the same permission flow as any other command. Has no effect on native Windows. |  |
| `sandbox.allowUnsandboxedCommands` | boolean | Allow commands to run outside the sandbox via the dangerouslyDisableSandbox parameter. When false, the dangerouslyDisableSandbox parameter is completely ignored and all commands must run sandboxed. Default: true. A false in managed, --settings or user settings holds whatever ${Ee} say (false there still applies). |  |
| `sandbox.network` | object (see sandbox.network.* rows) |  |  |
| `sandbox.network.allowedDomains` | array<string> | Domains sandboxed commands may reach without a prompt (wildcards such as *.example.com supported). Merged with WebFetch(domain:…) allow rules and across settings sources. <sandbox-lock note> With network.allowManagedDomainsOnly, only managed settings supply it. |  |
| `sandbox.network.deniedDomains` | array<string> | Domains that are always blocked, even if matched by allowedDomains. Supports the same wildcard syntax as allowedDomains. Merged from all settings sources regardless of allowManagedDomainsOnly. |  |
| `sandbox.network.strictAllowlist` | boolean | When true, the sandbox runtime deterministically denies hosts not in allowedDomains instead of prompting. Enforced for sandboxed commands only — in-process tools such as WebFetch are not gated by this setting. Only honored from user, managed/policy, or CLI (--settings) settings — ${Ee} are ignored, and while it is on their allowedDomains and WebFetch(domain:…) allow rules are left out of the allowlist. | Only honored from user, managed/policy, or CLI (--settings) settings — ${Ee} are ignored, and while it is on their allowedDomains and WebFetch(domain:…) allow rules are left out of the allowlist. |
| `sandbox.network.allowManagedDomainsOnly` | boolean | When true (and set in managed settings), only allowedDomains and WebFetch(domain:...) allow rules from managed settings are respected. User, project, local, and flag settings domains are ignored. Denied domains are still respected from all sources. | When true (and set in managed settings), only allowedDomains and WebFetch(domain:. User, project, local, and flag settings domains are ignored. |
| `sandbox.network.allowUnixSockets` | array<string> | macOS only: Unix socket paths to allow. Ignored on Linux (seccomp cannot filter by path). Merged across settings sources. <sandbox-lock note> |  |
| `sandbox.network.allowAllUnixSockets` | boolean | If true, allow all Unix sockets (disables blocking on both platforms). <sandbox-lock note> |  |
| `sandbox.network.allowLocalBinding` | boolean | macOS only: If true, sandboxed commands can bind to localhost ports. <sandbox-lock note> |  |
| `sandbox.network.allowMachLookup` | array<string> | macOS only: Additional XPC/Mach service names to allow looking up. Supports trailing-wildcard prefix matching (e.g., "com.apple.CoreSimulator.*"). Needed for tools that communicate via XPC such as the iOS Simulator or Playwright. Each entry lets sandboxed commands reach services outside the sandbox, and the sandbox does not confine what those services do for them. Merged across settings sources. <sandbox-lock note> |  |
| `sandbox.network.httpProxyPort` | number | Local TCP port of your own HTTP proxy for sandboxed traffic, used instead of the proxy Claude Code runs. <sandbox-lock note> |  |
| `sandbox.network.socksProxyPort` | number | Local TCP port of your own SOCKS5 proxy for sandboxed traffic, used instead of the proxy Claude Code runs. <sandbox-lock note> |  |
| `sandbox.network.tlsTerminate` | object | [EXPERIMENTAL] Enable in-process TLS termination so the per-request filter can see HTTPS request bodies. Provide a CA cert+key, or omit both to have sandbox-runtime generate an ephemeral one for the session. On native Windows an ephemeral CA cannot pass the sandbox trust check, so omitting the paths uses a persistent CA managed by the sandbox runtime (set up and trusted via /sandbox install); configured paths are passed to the sandbox runtime verbatim, which rejects a bad or incomplete pair at s… | Only honored from user, managed/policy, or CLI (`--settings`) settings — project settings (. json) are ignored. |
| `sandbox.network.tlsTerminate.caCertPath` | string min(1) |  |  |
| `sandbox.network.tlsTerminate.caKeyPath` | string min(1) |  |  |
| `sandbox.filesystem` | object (see sandbox.filesystem.* rows) |  |  |
| `sandbox.filesystem.allowWrite` | array<string> | Additional paths to allow writing within the sandbox. Merged with paths from Edit(...) allow permission rules. <sandbox-lock note> |  |
| `sandbox.filesystem.denyWrite` | array<string> | Additional paths to deny writing within the sandbox. Merged with paths from Edit(...) deny permission rules. |  |
| `sandbox.filesystem.denyRead` | array<string> | Additional paths to deny reading within the sandbox. Merged with paths from Read(...) deny permission rules. |  |
| `sandbox.filesystem.allowRead` | array<string> | Paths to re-allow reading within denyRead regions. Takes precedence over denyRead for matching paths. <sandbox-lock note> |  |
| `sandbox.filesystem.allowManagedReadPathsOnly` | boolean | When true (set in managed settings), only allowRead paths from policySettings are used. | When true (set in managed settings), only allowRead paths from policySettings are used. |
| `sandbox.filesystem.disabled` | boolean | macOS and Linux/WSL only: skip filesystem isolation entirely while keeping network and seccomp isolation. Ignored on native Windows, where the sandboxed process runs as a separate user with no inherent rights, so skipping the filesystem rules would withhold every access grant rather than loosen them — filesystem isolation stays on there. Sandboxed commands get unrestricted read/write access to the host filesystem; network egress is still confined to network.allowedDomains. Intended for deploymen… | Only honored from user, managed/policy, or CLI (`--settings`) settings — project settings (. json) are ignored. |
| `sandbox.credentials` | object (see sandbox.credentials.* rows) |  |  |
| `sandbox.credentials.files` | array<{path, mode:"deny"\|"mask", extract?, onExtractNoMatch?:"warn"\|"deny"\|"error", decode?:"jwt", maskClaims?, injectHosts?...}> | Credential files or directories to protect. `deny` blocks reads inside the sandbox; `mask` substitutes a sentinel inside the sandbox (whole-file, or per-`extract` capture) and injects the real value at the proxy. On macOS and Windows `mask` degrades to `deny`. |  |
| `sandbox.credentials.envVars` | array<{name, mode:"deny"\|"mask", extract?, onExtractNoMatch?, decode?:"jwt", maskClaims?, injectHosts?...}> | Environment variables to protect. `deny` unsets the variable for sandboxed commands; `mask` substitutes a sentinel inside the sandbox and injects the real value at the proxy. |  |
| `sandbox.credentials.allowPlaintextInject` | boolean | Allow sentinel→real substitution on the plain-HTTP proxy path. Defaults to false: without TLS termination the upstream identity is unverified and the credential travels in cleartext. Set only for trusted-network test fixtures. Only honored from user, managed/policy, or CLI (`--settings`) settings — project settings (.claude/settings.json and .claude/settings.local.json) are ignored. | Only honored from user, managed/policy, or CLI (`--settings`) settings — project settings (. json) are ignored. |
| `sandbox.credentials.awsPairs` | array<{accessKeyIdVar, secretAccessKeyVar, sessionTokenVar?}> | Explicit groupings of masked env vars into AWS credential pairs for SigV4 re-signing, for non-standard variable names. The conventional AWS_ACCESS_KEY_ID / AWS_SECRET_ACCESS_KEY / AWS_SESSION_TOKEN trio is paired automatically when masked. Only honored from user, managed/policy, or CLI (`--settings`) settings — project settings (.claude/settings.json and .claude/settings.local.json) are ignored. A member is only usable when its env var is forwarded as a whole-value `mask` entry (an entry carryin… | Only honored from user, managed/policy, or CLI (`--settings`) settings — project settings (. json) are ignored. |
| `sandbox.credentials.sigv4` | {streaming?, presigned?, sigv4a?: "deny"\|"passthrough"} | Policies for AWS SigV4 request shapes the proxy cannot re-sign (streaming, presigned, sigv4a) when they reference a masked credential pair: `deny` (default) or `passthrough`. Only honored from user, managed/policy, or CLI (`--settings`) settings — project settings (.claude/settings.json and .claude/settings.local.json) are ignored. | Only honored from user, managed/policy, or CLI (`--settings`) settings — project settings (. json) are ignored. |
| `sandbox.windows` | object | @internal Settings of the sandbox on native Windows. |  |
| `sandbox.windows.backend` | enum: "sandboxuser" \| "mxc" | Windows only: how sandboxed commands are confined. There is no default: until it is set, sandboxed commands are refused. "sandboxuser" runs them as the dedicated sandbox account that the sandbox set-up creates. "mxc" runs them in a Microsoft eXecution Container (BaseContainer) through the MXC SDK, with no install step; experimental. Managed settings decide over --settings, and --settings over user settings. On "mxc" only the PowerShell tool is enabled and Bash commands are refused (MXC cannot ru… | Read from user, managed/policy or --settings settings only; a value in ${Ee} is ignored. |
| `sandbox.ignoreViolations` | record<string, array<string>> | Sandbox violations to leave unreported: a map of command patterns ("*" for every command) to the filesystem paths whose violations are ignored. Merged across settings sources. <sandbox-lock note> | Sandbox violations to leave unreported: a map of command patterns ("*" for every command) to the filesystem paths whose violations are ignored. |
| `sandbox.enableWeakerNestedSandbox` | boolean | Linux only: Run without the fresh /proc mount, for hosts such as unprivileged Docker containers that cannot create one. **Reduces security** — the host /proc stays readable by sandboxed commands. Default: false. <sandbox-lock note> |  |
| `sandbox.allowNestedUserNamespaces` | boolean | Linux/WSL only: Let sandboxed commands create user namespaces of their own, which the sandbox refuses by default. Needed by tools that sandbox themselves that way, such as Chromium's and Electron's sandbox, a nested bubblewrap, and `unshare`. **Removes code-execution isolation** — in any folder a hostile command may write, it can then bypass filesystem.denyWrite, filesystem.denyRead, credentials.files entries and the paths the sandbox always write-protects (such as .claude/settings.json, git hoo… | Only honored from user, managed/policy, or CLI (--settings) settings — true from ${Ee} is ignored (false there still applies). |
| `sandbox.enableWeakerNetworkIsolation` | boolean | macOS only: Allow access to com.apple.trustd.agent in the sandbox. Needed for Go-based CLI tools (gh, gcloud, terraform, etc.) to verify TLS certificates when using httpProxyPort with a MITM proxy and custom CA. **Reduces security** — opens a potential data exfiltration vector through the trustd service. Default: false. <sandbox-lock note> |  |
| `sandbox.allowAppleEvents` | boolean | macOS only: Allow sandboxed commands to send Apple Events (and look up the appleeventsd Mach service). Needed for `open`, `osascript`, and browser-based auth flows that open URLs. **Removes code-execution isolation** — sandboxed commands can launch other applications unsandboxed with no user prompt, and can script running apps (e.g. Terminal) subject to the user's per-app TCC automation consent. Only honored from user, managed/policy, or CLI (--settings) settings — project settings (.claude/sett… | Only honored from user, managed/policy, or CLI (--settings) settings — project settings (. json) are ignored. |
| `sandbox.excludedCommands` | array<string> | Command patterns (Bash permission-rule syntax) for commands to run outside the sandbox. An entry takes a call out of the sandbox only when every command in the call matches an entry: in a Bash pipe or a chain such as `a && b`, each part needs its own match. Some calls stay sandboxed whatever the entries, such as one with a `cd`, a command substitution, or a redirect other than a file-descriptor duplication like `2>&1`, a heredoc included. A convenience, not a security boundary: excluded commands… |  |
| `sandbox.allowManagedExcludedCommandsOnly` | boolean | @internal When true (and set in managed settings), only excludedCommands entries from managed settings count. Entries in user, project, local and --settings sources are ignored, and /sandbox exclude is refused. It neither turns the sandbox on nor closes dangerouslyDisableSandbox: set enabled to true and allowUnsandboxedCommands to false beside it. | @internal When true (and set in managed settings), only excludedCommands entries from managed settings count. Entries in user, project, local and --settings sources are ignored, and /sandbox exclude is refused. |
| `sandbox.ripgrep` | object | Custom ripgrep configuration for bundled ripgrep support. Only honored from user, managed/policy, or CLI (--settings) settings — project settings (.claude/settings.json and .claude/settings.local.json) are ignored. | Only honored from user, managed/policy, or CLI (--settings) settings — project settings (. json) are ignored. |
| `sandbox.ripgrep.command` | string |  |  |
| `sandbox.ripgrep.args` | array<string> |  |  |
| `sandbox.bwrapPath` | string | Linux/WSL only: Absolute path to the bwrap (bubblewrap) binary. Overrides auto-detection via PATH. Only honored from admin-controlled managed settings. | Only honored from admin-controlled managed settings. |
| `sandbox.socatPath` | string | Linux/WSL only: Absolute path to the socat binary used for the sandbox network proxy. Overrides auto-detection via PATH. Only honored from admin-controlled managed settings. | Only honored from admin-controlled managed settings. |
| `feedbackSurveyRate` | number min(0) max(1) | Probability (0–1) that the session quality survey appears when eligible. 0.05 is a reasonable starting point. |  |
| `feedbackDrafts` | enum: "notify" \| "quiet" \| "off" | Model-drafted feedback (the SendFeedback tool). "notify" (default) shows a one-line notice when a draft is queued; "quiet" shows only the footer counter; "off" disables the tool entirely so drafts are never queued. |  |
| `spinnerTipsEnabled` | boolean | Whether to show tips in the spinner |  |
| `clawdFileProgressEnabled` | boolean | @internal Whether to show Clawd, Claude Code's mascot, carrying the file on the progress line when a file goes to or from a connector |  |
| `spinnerVerbs` | object | Customize spinner verbs. mode: "append" adds verbs to defaults, "replace" uses only your verbs. |  |
| `spinnerVerbs.mode` | enum: "append" \| "replace" |  |  |
| `spinnerVerbs.verbs` | array<string> |  |  |
| `spinnerTipsOverride` | object | Add your organization's own tips to the spinner tip rotation. tips: strings or {id, text, cooldownSessions?, priority?} objects; tipsFile: a JSON file of the same; label: prefix shown before your tips; excludeDefault: if true, only show your tips (default: false). |  |
| `spinnerTipsOverride.excludeDefault` | boolean |  |  |
| `spinnerTipsOverride.tips` | array<string \| {id,text,cooldownSessions?,priority?}> |  |  |
| `spinnerTipsOverride.tipsFile` | string | Absolute or ~/ local path to a JSON file holding an array of tips (same shapes as `tips`); honored from user, --settings and on-disk managed settings only. Read once per CLI process (restart to pick up edits). | Absolute or ~/ local path to a JSON file holding an array of tips (same shapes as `tips`); honored from user, --settings and on-disk managed settings only. |
| `spinnerTipsOverride.label` | string | Prefix shown before your tips in the spinner (default "Tip") |  |
| `syntaxHighlightingDisabled` | boolean | Whether to disable syntax highlighting in diffs |  |
| `maxProseWidth` | integer min(40) | Maximum width, in terminal columns, of the prose in Claude's responses (paragraphs, headings, lists, blockquotes). In a wider terminal the prose wraps at this width while tables and code blocks keep the full width; only the display wraps, the response text itself gains no line breaks. Minimum 40. Unset (the default) uses the full terminal width. |  |
| `spellcheck` | object | Underline misspelled words in the prompt input as you type, using an installed ${J8t.slice(0,-1).join(", ")} or ${J8t.at(-1)} (off unless "enabled" is true; does nothing if none is installed). Read from user, flag and managed settings only (the whole block from the highest-precedence of those applies); ignored in project .claude/settings.json and .claude/settings.local.json. | Read from user, flag and managed settings only (the whole block from the highest-precedence of those applies); ignored in project . |
| `spellcheck.enabled` | boolean | Turn on spell checking of the prompt input (default: false) |  |
| `spellcheck.checker` | string | Which spell checker to run: ${J8t.map((l)=>${l}).join(", ")}, or "auto" (default) for the first of those found on PATH |  |
| `spellcheck.language` | string | Dictionary to use, passed to the checker as-is (aspell --lang, hunspell -d, ispell -d), e.g. "en_GB"; names are checker-specific (letters, digits and _ - . , only). Default: the checker's own default |  |
| `spellcheck.color` | string | Color of misspelled words (they are also underlined): a terminal color name such as "red" or "magenta", "#rrggbb", "rgb(r,g,b)", "ansi256(n)" or "ansi:<name>". Default: the theme's error color |  |
| `terminalTitleFromRename` | boolean | Whether /rename updates the terminal tab title (defaults to true). Set to false to keep auto-generated topic titles. |  |
| `promptCacheTtl` | enum: "5m" \| "1h" | Prompt cache TTL for the main conversation (interactive, -p and SDK turns, plus the helpers that run inline with it): "5m" or "1h". Unset = automatic: 1 hour on a Claude subscription within its usage limits, 5 minutes on an API key, Bedrock, Vertex or Foundry. 1-hour cache writes are billed at a higher rate; the cache stays warm across longer breaks. The CLAUDE_CODE_PROMPT_CACHE_TTL environment variable takes precedence. |  |
| `subagentPromptCacheTtl` | enum: "5m" \| "1h" | Prompt cache TTL for everything outside the main conversation — subagents, workflows, background and helper requests: "5m" or "1h". Unset = automatic (5 minutes unless ENABLE_PROMPT_CACHING_1H=1). The CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL environment variable takes precedence. |  |
| `alwaysThinkingEnabled` | boolean | When false, thinking is disabled. When absent or true, thinking is enabled automatically for supported models. |  |
| `effortLevel` | enum: "low" \| "medium" \| "high" \| "xhigh" | Persisted effort level for supported models. |  |
| `maxEffortLevel` | enum: "low" \| "medium" \| "high" \| "xhigh" \| "max" | Maximum effort level. Anything above it (an /effort or /model pick, --effort, CLAUDE_CODE_EFFORT_LEVEL, a model default) is clamped to it, on every provider including Bedrock, Vertex and Foundry. Combines with an organization's per-model effort cap by taking the lower of the two; across settings files the lowest value wins, and modelSettings.<model>.maxEffortLevel replaces it per model. Enforced client-side: an effort supplied through CLAUDE_CODE_EXTRA_BODY is not clamped. |  |
| `modelSettings` | record<string, object> | Per-model settings keyed by canonical model name. |  |
| `modelSettings.<model>.effortLevel` | enum: "low" \| "medium" \| "high" \| "xhigh" | Persisted effort level for this model. |  |
| `modelSettings.<model>.maxEffortLevel` | enum: "low" \| "medium" \| "high" \| "xhigh" \| "max" | Maximum effort level for this model. Within one settings file it replaces the top-level maxEffortLevel for the model ("max" exempts it); across settings files the lowest applicable value wins. Keyed like effortLevel: the canonical model name also matches its dated, [1m], Bedrock and Vertex spellings. |  |
| `modelSettings.<model>.autoCompactWindow` | literal "auto" \| integer >= 100000 (invalid -> undefined) | Auto-compact window for this model, in tokens (at least 100000), or "auto" for the window tuned for the model. Within one settings file it replaces the top-level autoCompactWindow for the model. /autocompact saves here. The canonical model name as key also matches its dated, [1m], Bedrock and Vertex spellings. |  |
| `ultracode` | boolean | Enable ultracode for the session: standing dynamic-workflow orchestration at any effort level. Session-scoped — typically provided via --settings or the apply_flag_settings control request; interactive toggles never persist it. Requires workflows to be enabled and a model that supports ultracode. |  |
| `autoCompactWindow` | integer >= 100000 (invalid -> undefined) | Auto-compact window size |  |
| `advisorModel` | string | Advisor model for the server-side advisor tool. |  |
| `fastMode` | boolean | When true, fast mode is enabled. When absent or false, fast mode is off. On Vertex a saved value is ignored: use /fast each session. | On Vertex a saved value is ignored: use /fast each session. |
| `fastModePerSessionOptIn` | boolean | When true, fast mode does not persist across sessions. Each session starts with fast mode off. |  |
| `promptSuggestionEnabled` | boolean | When false, prompt suggestions are disabled. When absent or true, prompt suggestions are enabled. |  |
| `emojiCompletionEnabled` | boolean | When false, the :emoji: shortcode typeahead (the suggestion popup and the :name: inline replacement) is disabled. When absent or true, it is enabled. |  |
| `awaySummaryEnabled` | boolean | @internal When false, the session recap (shown when you return after being away for 5+ minutes) is disabled. When absent or true, recap is enabled. Hidden from public SDK types until external launch. |  |
| `responseComparisonEnabled` | boolean | @internal Set to false to stop Claude Code from showing two answers to one message and asking which is better. When absent or true, it may do so on some turns. Hidden from public SDK types until external launch. |  |
| `showClearContextOnPlanAccept` | boolean | When true, the plan-approval dialog offers a "clear context" option. Defaults to false. |  |
| `askUserQuestionTimeout` | enum: "60s" \| "5m" \| "10m" \| "never" | Idle time before Claude's questions in the terminal auto-continue with any answers selected so far. When unset, the terminal does not auto-continue. The Claude desktop and web apps show Claude's questions in their own interface and may move on from some unanswered ones after a wait the app sets. Claude is then told that nobody answered and uses its best judgment. In sessions that read this setting, only "never" stops the apps from moving on. Leaving it unset does not. Cloud sessions and Cowork t… | This setting is ignored in a project's settings files. |
| `dialogExpiry` | enum: "60s" \| "5m" \| "10m" \| "never" | Max time a permission/user dialog forwarded to a remote client stays parked awaiting an answer, and how long a HELD cross-session message awaits approval, before either resolves to its safe no-action default (cancelled / dropped-with-denial). Defaults to 5m to match the long-standing remote-dialog deadline; "never" disables the deadline. Local-only permission prompts (no remote client) are unaffected. The CLAUDE_CODE_USER_DIALOG_TIMEOUT_MS env var, when set, overrides this. Read from trusted sou… | Read from trusted sources only (never a checked-in repo settings file). |
| `agent` | string | Name of an agent (built-in or custom) to use for the main thread. Applies the agent's system prompt, tool restrictions, and model. |  |
| `modelProposedGoals` | enum: "auto" \| "alwaysAsk" \| "disabled" | @internal Controls the session goal tools (model-proposed goals). 'auto' (the default when absent) lets the model choose per proposal whether to ask for approval via its ask_user parameter; 'alwaysAsk' routes every model-proposed goal through the approval dialog; 'disabled' turns the tools off. Typing /goal works under every value. Unless disabled, the model can pause any active goal until the user's next message. Consent-affecting, so it is read from trusted sources only (user/policy/flag) — wo… | Consent-affecting, so it is read from trusted sources only (user/policy/flag) — workspace-resident project and local settings are ignored. |
| `companyAnnouncements` | array<string> | Company announcements to display at startup (one will be randomly selected if multiple are provided) |  |
| `pluginConfigs` | record<string, object> | Per-plugin configuration including MCP server user configs, keyed by plugin ID (plugin@marketplace format) |  |
| `pluginConfigs.<id>.mcpServers` | record<string, record<string, string \| number \| boolean \| array<string>>> | User configuration values for MCP servers keyed by server name |  |
| `pluginConfigs.<id>.options` | record<string, string \| number \| boolean \| array<string>> | Non-sensitive option values from plugin manifest userConfig, keyed by option name. Sensitive values go to secure storage instead. |  |
| `remote` | object | Cloud session configuration |  |
| `remote.defaultEnvironmentId` | string | Default environment ID to use for cloud sessions |  |
| `autoUpdatesChannel` | enum: "latest" \| "stable" \| "rc" | Release channel for auto-updates (latest or stable) |  |
| `minimumVersion` | string | Minimum version to stay on - prevents downgrades when switching to stable channel |  |
| `requiredMinimumVersion` | string | Minimum Claude Code version required to start. If the running version is older, Claude Code exits at startup with instructions to update. Only enforced from managed (policy) settings. | Only enforced from managed (policy) settings. |
| `requiredMaximumVersion` | string | Maximum Claude Code version allowed to start. If the running version is newer, Claude Code exits at startup with instructions to install an approved version. Only enforced from managed (policy) settings. | Only enforced from managed (policy) settings. |
| `downloadsMirrorUrl` | string | Anthropic-run mirror from which native installs download Claude Code releases (claude install, claude update, and auto-updates), instead of https://downloads.claude.ai. Must be exactly https://claude.fedstart.com/claude-downloads (Claude for Government). Any other value stops installs and updates with an error. CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC normally turns auto-updates off, but not with this mirror set. Only read from managed (policy) settings. | Only read from managed (policy) settings. |
| `plansDirectory` | string | Custom directory for plan files, relative to project root. If not set, defaults to ~/.claude/plans/ |  |
| `tui` | enum: "default" \| "fullscreen" | Terminal UI renderer. "fullscreen" uses the flicker-free alt-screen renderer with virtualized scrollback (equivalent to CLAUDE_CODE_NO_FLICKER=1). "default" uses the classic main-screen renderer. |  |
| `voice` | object | Voice mode settings (hold-to-talk / tap-to-toggle dictation) |  |
| `voice.enabled` | boolean |  |  |
| `voice.mode` | enum: "hold" \| "tap" | 'hold' (default): hold to talk. 'tap': tap to start, tap to stop+submit. |  |
| `voice.autoSubmit` | boolean | Submit the prompt when hold-to-talk is released (hold mode only) |  |
| `channelsEnabled` | boolean | Managed-org opt-in for channel notifications (MCP servers with the claude/channel capability pushing inbound messages). claude.ai Teams/Enterprise: default off. Console: default on unless managed settings exist. Set true to allow; users then select servers via --channels. |  |
| `allowedChannelPlugins` | array<{marketplace: string, plugin: string}> | Managed-org allowlist of channel plugins. When set, replaces the default Anthropic allowlist — admins decide which plugins may push inbound messages. Undefined falls back to the default. Requires channelsEnabled: true. |  |
| `prefersReducedMotion` | boolean | Reduce or disable animations for accessibility (spinner shimmer, flash effects, etc.) |  |
| `timeFormat` | enum: "auto" \| "12-hour" \| "24-hour" \| "24-hour-utc" \| string | Clock format for times shown in the UI: "auto" (default, follows the locale), "12-hour", "24-hour", "24-hour-utc" ("18:05Z"), or a strftime pattern such as "%H:%M" (any value containing "%"; other values read as "auto"). A pattern replaces the time everywhere; message timestamps show only the pattern, so include %Y-%m-%d for the date. /config offers the presets; a pattern is set here. |  |
| `timeZone` | string | IANA time zone for times shown in the UI, e.g. "UTC" or "Europe/Dublin". Default: the system time zone. An unknown name falls back to the system time zone. |  |
| `doneMeansMerged` | boolean | @internal When true, Claude keeps working until the PR is ready for you to merge, a cron/Monitor is armed to resume later, or it hands you a self-contained next step. |  |
| `totalTokensReminder` | enum: "off" \| "infinite" \| "fixed" \| "countdown" \| "padded-countdown" | @internal Emit a <total_tokens>N tokens left</total_tokens> block in the system prompt, after each tool result, and (when totalTokensReminderAfterUserTurn is on) after each regular user prompt. 'infinite' uses the literal value Infinite, 'fixed' uses 5000000, 'countdown' uses the live remaining context-window tokens, 'padded-countdown' counts down from totalTokensReminderBudget (re-anchoring to the full budget on each regular user prompt when totalTokensReminderAfterUserTurn is on — task-budget … |  |
| `totalTokensReminderBudget` | integer positive | @internal Starting budget (tokens) for totalTokensReminder 'padded-countdown' mode. Defaults to 15000000. Server-controlled via GrowthBook; env var CLAUDE_CODE_TOTAL_TOKENS_REMINDER_BUDGET overrides. |  |
| `totalTokensReminderAfterUserTurn` | boolean | @internal When true, emit the totalTokensReminder block after each regular user prompt and (for 'padded-countdown') re-anchor the task budget to the full configured value at the start of each user turn. When false, the reminder appears only in the system prompt and after each tool-result batch, and 'padded-countdown' counts down over the whole session. Defaults to on. Env var CLAUDE_CODE_TOTAL_TOKENS_REMINDER_AFTER_USER_TURN overrides; server-controlled via GrowthBook tengu_lapis_anchor_user_tur… |  |
| `autoMemoryEnabled` | boolean | Enable auto-memory for this project. When false, Claude will not read from or write to the auto-memory directory. |  |
| `autoMemoryDirectory` | string | Custom directory path for auto-memory storage. Supports ~/ prefix for home directory expansion. Ignored if set in projectSettings (checked-in .claude/settings.json) for security. When unset, defaults to ~/.claude/projects/<sanitized-cwd>/memory/. |  |
| `autoDreamEnabled` | boolean | Enable background memory consolidation (auto-dream). When set, overrides the server-side default. |  |
| `showThinkingSummaries` | boolean | Request API-side thinking summaries and show them in the conversation and in the transcript view (ctrl+o). Set explicitly to override the default for your install. |  |
| `skipDangerousModePermissionPrompt` | boolean | Whether the user has accepted the bypass permissions mode dialog |  |
| `skipWorkflowUsageWarning` | boolean | @internal Whether the user has accepted the multi-agent workflow usage warning. Until set, auto permission mode prompts before running a workflow. |  |
| `disableAutoMode` | enum: "disable" | Disable auto mode |  |
| `remoteTools` | object | @internal How this computer serves tool calls to cloud sessions |  |
| `remoteTools.allowUnattendedServing` | boolean | @internal When false in managed or user settings, a cloud session in auto mode may not run commands on this computer without a person approving each one, whatever consent the computer has given; a project, local or --settings value is ignored. Default: true. | @internal When false in managed or user settings, a cloud session in auto mode may not run commands on this computer without a person approving each one, whatever consent the computer has given; a project, local or --settings value is ignored. |
| `sshConfigs` | array<object> | SSH connection configurations for remote environments. Typically set in managed settings by enterprise administrators to pre-configure SSH connections for team members. | Typically set in managed settings by enterprise administrators to pre-configure SSH connections for team members. |
| `sshConfigs[].id` | string | Unique identifier for this SSH config. Used to match configs across settings sources. |  |
| `sshConfigs[].name` | string | Display name for the SSH connection |  |
| `sshConfigs[].sshHost` | string | SSH host in format "user@hostname" or "hostname", or a host alias from ~/.ssh/config |  |
| `sshConfigs[].sshPort` | integer | SSH port (default: 22) |  |
| `sshConfigs[].sshIdentityFile` | string | Path to SSH identity file (private key) |  |
| `sshConfigs[].startDirectory` | string | Default working directory on the remote host. Supports tilde expansion (e.g. ~/projects). If not specified, defaults to the remote user home directory. Can be overridden by the [dir] positional argument in `claude ssh <config> [dir]`. |  |
| `sshHostCommands` | unknown | SSH connections in Claude Desktop whose host comes from a command. A list of entries, each with `id`, `name` and `command`, and optionally `sshIdentityFile` and `startDirectory`. Desktop runs `command` on this computer when you create the connection or another host for it, not each time you connect. `command` is a program name or absolute path (single-quote a path with spaces), then plain arguments. Nothing else can be quoted. For pipes, variables or a leading `~`, use a script. On Windows, the … |  |
| `claudeMd` | string | CLAUDE.md-style instructions injected as organization-managed memory. Only honored from managed/policy settings. | Only honored from managed/policy settings. |
| `claudeMdExcludes` | array<string> | Glob patterns or absolute paths of CLAUDE.md files to exclude from loading. Patterns are matched against absolute file paths using picomatch. Only applies to User, Project, and Local memory types (Managed/policy files cannot be excluded). Examples: "/home/user/monorepo/CLAUDE.md", "**/code/CLAUDE.md", "**/some-dir/.claude/rules/**" |  |
| `pluginTrustMessage` | string | Custom message to append to the plugin trust warning shown before installation. Only read from policy settings (managed-settings.json / MDM). Useful for enterprise administrators to add organization-specific context (e.g., "All plugins from our internal marketplace are vetted and approved."). | Only read from policy settings (managed-settings. |
| `theme` | enum: "auto" \| "dark" \| "light" \| "light-daltonized" \| "dark-daltonized" \| "light-ansi" \| "dark-ansi" \| string | Color theme for the UI |  |
| `editorMode` | enum: "normal" \| "vim" | Key binding mode for the prompt input |  |
| `keybindingFlavor` | enum: "classic" \| "readline" | Deprecated: no longer has any effect. The prompt's word-editing keys always follow Bash (readline) conventions. |  |
| `vimInsertModeRemaps` | record<string, unknown> | Vim INSERT-mode key-sequence remaps, e.g. {"jj": "<Esc>"}. Each key is exactly two printable characters typed in sequence; "<Esc>" (return to NORMAL mode) is the only supported target. Applies when editorMode is "vim". |  |
| `verbose` | boolean | Show full tool output instead of truncated summaries |  |
| `preferredNotifChannel` | enum: "auto" \| "iterm2" \| "terminal_bell" \| "iterm2_with_bell" \| "kitty" \| "ghostty" \| "notifications_disabled" | Preferred OS notification channel |  |
| `autoCompactEnabled` | boolean | Automatically compact conversation when context fills |  |
| `precomputeCompactionEnabled` | boolean | Precompute the compaction summary in the background before it is needed. Only applies when auto-compact is on. |  |
| `precomputeArmTokens` | integer positive | @internal Read from the flag settings only, for a host that sends /compact below the automatic threshold: the main conversation starts its background compaction summary at this many tokens, when that is sooner than it would by itself, so that /compact finds it ready. Once the prompt cache has expired, that summary can also compact the conversation, unless idleCompaction is false. A window set below the billing boundary compacts without a background summary, and this does not change that. | @internal Read from the flag settings only, for a host that sends /compact below the automatic threshold: the main conversation starts its background compaction summary at this many tokens, when that is sooner than it would by itself, so that /compact finds it ready. |
| `autoCompactRaisedForLoad` | boolean | @internal Read from the flag settings only, in Claude Desktop's Code tab: true lets a conversation compact at twice what is still in each request after a summary (system prompt, tools, instruction files), where that is above its auto-compact threshold. | @internal Read from the flag settings only, in Claude Desktop's Code tab: true lets a conversation compact at twice what is still in each request after a summary (system prompt, tools, instruction files), where that is above its auto-compact threshold. |
| `autoCompactOfferAnswer` | object | @internal Read from the flag settings only, in Claude Desktop's Code tab: the person's answer to the app's offer of a lower auto-compact window, which Claude Code records on this computer. `tokens` is the window they chose or kept, and `at` is when they answered (epoch ms) | @internal Read from the flag settings only, in Claude Desktop's Code tab: the person's answer to the app's offer of a lower auto-compact window, which Claude Code records on this computer. |
| `autoCompactOfferAnswer.model` | string min(1) |  |  |
| `autoCompactOfferAnswer.choice` | enum: "accept" \| "keep" \| "undo" |  |  |
| `autoCompactOfferAnswer.tokens` | integer positive |  |  |
| `autoCompactOfferAnswer.at` | integer positive |  |  |
| `idleCompaction` | boolean | Set to false to stop Claude Code from compacting a long conversation while the session is idle, or before your first message when you resume one whose prompt cache has expired. Defaults to true. |  |
| `switchModelsOnFlag` | boolean | When safeguards flag a message, automatically switch to a different model to keep chatting. When off, your session will pause instead. |  |
| `autoContinueAtUsageLimit` | boolean | When a claude.ai usage limit stops your session, wait for the limit to reset and continue the task automatically. When off, the limit dialog offers the wait as a choice instead. |  |
| `autoScrollEnabled` | boolean | Auto-scroll the conversation view to bottom (fullscreen mode only) |  |
| `wheelScrollAccelerationEnabled` | boolean | Ramp mouse-wheel scroll speed during fast scrolls (fullscreen mode only) |  |
| `fileCheckpointingEnabled` | boolean | Snapshot files before edits so /rewind can restore them. In a session an SDK starts, only an administrator's false applies |  |
| `showTurnDuration` | boolean | Show "Cooked for Nm Ns" after each assistant turn |  |
| `showMessageTimestamps` | boolean | Stamp each message with its arrival time |  |
| `terminalProgressBarEnabled` | boolean | Emit OSC 9;4 progress sequences during long operations |  |
| `todoFeatureEnabled` | boolean | Enable the todo / task tracking panel |  |
| `teammateMode` | enum: "auto" \| "tmux" \| "iterm2" \| "in-process" | How spawned teammates execute (tmux, iterm2, in-process, auto) |  |
| `remoteControlAtStartup` | boolean | Start Remote Control bridge automatically each session |  |
| `remoteControl` | object | @internal Remote Control (`claude remote-control`) options |  |
| `remoteControl.shareHostProfile` | enum: "off" \| "basic" \| "full" | @internal What a Remote Control environment reports about this machine when it registers: 'off' reports nothing, 'basic' the OS, architecture and detected developer tools, 'full' also the names of MCP servers configured on this machine (never a repository's .mcp.json). When unset, the level comes from the feature rollout, which may be any of the three. Managed, --settings and user settings choose the level (the most restrictive wins); project and local settings can only lower it, never raise it.… |  |
| `isolatePeerMachines` | boolean | Require explicit approval before SendMessage can reach a peer session on another machine via Remote Control |  |
| `daemonColdStart` | enum: "transient" \| "ask" | When no background service is running: 'transient' spawns one for this login session; 'ask' offers to install it persistently |  |
| `crossSessionInbound` | enum: "accept" \| "hold" \| "refuse" | Inbound cross-session peer messages (SendMessage from your other sessions): 'accept' delivers them, 'hold' parks them for your review without letting Claude act, 'refuse' opts this session out. An explicit value always wins. Unset (mode parity): a message auto-delivers only when the sending session's permission-mode class matches yours (bypass↔bypass or prompting↔prompting); a mismatched sender's message is held for your approval; a sender that asserts no class is held only while this session by… |  |
| `remoteMessageReceipts` | enum: "on" \| "always" \| "off" | @internal Delivery notices for messages between this session and cloud or Remote Control sessions. 'on' (default): notices, local ones too, start at most 30 turns an hour and one for each recipient that holds. 'always': neither limit, so two sessions can keep waking each other. 'off': no notices about those sessions, and no reports on messages received through them; the limits still apply to local ones. Read only from managed and user settings; --settings counts only with 'off'. | Read only from managed and user settings; --settings counts only with 'off'. |
| `autoUploadSessions` | boolean | Mirror local sessions to claude.ai as view-only (no remote control) |  |
| `inputNeededNotifEnabled` | boolean | Push to mobile when a permission prompt or question is waiting |  |
| `agentPushNotifEnabled` | boolean | Allow Claude to push proactive mobile notifications |  |
| `skipAutoPermissionPrompt` | boolean | Whether the user has accepted the auto mode opt-in dialog | extra feature-block field (spread at the end of the schema). |
| `useAutoModeDuringPlan` | boolean | Whether plan mode uses auto mode semantics when auto mode is available (default: true) | extra feature-block field (spread at the end of the schema). |
| `autoMode` | object | Auto mode classifier prompt customization | extra feature-block field (spread at the end of the schema). |
| `autoMode.allow` | array<string> | Rules for the auto mode classifier allow section. Include the literal string "$defaults" to inherit the built-in rules at that position. | extra feature-block field (spread at the end of the schema). |
| `autoMode.soft_deny` | array<string> | Rules for the auto mode classifier SOFT BLOCK section — destructive/irreversible actions that user intent can clear. Include the literal string "$defaults" to inherit the built-in rules at that position. | extra feature-block field (spread at the end of the schema). |
| `autoMode.hard_deny` | array<string> | Rules for the auto mode classifier HARD BLOCK section — security boundaries that user intent does NOT clear. Include the literal string "$defaults" to inherit the built-in rules at that position. | extra feature-block field (spread at the end of the schema). |
| `autoMode.environment` | array<string> | Entries for the auto mode classifier environment section. Include the literal string "$defaults" to inherit the built-in entries at that position. | extra feature-block field (spread at the end of the schema). |
| `autoMode.classifyAllShell` | boolean | When true, every Bash/PowerShell allow rule is suspended while auto mode is active so all shell commands are routed through the classifier (higher safety, more classifier calls). Default: false. | extra feature-block field (spread at the end of the schema). |
| `disableDeepLinkRegistration` | enum: "disable" | Prevent claude-cli:// protocol handler registration with the OS | extra feature-block field (spread at the end of the schema). |
| `voiceEnabled` | boolean | Enable voice mode (hold-to-talk dictation) | extra feature-block field (spread at the end of the schema). |
| `defaultView` | enum: "chat" \| "transcript" | Default transcript view: chat (SendUserMessage checkpoints only) or transcript (full) | extra feature-block field (spread at the end of the schema). |
| `axScreenReader` | boolean | Render screen-reader friendly output (flat text, no decorative borders or animations). Overridden by the CLAUDE_AX_SCREEN_READER env var and the --ax-screen-reader CLI flag. Ignored in project and local settings. | extra feature-block field (spread at the end of the schema). |


## 6. Validation of settings files

### 6.1 What gets skipped [live]

Test: user `settings.json` containing `"model":"user-model"` and `"permissions":{"defaultMode":"plan"}` plus one defect, run with `claude -p hi --output-format stream-json --verbose`; the `init` message shows whether the valid keys survived.

| Defect in the file | Valid keys applied? | Conclusion |
|---|---|---|
| Malformed JSON (`{"model":"user-model", ... ,,}`) | no (`model` default, `permissionMode` default) | whole file skipped |
| Unknown top-level key (`"totallyUnknownKey":123`) | **yes** | unknown keys are tolerated |
| Wrong type on a strict key (`"cleanupPeriodDays":"x"`) | no | whole file skipped |
| Wrong type nested (`"permissions":{"allow":"Bash"}`) | no | whole file skipped |
| Invalid enum (`"permissions":{"defaultMode":"yolo"}`) | no | whole file skipped |
| Malformed permission rule inside a valid array (`"allow":["Bash(ls","Read"]`) | **yes** | only the bad rule is dropped |
| Top-level array (`[1,2]`) | no | whole file skipped |
| `--settings` inline JSON with a schema error | no (flag `model` not applied) | whole flag source skipped |
| `--settings` file with malformed JSON | no | skipped; no error (compare section 2.1: malformed *inline* JSON is a hard error) |

The interactive dialog says the same thing in words: `Files with errors are skipped entirely, not just the invalid settings.` The exceptions are the `.catch` keys listed in section 5 and malformed permission rules.

Other sources are unaffected: with a broken user file, project and flag settings still load.

### 6.2 Messages

**`claude -p`** [live]: nothing at all on stderr or stdout about the invalid file. The help text for `-p` says so: `Settings files that fail validation are silently ignored in this mode (no error dialog is shown).`

**Interactive startup** [live], with a broken user file and a broken project file. The dialog appears before the prompt:

```text
  Settings Error

  /tmp/claude-0/s/246201887044/scratchpad/proj2/.claude/settings.json
  └ Invalid or malformed JSON (line 1, column 11)

  /tmp/claude-0/s/246201887044/scratchpad/tmp.0UzYOj9LcJ/settings.json
  ├ cleanupPeriodDays: Expected number, but received string
  ├ permissions.allow: Invalid permission rule "Bash(ls" was skipped: Malformed Tool(content) rule. Rules take the
    form Tool or Tool(content) and must end at the closing ")"; parentheses inside the content are literal
  └ permissions.defaultMode: Invalid value. Expected one of: "acceptEdits", "auto", "bypassPermissions", "default",
    "dontAsk", "plan"

  Valid modes: "acceptEdits" (auto-accept file edits), "plan" (analysis only), "bypassPermissions" (auto-accept all),
  or "default" (standard behavior)
  Learn more: https://code.claude.com/docs/en/iam#permission-modes

  Files with errors are skipped entirely, not just the invalid settings.

  ❯ 1. Fix with Claude
    2. Exit and fix manually
    3. Continue without these settings

  Enter to confirm · Esc to cancel
```

The unknown key (`totallyUnknownKey`) present in the same file is not reported.

**`claude doctor`** [live] runs without a terminal and exits 0. Relevant part of its output:

```text
Invalid settings
- /tmp/claude-0/s/246201887044/scratchpad/tmp.0UzYOj9LcJ/settings.json › permissions.allow: Invalid permission rule "Bash(ls" was skipped: Malformed Tool(content) rule. Rules take the form Tool or Tool(content) and must end at the closing ")"; parentheses inside the content are literal
- /tmp/claude-0/s/246201887044/scratchpad/tmp.0UzYOj9LcJ/settings.json › cleanupPeriodDays: Expected number, but received string
- /tmp/claude-0/s/246201887044/scratchpad/tmp.0UzYOj9LcJ/settings.json › permissions.defaultMode: Invalid value. Expected one of: "acceptEdits", "auto", "bypassPermissions", "default", "dontAsk", "plan"
  Suggested fix: Valid modes: "acceptEdits" (auto-accept file edits), "plan" (analysis only), "bypassPermissions" (auto-accept all), or "default" (standard behavior)
- /tmp/claude-0/s/246201887044/scratchpad/proj2/.claude/settings.json: Invalid or malformed JSON
```

Full `claude doctor` output of that run:

```text
Claude Code doctor

Running: native (2.1.337)
Commit: 880a43ce831a
Platform: linux-x64
Path: /root/.local/share/claude/versions/2.1.337
Config install method: native
Search: OK (bundled)
Auto-updates: enabled
Auto-update channel: latest
Last update attempt: none recorded
Managed settings (remote): not fetched — not available with a custom ANTHROPIC_BASE_URL
Organization policy: not fetched with a custom ANTHROPIC_BASE_URL

API connectivity
- API (custom host): answered HTTP 404 in 11 ms
- ANTHROPIC_BASE_URL: set to a custom host · NODE_EXTRA_CA_CERTS: not set · CLAUDE_CODE_CLIENT_CERT: not set

Invalid settings
- /tmp/claude-0/s/246201887044/scratchpad/tmp.0UzYOj9LcJ/settings.json › permissions.allow: Invalid permission rule "Bash(ls" was skipped: Malformed Tool(content) rule. Rules take the form Tool or Tool(content) and must end at the closing ")"; parentheses inside the content are literal
- /tmp/claude-0/s/246201887044/scratchpad/tmp.0UzYOj9LcJ/settings.json › cleanupPeriodDays: Expected number, but received string
- /tmp/claude-0/s/246201887044/scratchpad/tmp.0UzYOj9LcJ/settings.json › permissions.defaultMode: Invalid value. Expected one of: "acceptEdits", "auto", "bypassPermissions", "default", "dontAsk", "plan"
  Suggested fix: Valid modes: "acceptEdits" (auto-accept file edits), "plan" (analysis only), "bypassPermissions" (auto-accept all), or "default" (standard behavior)
- /tmp/claude-0/s/246201887044/scratchpad/proj2/.claude/settings.json: Invalid or malformed JSON

Remote Control
Remote Control is only available when using Claude via api.anthropic.com. ANTHROPIC_BASE_URL is set and does not point at api.anthropic.com, so this session is using a custom endpoint — unset it (or run in a shell without it) to use Remote Control.
- Not connected to the Anthropic API (api.anthropic.com)
- Not signed in to claude.ai
- claude.ai subscription auth not active
- Sign-in is missing the user:profile scope
- Organization not found
- Remote Control not enabled for this account

No installation issues found.

For a full setup checkup that can also fix issues, run /doctor in a Claude Code session on this machine.
```

Line format: `<file> › <dotted.path>: <message>`, an optional indented `Suggested fix: ...`, and for a parse failure `<file>: Invalid or malformed JSON` (the dialog adds `(line N, column M)`).

Error objects in the bundle carry `file`, `path`, `message`, `severity` (`"warning"` or `"fatal"`), and optionally `expected`, `invalidValue`, `suggestion`, `statusOnly`.


## 7. The `env` block

Schema: `env` is `record<string, string>`; number and boolean values are coerced to strings. Names are validated when applied; a rejected entry logs ``Env key ${name} from ${source} is ignored: ${reason}.`` with reasons `it isn't a valid environment variable name`, `its value isn't a string, a number or a boolean`, `its value contains a NUL character` [bundle].

### 7.1 Sources and precedence [live + bundle]

Sources, lowest first: the `env` key of the global config (`.claude.json`, internal name `globalConfig`), then `userSettings`, `projectSettings`, `localSettings`, `flagSettings`, `policySettings`. The merged `env` object follows the normal object deep-merge, so a higher source overrides a lower one per variable.

The result is **assigned into `process.env`, replacing values inherited from the real environment**. Live check, hook command printing its environment:

| Variable | Real environment | user `env` | project `env` | Value seen by the hook |
|---|---|---|---|---|
| `FOO_PROC` | `process` | `from-user-settings` | | `from-user-settings` |
| `FOO_BOTH` | | `user` | `project` | `project` |
| `FOO_USER` | | `1` | | `1` |
| `FOO_PROJ` | | | `1` | `1` |

So precedence is: settings `env` (policy > flag > local > project > user > global config) > inherited environment. The schema text for `allowedProviders` relies on this: managed `env` values `replace the user's`.

Timing: applied during startup before hooks and the first request (the `SessionStart` hook saw the values). The bundle keeps a snapshot of the pre-settings environment (`getPreSettingsEnvSnapshot`) and re-applies on settings change, restoring a variable when no source sets it any more [bundle, unverified live].

Exception seen live: `ANTHROPIC_MODEL` in the real environment beat the `model` *setting*. That is a model-resolution rule (section 8), not an `env` rule. An `env.ANTHROPIC_MODEL` entry in settings was not tested.

### 7.2 Variables refused from project and local settings [bundle]

For `projectSettings` and `localSettings` a name filter runs first. A refused entry logs one of (templates verbatim):

- ``${name} in ${file} is ignored — project-scoped settings can't set this key. Set it in ~/.claude/settings.json or managed settings instead.``
- ``${name} in ${file} is ignored: a project's settings can only set it to "${value}". Set any other value in ~/.claude/settings.json or managed settings; in a remote or Cowork session, only in the environment Claude Code is started with.``
- ``${name} in ${file} is ignored: no settings file can set this key, only the environment Claude Code is started with or Claude Code itself.``
- ``MCP_TIMEOUT in ${file} is ignored: a project's settings can give MCP servers more time to connect, not less. ...``
- ``CLAUDE_CODE_USE_GATEWAY in ${file} is ignored: this computer has an organization sign-in or its cached policy. Set CLAUDE_CODE_USE_GATEWAY in your shell environment, ~/.claude/settings.json or --settings instead.``

where `${file}` is `.claude/settings.json` or `.claude/settings.local.json`.

The refused-name set (`wTi`) plus the prefix rule `CLAUDE_AX_*`. A few entries are allowed back with specific "off" values (for example `DISABLE_TELEMETRY`, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC`, `CLAUDE_CODE_MODEL_CATALOG=off`, `BUN_ENABLE_CRASH_REPORTING` off values). Names recovered from the bundle (some entries are spread from other constants and appear here only when the literal was recoverable):

```text
CLAUDE_CODE_STOP_ON_UNUSABLE_PROFILE, CLAUDE_CODE_DISABLE_ACCOUNT_DIALOG, CLAUDE_CODE_AUTOMOUNT_ROOTS,
__CFBUNDLEIDENTIFIER, CLAUDE_CODE_YOU_SHOULD_KNOW_AUTO_SEND, CLAUDE_CODE_CUSTOM_OAUTH_URL,
CLAUDE_CODE_DISABLE_SUBAGENT_HANDBACK, CLAUDE_CODE_DISABLE_REDIRECT_CHECK, CLAUDE_CODE_DISABLE_POLICY_SKILLS,
CLAUDE_CODE_DISABLE_EARLY_KEY_GUARD, CLAUDE_CODE_SYNC_SKILLS, CLAUDE_CODE_SYNC_PLUGINS,
CLAUDE_CODE_TRANSCRIPT_LOCAL_GC, BUGHUNTER_DEV_BUNDLE_B64, CLAUDE_CODE_CCR_SURFACE,
CLAUDE_CODE_INCREMENTAL_REQUEST_BODY, CLAUDE_CODE_GZIP_REQUEST_BODY_BLOCKS, CLAUDE_CODE_DISABLE_RESPONSE_COMPRESSION,
CLAUDE_CODE_NORMALIZE_PREFIX_CACHE, CLAUDE_CODE_NORMALIZE_PREFIX_CACHE_VERIFY,
CLAUDE_CODE_SKIP_PLUGIN_LOCAL_MCP_SERVERS, CLAUDE_CODE_SKIP_PLUGIN_MCP_BUNDLES, CLAUDE_CODE_SKIP_PLUGIN_MCP_SERVERS,
CLAUDE_CODE_SKIP_PLUGIN_MCP_SERVERS_EXCEPT, CLAUDE_CODE_PLUGIN_REMOTE_MCP_REACHABLE_HOSTS_HINT,
CLAUDE_CODE_RELAUNCH_PROACTIVITY_BASELINE, CLAUDE_CODE_RELAUNCH_PROACTIVITY_DECIDED,
CLAUDE_CODE_RELAUNCH_PROACTIVITY_EVER_ON, CLAUDE_CODE_RELAUNCH_PROACTIVITY_LEVEL, CLAUDE_CODE_DISABLE_PROACTIVITY,
CLAUDE_CODE_DISABLE_ATTACHMENTS, CLAUDE_CODE_TETHER_LIVE, CLAUDE_CODE_PROGRAM_USE_CASE_ID,
CLAUDE_CODE_PROGRAM_USE_CASE_STAMPED, CLAUDE_CODE_BRIDGE_CHILD_AUTO_DEFAULT, CLAUDE_CODE_BRIDGE_CHILD_HELD_TO_AUTO,
CLAUDE_CODE_BRIDGE_CHILD_ARTIFACT, CLAUDE_CODE_BRIDGE_CHILD_MACHINE_SETTINGS,
CLAUDE_CODE_BRIDGE_CHILD_PROJECTS_ENTRYPOINT, CLAUDE_CODE_BRIDGE_CHILD_CLI_ENTRYPOINT,
CLAUDE_CODE_BRIDGE_CHILD_START_DIR, CLAUDE_CODE_MCP_APPS_HOST, CLAUDE_CODE_MCP_APPS_NO_TOOL_ROUTE,
CLAUDE_CODE_NOTIFICATIONS_HOST, CLAUDE_CODE_MCP_TOOL_DISCOVERY, CLAUDE_CODE_COORDINATOR_MODE,
CLAUDE_CODE_COORDINATOR_EXTRA_TOOLS, CLAUDE_CODE_UPFRONT_TOOLS, CLAUDE_CODE_HOST_PROMPT_SUPERSEDES_RECORD,
CLAUDE_CODE_AWAIT_FIRST_MESSAGE, CLAUDE_CODE_REMOTE_TOOLS_PIN_STORED_LOGIN,
CLAUDE_CODE_REMOTE_TOOLS_HOST_ALLOWS_UNATTENDED, CLAUDE_CODE_REMOTE_TOOLS_HOST_IDLE_RELEASE_MINUTES,
CLAUDE_CODE_REMOTE_TOOLS_MCP_ONLY, CLAUDE_CODE_SDK_MCP_TOOL_IDLE_TIMEOUT, CLAUDE_CODE_3P_PROBE_WROTE_SONNET_DEFAULT,
CLAUDE_CODE_3P_PROBE_WROTE_OPUS_DEFAULT, CLAUDE_CODE_3P_PROBE_WROTE_HAIKU_DEFAULT,
CLAUDE_CODE_3P_SEEDED_SONNET_DEFAULT, CLAUDE_CODE_3P_SEEDED_OPUS_DEFAULT, CLAUDE_CODE_SANDBOXED,
CLAUDE_CODE_ATTRIBUTION_STATUS_TIMEOUT_MS, CLAUDE_CODE_TOOL_USE_ID, CLAUDE_CODE_DISABLE_ATTRIBUTION_CROSS_REPO,
CLAUDE_CODE_DISABLE_WEB_FETCH, CLAUDE_CODE_DISABLE_RESPONSE_COMPARISON, CLAUDE_CODE_DISABLE_MCP_TASKS,
CLAUDE_CODE_DISABLE_AGENT_PROGRESS_SUMMARIES, CLAUDE_CODE_DISABLE_CRON, CLAUDE_CODE_DISABLE_ULTRATHINK,
CLAUDE_CODE_DISABLE_DESKTOP_SHIP, CLAUDE_CODE_DISABLE_SHIP, CLAUDE_CODE_DISABLE_IN_PROCESS_SHELL_READS,
CLAUDE_CODE_DISABLE_FILE_MENTIONS, CLAUDE_CODE_DISABLE_SUBAGENT_NAMES, CCR_SESSION_PROFILE,
CLAUDE_CODE_OVERLOADED_RETRY_MAX_WAIT_MS, CLAUDE_CODE_MCP_STARTUP_WAIT_MS, CLAUDE_CODE_MCP_CONNECTOR_PREWAIT_MS,
CLAUDE_CODE_MCP_PREWAIT_SERVERS, CLAUDE_CODE_MCP_PREWAIT_SERVERS_MS, CLAUDE_CODE_MCP_PREWAIT_SERVERS_MS_BY_NAME,
CLAUDE_CODE_SORTED_OTTER, CLAUDE_CODE_SPARE_DEFER_ALL_MCP, CLAUDE_CODE_WOBBLY_TOUCAN, CLAUDE_CODE_SKILL_PROPOSALS,
CLAUDE_CODE_PLUGIN_CACHE_DIR, CLAUDE_CODE_PLUGIN_SEED_DIR, CLAUDE_CODE_PLUGIN_MCPB_DIR, CLAUDE_CODE_PLUGIN_DIRS,
CLAUDE_CODE_PLUGIN_DIR_WATCH, FORCE_AUTOUPDATE_PLUGINS, CLAUDE_CODE_ENABLE_FUNCTION_HOOKS,
CLAUDE_CODE_PLUGIN_ATTRIBUTION, CLAUDE_CODE_SKILL_ATTRIBUTION, CLAUDE_CODE_MODEL_CATALOG_URL,
CLAUDE_CODE_MODEL_CATALOG, CLAUDE_CODE_CLIENT_DATA_URL, CLAUDE_CODE_ALLOW_OTHER_MODELS,
CLAUDE_CODE_REMOVE_PROMPT_STRINGS, CLAUDE_CODE_SUBSCRIPTION_TYPE, CLAUDE_CODE_RATE_LIMIT_TIER,
CLAUDE_CODE_SANDBOX_LEAVE_DENIES_TO_SRT_WIN, CLAUDE_CODE_SANDBOX_LEAVE_PARENT_FOLDERS_ALONE,
CLAUDE_CODE_NANKEEN_KESTREL, CLAUDE_CODE_DISABLE_POWERSHELL_PARSER_OVERLAP, CLAUDE_CODE_DISABLE_DANGEROUS_RM_TIMEOUT,
CLAUDE_CODE_DISABLE_SUBSTITUTION_RM_PROMPT, CLAUDE_CODE_DISABLE_POWERSHELL_ALIAS_SHADOW_CHECK,
CLAUDE_CODE_DISABLE_POWERSHELL_LIBRARY_LOAD_GUARD, CLAUDE_CODE_DISABLE_INLINE_SHELL_RM_PROMPT,
CLAUDE_CODE_STRICT_INLINE_SHELL_RM_PROMPT, CLAUDE_CODE_IGNORE_PERSISTED_TRUST,
CLAUDE_CODE_LAUNCH_FOLDER_PLUGINS_TRUSTED, CLAUDE_CODE_DISABLE_MOUNTED_DRIVE_RM_PROMPT,
CLAUDE_CODE_DISABLE_EXPORTED_VARIABLE_PROMPT, CLAUDE_CODE_DISABLE_REDIRECT_DENY_RECHECK,
CLAUDE_CODE_EVEN_MORE_DANGEROUSLY_SKIP_PERMISSIONS, CLAUDE_CODE_DISABLE_POWERSHELL_CMD_RM_DENY,
CLAUDE_CODE_DISABLE_ULTRAREVIEW_TRUST_CHECK, CLAUDE_CODE_FEDERATION_CACHE_DIR, ANTHROPIC_CONFIG_DIR, XDG_CONFIG_HOME,
HOME, APPDATA, USERPROFILE, HOMEDRIVE, HOMEPATH, PROGRAMDATA, ALLUSERSPROFILE, SYSTEMROOT, WINDIR, COMSPEC,
SYSTEMDRIVE, PROGRAMFILES, PROGRAMFILES(X86), PROGRAMW6432, LOCALAPPDATA, PATHEXT, COMMONPROGRAMFILES,
COMMONPROGRAMFILES(X86), COMMONPROGRAMW6432, PSMODULEPATH, HOMESHARE, ONEDRIVE, ONEDRIVECONSUMER, ONEDRIVECOMMERCIAL,
CDPATH, PWD, XDG_DATA_HOME, XDG_CACHE_HOME, XDG_STATE_HOME, CLAUDE_CODE_SAFE_MODE, CLAUDE_CODE_SIMPLE,
CLAUDE_CODE_HARBOR_KITE, CLAUDE_CODE_HARBOR_KITE_CLOUD, CLAUDE_CODE_HARBOR_KITE_PACING_OFF,
CLAUDE_CODE_SILENT_TURN_REMINDER, CLAUDE_CODE_SILENT_TURN_REMINDER_TURNS, CLAUDE_CODE_SILENT_TURN_REMINDER_SECONDS,
CLAUDE_CODE_SILENT_TURN_REMINDER_TEXT, CLAUDE_CODE_MODEL_CAPABILITIES, CLAUDE_CODE_BASH_EDIT_DIFF,
CLAUDE_CODE_FORWARD_USER_INTENT, CLAUDE_CODE_WHIMSICAL_ELEPHANT, CLAUDE_CODE_CRYPTIC_HORIZON,
CLAUDE_CODE_QUIET_GIRAFFE, CLAUDE_CODE_LOOKING_GLASS, CLAUDE_CODE_PARSED_WILLOW, CLAUDE_CODE_DAPPER_CUPCAKE,
CLAUDE_CODE_DEEP_TWILIGHT, CLAUDE_CODE_SHINY_FOUNTAIN, CLAUDE_CODE_ELEGANT_MIST, CLAUDE_CODE_INDEXED_SALAMANDER,
CLAUDE_CODE_ARTIFACT_PRESENCE, CLAUDE_CODE_ARTIFACT_LIVE_WATCH, CLAUDE_CODE_ARTIFACT_OPEN_ACTION,
CLAUDE_CODE_ARTIFACT_REPL, CLAUDE_CODE_RESUME_CACHE_WARM, USER_TYPE, CLAUDE_CODE_MESSAGING_SOCKET,
CLAUDE_CODE_MESSAGING_TOKEN, CLAUDE_CODE_DISABLE_ADMIN_ENV_UNION, CLAUDE_CODE_MANAGED_SETTINGS_PATH,
CLAUDE_CODE_TOASTY_THIMBLE, CLAUDE_CODE_GENTLE_PARASOL, CLAUDE_CODE_STREAMED_BUMBLEBEE_TEXT,
CLAUDE_CODE_CURRIED_TRINKET, CLAUDE_CODE_LEGACY_BUNDLE, CCR_ENABLE_BUNDLE, CCR_FORCE_BUNDLE, GITHUB_ACTIONS,
RUNNER_ENVIRONMENT, CLAUDE_CODE_SUBPROCESS_ENV_SCRUB, ENABLE_BETA_TRACING_DETAILED, BETA_TRACING_ENDPOINT,
OTEL_LOG_RAW_API_BODIES, CLAUDE_PTY_RECORD, CLAUDE_CODE_DEBUG_LOGS_DIR, CLAUDE_CODE_DIAGNOSTICS_FILE,
CLAUDE_CODE_PERFETTO_TRACE, CLAUDE_CODE_FRAME_TIMING_LOG, CLAUDE_CODE_REMOTE_MEMORY_DIR,
CLAUDE_COWORK_MEMORY_PATH_OVERRIDE, AUTOMODE_DECISION_LOG, CLAUDE_CONFIG_DIR, CLAUDE_SECURESTORAGE_CONFIG_DIR,
CLAUDE_CODE_USE_COWORK_PLUGINS, CLAUDE_CODE_TMPDIR, CLAUDE_TMPDIR, TMPDIR, TMP, TEMP, XDG_RUNTIME_DIR, TERMUX_VERSION,
CLAUDE_JOB_DIR, CLAUDE_CODE_DISABLE_BG_STABLE_PATH, CLAUDE_CODE_NATIVE_APP_BUNDLE,
CLAUDE_CODE_RELOAD_LOCAL_NETWORK_RULES, CLAUDE_CODE_REMOTE_TOOLS_FORWARD, CLAUDE_CODE_REMOTE_TOOLS_DESKTOP_APP_HOST,
CLAUDE_CODE_USER_DIALOG_TIMEOUT_MS, CLAUDE_AFK_TIMEOUT_MS, CLAUDE_AFK_COUNTDOWN_MS, CLAUDE_AX_SCREEN_READER,
INK_SCREEN_READER, CLAUDE_CHROME_CLASSIFIER_FLOOR, CLAUDE_CHROME_PERMISSION_MODE, CLAUDE_CODE_ENABLE_CFC,
CLAUDE_CODE_WORKFLOW_SUBAGENT_MODEL, OTEL_EXPORTER_OTLP_ENDPOINT, OTEL_EXPORTER_OTLP_HEADERS,
OTEL_EXPORTER_OTLP_PROTOCOL, OTEL_EXPORTER_OTLP_CERTIFICATE, OTEL_EXPORTER_OTLP_CLIENT_CERTIFICATE,
OTEL_EXPORTER_OTLP_CLIENT_KEY, OTEL_EXPORTER_OTLP_INSECURE, OTEL_EXPORTER_OTLP_TRACES_ENDPOINT,
OTEL_EXPORTER_OTLP_TRACES_HEADERS, OTEL_EXPORTER_OTLP_TRACES_PROTOCOL, OTEL_EXPORTER_OTLP_TRACES_CERTIFICATE,
OTEL_EXPORTER_OTLP_TRACES_CLIENT_CERTIFICATE, OTEL_EXPORTER_OTLP_TRACES_CLIENT_KEY,
OTEL_EXPORTER_OTLP_TRACES_INSECURE, OTEL_EXPORTER_OTLP_METRICS_ENDPOINT, OTEL_EXPORTER_OTLP_METRICS_HEADERS,
OTEL_EXPORTER_OTLP_METRICS_PROTOCOL, OTEL_EXPORTER_OTLP_METRICS_CERTIFICATE,
OTEL_EXPORTER_OTLP_METRICS_CLIENT_CERTIFICATE, OTEL_EXPORTER_OTLP_METRICS_CLIENT_KEY,
OTEL_EXPORTER_OTLP_METRICS_INSECURE, OTEL_EXPORTER_OTLP_LOGS_ENDPOINT, OTEL_EXPORTER_OTLP_LOGS_HEADERS,
OTEL_EXPORTER_OTLP_LOGS_PROTOCOL, OTEL_EXPORTER_OTLP_LOGS_CERTIFICATE, OTEL_EXPORTER_OTLP_LOGS_CLIENT_CERTIFICATE,
OTEL_EXPORTER_OTLP_LOGS_CLIENT_KEY, OTEL_EXPORTER_OTLP_LOGS_INSECURE, OTEL_EXPORTER_OTLP_PROFILES_ENDPOINT,
OTEL_EXPORTER_OTLP_PROFILES_HEADERS, OTEL_EXPORTER_OTLP_PROFILES_PROTOCOL, OTEL_EXPORTER_OTLP_PROFILES_CERTIFICATE,
OTEL_EXPORTER_OTLP_PROFILES_CLIENT_CERTIFICATE, OTEL_EXPORTER_OTLP_PROFILES_CLIENT_KEY,
OTEL_EXPORTER_OTLP_PROFILES_INSECURE, OTEL_EXPORTER_PROMETHEUS_HOST, OTEL_EXPORTER_PROMETHEUS_PORT,
CLAUDE_CODE_ENABLE_TELEMETRY, OTEL_LOGS_EXPORTER, OTEL_METRICS_EXPORTER, OTEL_TRACES_EXPORTER,
CLAUDE_CODE_ENHANCED_TELEMETRY_BETA, ENABLE_ENHANCED_TELEMETRY_BETA, OTEL_LOG_USER_PROMPTS,
OTEL_LOG_ASSISTANT_RESPONSES, OTEL_LOG_TOOL_CONTENT, OTEL_LOG_TOOL_DETAILS, OTEL_LOG_MANAGED_SETTINGS,
OTEL_RESOURCE_INCLUDE_HOST, BUN_ENABLE_CRASH_REPORTING, BUN_CRASH_REPORT_URL, USE_STAGING_OAUTH, USE_LOCAL_OAUTH,
LOCAL_BRIDGE
```

Note what is **not** in that set: `ANTHROPIC_BASE_URL`, `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, `ANTHROPIC_MODEL`. Those go through separate provider-routing and trust checks (host-managed sessions, `allowedProviders`, stored-login pinning), which were not traced to the end [unverified].

### 7.3 Folder nobody has trusted, no way to ask [bundle]

When a session cannot show a trust dialog and the folder is not trusted, the project `env` block is reduced to an allowlist. Warning template: ``Ignoring ${names} in the env block of ${file}: ${reason}, and this session cannot show a trust dialog, so this folder's settings files may set only a short list of variables, each to certain values only, such as DISABLE_TELEMETRY=1. ...``

The live `-p` run in 3.5 did **not** trigger this for `FOO_*` variables (they were applied), so plain `-p` in an untrusted folder is not the triggering condition; the reason string in the bundle names `CLAUDE_CODE_IGNORE_PERSISTED_TRUST`, `--ignore-persisted-trust`, self-hosted runners and the VS Code extension [unverified].

The allowlist (`Gwl`, 220 names, plus `ANTHROPIC_CUSTOM_HEADERS` when its header names pass a filter, plus the "off-only" names `API_FORCE_IDLE_TIMEOUT, CLAUDE_CODE_DISABLE_AGENT_PROGRESS_SUMMARIES, CLAUDE_CODE_DISABLE_CRON, CLAUDE_CODE_DISABLE_DESKTOP_SHIP, CLAUDE_CODE_DISABLE_IN_PROCESS_SHELL_READS, CLAUDE_CODE_DISABLE_MCP_TASKS, CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC, CLAUDE_CODE_DISABLE_RESPONSE_COMPARISON, CLAUDE_CODE_DISABLE_SHIP, CLAUDE_CODE_DISABLE_ULTRATHINK, CLAUDE_CODE_DISABLE_WEB_FETCH, DISABLE_ERROR_REPORTING, DISABLE_TELEMETRY, DO_NOT_TRACK` accepted only with a truthy value):

```text
ANTHROPIC_BEDROCK_REGION_PREFIX, ANTHROPIC_BEDROCK_SERVICE_TIER, ANTHROPIC_CUSTOM_MODEL_OPTION,
ANTHROPIC_CUSTOM_MODEL_OPTION_DESCRIPTION, ANTHROPIC_CUSTOM_MODEL_OPTION_NAME,
ANTHROPIC_CUSTOM_MODEL_OPTION_SUPPORTED_CAPABILITIES, ANTHROPIC_DEFAULT_FABLE_MODEL,
ANTHROPIC_DEFAULT_FABLE_MODEL_DESCRIPTION, ANTHROPIC_DEFAULT_FABLE_MODEL_NAME,
ANTHROPIC_DEFAULT_FABLE_MODEL_SUPPORTED_CAPABILITIES, ANTHROPIC_DEFAULT_MODEL, ANTHROPIC_DEFAULT_HAIKU_MODEL,
ANTHROPIC_DEFAULT_HAIKU_MODEL_DESCRIPTION, ANTHROPIC_DEFAULT_HAIKU_MODEL_NAME,
ANTHROPIC_DEFAULT_HAIKU_MODEL_SUPPORTED_CAPABILITIES, ANTHROPIC_DEFAULT_OPUS_MODEL,
ANTHROPIC_DEFAULT_OPUS_MODEL_DESCRIPTION, ANTHROPIC_DEFAULT_OPUS_MODEL_NAME,
ANTHROPIC_DEFAULT_OPUS_MODEL_SUPPORTED_CAPABILITIES, ANTHROPIC_DEFAULT_SONNET_MODEL,
ANTHROPIC_DEFAULT_SONNET_MODEL_DESCRIPTION, ANTHROPIC_DEFAULT_SONNET_MODEL_NAME,
ANTHROPIC_DEFAULT_SONNET_MODEL_SUPPORTED_CAPABILITIES, ANTHROPIC_FOUNDRY_API_KEY, ANTHROPIC_MODEL,
ANTHROPIC_SMALL_FAST_MODEL_AWS_REGION, ANTHROPIC_SMALL_FAST_MODEL, AWS_DEFAULT_REGION, AWS_PROFILE, AWS_REGION,
BASH_DEFAULT_BACKGROUND_TIMEOUT_MS, BASH_DEFAULT_TIMEOUT_MS, BASH_MAX_OUTPUT_LENGTH, BASH_MAX_TIMEOUT_MS,
CLAUDE_BASH_MAINTAIN_PROJECT_WORKING_DIR, CLAUDE_CODE_API_KEY_HELPER_TTL_MS, CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS,
CLAUDE_CODE_DISABLE_FEATURE_FLAGS, CLAUDE_CODE_DISABLE_TERMINAL_TITLE, CLAUDE_CODE_ENABLE_AUTO_MODE,
CLAUDE_CODE_ENABLE_DESIGN_SYNC, CLAUDE_CODE_ENABLE_FEEDBACK_SURVEY_FOR_OTEL, CLAUDE_CODE_ENABLE_TELEMETRY,
CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS, CLAUDE_CODE_IDE_SKIP_AUTO_INSTALL, CLAUDE_CODE_MAX_MCP_DESCRIPTION_LENGTH,
CLAUDE_CODE_MAX_OUTPUT_TOKENS, CLAUDE_CODE_SKIP_BEDROCK_AUTH, CLAUDE_CODE_SKIP_FOUNDRY_AUTH,
CLAUDE_CODE_SKIP_ANTHROPIC_AWS_AUTH, CLAUDE_CODE_SKIP_ANTHROPIC_GOOGLE_CLOUD_AUTH, CLAUDE_CODE_SKIP_MANTLE_AUTH,
CLAUDE_CODE_SKIP_VERTEX_AUTH, CLAUDE_CODE_SUBAGENT_MODEL, CLAUDE_CODE_USE_BEDROCK, CLAUDE_CODE_USE_FOUNDRY,
CLAUDE_CODE_USE_ANTHROPIC_AWS, CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD, CLAUDE_CODE_USE_GATEWAY,
CLAUDE_CODE_USE_MANTLE, CLAUDE_CODE_USE_POWERSHELL_TOOL, CLAUDE_CODE_USE_VERTEX, CLAUDE_CODE_WORKFLOW_SUBAGENT_MODEL,
DISABLE_AUTOUPDATER, DISABLE_BUG_COMMAND, DISABLE_COST_WARNINGS, DISABLE_FEEDBACK_COMMAND, DISABLE_GROWTHBOOK,
DISABLE_INSTALLATION_CHECKS, DISABLE_UPDATES, ENABLE_TOOL_SEARCH, MAX_MCP_OUTPUT_TOKENS, MAX_THINKING_TOKENS,
MCP_CONNECT_TIMEOUT_MS, MCP_TIMEOUT, MCP_TOOL_TIMEOUT, OTEL_EXPORTER_OTLP_COMPRESSION, OTEL_EXPORTER_OTLP_HEADERS,
OTEL_EXPORTER_OTLP_LOGS_COMPRESSION, OTEL_EXPORTER_OTLP_LOGS_HEADERS, OTEL_EXPORTER_OTLP_LOGS_PROTOCOL,
OTEL_EXPORTER_OTLP_METRICS_COMPRESSION, OTEL_EXPORTER_OTLP_METRICS_HEADERS, OTEL_EXPORTER_OTLP_METRICS_PROTOCOL,
OTEL_EXPORTER_OTLP_METRICS_TEMPORALITY_PREFERENCE, OTEL_EXPORTER_OTLP_PROTOCOL, OTEL_EXPORTER_OTLP_TRACES_COMPRESSION,
OTEL_EXPORTER_OTLP_TRACES_HEADERS, OTEL_EXPORTER_OTLP_TRACES_PROTOCOL, OTEL_LOG_ASSISTANT_RESPONSES,
OTEL_LOG_TOOL_CONTENT, OTEL_LOG_TOOL_DETAILS, OTEL_LOG_USER_PROMPTS, OTEL_LOGS_EXPORT_INTERVAL, OTEL_LOGS_EXPORTER,
OTEL_METRIC_EXPORT_INTERVAL, OTEL_METRICS_EXPORTER, OTEL_METRICS_INCLUDE_ACCOUNT_UUID,
OTEL_METRICS_INCLUDE_ENTRYPOINT, OTEL_METRICS_INCLUDE_REPOSITORY, OTEL_METRICS_INCLUDE_RESOURCE_ATTRIBUTES,
OTEL_METRICS_INCLUDE_SESSION_ID, OTEL_METRICS_INCLUDE_VERSION, OTEL_RESOURCE_ATTRIBUTES, OTEL_RESOURCE_INCLUDE_HOST,
OTEL_SERVICE_NAME, OTEL_TRACES_EXPORT_INTERVAL, OTEL_TRACES_EXPORTER, USE_BUILTIN_RIPGREP,
VERTEX_REGION_CLAUDE_3_5_HAIKU, VERTEX_REGION_CLAUDE_3_5_SONNET, VERTEX_REGION_CLAUDE_3_7_SONNET,
VERTEX_REGION_CLAUDE_4_0_OPUS, VERTEX_REGION_CLAUDE_4_0_SONNET, VERTEX_REGION_CLAUDE_4_1_OPUS,
VERTEX_REGION_CLAUDE_4_5_OPUS, VERTEX_REGION_CLAUDE_4_6_OPUS, VERTEX_REGION_CLAUDE_4_7_OPUS,
VERTEX_REGION_CLAUDE_4_8_OPUS, VERTEX_REGION_CLAUDE_5_OPUS, VERTEX_REGION_CLAUDE_5_5_OPUS,
VERTEX_REGION_CLAUDE_FABLE_5, VERTEX_REGION_CLAUDE_FABLE_5_1, VERTEX_REGION_CLAUDE_FABLE_5_2,
VERTEX_REGION_CLAUDE_4_5_SONNET, VERTEX_REGION_CLAUDE_4_6_SONNET, VERTEX_REGION_CLAUDE_5_SONNET,
VERTEX_REGION_CLAUDE_5_5_SONNET, VERTEX_REGION_CLAUDE_HAIKU_4_5, VERTEX_REGION_CLAUDE_HAIKU_5_5,
CLAUDE_AUTOCOMPACT_PCT_OVERRIDE, CLAUDE_CODE_AUTO_COMPACT_WINDOW,
CLAUDE_CODE_DISABLE_UNKNOWN_MODEL_WINDOW_ENFORCEMENT, CLAUDE_CODE_IDLE_COMPACT_MIN_TOKENS,
CLAUDE_CODE_MAX_CONTEXT_TOKENS, DISABLE_AUTO_COMPACT, DISABLE_COMPACT, CLAUDE_CODE_ALWAYS_ENABLE_EFFORT,
CLAUDE_CODE_DISABLE_ADAPTIVE_THINKING, CLAUDE_CODE_DISABLE_FAST_MODE, CLAUDE_CODE_DISABLE_LEGACY_MODEL_REMAP,
CLAUDE_CODE_DISABLE_NONSTREAMING_FALLBACK, CLAUDE_CODE_DISABLE_THINKING, CLAUDE_CODE_EFFORT_LEVEL,
CLAUDE_CODE_MAX_EFFORT_REMINDER, CLAUDE_CODE_SUBAGENT_EFFORT, CLAUDE_CODE_MESSAGES_PROMPT_CACHE_TTL,
CLAUDE_CODE_PROMPT_CACHE_TTL, CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL, DISABLE_INTERLEAVED_THINKING,
DISABLE_PROMPT_CACHING, DISABLE_PROMPT_CACHING_FABLE, DISABLE_PROMPT_CACHING_HAIKU, DISABLE_PROMPT_CACHING_OPUS,
DISABLE_PROMPT_CACHING_SONNET, ENABLE_PROMPT_CACHING_1H, ENABLE_PROMPT_CACHING_1H_BEDROCK,
FALLBACK_FOR_ALL_PRIMARY_MODELS, FORCE_PROMPT_CACHING_5M, CLAUDE_AUTO_BACKGROUND_TASKS,
CLAUDE_CODE_DISABLE_ADVISOR_TOOL, CLAUDE_CODE_DISABLE_AGENT_VIEW, CLAUDE_CODE_DISABLE_ARTIFACT,
CLAUDE_CODE_DISABLE_BACKGROUND_TASKS, CLAUDE_CODE_DISABLE_BUNDLED_SKILLS, CLAUDE_CODE_DISABLE_EXPLORE_PLAN_AGENTS,
CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY, CLAUDE_CODE_DISABLE_FILE_CHECKPOINTING, CLAUDE_CODE_DISABLE_MCP_TASK_BACKGROUND,
CLAUDE_CODE_DISABLE_MEMORY_RO_UNSAVED_NOTICE, CLAUDE_CODE_DISABLE_WORKFLOWS, CLAUDE_CODE_ENABLE_AWAY_SUMMARY,
CLAUDE_CODE_ENABLE_FINE_GRAINED_TOOL_STREAMING, CLAUDE_CODE_ENABLE_FUNCTION_HOOKS,
CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION, CLAUDE_CODE_ENABLE_TASKS, CLAUDE_CODE_FORK_SUBAGENT,
CLAUDE_CODE_PLAN_MODE_REQUIRED, DISABLE_DOCTOR_COMMAND, DISABLE_EXTRA_USAGE_COMMAND,
DISABLE_INSTALL_GITHUB_APP_COMMAND, DISABLE_LOGIN_COMMAND, DISABLE_LOGOUT_COMMAND, DISABLE_UPGRADE_COMMAND,
CLAUDE_AX_SCREEN_READER, CLAUDE_CODE_ACCESSIBILITY, CLAUDE_CODE_DISABLE_ALTERNATE_SCREEN, CLAUDE_CODE_DISABLE_MOUSE,
CLAUDE_CODE_DISABLE_MOUSE_CLICKS, CLAUDE_CODE_DISABLE_VIRTUAL_SCROLL, CLAUDE_CODE_FORCE_STRIKETHROUGH,
CLAUDE_CODE_FORCE_TERMINAL_IMAGES, CLAUDE_CODE_HIDE_CWD, CLAUDE_CODE_NATIVE_CURSOR, CLAUDE_CODE_NO_FLICKER,
CLAUDE_CODE_SCROLL_SPEED, CLAUDE_CODE_SYNTAX_HIGHLIGHT, API_TIMEOUT_MS, CLAUDE_ASYNC_AGENT_STALL_TIMEOUT_MS,
CLAUDE_CODE_FILE_READ_MAX_OUTPUT_TOKENS, CLAUDE_CODE_GLOB_TIMEOUT_SECONDS, CLAUDE_CODE_MAX_RETRIES,
CLAUDE_CODE_MAX_SUBAGENTS_PER_SESSION, CLAUDE_CODE_MAX_TOOL_USE_CONCURRENCY, CLAUDE_CODE_MAX_WEB_SEARCHES_PER_SESSION,
CLAUDE_CODE_MCP_AUTO_BACKGROUND_MS, CLAUDE_CODE_MCP_TOOL_IDLE_TIMEOUT, CLAUDE_CODE_TEAM_TEARDOWN_PARK_TIMEOUT_MS,
CLAUDE_CODE_WEB_SEARCH_REFILLS_PER_HOUR, CLAUDE_STREAM_FIRST_BYTE_TIMEOUT_MS, CLAUDE_STREAM_IDLE_TIMEOUT_MS,
MAX_STRUCTURED_OUTPUT_RETRIES, MCP_REMOTE_SERVER_CONNECTION_BATCH_SIZE, MCP_SERVER_CONNECTION_BATCH_SIZE,
SLASH_COMMAND_TOOL_CHAR_BUDGET, TASK_MAX_OUTPUT_LENGTH, MCP_CONNECTION_NONBLOCKING, CLAUDE_ENABLE_BYTE_WATCHDOG,
CLAUDE_ENABLE_BYTE_WATCHDOG_BEDROCK, CLAUDE_ENABLE_STREAM_WATCHDOG
```

### 7.4 Other `env` rules found [bundle, unverified live]

- `ANTHROPIC_CUSTOM_HEADERS` and `CLAUDE_CODE_EXTRA_BODY` in settings can be dropped whole under a condition not traced: ``${name} in settings is ignored, all of it: it names a use case or replaces the system text, which only the environment Claude Code is started with can do.``
- On a self-hosted runner the user-settings `env` block is frozen at first read.
- Managed `env` entries for OTEL endpoints "dominate" lower-trust sources: ``Dropping ${name}: ${key} is claimed by managed settings, so lower-trust scopes cannot redirect ${signal}``.
- `managedSourcesBehavior` text: `env keeps its own per-key union` across managed sources.


## 8. Model selection

### 8.1 Precedence [live]

Same directory, settings `model` set in user/project/local as in 3.1, stream-json `init.model`:

| Inputs | Model used |
|---|---|
| settings only | `local-model` (highest settings source) |
| `ANTHROPIC_MODEL=env-model` + settings | `env-model` |
| `ANTHROPIC_MODEL=env-model` + settings + `--model cli-model` | `cli-model` |
| nothing set, API key auth | `claude-opus-5-5` |

Order: `--model` (and an in-session `/model` pick) > `ANTHROPIC_MODEL` environment variable > `model` setting (policy > flag > local > project > user) > built-in default. The bundle agrees: the code that annotates where the model came from checks the session override first, then `ANTHROPIC_MODEL`, then asks which settings source supplied `model` (suffix `(from .claude/settings.json)` or `(from managed settings)`).

### 8.2 Aliases [bundle + live]

Alias list constant: `["sonnet","opus","haiku","fable","best","sonnet[1m]","opus[1m]","fable[1m]","opusplan"]`; family list `["sonnet","opus","haiku","fable"]`. `opusplan[1m]` is also handled. `default` is the picker's first row and is stored as "no `model` key" (8.5); `fallbackModel` entries accept `"default"` (`"default" expands to the default model`).

Resolution seen live through the gateway's error text: `opus` → `claude-opus-5-5`, `sonnet` → `claude-sonnet-5-5`. Picker labels: Opus 5.5, Fable 5.2, Sonnet 5.5, Haiku 5.5. `/model opus[1m]` was accepted and stored verbatim as `"model": "opus[1m]"`.

`opusplan`: opus in plan mode, sonnet otherwise (bundle: `opusplan` maps to `opus`, and the helper pairs `haiku` with `sonnet`) [unverified live]. `best`: an alias whose target `depends on the release or settings` (schema wording) [unverified].

### 8.3 Environment variables for models [bundle; names certain, semantics partly unverified]

| Variable | Meaning |
|---|---|
| `ANTHROPIC_MODEL` | Main model; beats the `model` setting [live] |
| `ANTHROPIC_DEFAULT_OPUS_MODEL`, `ANTHROPIC_DEFAULT_SONNET_MODEL`, `ANTHROPIC_DEFAULT_HAIKU_MODEL`, `ANTHROPIC_DEFAULT_FABLE_MODEL` | Model ID an alias family resolves to (the bundle reads e.g. `ANTHROPIC_DEFAULT_HAIKU_MODEL` first when resolving `haiku`) |
| `ANTHROPIC_DEFAULT_<FAMILY>_MODEL_NAME`, `..._DESCRIPTION`, `..._SUPPORTED_CAPABILITIES` | Label, subtitle and capability list for that family's picker row |
| `ANTHROPIC_DEFAULT_MODEL` | Exists; values `inherit` and `default` are special-cased [unverified] |
| `ANTHROPIC_SMALL_FAST_MODEL`, `ANTHROPIC_SMALL_FAST_MODEL_AWS_REGION` | Background/"small fast" model (older name for the haiku-class model) [unverified whether still honoured or only migrated] |
| `CLAUDE_CODE_SUBAGENT_MODEL`, `CLAUDE_CODE_SUBAGENT_MODEL_FORCE` | Model for subagents |
| `CLAUDE_CODE_WORKFLOW_SUBAGENT_MODEL` | Model for workflow subagents (refused from project `env`) |
| `CLAUDE_CODE_AUTO_MODE_MODEL` | Model for the auto-mode classifier |
| `ANTHROPIC_CUSTOM_MODEL_OPTION` | Adds one extra row to `/model` whose value is this model ID [live] |
| `ANTHROPIC_CUSTOM_MODEL_OPTION_NAME` | Row label [live] |
| `ANTHROPIC_CUSTOM_MODEL_OPTION_DESCRIPTION` | Row subtitle [live] |
| `ANTHROPIC_CUSTOM_MODEL_OPTION_SUPPORTED_CAPABILITIES` | Capability list for that model |
| `CLAUDE_CODE_EFFORT_LEVEL`, `CLAUDE_CODE_SUBAGENT_EFFORT`, `CLAUDE_CODE_ALWAYS_ENABLE_EFFORT` | Effort overrides |
| `CLAUDE_CODE_MODEL_CATALOG`, `CLAUDE_CODE_MODEL_CATALOG_URL` | Signed model catalog (see `modelCatalogUrl`) |
| `CLAUDE_CODE_MAX_CONTEXT_TOKENS`, `CLAUDE_CODE_AUTO_COMPACT_WINDOW`, `CLAUDE_CODE_DISABLE_UNKNOWN_MODEL_WINDOW_ENFORCEMENT` | Context window handling for unknown models |

### 8.4 `/model` picker (verbatim captures) [live]

Launched with `--model gpt-6-luna` (an unknown model). The banner shows `gpt-6-luna · API Usage Billing` and the warning `⚠ Model "gpt-6-luna" isn't recognized · context assumed to be 1m tokens · update Claude Code, or see the docs`. The unknown session model is appended as a row described `Custom model`:

```text
  Select model
  Your pick is the default for new sessions. For other models, use --model.

    1. Default (recommended)  Use the default model (currently Opus 5.5) · $4/$20 per Mtok
    2. Opus                   Opus 5.5 · Best for everyday, complex tasks · $4/$20 per Mtok
    3. Fable                  Fable 5.2 · Most capable for your hardest and longest-running tasks · $8/$40 per Mtok
    4. Sonnet                 Sonnet 5.5 · Efficient for routine tasks · $2/$10 per Mtok
    5. Haiku                  Haiku 5.5 · Fastest for quick answers · $0.10/$0.50 per Mtok ($0.50/$2.50 for prompts
                              over 100k)
  ❯ 6. gpt-6-luna ✔           Custom model

  ● High effort (default) ←/→ to adjust

  ↑/↓ to navigate · s to use this session only · Enter to save · Esc to cancel
```

Launched without `--model`, with `ANTHROPIC_CUSTOM_MODEL_OPTION=gpt-6-luna ANTHROPIC_CUSTOM_MODEL_OPTION_NAME='Luna Six' ANTHROPIC_CUSTOM_MODEL_OPTION_DESCRIPTION='Local gateway model'`:

```text
  Select model
  Your pick is the default for new sessions. For other models, use --model.

  ❯ 1. Default (recommended) ✔  Use the default model (currently Opus 5.5) · $4/$20 per Mtok
    2. Opus                     Opus 5.5 · Best for everyday, complex tasks · $4/$20 per Mtok
    3. Fable                    Fable 5.2 · Most capable for your hardest and longest-running tasks · $8/$40 per Mtok
    4. Sonnet                   Sonnet 5.5 · Efficient for routine tasks · $2/$10 per Mtok
    5. Haiku                    Haiku 5.5 · Fastest for quick answers · $0.10/$0.50 per Mtok ($0.50/$2.50 for prompts
                                over 100k)
    6. Luna Six                 Local gateway model

  ◐ Medium effort (default) ←/→ to adjust

  ↑/↓ to navigate · s to use this session only · Enter to save · Esc to cancel
```

With user settings `"availableModels":["sonnet","claude-haiku-5-5"]` and `ANTHROPIC_CUSTOM_MODEL_OPTION=gpt-6-luna` (the custom row disappears; Default stays and still means Opus 5.5 because `enforceAvailableModels` is unset):

```text
  Select model
  Your pick is the default for new sessions. For other models, use --model.

  ❯ 1. Default (recommended) ✔  Use the default model (currently Opus 5.5) · $4/$20 per Mtok
    2. Sonnet                   Sonnet 5.5 · Efficient for routine tasks · $2/$10 per Mtok
    3. Haiku                    Haiku 5.5 · Fastest for quick answers · $0.10/$0.50 per Mtok ($0.50/$2.50 for prompts
                                over 100k)

  ◐ Medium effort (default) ←/→ to adjust

  ↑/↓ to navigate · s to use this session only · Enter to save · Esc to cancel
```

Keys: `↑/↓` move, `←/→` change effort for the highlighted model, `Enter` saves as default, `s` applies to this session only, `Esc` cancels (result line `Kept model as Opus 5.5 (default)`).

### 8.5 Where `/model` persists the choice [live]

| Action | Result line | Change in `<config dir>/settings.json` |
|---|---|---|
| Pick `Sonnet`, Enter | `Set model to Sonnet 5.5 and saved as your default for new sessions` | adds `"model": "sonnet"` (the alias, not the full ID) |
| Pick `Default`, effort moved to High, Enter | `Set model to Opus 5.5 (default) and saved as your default for new sessions with high effort` | **removes** `model`; adds `"modelSettings": {"claude-opus-5-5": {"effortLevel": "high"}}` |
| `/model opus[1m]` | `Set model to Opus 5.5 and saved as your default for new sessions` | adds `"model": "opus[1m]"` |
| Pick the custom row (`Luna Six`), Enter | `Set model to gpt-6-luna and saved as your default for new sessions` | adds `"model": "gpt-6-luna"` |

So: user settings, key `model`; effort goes to `modelSettings.<canonical model id>.effortLevel` (not the top-level `effortLevel`). Nothing is written to `.claude.json`. `--model` on the command line does not persist.

### 8.6 `availableModels` [live + schema]

With `"availableModels":["sonnet","claude-haiku-5-5"]` in **user** settings (the restriction applies from any source; the wording of messages assumes an organization):

| Action | Outcome (verbatim) |
|---|---|
| `/model opus` | `Model 'opus' is not available. Your organization restricts model selection.` |
| `/model gpt-6-luna` | `Model 'gpt-6-luna' is not available. Your organization restricts model selection.` |
| `claude -p hi --model gpt-6-luna` | stdout line `Model "gpt-6-luna" is restricted by your organization's settings. Using claude-opus-5-5 instead.` then the request goes out with the default model |
| `claude -p hi --model opus` | no message; `claude-opus-5-5` is used (it is the default model, and the default is exempt unless `enforceAvailableModels` is true) |
| `claude -p hi --model sonnet` | no message; `claude-sonnet-5-5` |

Matching rules, from the schema text: family aliases allow the whole family; a version prefix allows IDs that extend it; `availableModelsMatch: "exact"` (managed only) tightens that; `deniedModels` (managed only) subtracts; empty array means only the default model; undefined means everything.

`modelOverrides` (`record<string,string>`): `Override mapping from Anthropic model ID (e.g. "claude-opus-4-6") to provider-specific model ID (e.g. a Bedrock inference profile ARN)`. Not exercised.

`modelPicker`: replaces or extends the picker rows; honoured from managed, flag and user settings only; highest source wins whole. Not exercised.

### 8.7 Unknown `--model` [live]

Sent to the API unchanged. `-p` prints two stderr lines (quoted in 2.2). Interactive shows the banner warning quoted in 8.4. Context window assumed 1m tokens. The call succeeded against the gateway (`claude -p "Reply with the single word OK" --model gpt-6-luna` → `OK`, exit 0).


## 9. `/config` UI

### 9.1 Screen [live]

`/config` opens a panel titled `Settings` with tabs `Status`, `Config`, `Usage`, `Stats` (the `Config` tab is selected), a search box `⌕ Search settings…`, and a scrolling list. Footer hints change with the row type: `↑/↓ to navigate · Space to toggle · / to search · Esc to close` (boolean), `... · Enter to open · ...` (rows ending in `›`), `↓ to navigate · ←/→ to switch · Esc to close` (on the tab bar). The list wraps from the last row to the first. On close, a summary is printed under the command, one line per change, e.g. `Set Auto-compact to off`, `Set Editor mode to vim`.

All 44 rows as shown in a fresh config directory (API key auth, Linux, terminal 120x50), in order:

```text
    Auto-compact                                on
    Auto-compact window                         auto ›
    Idle compaction                             on
    Continue automatically at usage limit       on
    Switch models when a message is flagged     Switch automatically ›
    Show tips                                   on
    Reduce motion                               off
    Thinking mode                               on
    Prompt suggestions                          on
    Session recap                               on
    Rewind code (checkpoints)                   on
    Dynamic workflows                           on
    Ultracode keyword trigger                   on
    Dynamic workflow size                       medium (default)
    Artifacts                                   on
    Verbose output                              off
    Terminal progress bar                       on
    Show turn duration                          on
    Time format                                 auto ›
    Default permission mode                     Auto (default)
    Worktree base ref                           fresh
    Use auto mode during plan                   on
    Respect .gitignore in file picker           on
    Skip the /copy picker                       off
    Copy on select                              on
    Auto-scroll                                 on
    Open agents view by default                 off
    ← opens agents                              on
    Auto-update channel                         latest ›
    Theme                                       Auto (match terminal) ›
    Local notifications                         Auto
    Output style                                default ›
    Language                                    Default (English) ›
    Editor mode                                 normal
    Question auto-continue timeout              never
    Show last response in external editor       off
    Show PR status footer                       on
    Model                                       gpt-6-luna ›
    Auto-connect to IDE (external terminal)     off
    Claude in Chrome enabled by default         off
    Dialog expiry                               default
    Messaging                                   2 settings ›
    Use custom API key: dummy                   on
    Project instructions · cc-plugin-agents-md  claude-md-or-agents-md ›
```

### 9.2 Where each row writes

"user settings" = `<config dir>/settings.json` (source `userSettings`); "local settings" = `<project>/.claude/settings.local.json`; "global" = `<config dir>/.claude.json` top level. Evidence: **live** = toggled and the config directory diffed; **bundle** = the row's `onChange` handler calls the user-settings writer, the local-settings writer or the global-config writer.

| Row | Row id | Storage | Key and value notes | Evidence |
|---|---|---|---|---|
| Auto-compact | `autoCompact` | user settings | `autoCompactEnabled` (wrote `false`) | live |
| Auto-compact window | | user settings | `autoCompactWindow` or `modelSettings.<model>.autoCompactWindow` (`/autocompact saves here` per schema) | unverified |
| Idle compaction | `idleCompaction` | user settings | `idleCompaction` | bundle |
| Continue automatically at usage limit | `autoContinueAtUsageLimit` | user settings | `autoContinueAtUsageLimit` | bundle |
| Switch models when a message is flagged | `switchModelsOnFlag` | user settings (through a helper) | `switchModelsOnFlag`; options `Switch automatically` / ask each time | bundle, target file unverified |
| Show tips | `tips` | user settings | `spinnerTipsEnabled` (wrote `false`) | live |
| Reduce motion | `reduceMotion` | user settings | `prefersReducedMotion` | bundle |
| Thinking mode | `thinking` | user settings | `alwaysThinkingEnabled`: off writes `false`, on **removes** the key | bundle |
| Prompt suggestions | `promptSuggestionEnabled` | user settings | `promptSuggestionEnabled`: off writes `false`, on removes the key | bundle |
| Session recap | `recap` | user settings | `awaySummaryEnabled`: off writes `false`, on removes the key | bundle |
| Rewind code (checkpoints) | `checkpoints` | user settings | `fileCheckpointingEnabled` | bundle |
| Dynamic workflows | `workflows` | user settings | `enableWorkflows`, and clears `disableWorkflows` | bundle |
| Ultracode keyword trigger | `workflowKeywordTriggerEnabled` | user settings | `workflowKeywordTriggerEnabled` | bundle |
| Dynamic workflow size | `workflowSizeGuideline` | **global** | `workflowSizeGuideline`: `unrestricted`, `small`, `medium`, `large`. Row hidden when a settings file sets the key | bundle |
| Artifacts | `artifacts` | user settings | `enableArtifact`, and clears `disableArtifact` | bundle |
| Verbose output | `verbose` | user settings | `verbose` (wrote `true`) | live |
| Terminal progress bar | `progressBar` | user settings | `terminalProgressBarEnabled` | bundle |
| Show turn duration | `turnDuration` | user settings | `showTurnDuration` | bundle |
| Time format | `timeFormat` | user settings | `timeFormat`: `auto`, `12-hour`, `24-hour`, `24-hour-utc` | bundle |
| Default permission mode | `permissionMode` | user settings | `permissions.defaultMode`. Options: `default`, `plan`, then the other modes except `bypassPermissions` | bundle |
| Worktree base ref | `worktreeBaseRef` | user settings | `worktree.baseRef`: `fresh`, `head` | bundle |
| Use auto mode during plan | `useAutoModeDuringPlan` | user settings | `useAutoModeDuringPlan` | bundle |
| Respect .gitignore in file picker | `gitignore` | **global** | `respectGitignore` (wrote `false`) | live |
| Skip the /copy picker | `copyFullResponse` | **global** | `copyFullResponse` | bundle |
| Copy on select | `copyOnSelect` | **global** | `copyOnSelect` (wrote `false`) | live |
| Auto-scroll | `autoScroll` | user settings | `autoScrollEnabled` | bundle |
| Open agents view by default | `defaultToAgentsView` | **global** | `defaultToAgentsView` | bundle |
| ← opens agents | `leftArrowOpensAgents` | **global** | `leftArrowOpensAgents` | bundle |
| Auto-update channel | `autoUpdatesChannel` | user settings (submenu) | `autoUpdatesChannel`: `latest`, `stable` (schema also allows `rc`) | bundle label, write path unverified |
| Theme | | user settings | `theme` (onboarding wrote `"theme": "auto"`) | live (onboarding) |
| Local notifications | `notifChannel` | user settings | `preferredNotifChannel` (cycling once wrote `"iterm2"`, shown as `iTerm2 (OSC 9)`) | live |
| Output style | `outputStyle` | **local settings** | `outputStyle` | bundle |
| Language | `language` | user settings | `language` | bundle |
| Editor mode | `editor` | user settings | `editorMode`: `normal`, `vim` (wrote `"vim"`) | live |
| Question auto-continue timeout | `askUserQuestionTimeout` | user settings | `askUserQuestionTimeout`: `60s`, `5m`, `10m`, `never` | bundle |
| Show last response in external editor | `externalEditorContext` | **global** | `externalEditorContext` | bundle |
| Show PR status footer | `prStatus` | **global** | `prStatusFooterEnabled` | bundle |
| Model | `model` | user settings | `model` (same code path as `/model`; `default` removes the key) | live through `/model` |
| Auto-connect to IDE (external terminal) | `autoConnectIde` | **global** | `autoConnectIde` | bundle |
| Claude in Chrome enabled by default | `chrome` | **global** | `claudeInChromeDefaultEnabled` | bundle |
| Dialog expiry | `dialogExpiry` | user settings | `dialogExpiry` | bundle |
| Messaging (submenu, 2 settings) | `crossSessionInbound`, `remoteMessageReceipts` | user settings | `crossSessionInbound`; `remoteMessageReceipts` (`on` removes the key) | bundle |
| Use custom API key: … | `apiKey` | **global** | `customApiKeyResponses.approved` / `.rejected` | bundle |
| Project instructions · cc-plugin-agents-md | | plugin option | presumably `pluginConfigs["cc-plugin-agents-md@builtin"].options` | unverified |

Rows defined in the bundle but not shown in this environment (feature-gated or platform-specific), with their storage: `Show message timestamps` (user `showMessageTimestamps`), `Precompute compaction` (user `precomputeCompactionEnabled`), `Show status in terminal tab` (global `showStatusInTerminalTab`), `Fast mode (...)` (user `fastMode`: `true` or removed), `Claude-drafted feedback` (`feedbackDrafts`), `Show Clawd carrying files` (user `clawdFileProgressEnabled`), `Default view` (**local** `defaultView`: `transcript`, `chat`, `default`), `Claude-proposed goals` (user `modelProposedGoals`), `Diff tool` (global `diffTool`: `terminal`, `auto`), `Auto-install IDE extension` (global `autoInstallIdeExtension`), teammate mode (user `teammateMode`), `Enable Remote Control for all sessions` (`true`/`false`/`default`), `Push when actions required` (`inputNeededNotifEnabled`), `Push when Claude decides` (`agentPushNotifEnabled`), `Notifications`, `Agents view`, `External CLAUDE.md includes`, `Use this machine's settings in cloud sessions`, `Unattended commands from cloud sessions on this computer`, `How Claude uses the apps you allow`, `Always deliver in this session`, `Synced project memory`, message delay after Stop.

A row can carry a "notice" naming a higher source that overrides it (the handlers pass the key and a source to a notice helper), and some rows become read-only (`managedEnum`) under policy [bundle, not exercised].

### 9.3 Diff from the live toggles [live]

Toggled: Auto-compact, Show tips, Verbose output, Respect .gitignore, Copy on select, Local notifications, Editor mode.

```text
.claude.json:
+  "copyOnSelect": false,
+  "respectGitignore": false,
settings.json (was {"theme": "auto"}):
+  "autoCompactEnabled": false,
+  "editorMode": "vim",
+  "preferredNotifChannel": "iterm2",
+  "spinnerTipsEnabled": false,
+  "verbose": true
```

User `settings.json` after those toggles and the `/model` steps of 8.5 (key order as written by the program):

```json
{
  "spinnerTipsEnabled": false,
  "modelSettings": {
    "claude-opus-5-5": {
      "effortLevel": "high"
    }
  },
  "theme": "auto",
  "editorMode": "vim",
  "verbose": true,
  "preferredNotifChannel": "iterm2",
  "autoCompactEnabled": false,
  "model": "opus[1m]"
}
```


## 10. Auth settings

### 10.1 `apiKeyHelper` [bundle; not run live]

| Aspect | Finding |
|---|---|
| Schema | `apiKeyHelper`: string, `Path to a script that outputs authentication values` |
| Execution | Run as a shell command with a 600000 ms (10 min) timeout. Working directory is the session directory, or `/` when the helper is named by an administrator source (then also with a reduced environment). |
| Output contract | stdout, trimmed, is the key. Empty output → error `did not return a value`. Output that is not a printable-ASCII token → `returned output that cannot be used as an API key: <why>. The script must print only the key to stdout.` Non-zero exit → `exited <code>: <first 500 chars of stderr>`; timeout → `timed out`. |
| Failure report | stderr, in red: `apiKeyHelper failed: <message>`; debug log: `Error getting API key from apiKeyHelper: <message>` |
| Cache TTL | `CLAUDE_CODE_API_KEY_HELPER_TTL_MS`, default **300000** ms (5 min). Must be a number >= 0, otherwise logged: `Found CLAUDE_CODE_API_KEY_HELPER_TTL_MS env var, but it was not a valid number. Got <value>` and the default is used. |
| Cache behaviour | Stale-while-revalidate: within the TTL the cached value is returned; after the TTL the cached value is **still returned** while one background refresh runs. If the cached value is a token with an expiry (JWT-like) and it is about to expire, the refresh is awaited instead. |
| On helper failure | Background refresh with a previous good value: keep the old value and restart its TTL. No previous value (or a forced refresh): cache the placeholder value `" "` (one space), so requests go out with an unusable key and fail at the API. |
| 401 handling | A cache-reset function exists (drops the cached value and bumps an epoch so in-flight results are discarded). Which API statuses call it was not traced [unverified]. |
| Trust | Not run from an untrusted folder's project/local settings: see the message in 3.4. If it would run before trust is confirmed the bundle throws `Security: apiKeyHelper executed before workspace trust is confirmed. ...` |
| Sources | Accepted in any settings file by the schema; honoured from user, flag and managed settings, and from project/local settings only once the folder is trusted (or in headless mode per the trust rules). In managed "merge" mode it is taken from the highest managed source only. Also present in the legacy global-config key list (`.claude.json` `apiKeyHelper`). |
| `--bare` | Help text: `Anthropic auth is strictly ANTHROPIC_API_KEY or apiKeyHelper via --settings (OAuth and keychain are never read).` |
| Related helpers | `proxyAuthHelper` (`CLAUDE_CODE_PROXY_AUTH_HELPER_TTL_MS`, `CLAUDE_CODE_ENABLE_PROXY_AUTH_HELPER`), `awsAuthRefresh`, `awsCredentialExport`, `gcpAuthRefresh`, `otelHeadersHelper` |

### 10.2 Credential sources and their labels [bundle + live]

The bundle maps each credential source to a label used in messages: `ANTHROPIC_API_KEY` (` from ANTHROPIC_API_KEY`), `apiKeyHelper` (` from apiKeyHelper`), `/login managed key` (` from the saved /login API key`), `ANTHROPIC_AUTH_TOKEN`, `CLAUDE_CODE_OAUTH_TOKEN`, `CLAUDE_CODE_OAUTH_TOKEN_FILE_DESCRIPTOR`, `CCR_OAUTH_TOKEN_FILE`.

| Item | Finding | Evidence |
|---|---|---|
| `ANTHROPIC_API_KEY` in `-p` | Used directly; `init.apiKeySource` = `"ANTHROPIC_API_KEY"` | live |
| `ANTHROPIC_API_KEY` interactive, first run | Dialog `Detected a custom API key in your environment` / `ANTHROPIC_API_KEY: sk-ant-...dummy` / `Do you want to use this API key?` with `Yes` and `No (recommended)` (default No). The answer is stored in `.claude.json` `customApiKeyResponses` and can be flipped by the `/config` row `Use custom API key: …` | live |
| No credentials, `-p` | stdout `Not logged in · Please run /login`, exit 1 | live |
| `ANTHROPIC_AUTH_TOKEN` | Bearer token alternative to the API key | bundle name, not exercised |
| `ANTHROPIC_BASE_URL` | Custom endpoint. `claude doctor` reports `ANTHROPIC_BASE_URL: set to a custom host` and skips remote managed settings and Remote Control | live |
| `ANTHROPIC_CUSTOM_HEADERS` | Extra request headers, newline-separated `Name: value`. Restricted when it comes from settings (7.4) | bundle |
| `ANTHROPIC_BETAS`, `--betas` | Extra beta headers (`API key users only`) | help, bundle name |
| `CLAUDE_CODE_API_KEY_FILE_DESCRIPTOR`, `CLAUDE_CODE_OAUTH_TOKEN`, `CLAUDE_CODE_OAUTH_TOKEN_FILE_DESCRIPTOR` | Credential passed by fd or env | bundle names |
| `forceLoginMethod`, `forceLoginOrgUUID`, `forceLoginGatewayUrl` | Login pins (section 5) | schema |
| `claude auth login|logout|status`, `claude setup-token` | See help in 1.2 | live (help) |

### 10.3 Provider switches (names only) [bundle]

| Provider | Selector | Skip-auth | Base URL |
|---|---|---|---|
| Amazon Bedrock | `CLAUDE_CODE_USE_BEDROCK` | `CLAUDE_CODE_SKIP_BEDROCK_AUTH` | `ANTHROPIC_BEDROCK_BASE_URL` |
| Google Vertex AI | `CLAUDE_CODE_USE_VERTEX` | `CLAUDE_CODE_SKIP_VERTEX_AUTH` | `ANTHROPIC_VERTEX_BASE_URL` |
| Microsoft Foundry | `CLAUDE_CODE_USE_FOUNDRY` | `CLAUDE_CODE_SKIP_FOUNDRY_AUTH` | `ANTHROPIC_FOUNDRY_BASE_URL` (also `ANTHROPIC_FOUNDRY_RESOURCE`, `ANTHROPIC_FOUNDRY_API_KEY`) |
| Claude Platform on AWS | `CLAUDE_CODE_USE_ANTHROPIC_AWS` | `CLAUDE_CODE_SKIP_ANTHROPIC_AWS_AUTH` | `ANTHROPIC_AWS_BASE_URL` (also `ANTHROPIC_AWS_API_KEY`) |
| Claude Platform on Google Cloud | `CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD` | `CLAUDE_CODE_SKIP_ANTHROPIC_GOOGLE_CLOUD_AUTH` | `ANTHROPIC_GOOGLE_CLOUD_BASE_URL` |
| Bedrock Mantle | `CLAUDE_CODE_USE_MANTLE` | `CLAUDE_CODE_SKIP_MANTLE_AUTH` | `ANTHROPIC_BEDROCK_MANTLE_BASE_URL` |
| Cloud gateway sign-in | `CLAUDE_CODE_USE_GATEWAY` | | |
| Anthropic API, custom host | | | `ANTHROPIC_BASE_URL` |

Also: `AWS_BEARER_TOKEN_BEDROCK`, `AWS_REGION`, `AWS_DEFAULT_REGION`, `AWS_PROFILE`, `ANTHROPIC_BEDROCK_REGION_PREFIX`, `ANTHROPIC_BEDROCK_SERVICE_TIER`, `VERTEX_REGION_CLAUDE_*` (one per model family/version), `CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST`, `CLAUDE_CODE_HOST_AUTH_ENV_VAR`. The settings key `allowedProviders` (managed only) restricts which may be used.

## 10b. MCP server scopes and storage [live]

`claude mcp add -s <scope>`; default scope `local`. Bad scope: `Invalid scope: bogus. Must be one of: local, user, project, dynamic, enterprise, claudeai, managed, agent` (exit 1). Only `local`, `user`, `project` are writable from the CLI; the rest are read-only origins.

| Scope | Stored in | Success message (verbatim) |
|---|---|---|
| `local` | `<config dir>/.claude.json` → `projects["<abs project path>"].mcpServers.<name>` | `Added stdio MCP server srv-local with command: echo hi to local config` / `File modified: <config dir>/.claude.json [project: <abs project path>]` |
| `user` | `<config dir>/.claude.json` → top-level `mcpServers.<name>` | `Added stdio MCP server srv-user with command: echo hi to user config` / `File modified: <config dir>/.claude.json` |
| `project` | `<project root>/.mcp.json` → `mcpServers.<name>` | `Added stdio MCP server srv-project with command: echo hi to project config` / `File modified: <project>/.mcp.json` |
| `enterprise` | `managed-mcp.json` in the managed settings directory | bundle |
| `managed` | settings key `managedMcpServers` (label `managed settings (managedMcpServers)`) | bundle |
| `dynamic` | `--mcp-config` / SDK (label `Dynamically configured`) | bundle |
| `claudeai` | claude.ai connectors | bundle |
| `agent` | agent frontmatter | bundle |

Entry shapes as written: stdio `{"type":"stdio","command":"echo","args":["hi"],"env":{}}`; HTTP `{"type":"http","url":"https://example.invalid/mcp","headers":{"X-A":"b"}}`. Transport values: `stdio`, `sse`, `http` (`streamable-http` accepted as `http`); otherwise `Invalid transport type: <x>. Must be one of: stdio, sse, http (or streamable-http)`.

Approval state of `.mcp.json` servers: `enabledMcpjsonServers` / `disabledMcpjsonServers` (both exist as settings keys and as per-project keys in `.claude.json`), and `enableAllProjectMcpServers`. `claude mcp reset-project-choices` clears them. Reasons MCP config is ignored, as labelled in the bundle: `strictPluginOnlyCustomization`, `--strict-mcp-config`, `--safe-mode`, `--bare`, `remote mode`, `enterprise MCP config`, `this cloud session`.


## 11. Environment variables

### 11.1 Configuration variables with known meaning

Meaning source: schema descriptions, help text, or behaviour seen in this study. Names are certain; a meaning without a label is [bundle/schema].

| Variable | Meaning |
|---|---|
| `CLAUDE_CONFIG_DIR` | Config directory replacing `~/.claude`; `.claude.json` then lives inside it [live]. Cannot be set from a project `env` block |
| `CLAUDE_CODE_SIMPLE` | Set to 1 by `--bare` |
| `CLAUDE_CODE_SAFE_MODE` | Set to 1 by `--safe-mode` |
| `CLAUDE_CODE_MANAGED_SETTINGS_PATH` | Managed settings location override [unverified] |
| `CLAUDE_CODE_PROCESS_WRAPPER` | Same as setting `processWrapper`; the variable wins |
| `CLAUDE_CODE_IGNORE_PERSISTED_TRUST` | Ignore stored workspace trust (`--ignore-persisted-trust`) |
| `ANTHROPIC_MODEL`, `ANTHROPIC_DEFAULT_*_MODEL`, `ANTHROPIC_CUSTOM_MODEL_OPTION*`, `ANTHROPIC_SMALL_FAST_MODEL`, `CLAUDE_CODE_SUBAGENT_MODEL` | Section 8.3 |
| `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, `ANTHROPIC_BASE_URL`, `ANTHROPIC_CUSTOM_HEADERS`, `ANTHROPIC_BETAS`, `CLAUDE_CODE_API_KEY_HELPER_TTL_MS`, `CLAUDE_CODE_USE_*`, `CLAUDE_CODE_SKIP_*_AUTH` | Section 10 |
| `CLAUDE_CODE_EFFORT_LEVEL` | Effort; clamped by `maxEffortLevel` |
| `CLAUDE_CODE_SUBAGENT_EFFORT`, `CLAUDE_CODE_ALWAYS_ENABLE_EFFORT` | Effort variants |
| `MAX_THINKING_TOKENS`, `CLAUDE_CODE_DISABLE_THINKING`, `CLAUDE_CODE_DISABLE_ADAPTIVE_THINKING`, `DISABLE_INTERLEAVED_THINKING` | Thinking controls |
| `CLAUDE_CODE_MAX_OUTPUT_TOKENS`, `CLAUDE_CODE_MAX_CONTEXT_TOKENS` | Token limits |
| `CLAUDE_CODE_AUTO_COMPACT_WINDOW` | Auto-compact window; at least 100k, accepts `200k`/`200000`. Invalid value message: `CLAUDE_CODE_AUTO_COMPACT_WINDOW="…" isn't a usable size, so Claude Code ignores it. Set it to a size of at least 100k, such as 200k or 200000, or unset it.` |
| `CLAUDE_AUTOCOMPACT_PCT_OVERRIDE`, `DISABLE_AUTO_COMPACT`, `DISABLE_COMPACT`, `CLAUDE_CODE_IDLE_COMPACT_MIN_TOKENS` | Compaction controls |
| `CLAUDE_CODE_PROMPT_CACHE_TTL`, `CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL`, `ENABLE_PROMPT_CACHING_1H`, `DISABLE_PROMPT_CACHING`, `DISABLE_PROMPT_CACHING_{FABLE,HAIKU,OPUS,SONNET}` | Prompt cache; the TTL variables beat settings `promptCacheTtl` / `subagentPromptCacheTtl` |
| `CLAUDE_CODE_EXTRA_BODY`, `CLAUDE_CODE_EXTRA_METADATA` | Extra request body / metadata |
| `API_TIMEOUT_MS`, `CLAUDE_CODE_MAX_RETRIES`, `CLAUDE_STREAM_IDLE_TIMEOUT_MS`, `CLAUDE_STREAM_FIRST_BYTE_TIMEOUT_MS` | Request timeouts and retries |
| `BASH_DEFAULT_TIMEOUT_MS`, `BASH_MAX_TIMEOUT_MS`, `BASH_DEFAULT_BACKGROUND_TIMEOUT_MS` | Bash tool timeouts |
| `BASH_MAX_OUTPUT_LENGTH` | Bash output read-back size; replaced by setting `bashOutputMaxChars` when that is set |
| `TASK_MAX_OUTPUT_LENGTH` | Task output size |
| `CLAUDE_BASH_MAINTAIN_PROJECT_WORKING_DIR` | Reset cwd after each Bash command |
| `CLAUDE_CODE_USE_POWERSHELL_TOOL` | Enable the PowerShell tool |
| `MCP_TIMEOUT` | MCP connect timeout; a project `env` may only raise it |
| `MCP_TOOL_TIMEOUT`, `MCP_CONNECT_TIMEOUT_MS`, `MAX_MCP_OUTPUT_TOKENS`, `MCP_SERVER_CONNECTION_BATCH_SIZE`, `MCP_REMOTE_SERVER_CONNECTION_BATCH_SIZE`, `MCP_CONNECTION_NONBLOCKING`, `MCP_CLIENT_SECRET`, `CLAUDE_CODE_MAX_MCP_DESCRIPTION_LENGTH` | MCP limits and auth (`MCP_CLIENT_SECRET` per `claude mcp add --client-secret` help) |
| `ENABLE_TOOL_SEARCH`, `SLASH_COMMAND_TOOL_CHAR_BUDGET`, `CLAUDE_CODE_MAX_TOOL_USE_CONCURRENCY`, `CLAUDE_CODE_FILE_READ_MAX_OUTPUT_TOKENS`, `CLAUDE_CODE_GLOB_TIMEOUT_SECONDS` | Tool behaviour |
| `DISABLE_TELEMETRY`, `DISABLE_ERROR_REPORTING`, `DO_NOT_TRACK`, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC`, `DISABLE_GROWTHBOOK`, `CLAUDE_CODE_DISABLE_FEATURE_FLAGS` | Telemetry and network opt-outs |
| `DISABLE_AUTOUPDATER`, `DISABLE_UPDATES`, `FORCE_AUTOUPDATE_PLUGINS`, `DISABLE_INSTALLATION_CHECKS` | Updates |
| `DISABLE_BUG_COMMAND`, `DISABLE_FEEDBACK_COMMAND`, `DISABLE_DOCTOR_COMMAND`, `DISABLE_LOGIN_COMMAND`, `DISABLE_LOGOUT_COMMAND`, `DISABLE_UPGRADE_COMMAND`, `DISABLE_EXTRA_USAGE_COMMAND`, `DISABLE_INSTALL_GITHUB_APP_COMMAND`, `DISABLE_COST_WARNINGS` | Hide commands / warnings |
| `CLAUDE_CODE_DISABLE_BUNDLED_SKILLS` | Same as setting `disableBundledSkills` |
| `CLAUDE_CODE_DISABLE_AGENT_VIEW` | Same as setting `disableAgentView` |
| `CLAUDE_CODE_DISABLE_WORKFLOWS` | Disables Workflows |
| `CLAUDE_CODE_DISABLE_FILE_CHECKPOINTING`, `CLAUDE_CODE_DISABLE_BACKGROUND_TASKS`, `CLAUDE_CODE_DISABLE_FAST_MODE`, `CLAUDE_CODE_DISABLE_TERMINAL_TITLE`, `CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS`, `CLAUDE_CODE_DISABLE_ARTIFACT` | Feature switches |
| `CLAUDE_CODE_NO_FLICKER` | Same as `tui: "fullscreen"` |
| `CLAUDE_AX_SCREEN_READER`, `CLAUDE_CODE_ACCESSIBILITY` | Screen-reader output; overrides setting `axScreenReader` |
| `CLAUDE_CODE_ATTRIBUTION_PROJECT`, `CLAUDE_CODE_ATTRIBUTION_HEADER` | Usage attribution; beats setting `attributionProject` |
| `CLAUDE_CODE_USER_DIALOG_TIMEOUT_MS` | Overrides setting `dialogExpiry` |
| `CLAUDE_CODE_TOTAL_TOKENS_REMINDER*` | Override `totalTokensReminder*` settings |
| `CLAUDE_CODE_MODEL_CATALOG`, `CLAUDE_CODE_MODEL_CATALOG_URL`, `CLAUDE_CODE_CLIENT_DATA_URL`, `CLAUDE_CODE_ALLOW_OTHER_MODELS` | Model catalog / client data |
| `CLAUDE_CODE_ENABLE_TELEMETRY`, `OTEL_*`, `OTEL_LOG_USER_PROMPTS`, `OTEL_LOG_TOOL_CONTENT`, `OTEL_LOG_TOOL_DETAILS`, `OTEL_METRICS_INCLUDE_*` | OpenTelemetry export |
| `HTTPS_PROXY`, `HTTP_PROXY`, `NO_PROXY`, `NODE_EXTRA_CA_CERTS`, `CLAUDE_CODE_CERT_STORE`, `CLAUDE_CODE_CLIENT_CERT`, `CLAUDE_CODE_CLIENT_KEY`, `CLAUDE_CODE_CLIENT_KEY_PASSPHRASE` | Network path and TLS |
| `CLAUDE_CODE_TMPDIR`, `CLAUDE_TMPDIR`, `CLAUDE_CODE_DEBUG_LOGS_DIR`, `CLAUDE_CODE_PLUGIN_CACHE_DIR`, `CLAUDE_CODE_PLUGIN_DIRS` | Directories |
| `CLAUDE_CODE_ENTRYPOINT`, `CLAUDE_CODE_ENVIRONMENT_KIND`, `CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST` | Set by hosts (Desktop, SDK, runners) |
| `CLAUDE_CODE_ENABLE_XAA` | Adds `xaaIdp` to the settings schema |
| `USE_BUILTIN_RIPGREP` | Use bundled ripgrep |
| `IS_SANDBOX`, `IS_DEMO` | Environment markers |

### 11.2 Every name found [bundle]

1256 names: the union of the bundle's typed environment registry (1187 names, with the declared parser: `str`, `rawStr`, `bool`, `triBool`, `int(...)`, `names(n)`), plus every `process.env.X` reference, filtered to the prefixes `CLAUDE_`, `ANTHROPIC_`, `DISABLE_`, `ENABLE_`, `MAX_`, `BASH_`, `MCP_`, `API_`, `USE_`, `FORCE_`, `CCR_`, `OTEL_`, `VERTEX_`, `AWS_BEARER`, `SLASH_`, `TASK_`, `IS_`, `DEBUG`, `DEV`, `SELF_HOSTED`. A blank type means the name is read directly and is not in the registry. Meanings beyond 11.1 are [unverified]; many are internal experiment switches (`CLAUDE_CODE_<ADJECTIVE>_<ANIMAL>`).

```text
ANTHROPIC_API_KEY  ?
ANTHROPIC_AUTH_TOKEN  ?
ANTHROPIC_AWS_API_KEY  ?
ANTHROPIC_AWS_BASE_URL  ?
ANTHROPIC_AWS_WORKSPACE_ID  ?
ANTHROPIC_BASE_URL  ?
ANTHROPIC_BEDROCK_BASE_URL  ?
ANTHROPIC_BEDROCK_MANTLE_BASE_URL  ?
ANTHROPIC_BEDROCK_REGION_PREFIX  ?
ANTHROPIC_BEDROCK_SERVICE_TIER  ?
ANTHROPIC_BETAS
ANTHROPIC_CONFIG_DIR  str
ANTHROPIC_CUSTOM_HEADERS
ANTHROPIC_CUSTOM_MODEL_OPTION  ?
ANTHROPIC_CUSTOM_MODEL_OPTION_DESCRIPTION  ?
ANTHROPIC_CUSTOM_MODEL_OPTION_NAME  ?
ANTHROPIC_DEFAULT_FABLE_MODEL  ?
ANTHROPIC_DEFAULT_FABLE_MODEL_DESCRIPTION  ?
ANTHROPIC_DEFAULT_FABLE_MODEL_NAME  ?
ANTHROPIC_DEFAULT_HAIKU_MODEL  ?
ANTHROPIC_DEFAULT_HAIKU_MODEL_DESCRIPTION  ?
ANTHROPIC_DEFAULT_HAIKU_MODEL_NAME  ?
ANTHROPIC_DEFAULT_MODEL  ?
ANTHROPIC_DEFAULT_OPUS_MODEL  ?
ANTHROPIC_DEFAULT_OPUS_MODEL_DESCRIPTION  ?
ANTHROPIC_DEFAULT_OPUS_MODEL_NAME  ?
ANTHROPIC_DEFAULT_SONNET_MODEL  ?
ANTHROPIC_DEFAULT_SONNET_MODEL_DESCRIPTION  ?
ANTHROPIC_DEFAULT_SONNET_MODEL_NAME  ?
ANTHROPIC_FEDERATION_RULE_ID  ?
ANTHROPIC_FOUNDRY_API_KEY  ?
ANTHROPIC_FOUNDRY_AUTH_TOKEN  ?
ANTHROPIC_FOUNDRY_BASE_URL  ?
ANTHROPIC_FOUNDRY_RESOURCE  ?
ANTHROPIC_GOOGLE_CLOUD_BASE_URL  ?
ANTHROPIC_GOOGLE_CLOUD_LOCATION  ?
ANTHROPIC_GOOGLE_CLOUD_PROJECT  ?
ANTHROPIC_GOOGLE_CLOUD_WORKSPACE_ID  ?
ANTHROPIC_IDENTITY_TOKEN_FILE  ?
ANTHROPIC_MODEL  ?
ANTHROPIC_ORGANIZATION_ID  ?
ANTHROPIC_PROFILE  ?
ANTHROPIC_SMALL_FAST_MODEL  ?
ANTHROPIC_SMALL_FAST_MODEL_AWS_REGION  ?
ANTHROPIC_UNIX_SOCKET  ?
ANTHROPIC_VERTEX_BASE_URL  ?
ANTHROPIC_VERTEX_PROJECT_ID  ?
ANTHROPIC_WORKSPACE_ID  ?
API_FORCE_IDLE_TIMEOUT
API_TIMEOUT_MS
AWS_BEARER_TOKEN_BEDROCK  ?
BASH_DEFAULT_BACKGROUND_TIMEOUT_MS  int
BASH_MAX_OUTPUT_LENGTH  int
CCR_AGENT_PROXY_CA_CERT_B64  ?
CCR_AGENT_PROXY_CA_WATCH_ENABLED  ?
CCR_AGENT_PROXY_CONNECTION_LIMITS_DISABLED  ?
CCR_AGENT_PROXY_ENABLED  ?
CCR_AGENT_PROXY_FRAME_HOSTS  ?
CCR_AGENT_PROXY_INCLUDE_HOSTS  ?
CCR_AGENT_PROXY_JAVA_STORE_DIRECT_DISABLED  ?
CCR_AGENT_PROXY_LONG_POOL_IDLE_DISABLED  ?
CCR_AGENT_PROXY_MAX_BUSY_TUNNELS  ?
CCR_AGENT_PROXY_NO_PROXY_LOCAL_ONLY  ?
CCR_AGENT_PROXY_NSS_PRIVATE_VIEW_DISABLED  ?
CCR_AGENT_PROXY_NSS_RECORDS_DISABLED  ?
CCR_AGENT_PROXY_RECEIVE_GATE_DISABLED  ?
CCR_AGENT_PROXY_RELAY_MODE  ?
CCR_AGENT_PROXY_TOKEN_FILE_DESCRIPTOR  str
CCR_AGENT_PROXY_UPLOAD_GATE_DISABLED  ?
CCR_BYOC_RESOURCE_WATCHDOG_TELEMETRY  bool
CCR_CHECKPOINT_URL  str
CCR_ENABLE_BUNDLE  ?
CCR_FORCE_BUNDLE  ?
CCR_ON_BRANCH_DEFAULT_GUARD  ?
CCR_SESSION_PROFILE  bool
CCR_SHR_SSE_HINTS
CCR_SPAWN_TIMESTAMP_MS
CCR_TRIGGER_SOURCE  str
CLAUDE_AFK_COUNTDOWN_MS  int
CLAUDE_AFK_TIMEOUT_MS  int
CLAUDE_AFTER_LAST_COMPACT  bool
CLAUDE_AGENTS_SELECT  str
CLAUDE_AGENT_SDK_CLIENT_APP  str
CLAUDE_AGENT_SDK_DISABLE_BUILTIN_AGENTS  bool
CLAUDE_AGENT_SDK_DISABLE_MCP_MANIFESTS  bool
CLAUDE_AGENT_SDK_MCP_NO_PREFIX  bool
CLAUDE_AGENT_SDK_VERSION  str
CLAUDE_ARTIFACT_HOST_GRANT  rawStr
CLAUDE_ASYNC_AGENT_STALL_TIMEOUT_MS  int({min:1,max:2147483647,digitsOnly:!0})
CLAUDE_AUTOCOMPACT_PCT_OVERRIDE  str
CLAUDE_AUTO_BACKGROUND_TASKS  bool
CLAUDE_AX_ANNOUNCEMENT_HOLD_MS  int({min:0})
CLAUDE_AX_PREPARK_MS  int({min:0})
CLAUDE_AX_REWRITE_HELD_ANNOUNCEMENT  triBool
CLAUDE_AX_SCREEN_READER  triBool
CLAUDE_AX_SCREEN_READER_FROM_EDITOR  bool
CLAUDE_AX_STARTUP_QUIET_MS  int({min:0})
CLAUDE_BASH_MAINTAIN_PROJECT_WORKING_DIR  bool
CLAUDE_BG_AUTH_SNAPSHOT_PATH  str
CLAUDE_BG_AUTO_MEMORY_OFF  str
CLAUDE_BG_BACKEND  str
CLAUDE_BG_CARRIED_PROMPTS_SHA256  str
CLAUDE_BG_CLAIM_AUTH  str
CLAUDE_BG_DISPATCHER_RATE_LIMIT_TIER  str
CLAUDE_BG_DISPATCHER_SUBSCRIPTION_TYPE  str
CLAUDE_BG_DISPATCH_ENTRYPOINT  str
CLAUDE_BG_GATEWAY_WITHHELD  str
CLAUDE_BG_ISOLATION  str
CLAUDE_BG_LAUNCH_MODEL_REQUEST  str
CLAUDE_BG_MEMORY_TOGGLED_OFF  str
CLAUDE_BG_POST_CLEAR_RESPAWN  bool
CLAUDE_BG_PTY_AUTH  str
CLAUDE_BG_RELOAD_NETWORK_RULES  str
CLAUDE_BG_RENDEZVOUS_SOCK  str
CLAUDE_BG_RV_AUTH  str
CLAUDE_BG_SESSION_CREDENTIAL  str
CLAUDE_BG_SESSION_PERMISSION_RULES  str
CLAUDE_BG_SILENT_PEER_TIMEOUT_MS  int({min:100,max:5000})
CLAUDE_BG_SOCKET_TOKENS_PATH  str
CLAUDE_BG_SOCK_ADMIT_SILENT_PEERS  str
CLAUDE_BG_SOURCE  str
CLAUDE_BG_STARTUP_WEDGE_MS  int
CLAUDE_BG_TCC_DISCLAIMED  str
CLAUDE_BG_WORKSPACE_TRUSTED  bool
CLAUDE_BRIDGE_BASE_URL  str
CLAUDE_BRIDGE_OAUTH_TOKEN  str
CLAUDE_BRIDGE_REATTACH_GROUPING  str
CLAUDE_BRIDGE_REATTACH_NO_BACKFILL  bool
CLAUDE_BRIDGE_REATTACH_OUTBOUND_ONLY  bool
CLAUDE_BRIDGE_REATTACH_OWNER_ACCT  str
CLAUDE_BRIDGE_REATTACH_OWNER_ORG  str
CLAUDE_BRIDGE_REATTACH_SEQ  int
CLAUDE_BRIDGE_REATTACH_SESSION  str
CLAUDE_BRIDGE_SESSION_INGRESS_URL  str
CLAUDE_BYTE_STREAM_IDLE_TIMEOUT_MS
CLAUDE_CHROME_CLASSIFIER_FLOOR  triBool
CLAUDE_CHROME_PAIRED_DEVICE_ID  str
CLAUDE_CHROME_PERMISSION_MODE  rawStr
CLAUDE_CHROME_TAB_GROUP_KEY  str
CLAUDE_CLIENT_PRESENCE_FILE  str
CLAUDE_CODE_3P_PROBE_WROTE_HAIKU_DEFAULT  ?
CLAUDE_CODE_3P_PROBE_WROTE_OPUS_DEFAULT  ?
CLAUDE_CODE_3P_PROBE_WROTE_SONNET_DEFAULT  ?
CLAUDE_CODE_3P_SEEDED_OPUS_DEFAULT  ?
CLAUDE_CODE_3P_SEEDED_SONNET_DEFAULT  ?
CLAUDE_CODE_ACCESSIBILITY  bool
CLAUDE_CODE_ACCOUNT_TAGGED_ID  ?
CLAUDE_CODE_ACCOUNT_UUID  ?
CLAUDE_CODE_ACTION  str
CLAUDE_CODE_ACT_DONT_REDERIVE  triBool
CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD  str
CLAUDE_CODE_ADDITIONAL_PROTECTION  bool
CLAUDE_CODE_AGENT  str
CLAUDE_CODE_AGENT_PROGRESS_SUMMARIES  bool
CLAUDE_CODE_AGENT_PROXY_GH_SHIM  ?
CLAUDE_CODE_AGENT_PROXY_GIT_CONFIG  ?
CLAUDE_CODE_AGENT_PROXY_GIT_HOSTS  ?
CLAUDE_CODE_ALLOW_OTHER_MODELS  ?
CLAUDE_CODE_ALT_SCREEN_FULL_REPAINT  bool
CLAUDE_CODE_ALWAYS_ENABLE_EFFORT  ?
CLAUDE_CODE_AMBER_ASTROLABE  bool
CLAUDE_CODE_API_BASE_URL  ?
CLAUDE_CODE_API_KEY_FILE_DESCRIPTOR  ?
CLAUDE_CODE_API_KEY_HELPER_TTL_MS  ?
CLAUDE_CODE_APPEND_PROMPT_HEAD  str
CLAUDE_CODE_ARTIFACT  str
CLAUDE_CODE_ARTIFACTS_API_BASE_URL  str
CLAUDE_CODE_ARTIFACTS_API_TOKEN  str
CLAUDE_CODE_ARTIFACT_ASK_FIRST  triBool
CLAUDE_CODE_ARTIFACT_ASSETS  triBool
CLAUDE_CODE_ARTIFACT_ASSET_BASE_URL  str
CLAUDE_CODE_ARTIFACT_AUTO_OPEN  str
CLAUDE_CODE_ARTIFACT_COMMENTS  triBool
CLAUDE_CODE_ARTIFACT_COMMENTS_AUTOREACT  triBool
CLAUDE_CODE_ARTIFACT_COMMENT_FAST_ACK  triBool
CLAUDE_CODE_ARTIFACT_COMMENT_FAST_ACK_FIXED  triBool
CLAUDE_CODE_ARTIFACT_COMMENT_RESPONDER  triBool
CLAUDE_CODE_ARTIFACT_DB  triBool
CLAUDE_CODE_ARTIFACT_DB_STR_REPLACE  triBool
CLAUDE_CODE_ARTIFACT_DELETE  triBool
CLAUDE_CODE_ARTIFACT_FRESH_READ  triBool
CLAUDE_CODE_ARTIFACT_HOT  triBool
CLAUDE_CODE_ARTIFACT_LIVE_BASE_URL  str
CLAUDE_CODE_ARTIFACT_LIVE_WATCH  triBool
CLAUDE_CODE_ARTIFACT_MULTI_FILE  triBool
CLAUDE_CODE_ARTIFACT_OPENING_PREFETCH  triBool
CLAUDE_CODE_ARTIFACT_OPEN_ACTION  triBool
CLAUDE_CODE_ARTIFACT_PATH_PIN  triBool
CLAUDE_CODE_ARTIFACT_PIN  triBool
CLAUDE_CODE_ARTIFACT_PRESENCE  triBool
CLAUDE_CODE_ARTIFACT_PUBLISH_EDITS  triBool
CLAUDE_CODE_ARTIFACT_QUICKSTART  triBool
CLAUDE_CODE_ARTIFACT_REPL  triBool
CLAUDE_CODE_ARTIFACT_SHARE  triBool
CLAUDE_CODE_ARTIFACT_SHARE_PROBE_REUSE_MS  int({min:0})
CLAUDE_CODE_ARTIFACT_START_KIT  triBool
CLAUDE_CODE_ARTIFACT_SYNC_BASE_URL  str
CLAUDE_CODE_ARTIFACT_TOOLSET  triBool
CLAUDE_CODE_ARTIFACT_TYPES  triBool
CLAUDE_CODE_ARTIFACT_TYPE_CATALOG  triBool
CLAUDE_CODE_ARTIFACT_TYPE_CLOUD_CREATE  triBool
CLAUDE_CODE_ARTIFACT_VERIFY  triBool
CLAUDE_CODE_ARTIFACT_VERSIONS  bool
CLAUDE_CODE_ARTIFACT_VIEWER_BASE_URL  str
CLAUDE_CODE_ATTACHMENTS_BY_PATH  bool
CLAUDE_CODE_ATTACHMENTS_IN_USER_DATA  bool
CLAUDE_CODE_ATTRIBUTION_ANNOUNCEMENT  triBool
CLAUDE_CODE_ATTRIBUTION_HEADER
CLAUDE_CODE_ATTRIBUTION_PROJECT  str
CLAUDE_CODE_ATTRIBUTION_STATUS_TIMEOUT_MS  int({min:0})
CLAUDE_CODE_AUTH_FAIL_EXIT_MS  ?
CLAUDE_CODE_AUTOMOUNT_ROOTS  str
CLAUDE_CODE_AUTOUPDATER_DISABLED_BY_HOST  str
CLAUDE_CODE_AUTO_COMPACT_WINDOW  str
CLAUDE_CODE_AUTO_CONNECT_IDE  triBool
CLAUDE_CODE_AUTO_MODE_EXTERNAL_PERMISSIONS  bool
CLAUDE_CODE_AUTO_MODE_FULL_CONTEXT  bool
CLAUDE_CODE_AUTO_MODE_MODEL  ?
CLAUDE_CODE_AUTO_MODE_SERVER  str
CLAUDE_CODE_AUTO_MODE_TIER  rawStr
CLAUDE_CODE_AWAIT_FIRST_MESSAGE  bool
CLAUDE_CODE_AWS_CHAIN_RESOLVE_TIMEOUT_MS  ?
CLAUDE_CODE_BASALT_COVE  bool
CLAUDE_CODE_BASE_REF  str
CLAUDE_CODE_BASE_REFS  str
CLAUDE_CODE_BASH_EDIT_DIFF  triBool
CLAUDE_CODE_BASH_OUTPUT_AUDIENCE_NOTE  triBool
CLAUDE_CODE_BASH_SANDBOX_SHOW_INDICATOR  bool
CLAUDE_CODE_BENCH_LIVE_COUNTS  ?
CLAUDE_CODE_BG_CLASSIFIER_MODEL  ?
CLAUDE_CODE_BG_TASKS_REPORT_RUNNING  triBool
CLAUDE_CODE_BISON_CAIRN  triBool
CLAUDE_CODE_BLOCKING_LIMIT_OVERRIDE  str
CLAUDE_CODE_BREEZY_HORIZON  str
CLAUDE_CODE_BRIDGE_CHILD_ARTIFACT  bool
CLAUDE_CODE_BRIDGE_CHILD_AUTO_DEFAULT  bool
CLAUDE_CODE_BRIDGE_CHILD_CLI_ENTRYPOINT  bool
CLAUDE_CODE_BRIDGE_CHILD_HELD_TO_AUTO  bool
CLAUDE_CODE_BRIDGE_CHILD_MACHINE_SETTINGS  bool
CLAUDE_CODE_BRIDGE_CHILD_PROJECTS_ENTRYPOINT  bool
CLAUDE_CODE_BRIDGE_CHILD_START_DIR  str
CLAUDE_CODE_BRIDGE_MCP_CARRIER  enum(["1","spent"])
CLAUDE_CODE_BRIDGE_OWNER_ACCOUNT_UUID  str
CLAUDE_CODE_BRIDGE_OWNER_ORG_UUID  str
CLAUDE_CODE_BRIDGE_PROMPT_SHA256  str
CLAUDE_CODE_BRIDGE_SESSION_ID  str
CLAUDE_CODE_BRIDGE_SETTINGS_BINDING  rawStr
CLAUDE_CODE_BRIDGE_SOURCE_DIR  str
CLAUDE_CODE_BRIEF  bool
CLAUDE_CODE_BRIEF_UPLOAD  bool
CLAUDE_CODE_BUBBLEWRAP  bool
CLAUDE_CODE_BYOC_ENABLE_DATADOG  ?
CLAUDE_CODE_CALM_MOCHI  str
CLAUDE_CODE_CCR_AFFINITY_KEY  str
CLAUDE_CODE_CCR_EARLY_HYDRATE_PREFETCH  bool
CLAUDE_CODE_CCR_EARLY_PLUGINS_SYNC  bool
CLAUDE_CODE_CCR_EARLY_REMOTE_CONNECT  bool
CLAUDE_CODE_CCR_EARLY_SKILLS_SYNC  bool
CLAUDE_CODE_CCR_EARLY_SYNC_AFTER_SETTINGS_REFUSAL  bool
CLAUDE_CODE_CCR_EVENT_FLUSH_POLICY  str
CLAUDE_CODE_CCR_LONG_POLL  triBool
CLAUDE_CODE_CCR_ONE_PLUGIN_LOAD_PER_RELOAD  bool
CLAUDE_CODE_CCR_OWN_CONNECTION_POOL  bool
CLAUDE_CODE_CCR_SKIP_FRESH_MIGRATIONS  bool
CLAUDE_CODE_CCR_SURFACE  str
CLAUDE_CODE_CERT_STORE
CLAUDE_CODE_CFC_REFUSED  str
CLAUDE_CODE_CHILD_NOTES_DIR  str
CLAUDE_CODE_CHILD_SESSION  bool
CLAUDE_CODE_CHROME_LATE_MCP_SERVER  bool
CLAUDE_CODE_CHROME_MCP_ORG_DENIED  bool
CLAUDE_CODE_CHROME_SIDE_PANEL  enum(["0","1"])
CLAUDE_CODE_CLASSIFIER_SUMMARY  str
CLAUDE_CODE_CLIENT_CERT
CLAUDE_CODE_CLIENT_DATA_URL  ?
CLAUDE_CODE_CLIENT_KEY
CLAUDE_CODE_CLIENT_KEY_PASSPHRASE
CLAUDE_CODE_COLD_COMPACT  bool
CLAUDE_CODE_CONFIG_LOCK_WAIT_MS  int({min:0,wholeValue:!0})
CLAUDE_CODE_CONFIG_PROBE  bool
CLAUDE_CODE_CONFIG_WATCH_EVENTS  bool
CLAUDE_CODE_CONTAINER_ID  str
CLAUDE_CODE_COORDINATOR_EXTRA_TOOLS
CLAUDE_CODE_COORDINATOR_FORCE_WORKER_INHERIT_MODEL  bool
CLAUDE_CODE_COORDINATOR_MODE
CLAUDE_CODE_COORDINATOR_SKILL_GUIDANCE  bool
CLAUDE_CODE_COUNT_GARBAGE_COLLECTIONS
CLAUDE_CODE_COWORK_FRAME_ARTIFACTS  bool
CLAUDE_CODE_COWORK_GUEST_WRITES_CONFIG  bool
CLAUDE_CODE_COWORK_MARKS_DISPATCH_SENDS  bool
CLAUDE_CODE_COWORK_PLUGIN_SKILL  bool
CLAUDE_CODE_COWORK_SAVE_CARDS  bool
CLAUDE_CODE_COWORK_SHELL_CHECK  bool
CLAUDE_CODE_COZY_TEAPOT  enum(["strict","relaxed"])
CLAUDE_CODE_CRYPTIC_HORIZON  triBool
CLAUDE_CODE_CURRIED_TRINKET  str
CLAUDE_CODE_CUSTOM_OAUTH_URL  ?
CLAUDE_CODE_DAEMON_COLD_START  bool
CLAUDE_CODE_DAPPER_CUPCAKE  triBool
CLAUDE_CODE_DATADOG_FLUSH_INTERVAL_MS  ?
CLAUDE_CODE_DD_ERROR_TRACKING_FLUSH_INTERVAL_MS  ?
CLAUDE_CODE_DEBUG_LOGS_DIR  ?
CLAUDE_CODE_DEBUG_LOG_LEVEL  ?
CLAUDE_CODE_DEBUG_REPAINTS  ?
CLAUDE_CODE_DEEP_TWILIGHT  triBool
CLAUDE_CODE_DESIGN_OAUTH_CLIENT_ID  ?
CLAUDE_CODE_DESKTOP_APP_VERSION  rawStr
CLAUDE_CODE_DESKTOP_CONNECTOR_NAMES  bool
CLAUDE_CODE_DESKTOP_MESSAGE_CARD  bool
CLAUDE_CODE_DESKTOP_MODE_FROM_RECORD  bool
CLAUDE_CODE_DESKTOP_PLUGIN_INSTALL_FRAMES  bool
CLAUDE_CODE_DESKTOP_RESULT_FIRST  bool
CLAUDE_CODE_DESKTOP_SKILLS_PLUGIN_DIR  str
CLAUDE_CODE_DESKTOP_SKILL_SWITCHES  bool
CLAUDE_CODE_DESKTOP_WORKFLOW_LIMIT_WAIT  bool
CLAUDE_CODE_DEV_RAW_CHANGELOG_URL  str
CLAUDE_CODE_DIAGNOSTICS_FILE  ?
CLAUDE_CODE_DIFF_COPY_ROOT  str
CLAUDE_CODE_DISABLE_1M_CONTEXT  ?
CLAUDE_CODE_DISABLE_ACCOUNT_DIALOG  bool
CLAUDE_CODE_DISABLE_ADAPTIVE_THINKING  bool
CLAUDE_CODE_DISABLE_ADMIN_ENV_UNION  bool
CLAUDE_CODE_DISABLE_ADVISOR_TOOL  bool
CLAUDE_CODE_DISABLE_AGENT_PROGRESS_SUMMARIES  bool
CLAUDE_CODE_DISABLE_AGENT_VIEW  bool
CLAUDE_CODE_DISABLE_ALTERNATE_SCREEN  bool
CLAUDE_CODE_DISABLE_ARTIFACT  bool
CLAUDE_CODE_DISABLE_ATTACHMENTS  bool
CLAUDE_CODE_DISABLE_ATTRIBUTION_BASELINE_REUSE  bool
CLAUDE_CODE_DISABLE_ATTRIBUTION_CROSS_REPO  bool
CLAUDE_CODE_DISABLE_AUTH_REFRESH_LOCK  bool
CLAUDE_CODE_DISABLE_AUTO_MEMORY  bool
CLAUDE_CODE_DISABLE_AWAITING_USER_IDLE  bool
CLAUDE_CODE_DISABLE_BACKGROUND_TASKS  bool
CLAUDE_CODE_DISABLE_BEDROCK_CONTENT_TYPE_DEFAULT  bool
CLAUDE_CODE_DISABLE_BEDROCK_CONTENT_TYPE_GUARD  bool
CLAUDE_CODE_DISABLE_BG_EXIT_HANDOFF  bool
CLAUDE_CODE_DISABLE_BG_SHELL_PRESSURE_REAP  bool
CLAUDE_CODE_DISABLE_BG_STABLE_PATH  bool
CLAUDE_CODE_DISABLE_BOOT_IDLE_REPORT  bool
CLAUDE_CODE_DISABLE_BUNDLED_SKILLS  bool
CLAUDE_CODE_DISABLE_CFC_PROMPT  bool
CLAUDE_CODE_DISABLE_CLAUDE_API_SKILL  bool
CLAUDE_CODE_DISABLE_CLAUDE_CODE_SKILL  bool
CLAUDE_CODE_DISABLE_CLAUDE_MDS  bool
CLAUDE_CODE_DISABLE_CRON  bool
CLAUDE_CODE_DISABLE_DANGEROUS_RM_TIMEOUT  bool
CLAUDE_CODE_DISABLE_DEFERRED_TOOL_RESUME  bool
CLAUDE_CODE_DISABLE_DESKTOP_SHIP  bool
CLAUDE_CODE_DISABLE_EARLY_KEY_GUARD  triBool
CLAUDE_CODE_DISABLE_EMPTY_CLASSIC_DISPATCH_SKIP  bool
CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS  bool
CLAUDE_CODE_DISABLE_EXPLORE_INHERIT_CAP  ?
CLAUDE_CODE_DISABLE_EXPLORE_PLAN_AGENTS  bool
CLAUDE_CODE_DISABLE_EXPORTED_VARIABLE_PROMPT  bool
CLAUDE_CODE_DISABLE_FAST_MODE  ?
CLAUDE_CODE_DISABLE_FEATURE_FLAGS  bool
CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY  bool
CLAUDE_CODE_DISABLE_FILE_CHECKPOINTING  bool
CLAUDE_CODE_DISABLE_FILE_MENTIONS  bool
CLAUDE_CODE_DISABLE_GIT_INSTRUCTIONS  triBool
CLAUDE_CODE_DISABLE_HELD_MESSAGE_RECOGNITION  bool
CLAUDE_CODE_DISABLE_HOOK_FORWARDING  bool
CLAUDE_CODE_DISABLE_HTTPS_AGENT_KEEPING  bool
CLAUDE_CODE_DISABLE_INLINE_SHELL_RM_PROMPT  bool
CLAUDE_CODE_DISABLE_IN_PLACE_DELTAS  bool
CLAUDE_CODE_DISABLE_IN_PROCESS_SHELL_READS  bool
CLAUDE_CODE_DISABLE_LAUNCHER_SIGN_IN  ?
CLAUDE_CODE_DISABLE_LAUNCH_COMPOSER  bool
CLAUDE_CODE_DISABLE_LAYOUT_CHECK  bool
CLAUDE_CODE_DISABLE_LEGACY_MODEL_REMAP  ?
CLAUDE_CODE_DISABLE_LONE_SEC_DEFAULT_SHORTCUT  bool
CLAUDE_CODE_DISABLE_LOOPED_CROSS_CERT_DROP
CLAUDE_CODE_DISABLE_MCP_INDEX_ROOM_COUNT  bool
CLAUDE_CODE_DISABLE_MCP_TASKS  bool
CLAUDE_CODE_DISABLE_MCP_TASK_BACKGROUND  bool
CLAUDE_CODE_DISABLE_MEMORY_BULK_INFLATE  bool
CLAUDE_CODE_DISABLE_MEMORY_MASS_DELETE_HOLD  bool
CLAUDE_CODE_DISABLE_MEMORY_PERIODIC_RESYNC  bool
CLAUDE_CODE_DISABLE_MEMORY_RO_UNSAVED_NOTICE  bool
CLAUDE_CODE_DISABLE_MEMORY_STREAM_LIST  bool
CLAUDE_CODE_DISABLE_MODEL_ACCESS_FALLBACK  ?
CLAUDE_CODE_DISABLE_MOUNTED_DRIVE_RM_PROMPT  bool
CLAUDE_CODE_DISABLE_MOUSE  triBool
CLAUDE_CODE_DISABLE_MOUSE_CLICKS  triBool
CLAUDE_CODE_DISABLE_MTLS_RELOAD_ON_STALE_CONNECTION
CLAUDE_CODE_DISABLE_NESTED_CHAIN_IDLE  bool
CLAUDE_CODE_DISABLE_NESTED_SESSION_ID  bool
CLAUDE_CODE_DISABLE_NESTED_USER_REPAIR  bool
CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC  bool
CLAUDE_CODE_DISABLE_NONSTREAMING_FALLBACK  bool
CLAUDE_CODE_DISABLE_NOTIFICATION_PRESENCE_CHECK  bool
CLAUDE_CODE_DISABLE_OFFICIAL_MARKETPLACE_AUTOINSTALL  bool
CLAUDE_CODE_DISABLE_ORG_MEMORY  bool
CLAUDE_CODE_DISABLE_OTEL_EVENT_SKIP  bool
CLAUDE_CODE_DISABLE_PERMISSION_PROMPT_NOTIFY_HOOKS  bool
CLAUDE_CODE_DISABLE_PLUGIN_FORWARDING  bool
CLAUDE_CODE_DISABLE_POLICY_SKILLS  bool
CLAUDE_CODE_DISABLE_POOLED_CONNECTION_IDLE_LIMIT  bool
CLAUDE_CODE_DISABLE_POWERSHELL_ALIAS_SHADOW_CHECK  bool
CLAUDE_CODE_DISABLE_POWERSHELL_CMD_RM_DENY  bool
CLAUDE_CODE_DISABLE_POWERSHELL_LIBRARY_LOAD_GUARD  bool
CLAUDE_CODE_DISABLE_POWERSHELL_PARSER_OVERLAP  bool
CLAUDE_CODE_DISABLE_PRECOMPACT_SKIP  bool
CLAUDE_CODE_DISABLE_PROACTIVITY  bool
CLAUDE_CODE_DISABLE_PROXY_SCHEME_REPAIR
CLAUDE_CODE_DISABLE_QUIET_BACKGROUND_WAIT  bool
CLAUDE_CODE_DISABLE_REDIRECT_CHECK  bool
CLAUDE_CODE_DISABLE_REDIRECT_DENY_RECHECK  bool
CLAUDE_CODE_DISABLE_REFUSAL_FALLBACK  bool
CLAUDE_CODE_DISABLE_REFUSAL_RETRY  bool
CLAUDE_CODE_DISABLE_REPLAYED_THINKING_PROBE  bool
CLAUDE_CODE_DISABLE_RESPONSE_COMPARISON  bool
CLAUDE_CODE_DISABLE_RESPONSE_COMPRESSION
CLAUDE_CODE_DISABLE_RESUME_LOAD_GOODBYE_SKIP  bool
CLAUDE_CODE_DISABLE_SELF_NAMED_CERT_DROP
CLAUDE_CODE_DISABLE_SHELL_HEAD_START  bool
CLAUDE_CODE_DISABLE_SHIP  bool
CLAUDE_CODE_DISABLE_STARTUP_WORK_GATE  bool
CLAUDE_CODE_DISABLE_STOP_OF_HELD_MESSAGES  bool
CLAUDE_CODE_DISABLE_STREAM_DAMAGE_CHECK  bool
CLAUDE_CODE_DISABLE_STRUCTURED_OUTPUTS  bool
CLAUDE_CODE_DISABLE_SUBAGENT_HANDBACK  bool
CLAUDE_CODE_DISABLE_SUBAGENT_NAMES  bool
CLAUDE_CODE_DISABLE_SUBSTITUTION_RM_PROMPT  bool
CLAUDE_CODE_DISABLE_TERMINAL_TITLE  bool
CLAUDE_CODE_DISABLE_THINKING  bool
CLAUDE_CODE_DISABLE_TRANSCRIPT_READ_AHEAD  bool
CLAUDE_CODE_DISABLE_TURN_HANDOFF  bool
CLAUDE_CODE_DISABLE_ULTRAREVIEW_TRUST_CHECK  bool
CLAUDE_CODE_DISABLE_ULTRATHINK  bool
CLAUDE_CODE_DISABLE_UNCHECKED_ACTIONS_ERROR  bool
CLAUDE_CODE_DISABLE_UNKNOWN_MODEL_WINDOW_ENFORCEMENT  ?
CLAUDE_CODE_DISABLE_VIRTUAL_SCROLL  bool
CLAUDE_CODE_DISABLE_VITALS_EMITTER  bool
CLAUDE_CODE_DISABLE_WEB_FETCH  bool
CLAUDE_CODE_DISABLE_WINDOWS_SHELL_LAUNCHER  bool
CLAUDE_CODE_DISABLE_WORKFLOWS  bool
CLAUDE_CODE_DISABLE_WORKING_SYNC  bool
CLAUDE_CODE_DISABLE_WORKING_SYNC_WATCH  bool
CLAUDE_CODE_DONT_INHERIT_ENV  bool
CLAUDE_CODE_DOWNLOAD_DEADLINE_MS_FOR_TESTING  str
CLAUDE_CODE_DROP_UNAVAILABLE_DEFERRED_TOOL  bool
CLAUDE_CODE_EAGER_FLUSH
CLAUDE_CODE_EDITOR_CODELIVERY  bool
CLAUDE_CODE_EFFORT_LEVEL  ?
CLAUDE_CODE_ELEGANT_MEADOW  triBool
CLAUDE_CODE_ELEGANT_MIST  enum(["off","messages","messages_and_replies","messages_and_reply_ends"])
CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS  bool
CLAUDE_CODE_EMIT_STARTUP_TIMING  bool
CLAUDE_CODE_EMIT_STOP_HOOK_EVENTS  bool
CLAUDE_CODE_EMIT_TOOL_USE_SUMMARIES  triBool
CLAUDE_CODE_EMIT_USER_PROMPT_SUBMIT_HOOK_EVENTS  bool
CLAUDE_CODE_ENABLE_APPEND_SUBAGENT_PROMPT  bool
CLAUDE_CODE_ENABLE_AWAY_SUMMARY  bool
CLAUDE_CODE_ENABLE_BACKGROUND_PLUGIN_REFRESH  bool
CLAUDE_CODE_ENABLE_CFC  triBool
CLAUDE_CODE_ENABLE_DESIGN_SYNC  bool
CLAUDE_CODE_ENABLE_EXPERIMENTAL_ADVISOR_TOOL  bool
CLAUDE_CODE_ENABLE_FEEDBACK_SURVEY_FOR_OTEL  bool
CLAUDE_CODE_ENABLE_FINE_GRAINED_TOOL_STREAMING  triBool
CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY  ?
CLAUDE_CODE_ENABLE_LAUNCH_COMPOSER  bool
CLAUDE_CODE_ENABLE_MENU_KIND_LANES  bool
CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION  triBool
CLAUDE_CODE_ENABLE_PROXY_AUTH_HELPER  ?
CLAUDE_CODE_ENABLE_REFRESH_MCP_TOOLS  bool
CLAUDE_CODE_ENABLE_REMOTE_RECAP  triBool
CLAUDE_CODE_ENABLE_SDK_FILE_CHECKPOINTING  bool
CLAUDE_CODE_ENABLE_SHARE_BUNDLE  bool
CLAUDE_CODE_ENABLE_TASKS  triBool
CLAUDE_CODE_ENABLE_TELEMETRY
CLAUDE_CODE_ENABLE_TODO_TOOLS  bool
CLAUDE_CODE_ENABLE_TOKEN_USAGE_ATTACHMENT  bool
CLAUDE_CODE_ENABLE_WRAP_UP  triBool
CLAUDE_CODE_ENABLE_XAA  bool
CLAUDE_CODE_ENDPOINT_SERVES_WEB_SEARCH  ?
CLAUDE_CODE_ENHANCED_TELEMETRY_BETA  ?
CLAUDE_CODE_ENTRYPOINT  str
CLAUDE_CODE_ENTRYPOINT_ON_REQUESTS  str
CLAUDE_CODE_ENVIRONMENT_KIND  str
CLAUDE_CODE_ENVIRONMENT_RUNNER_VERSION  str
CLAUDE_CODE_EVAL_AWAIT_SETTINGS  bool
CLAUDE_CODE_EVAL_CONFINED  bool
CLAUDE_CODE_EVAL_INTERVIEW_SESSION  bool
CLAUDE_CODE_EVAL_MOCKED_TOOLS  str
CLAUDE_CODE_EVEN_MORE_DANGEROUSLY_SKIP_PERMISSIONS  bool
CLAUDE_CODE_EXIT_AFTER_FIRST_RENDER  bool
CLAUDE_CODE_EXIT_AFTER_STOP_DELAY  int
CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS  bool
CLAUDE_CODE_EXPERIMENTAL_CODE_MODE  rawStr
CLAUDE_CODE_EXPERIMENTAL_CODE_MODE_RESTART  enum(["retried","admin","admin_unread","credential_changed","compliance","credentials","no_setup","provider","model","gate"])
CLAUDE_CODE_EXPERIMENTAL_CODE_MODE_RESTARTED_FROM  str
CLAUDE_CODE_EXPERIMENTAL_OBSERVER_AGENTS  bool
CLAUDE_CODE_EXTRA_BODY
CLAUDE_CODE_EXTRA_METADATA
CLAUDE_CODE_FEATURE_FLAGS_KICK_FROM_INIT  bool
CLAUDE_CODE_FEATURE_FLAGS_KICK_ON_WARM_CACHE  bool
CLAUDE_CODE_FEATURE_FLAGS_REFRESH_INTERVAL_MS  ?
CLAUDE_CODE_FEDERATION_CACHE_DIR  ?
CLAUDE_CODE_FETCH_PERSONAL_CLOUD_CONFIGURATION  bool
CLAUDE_CODE_FILE_READ_MAX_OUTPUT_TOKENS
CLAUDE_CODE_FILE_READ_MAX_PDF_PAGES_PER_MESSAGE
CLAUDE_CODE_FILE_READ_MAX_PDF_PAGES_PER_TURN
CLAUDE_CODE_FIRST_CALL_THINKING_TITLES  bool
CLAUDE_CODE_FIZZY_GROVE  triBool
CLAUDE_CODE_FLAG_FETCH_WAIT_MS  int({min:0})
CLAUDE_CODE_FLAG_SURFACE  enum(["task_thread","routine_run"])
CLAUDE_CODE_FLEETVIEW_SIMPLE  bool
CLAUDE_CODE_FOOTER_INDICATOR  str
CLAUDE_CODE_FORCE_BRIDGE  bool
CLAUDE_CODE_FORCE_EVALUATE_MEMORY  bool
CLAUDE_CODE_FORCE_FULLSCREEN_UPSELL  bool
CLAUDE_CODE_FORCE_MEMORY_SURVEY  bool
CLAUDE_CODE_FORCE_MID_CONVERSATION_SYSTEM  bool
CLAUDE_CODE_FORCE_SESSION_PERSISTENCE  bool
CLAUDE_CODE_FORCE_STRIKETHROUGH  bool
CLAUDE_CODE_FORCE_SYNC_OUTPUT
CLAUDE_CODE_FORCE_TERMINAL_IMAGES  bool
CLAUDE_CODE_FORCE_TIP_ID  str
CLAUDE_CODE_FORCE_WINDOWS_CREDMAN  str
CLAUDE_CODE_FORK_SUBAGENT  triBool
CLAUDE_CODE_FORWARD_SUBAGENT_TEXT  bool
CLAUDE_CODE_FORWARD_USER_INTENT  bool
CLAUDE_CODE_FRAME_TIMING_LOG  ?
CLAUDE_CODE_FRAME_TIMING_SAMPLE_EVERY  ?
CLAUDE_CODE_FULL_SIGN_IN_LINK  ?
CLAUDE_CODE_GATEWAY_HINT_HEADERS  triBool
CLAUDE_CODE_GATEWAY_MODEL_DISCOVERY_TIMEOUT_MS  ?
CLAUDE_CODE_GATEWAY_TOKEN_FILE_DESCRIPTOR  ?
CLAUDE_CODE_GB_BASE_URL  ?
CLAUDE_CODE_GB_DISK_CACHE_WHEN_TELEMETRY_OFF  bool
CLAUDE_CODE_GENTLE_PARASOL  str
CLAUDE_CODE_GIT_BASH_PATH  str
CLAUDE_CODE_GIT_CHECK_ONLY_IN_REPOSITORY  bool
CLAUDE_CODE_GLOB_HIDDEN  bool
CLAUDE_CODE_GLOB_NO_IGNORE  bool
CLAUDE_CODE_GLOB_TIMEOUT_SECONDS  int({min:1})
CLAUDE_CODE_GOAL_CHECKIN_MINUTES  int({min:0,max:10080,digitsOnly:!0})
CLAUDE_CODE_GORSE_PLOVER  bool
CLAUDE_CODE_GROWTHBOOK_KICK_FROM_INIT  bool
CLAUDE_CODE_GROWTHBOOK_KICK_ON_WARM_CACHE  bool
CLAUDE_CODE_GZIP_CCR_REQUEST_BODIES
CLAUDE_CODE_GZIP_DATADOG_LOGS
CLAUDE_CODE_GZIP_REQUEST_BODIES
CLAUDE_CODE_GZIP_REQUEST_BODY_BLOCKS
CLAUDE_CODE_GZIP_REQUEST_BODY_LEVEL
CLAUDE_CODE_HARBOR_KITE  str
CLAUDE_CODE_HARBOR_KITE_CLOUD  bool
CLAUDE_CODE_HARBOR_KITE_PACING_OFF  bool
CLAUDE_CODE_HARMONIC_RIDDLE  str
CLAUDE_CODE_HFI_BEARER_TOKEN  ?
CLAUDE_CODE_HIDE_CWD  bool
CLAUDE_CODE_HIDE_REPLY_SERVER_NAME  bool
CLAUDE_CODE_HIDE_SETTINGS_HINT  str
CLAUDE_CODE_HOLD_REPORT_PARK_AT_INIT  bool
CLAUDE_CODE_HOME_SEED_HOLD_TIMEOUT_MS  int({min:0})
CLAUDE_CODE_HOME_SEED_VERDICT_TIMEOUT_MS  int({min:0})
CLAUDE_CODE_HOOKS_SAME_THREAD  bool
CLAUDE_CODE_HOOK_HEARTBEAT_INTERVAL_MS  int({min:100,max:30000})
CLAUDE_CODE_HOSTED_DESKTOP  bool
CLAUDE_CODE_HOST_ALLOW_RESETS_DENIAL_STREAK  bool
CLAUDE_CODE_HOST_ARTIFACT_TYPE_COMMANDS  names(8)
CLAUDE_CODE_HOST_AUTH_ASK_AT_START  ?
CLAUDE_CODE_HOST_AUTH_ENV_VAR  ?
CLAUDE_CODE_HOST_AUTH_REFRESH_TIMEOUT_MS  ?
CLAUDE_CODE_HOST_CHECKED_FOLDER  str
CLAUDE_CODE_HOST_CREDS_FILE  ?
CLAUDE_CODE_HOST_FIRST_TURN_PLUGIN_FETCH_TIMEOUT_MS  int({min:1})
CLAUDE_CODE_HOST_GATEWAY_LINEAGE  ?
CLAUDE_CODE_HOST_GUARDS_ARTIFACTS_MCP  bool
CLAUDE_CODE_HOST_HONORS_DEFAULT_TO_NO_IN_DIFF  bool
CLAUDE_CODE_HOST_KEEPS_ROUTE  bool
CLAUDE_CODE_HOST_KEPT_ENV  str
CLAUDE_CODE_HOST_NARROWS_SERVED_SETTINGS  bool
CLAUDE_CODE_HOST_OWNED_CONFIG_DIR  rawStr
CLAUDE_CODE_HOST_OWNED_SPAWN_ENV  bool
CLAUDE_CODE_HOST_PLATFORM  str
CLAUDE_CODE_HOST_PROMPT_SUPERSEDES_RECORD  bool
CLAUDE_CODE_HOST_READS_NO_BASH_EDIT_DIFF  bool
CLAUDE_CODE_HOST_SCHEDULED_RUN  bool
CLAUDE_CODE_HOST_SESSION_ID  str
CLAUDE_CODE_HOST_SHORT_SCRATCHPAD  bool
CLAUDE_CODE_HOST_SHORT_TEMP_DIRS  triBool
CLAUDE_CODE_HOST_SHOWS_CONNECTION_NOTICE  bool
CLAUDE_CODE_HOST_SKILL_CATALOG  str
CLAUDE_CODE_HOST_STARTED_AHEAD  bool
CLAUDE_CODE_HOST_STARTED_TO_SIGN_IN  bool
CLAUDE_CODE_HOST_WORKTREE  str
CLAUDE_CODE_HOST_WORKTREE_FENCE  str
CLAUDE_CODE_HOVER_REST  triBool
CLAUDE_CODE_HUMBLE_HAMMOCK  triBool
CLAUDE_CODE_IDE_HOST_OVERRIDE  str
CLAUDE_CODE_IDE_SKIP_AUTO_INSTALL  bool
CLAUDE_CODE_IDE_SKIP_VALID_CHECK  bool
CLAUDE_CODE_IDLE_COMPACT_MIN_TOKENS  int({min:1,wholeValue:!0})
CLAUDE_CODE_IDLE_THRESHOLD_MINUTES  int
CLAUDE_CODE_IDLE_TOKEN_THRESHOLD  int
CLAUDE_CODE_IGNORE_PERSISTED_TRUST  bool
CLAUDE_CODE_INCLUDE_PARTIAL_MESSAGES  bool
CLAUDE_CODE_INCREMENTAL_REQUEST_BODY
CLAUDE_CODE_INDEXED_SALAMANDER  triBool
CLAUDE_CODE_INLINE_TOOLS  triBool
CLAUDE_CODE_IS_COWORK  bool
CLAUDE_CODE_JIT_POLICY_AFTER_STARTUP  int({min:1,max:100,digitsOnly:!0})
CLAUDE_CODE_JOYFUL_DOVE  bool
CLAUDE_CODE_JUNIPER_SUNDIAL  int({min:1,digitsOnly:!0})
CLAUDE_CODE_KB_COHESION_FIXES  bool
CLAUDE_CODE_KEEP_AGENT_MEMORY  bool
CLAUDE_CODE_KEEP_LAUNCH_SIGN_IN  bool
CLAUDE_CODE_LANTERN_PRISM  bool
CLAUDE_CODE_LARCH_CISTERN  bool
CLAUDE_CODE_LAUNCHED_BY_SESSION_IDS  str
CLAUDE_CODE_LAUNCHER_RUNS_API_KEY_HELPER  ?
CLAUDE_CODE_LAUNCH_FOLDER_PLUGINS_TRUSTED  bool
CLAUDE_CODE_LAZY_WORKTREE  rawStr
CLAUDE_CODE_LEGACY_BUNDLE  bool
CLAUDE_CODE_LINKED_SPINDLE  triBool
CLAUDE_CODE_LOOKING_GLASS  triBool
CLAUDE_CODE_LOOP_KEEPALIVE  triBool
CLAUDE_CODE_LOOP_PERSISTENT  bool
CLAUDE_CODE_MAIN_REPLY_HOLD_MS
CLAUDE_CODE_MANAGED_CONFIG_PREFETCH  triBool
CLAUDE_CODE_MANAGED_SETTINGS_PATH  str
CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS  int({min:1,digitsOnly:!0})
CLAUDE_CODE_MAX_CONTEXT_TOKENS
CLAUDE_CODE_MAX_EFFORT_REMINDER  ?
CLAUDE_CODE_MAX_MCP_DESCRIPTION_LENGTH  int({min:1,digitsOnly:!0})
CLAUDE_CODE_MAX_OUTPUT_TOKENS
CLAUDE_CODE_MAX_RETRIES
CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH  int({min:1,digitsOnly:!0})
CLAUDE_CODE_MAX_TOOL_USE_CONCURRENCY
CLAUDE_CODE_MAX_TURNS
CLAUDE_CODE_MAX_WEB_SEARCHES_PER_SESSION  int({min:1,digitsOnly:!0})
CLAUDE_CODE_MCP_ALLOWLIST_ENV  triBool
CLAUDE_CODE_MCP_ALWAYS_LOAD_JOIN_BEFORE_INPUT  bool
CLAUDE_CODE_MCP_APPS_HOST  bool
CLAUDE_CODE_MCP_APPS_NO_TOOL_ROUTE  bool
CLAUDE_CODE_MCP_AUTO_BACKGROUND_MS  int
CLAUDE_CODE_MCP_CONNECTOR_PREWAIT_MS  int({min:1})
CLAUDE_CODE_MCP_MEMORY_CGROUP  str
CLAUDE_CODE_MCP_NO_REDIAL_AFTER_POLICY_REFUSAL  bool
CLAUDE_CODE_MCP_PREWAIT_SERVERS  str
CLAUDE_CODE_MCP_PREWAIT_SERVERS_MS  int({min:0,digitsOnly:!0})
CLAUDE_CODE_MCP_PREWAIT_SERVERS_MS_BY_NAME  str
CLAUDE_CODE_MCP_REGISTRY_FETCH_AT_STARTUP  bool
CLAUDE_CODE_MCP_SERVE_AUTH_TOKEN  rawStr
CLAUDE_CODE_MCP_SERVE_CHILD  rawStr
CLAUDE_CODE_MCP_SERVE_ENABLED_PLUGINS  rawStr
CLAUDE_CODE_MCP_SERVE_GARBAGE_COLLECTIONS  str
CLAUDE_CODE_MCP_SERVE_INTERFACE_MIN_VERSION  int({min:1,digitsOnly:!0})
CLAUDE_CODE_MCP_SERVE_MACHINE_PLUGINS  str
CLAUDE_CODE_MCP_SERVE_SETTINGS  rawStr
CLAUDE_CODE_MCP_SERVE_TOOL_OUTPUT  bool
CLAUDE_CODE_MCP_SERVE_TUNNEL_BINARY_FRAMES  bool
CLAUDE_CODE_MCP_SERVE_WORKSPACE_ROOT  str
CLAUDE_CODE_MCP_STARTUP_WAIT_MS  int({min:0})
CLAUDE_CODE_MCP_TOOL_DISCOVERY  triBool
CLAUDE_CODE_MCP_TOOL_IDLE_TIMEOUT  int
CLAUDE_CODE_MEMORY_CONTEXT_NO_WAIT  bool
CLAUDE_CODE_MEMORY_PUSH_DELETE_MODE  enum(["corroborate","immediate","never","recorded"])
CLAUDE_CODE_MEMORY_SUBAGENT_APPEND  bool
CLAUDE_CODE_MESSAGES_PROMPT_CACHE_TTL  enum(["5m"])
CLAUDE_CODE_MESSAGING_SOCKET  str
CLAUDE_CODE_MESSAGING_TOKEN  str
CLAUDE_CODE_MODEL_CAPABILITIES  str
CLAUDE_CODE_MODEL_CATALOG  ?
CLAUDE_CODE_MODEL_CATALOG_URL  ?
CLAUDE_CODE_MODEL_NOBODY_CHOSE  bool
CLAUDE_CODE_NANKEEN_KESTREL  bool
CLAUDE_CODE_NATIVE_APP_BUNDLE  triBool
CLAUDE_CODE_NATIVE_CURSOR  bool
CLAUDE_CODE_NEW_INIT  bool
CLAUDE_CODE_NEW_RENDERER  triBool
CLAUDE_CODE_NONBLOCKING_STDOUT  triBool
CLAUDE_CODE_NONSTREAMING_TIMEOUT_RETRIES
CLAUDE_CODE_NORMALIZE_PREFIX_CACHE  triBool
CLAUDE_CODE_NORMALIZE_PREFIX_CACHE_VERIFY  ?
CLAUDE_CODE_NOTIFICATIONS_HOST  bool
CLAUDE_CODE_NO_FLICKER  triBool
CLAUDE_CODE_NO_MODEL_FALLBACK  ?
CLAUDE_CODE_OAUTH_401_WAIT_MS  ?
CLAUDE_CODE_OAUTH_CLIENT_ID  ?
CLAUDE_CODE_OAUTH_REFRESH_TOKEN  ?
CLAUDE_CODE_OAUTH_SCOPES  ?
CLAUDE_CODE_OAUTH_TOKEN  ?
CLAUDE_CODE_OAUTH_TOKEN_FILE_DESCRIPTOR  ?
CLAUDE_CODE_OFF_PERSONS_MACHINE  bool
CLAUDE_CODE_ORGANIZATION_UUID  ?
CLAUDE_CODE_OTEL_CONTENT_MAX_LENGTH  ?
CLAUDE_CODE_OTEL_DIAG_STDERR  ?
CLAUDE_CODE_OTEL_FLUSH_TIMEOUT_MS  ?
CLAUDE_CODE_OTEL_HEADERS_HELPER_DEBOUNCE_MS  ?
CLAUDE_CODE_OTEL_SHUTDOWN_TIMEOUT_MS  ?
CLAUDE_CODE_OVERLOADED_RETRY_BASE_DELAY_MS
CLAUDE_CODE_OVERLOADED_RETRY_MAX_DELAY_MS
CLAUDE_CODE_OVERLOADED_RETRY_MAX_WAIT_MS
CLAUDE_CODE_OVERRIDE_DATE  str
CLAUDE_CODE_OWNER_TYPING_WAKE_AT  int({min:0})
CLAUDE_CODE_PACKAGE_MANAGER_AUTO_UPDATE  bool
CLAUDE_CODE_PARKED_PERMISSION_WAIT_MS  int({min:0})
CLAUDE_CODE_PARKED_RUN_BEFORE_CLEAR  bool
CLAUDE_CODE_PARKED_STOP_RETIRES  triBool
CLAUDE_CODE_PARSED_WILLOW  triBool
CLAUDE_CODE_PEPPY_STARLIGHT  triBool
CLAUDE_CODE_PERFETTO_TRACE  ?
CLAUDE_CODE_PERFETTO_WRITE_INTERVAL_S  ?
CLAUDE_CODE_PERFORCE_MODE  str
CLAUDE_CODE_PERSONAL_CONFIG_FIX  str
CLAUDE_CODE_PERSONAL_HOOKS_OFF  str
CLAUDE_CODE_PEWTER_OWL  triBool
CLAUDE_CODE_PEWTER_OWL_TOOL  triBool
CLAUDE_CODE_PLAIN_DELTA_DIRECT_WRITE  bool
CLAUDE_CODE_PLAIN_DELTA_FAST_PATH  rawStr
CLAUDE_CODE_PLAN_MODE_REQUIRED  bool
CLAUDE_CODE_PLAN_V2_AGENT_COUNT  int
CLAUDE_CODE_PLAN_V2_EXPLORE_AGENT_COUNT  int
CLAUDE_CODE_PLUGIN_ATTRIBUTION  str
CLAUDE_CODE_PLUGIN_BINARY_ASSETS  bool
CLAUDE_CODE_PLUGIN_CACHE_DIR  str
CLAUDE_CODE_PLUGIN_DIRS  str
CLAUDE_CODE_PLUGIN_DIR_WATCH  triBool
CLAUDE_CODE_PLUGIN_GIT_TIMEOUT_MS  int
CLAUDE_CODE_PLUGIN_KEEP_MARKETPLACE_ON_FAILURE  bool
CLAUDE_CODE_PLUGIN_MCPB_DIR  str
CLAUDE_CODE_PLUGIN_PREFER_HTTPS  bool
CLAUDE_CODE_PLUGIN_REMOTE_MCP_REACHABLE_HOSTS_HINT  str
CLAUDE_CODE_PLUGIN_RULES  str
CLAUDE_CODE_PLUGIN_SEED_DIR  str
CLAUDE_CODE_PLUGIN_USE_ZIP_CACHE  bool
CLAUDE_CODE_POLISHED_DEWDROP  enum(["drop","block","off"])
CLAUDE_CODE_POLL_EVENTS  bool
CLAUDE_CODE_POLL_EVENT_DECLARATIONS  str
CLAUDE_CODE_POST_TURN_MEMORY  bool
CLAUDE_CODE_POST_TURN_MEMORY_CONFIG  str
CLAUDE_CODE_POST_TURN_MEMORY_SYNC  bool
CLAUDE_CODE_POWERSHELL_RESPECT_EXECUTION_POLICY  bool
CLAUDE_CODE_POWERUP_ONBOARDING  str
CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS
CLAUDE_CODE_PROACTIVE  bool
CLAUDE_CODE_PROFILE_STARTUP  ?
CLAUDE_CODE_PROGRAM_USE_CASE_ID  str
CLAUDE_CODE_PROGRAM_USE_CASE_STAMPED  str
CLAUDE_CODE_PROJECTS_FEATURE_FLAGS  str
CLAUDE_CODE_PROJECTS_SESSION  bool
CLAUDE_CODE_PROJECT_DIR_NAME  str
CLAUDE_CODE_PROMPT_CACHE_TTL  enum(Vbn)
CLAUDE_CODE_PROPAGATE_TRACEPARENT  bool
CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST  ?
CLAUDE_CODE_PROXY_AUTH_HELPER_TTL_MS  ?
CLAUDE_CODE_PROXY_RESOLVES_HOSTS  ?
CLAUDE_CODE_PWSH_PARSE_TIMEOUT_MS  int
CLAUDE_CODE_QUESTION_EXTENDED  bool
CLAUDE_CODE_QUESTION_OPTIONAL_DESCRIPTIONS  bool
CLAUDE_CODE_QUESTION_PREVIEW_FORMAT  str
CLAUDE_CODE_QUEUED_NOTIFICATIONS_BY_POLL  bool
CLAUDE_CODE_QUIET_GIRAFFE  triBool
CLAUDE_CODE_RATE_LIMIT_TIER  ?
CLAUDE_CODE_REFUSAL_FALLBACK_CATCH_ALL  triBool
CLAUDE_CODE_RELAUNCH_BYPASS_SWITCH  str
CLAUDE_CODE_RELAUNCH_FOLDERS_LEFT_OUT  rawStr
CLAUDE_CODE_RELAUNCH_HOME_TRUST  str
CLAUDE_CODE_RELAUNCH_PROACTIVITY_BASELINE  str
CLAUDE_CODE_RELAUNCH_PROACTIVITY_DECIDED  str
CLAUDE_CODE_RELAUNCH_PROACTIVITY_EVER_ON  str
CLAUDE_CODE_RELAUNCH_PROACTIVITY_LEVEL  str
CLAUDE_CODE_RELAUNCH_RESUME_HINT_FLAGS  rawStr
CLAUDE_CODE_RELAUNCH_SANDBOX_HOLD  str
CLAUDE_CODE_RELAUNCH_SEAT_LAUNCH  str
CLAUDE_CODE_RELAUNCH_TERMINAL_SIZE  str
CLAUDE_CODE_RELOAD_LOCAL_NETWORK_RULES  triBool
CLAUDE_CODE_REMOTE  bool
CLAUDE_CODE_REMOTE_ENVIRONMENT_TYPE  str
CLAUDE_CODE_REMOTE_HERMETIC_MODE  bool
CLAUDE_CODE_REMOTE_MCP_CONFIG  str
CLAUDE_CODE_REMOTE_MEMORY_DIR  str
CLAUDE_CODE_REMOTE_RAW_EVENTS_FILE  str
CLAUDE_CODE_REMOTE_SDK_URL  str
CLAUDE_CODE_REMOTE_SEND_KEEPALIVES  bool
CLAUDE_CODE_REMOTE_SESSION_ID  str
CLAUDE_CODE_REMOTE_SESSION_ORIGIN  str
CLAUDE_CODE_REMOTE_SETTINGS_PATH  str
CLAUDE_CODE_REMOTE_SETTINGS_POLL_MS  int
CLAUDE_CODE_REMOTE_STALL_CHECK_INTERVAL_MS  int({min:1000,max:5000,digitsOnly:!0})
CLAUDE_CODE_REMOTE_TOOLS_DESKTOP_APP_HOST  str
CLAUDE_CODE_REMOTE_TOOLS_FORWARD  bool
CLAUDE_CODE_REMOTE_TOOLS_HOST_ALLOWS_UNATTENDED  str
CLAUDE_CODE_REMOTE_TOOLS_HOST_IDLE_RELEASE_MINUTES  int({min:1,max:10080,digitsOnly:!0})
CLAUDE_CODE_REMOTE_TOOLS_MCP_ONLY  rawStr
CLAUDE_CODE_REMOTE_TOOLS_PIN_STORED_LOGIN  bool
CLAUDE_CODE_REMOVE_PROMPT_STRINGS  str
CLAUDE_CODE_REPL  triBool
CLAUDE_CODE_REPLY_GATE_POLICY  str
CLAUDE_CODE_REPORT_FINDINGS  bool
CLAUDE_CODE_REPORT_REPO_PROVENANCE  triBool
CLAUDE_CODE_REPO_CHECKOUTS  str
CLAUDE_CODE_REQUIRED_PLUGINS_HOLD  bool
CLAUDE_CODE_RESTRICTED  bool
CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG  bool
CLAUDE_CODE_RESULT_NONCE  str
CLAUDE_CODE_RESUME_CACHE_WARM  triBool
CLAUDE_CODE_RESUME_FILES_KEPT  bool
CLAUDE_CODE_RESUME_FROM_SESSION  str
CLAUDE_CODE_RESUME_HINT_COMMAND  str
CLAUDE_CODE_RESUME_INTERRUPTED_TURN  bool
CLAUDE_CODE_RESUME_INTERRUPTED_TURN_MAX_AGE_MS  str
CLAUDE_CODE_RESUME_PROMPT  str
CLAUDE_CODE_RESUME_REASON  str
CLAUDE_CODE_RESUME_SESSIONSTART_HOOKS_WAIT_MS  int({min:1,max:2147483647,wholeValue:!0})
CLAUDE_CODE_RESUME_SHOWS_CUT_OFF_CALLS  triBool
CLAUDE_CODE_RESUME_SOURCE_ALIVE  str
CLAUDE_CODE_RESUME_THRESHOLD_MINUTES  int
CLAUDE_CODE_RESUME_TOKEN_THRESHOLD  int
CLAUDE_CODE_RESUME_TOLERATES_CONTEXT_APPENDS  bool
CLAUDE_CODE_RESUME_TOLERATES_CONTEXT_SEEDS  bool
CLAUDE_CODE_RETRY_WATCHDOG
CLAUDE_CODE_RETRY_WATCHDOG_END_AT_ADMIN_LIMIT
CLAUDE_CODE_RETRY_WATCHDOG_MAX_SUBAGENT_MODEL_LIMIT_WAIT_MS
CLAUDE_CODE_RETRY_WATCHDOG_MAX_USAGE_LIMIT_WAIT_MS
CLAUDE_CODE_RETRY_WATCHDOG_MAX_WAIT_MS
CLAUDE_CODE_RETRY_WATCHDOG_SCOPE
CLAUDE_CODE_RETRY_WATCHDOG_USAGE_LIMIT_RECHECK_MS
CLAUDE_CODE_RIPPLING_TULIP  str
CLAUDE_CODE_RUNNER_MODEL_SOCKET  ?
CLAUDE_CODE_RUNNER_START_NOTES  str
CLAUDE_CODE_RUSTLING_PIXEL  str
CLAUDE_CODE_SAFE_MODE  bool
CLAUDE_CODE_SANDBOXED  bool
CLAUDE_CODE_SANDBOX_LEAVE_DENIES_TO_SRT_WIN  bool
CLAUDE_CODE_SANDBOX_LEAVE_PARENT_FOLDERS_ALONE  bool
CLAUDE_CODE_SCRATCHPAD_DIR  str
CLAUDE_CODE_SCRIPT_CAPS  int
CLAUDE_CODE_SCROLL_SPEED  str
CLAUDE_CODE_SDK_HAS_HOST_AUTH_REFRESH  ?
CLAUDE_CODE_SDK_HAS_OAUTH_REFRESH  ?
CLAUDE_CODE_SDK_HAS_SESSIONS_OAUTH_REFRESH  ?
CLAUDE_CODE_SDK_MCP_TOOL_IDLE_TIMEOUT  int({min:1,wholeValue:!0})
CLAUDE_CODE_SDK_READS_SESSION_STATE  bool
CLAUDE_CODE_SDK_READS_STARTUP_MARKS  bool
CLAUDE_CODE_SENDS_VIA_SESSION_SERVICE  str
CLAUDE_CODE_SEND_FEEDBACK  triBool
CLAUDE_CODE_SESSIONEND_HOOKS_TIMEOUT_MS  int({min:1})
CLAUDE_CODE_SESSIONS_OAUTH_TOKEN  ?
CLAUDE_CODE_SESSION_ACCESS_TOKEN  ?
CLAUDE_CODE_SESSION_ATTENDED  triBool
CLAUDE_CODE_SESSION_BEGAN_AS_COPY  enum(["1"])
CLAUDE_CODE_SESSION_CREATED_AT_MS  int({min:1,max:9999999999999,digitsOnly:!0})
CLAUDE_CODE_SESSION_ID  str
CLAUDE_CODE_SESSION_IDENTITY_TOKEN  ?
CLAUDE_CODE_SESSION_KIND  str
CLAUDE_CODE_SESSION_LOG  ?
CLAUDE_CODE_SESSION_NAME  str
CLAUDE_CODE_SESSION_ORIGIN  enum(["claude_ai_chat"])
CLAUDE_CODE_SESSION_START_ANNOUNCEMENTS_BEFORE_PROMPT  bool
CLAUDE_CODE_SHELL  str
CLAUDE_CODE_SHELL_PREFIX  str
CLAUDE_CODE_SHINY_FOUNTAIN  triBool
CLAUDE_CODE_SHOWN_PLUGINS_DIR  str
CLAUDE_CODE_SHOW_HIDDEN_CHARACTERS  triBool
CLAUDE_CODE_SIDE_CHAT  bool
CLAUDE_CODE_SILENT_TURN_REMINDER  triBool
CLAUDE_CODE_SILENT_TURN_REMINDER_SECONDS  int({min:1,wholeValue:!0})
CLAUDE_CODE_SILENT_TURN_REMINDER_TEXT  str
CLAUDE_CODE_SILENT_TURN_REMINDER_TURNS  int({min:1})
CLAUDE_CODE_SIMPLE  bool
CLAUDE_CODE_SIMPLE_SYSTEM_PROMPT  str
CLAUDE_CODE_SIMULATE_PROXY_USAGE  ?
CLAUDE_CODE_SKILL_ATTRIBUTION  str
CLAUDE_CODE_SKILL_PROPOSALS  bool
CLAUDE_CODE_SKIP_ANTHROPIC_AWS_AUTH  ?
CLAUDE_CODE_SKIP_ANTHROPIC_GOOGLE_CLOUD_AUTH  ?
CLAUDE_CODE_SKIP_AWS_CRED_CACHE  ?
CLAUDE_CODE_SKIP_BEDROCK_AUTH  ?
CLAUDE_CODE_SKIP_FAST_MODE_NETWORK_ERRORS  ?
CLAUDE_CODE_SKIP_FAST_MODE_ORG_CHECK  ?
CLAUDE_CODE_SKIP_FOUNDRY_AUTH  ?
CLAUDE_CODE_SKIP_HFI_VERSION_CHECK  ?
CLAUDE_CODE_SKIP_MANTLE_AUTH  ?
CLAUDE_CODE_SKIP_MCP_DEBUG_LOG_FILES  bool
CLAUDE_CODE_SKIP_MODEL_ACCESS_MEMORY  ?
CLAUDE_CODE_SKIP_PLUGIN_LOCAL_MCP_SERVERS  bool
CLAUDE_CODE_SKIP_PLUGIN_MCP_BUNDLES  bool
CLAUDE_CODE_SKIP_PLUGIN_MCP_SERVERS  bool
CLAUDE_CODE_SKIP_PLUGIN_MCP_SERVERS_EXCEPT  str
CLAUDE_CODE_SKIP_PROJECT_BACKFILL  bool
CLAUDE_CODE_SKIP_PROMPT_HISTORY  bool
CLAUDE_CODE_SKIP_REPO_UPLOAD  bool
CLAUDE_CODE_SKIP_VERTEX_AUTH  ?
CLAUDE_CODE_SLEEP_COMPACT  bool
CLAUDE_CODE_SLEEP_COMPACT_AFTER_MS  int({min:1,wholeValue:!0})
CLAUDE_CODE_SLOW_OPERATION_THRESHOLD_MS
CLAUDE_CODE_SNAPPY_PELICAN  triBool
CLAUDE_CODE_SORTED_OTTER  triBool
CLAUDE_CODE_SPARE_DEFER_ALL_MCP  bool
CLAUDE_CODE_SPAWNED_BY_SERVER  rawStr
CLAUDE_CODE_SPAWN_TIMESTAMP_MS  int
CLAUDE_CODE_SPEND_PROJECT  str
CLAUDE_CODE_SPEND_TAGS  str
CLAUDE_CODE_SSE_PORT  int
CLAUDE_CODE_STALL_TIMEOUT_MS_FOR_TESTING  str
CLAUDE_CODE_STARTER_MAY_HOLD_CONNECTOR_FILE  bool
CLAUDE_CODE_STARTER_READS_FOLDER_SETTINGS  triBool
CLAUDE_CODE_STARTER_SAVES_NOTHING  bool
CLAUDE_CODE_STARTUP_FAILURE_RESULTS  bool
CLAUDE_CODE_STELLAR_DRIFT  triBool
CLAUDE_CODE_STOP_HOLD_SECONDS  int({min:0,max:120,digitsOnly:!0})
CLAUDE_CODE_STOP_HOOK_BLOCK_CAP  int
CLAUDE_CODE_STOP_ON_UNUSABLE_PROFILE  bool
CLAUDE_CODE_STREAMED_BUMBLEBEE  triBool
CLAUDE_CODE_STREAMED_BUMBLEBEE_TEXT  str
CLAUDE_CODE_STREAM_EVENT_HOLD_MS
CLAUDE_CODE_STREAM_EVENT_MAX_LINE_BYTES
CLAUDE_CODE_STREAM_EVENT_NO_SUBSCRIBER_HOLD_MS
CLAUDE_CODE_STRICT_INLINE_SHELL_RM_PROMPT  bool
CLAUDE_CODE_SUBAGENT_CACHE_EVICT  bool
CLAUDE_CODE_SUBAGENT_CONFIG_WARNING  triBool
CLAUDE_CODE_SUBAGENT_EFFORT  ?
CLAUDE_CODE_SUBAGENT_HISTORY  triBool
CLAUDE_CODE_SUBAGENT_MODEL  ?
CLAUDE_CODE_SUBAGENT_MODEL_FORCE  ?
CLAUDE_CODE_SUBAGENT_NO_SMALL_MODELS  ?
CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL  enum(Vbn)
CLAUDE_CODE_SUBAGENT_PROMPT_SNAPSHOT  bool
CLAUDE_CODE_SUBPROCESS_ENV_SCRUB  triBool
CLAUDE_CODE_SUBSCRIPTION_TYPE  ?
CLAUDE_CODE_SUPERVISED  bool
CLAUDE_CODE_SUPPRESS_SESSION_ATTRIBUTION  bool
CLAUDE_CODE_SYNC_PLUGINS  bool
CLAUDE_CODE_SYNC_PLUGINS_BUFFERED_DOWNLOAD  bool
CLAUDE_CODE_SYNC_PLUGINS_DOWNLOAD_CONCURRENCY  int({min:1,max:32,digitsOnly:!0})
CLAUDE_CODE_SYNC_PLUGINS_DOWNLOAD_STALL_MS  int({min:1})
CLAUDE_CODE_SYNC_PLUGINS_INSTALL_TIMEOUT_MS  int({min:1})
CLAUDE_CODE_SYNC_PLUGINS_MCP_TIMEOUT_MS  int({min:0})
CLAUDE_CODE_SYNC_PLUGIN_INSTALL  bool
CLAUDE_CODE_SYNC_PLUGIN_INSTALL_TIMEOUT_MS  int({min:1})
CLAUDE_CODE_SYNC_REUSE_WITHIN_MS  int({min:0,max:86400000})
CLAUDE_CODE_SYNC_SESSION_REFS  bool
CLAUDE_CODE_SYNC_SKILLS  bool
CLAUDE_CODE_SYNC_SKILLS_INSTALL_TIMEOUT_MS  int
CLAUDE_CODE_SYNC_SKILLS_WAIT_TIMEOUT_MS  int
CLAUDE_CODE_SYNTAX_HIGHLIGHT  str
CLAUDE_CODE_SYSTEM_PROMPT_FEATURE_FLAG  str
CLAUDE_CODE_SYSTEM_PROMPT_GB_FEATURE  str
CLAUDE_CODE_TAGS  str
CLAUDE_CODE_TAG_ISMETA_MESSAGES  bool
CLAUDE_CODE_TASK_LIST_ID  str
CLAUDE_CODE_TEAM_TEARDOWN_PARK_TIMEOUT_MS  int({min:1000,max:60000})
CLAUDE_CODE_TEE_SDK_STDOUT  ?
CLAUDE_CODE_TELEPORT_MOVE  str
CLAUDE_CODE_TERMINAL_MCP_TOOLS  str
CLAUDE_CODE_TERMINAL_RECORDING  ?
CLAUDE_CODE_TETHER_LIVE  triBool
CLAUDE_CODE_THINKING_DISPLAY_UPDATES  triBool
CLAUDE_CODE_THINKING_RESUMPTION  triBool
CLAUDE_CODE_THISTLE_GREBE  str
CLAUDE_CODE_THREAD_CPU_ONE_IN
CLAUDE_CODE_THRIFTY_SONIC  triBool
CLAUDE_CODE_TMPDIR  str
CLAUDE_CODE_TMUX_PREFIX  str
CLAUDE_CODE_TMUX_PREFIX_CONFLICTS  bool
CLAUDE_CODE_TMUX_SESSION  str
CLAUDE_CODE_TMUX_TRUECOLOR  rawStr
CLAUDE_CODE_TOASTY_THIMBLE  str
CLAUDE_CODE_TODO_REMINDER_MODE  enum(["baseline","off"])
CLAUDE_CODE_TOOL_MEMORY_CGROUP_EXCLUDE  str
CLAUDE_CODE_TOOL_MEMORY_LIMIT  str
CLAUDE_CODE_TOOL_PICTURE_SERVERS  str
CLAUDE_CODE_TOTAL_TOKENS_REMINDER  str
CLAUDE_CODE_TOTAL_TOKENS_REMINDER_AFTER_USER_TURN  triBool
CLAUDE_CODE_TOTAL_TOKENS_REMINDER_BUDGET  int
CLAUDE_CODE_TRANSCRIPT_LOCAL_GC  triBoolOr("keep")
CLAUDE_CODE_TRANSCRIPT_SLIM_TOOL_RESULTS  bool
CLAUDE_CODE_TRANSCRIPT_TAIL_LOAD  enum(["on","verify"])
CLAUDE_CODE_TRIGGER_ID  str
CLAUDE_CODE_TUI_ASKED  str
CLAUDE_CODE_TUI_JUST_SWITCHED  str
CLAUDE_CODE_TUI_TRIAL  str
CLAUDE_CODE_TURN_UPDATES  triBool
CLAUDE_CODE_TWO_STAGE_CLASSIFIER  bool
CLAUDE_CODE_ULTRAREVIEW_LAUNCH_RECORD  str
CLAUDE_CODE_ULTRAREVIEW_PR_AS_MERGED  bool
CLAUDE_CODE_ULTRAREVIEW_REVIEW_MD_FILE  str
CLAUDE_CODE_UNWATCHED_REPLY_HOLD_MS
CLAUDE_CODE_UPFRONT_TOOLS  names(16)
CLAUDE_CODE_UPLOADS_KEPT_IN  enum(["memory","memory_only","disk"])
CLAUDE_CODE_USER_DELEGATED_SESSION  bool
CLAUDE_CODE_USER_DELEGATED_SESSION_ALLOWED_CHECK_MODELS  names(8)
CLAUDE_CODE_USER_DELEGATED_SESSION_ANY_CHECK_MODEL  bool
CLAUDE_CODE_USER_DELEGATED_SESSION_DIRECT_API  bool
CLAUDE_CODE_USER_DELEGATED_SESSION_ROUTINE_SERVER_CHECK_PROVIDERS  rawStr
CLAUDE_CODE_USER_DELEGATED_SESSION_SERVER_CHECK_PROVIDERS  rawStr
CLAUDE_CODE_USER_DIALOG_TIMEOUT_MS  int({wholeValue:!0})
CLAUDE_CODE_USER_EMAIL  ?
CLAUDE_CODE_USE_ANTHROPIC_AWS  ?
CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD  ?
CLAUDE_CODE_USE_BEDROCK  ?
CLAUDE_CODE_USE_COWORK_PLUGINS  bool
CLAUDE_CODE_USE_FOUNDRY  ?
CLAUDE_CODE_USE_GATEWAY  ?
CLAUDE_CODE_USE_MANTLE  ?
CLAUDE_CODE_USE_NATIVE_FILE_SEARCH  bool
CLAUDE_CODE_USE_POWERSHELL_TOOL  triBool
CLAUDE_CODE_USE_VERTEX  ?
CLAUDE_CODE_VOICE_FORWARD_INTERIMS_TYPED  bool
CLAUDE_CODE_WARN_DISK_FREE_GIB  int({min:0,digitsOnly:!0})
CLAUDE_CODE_WARN_MEMORY_FREE_GIB  int({min:0,digitsOnly:!0})
CLAUDE_CODE_WEBFETCH_CACHE_TTL_MS  int({min:1,digitsOnly:!0})
CLAUDE_CODE_WEBFETCH_DEADLINE_MS  int({min:0,digitsOnly:!0})
CLAUDE_CODE_WEBFETCH_MCP_TOOL  str
CLAUDE_CODE_WEBFETCH_SILENCE_MS  int({min:0,digitsOnly:!0})
CLAUDE_CODE_WEBFETCH_USE_CCR_PROXY  bool
CLAUDE_CODE_WEBSEARCH_CITATIONS  bool
CLAUDE_CODE_WEBSEARCH_USE_CCR_PROXY  bool
CLAUDE_CODE_WEBSOCKET_AUTH_FILE_DESCRIPTOR  ?
CLAUDE_CODE_WEB_FETCH_AGENT  triBool
CLAUDE_CODE_WEB_SEARCH_FAST_ARG  triBool
CLAUDE_CODE_WEB_SEARCH_REFILLS_PER_HOUR  int({min:0,digitsOnly:!0})
CLAUDE_CODE_WHIMSICAL_ELEPHANT  triBool
CLAUDE_CODE_WILLOW_TERN  bool
CLAUDE_CODE_WISE_COMET  triBool
CLAUDE_CODE_WITHHOLD_PRODUCT_EVENTS  rawStr
CLAUDE_CODE_WITTY_DEWDROP  bool
CLAUDE_CODE_WOBBLY_TOUCAN  str
CLAUDE_CODE_WORKER_CHECKIN_SCHEDULE  str
CLAUDE_CODE_WORKER_EPOCH  int
CLAUDE_CODE_WORKFLOWS  triBool
CLAUDE_CODE_WORKFLOW_MAX_CONCURRENT_AGENTS  int({min:1,max:256,digitsOnly:!0})
CLAUDE_CODE_WORKFLOW_PREFIX_STAGGER_MS  int({min:0})
CLAUDE_CODE_WORKFLOW_SIZE_WARNING_AGENTS  int({min:1})
CLAUDE_CODE_WORKFLOW_SIZE_WARNING_TOKENS  int({min:1})
CLAUDE_CODE_WORKFLOW_SUBAGENT_MODEL  ?
CLAUDE_CODE_WORKSPACE_HOST_PATHS  str
CLAUDE_CONFIG_DIR  str
CLAUDE_COWORK_MEMORY_EXTRA_GUIDELINES  str
CLAUDE_COWORK_MEMORY_GUIDELINES  str
CLAUDE_COWORK_MEMORY_INDEX_CONTENT  rawStr
CLAUDE_COWORK_MEMORY_PATH_OVERRIDE  str
CLAUDE_DEBUG  ?
CLAUDE_DISABLE_ADOPT  bool
CLAUDE_ENABLE_BYTE_WATCHDOG
CLAUDE_ENABLE_BYTE_WATCHDOG_BEDROCK
CLAUDE_ENABLE_STREAM_WATCHDOG
CLAUDE_ENV_FILE  str
CLAUDE_FORCE_DISPLAY_SURVEY  bool
CLAUDE_GATEWAY_ALLOW_LOOPBACK  ?
CLAUDE_GATEWAY_DRAIN_TIMEOUT_MS  ?
CLAUDE_GATEWAY_IDP_CONNECT_BY_HOSTNAME  ?
CLAUDE_GATEWAY_LOG_FORMAT  ?
CLAUDE_GATEWAY_LOG_LEVEL  ?
CLAUDE_GATEWAY_PROXY_IS_EGRESS_BOUNDARY  ?
CLAUDE_IMPORT_CONVERSATIONS  bool
CLAUDE_INTERNAL_ASSISTANT_TEAM_NAME  str
CLAUDE_INTERNAL_FC_OVERRIDES  str
CLAUDE_INTERNAL_SESSION_TASK_LIST_ID  str
CLAUDE_JOB_DIR  str
CLAUDE_LOCAL_OAUTH_API_BASE  ?
CLAUDE_LOCAL_OAUTH_APPS_BASE  ?
CLAUDE_LOCAL_OAUTH_CONSOLE_BASE  ?
CLAUDE_MEMORY_STORES  str
CLAUDE_PROJECT_UUID  str
CLAUDE_PTY_HEARTBEAT_MS  int({min:1})
CLAUDE_PTY_HOST_EXEC  str
CLAUDE_PTY_HOST_NO_STABLE_PATH  str
CLAUDE_PTY_ORPHAN_CHECK_MS  int({min:1})
CLAUDE_PTY_RECORD  ?
CLAUDE_RELAUNCH_SESSION_ADD_DIRS  str
CLAUDE_REMOTE_CONTROL_SESSION_NAME_PREFIX  str
CLAUDE_REMOTE_WORKFLOW_ARGS  str
CLAUDE_REMOTE_WORKFLOW_SCRIPT  str
CLAUDE_RUNNER_ACTIVITY_FD  int({min:3})
CLAUDE_RUNNER_ALIVE_EVERY_MS  int({min:1,max:2147483647,digitsOnly:!0})
CLAUDE_RUNNER_CLIENT_PLATFORM  str
CLAUDE_RUNNER_DISABLE_AWAITING_ACTION_OVERRIDE  bool
CLAUDE_RUNNER_DISABLE_RENEWAL_WARNING  bool
CLAUDE_RUNNER_DISABLE_START_HEARTBEATS  bool
CLAUDE_RUNNER_DISABLE_TURN_BEGAN_BEFORE_INIT  bool
CLAUDE_RUNNER_FETCH_DEPTH  str
CLAUDE_RUNNER_FETCH_SERVER_PROGRESS_CAP_MS  str
CLAUDE_RUNNER_HOST_DISABLES_AUTO_MODE  bool
CLAUDE_RUNNER_OFFERS_NEW_MACHINE  bool
CLAUDE_RUNNER_REPORT_READY_IDLE  bool
CLAUDE_RUNNER_SESSION_UUID  rawStr
CLAUDE_RUNNER_SKIP_GIT_VERIFY
CLAUDE_RUNNER_START_FOLDER  str
CLAUDE_RUNNER_UPDATE_BIN  str
CLAUDE_RUNNER_USE_GIT_PROXY
CLAUDE_SECURESTORAGE_CONFIG_DIR  str
CLAUDE_SERVE_DRAIN_TIMEOUT_MS  int({min:1})
CLAUDE_SESSION_INGRESS_TOKEN_FILE  ?
CLAUDE_SLOW_FIRST_BYTE_MS
CLAUDE_SNIP  str
CLAUDE_SSH_DAEMON_CHILD  str
CLAUDE_SSH_LOCAL_BINARY  str
CLAUDE_SSH_RUN_DIR  str
CLAUDE_SSH_VERSION  str
CLAUDE_STAGE_FILE_ROOT  str
CLAUDE_STREAM_FIRST_BYTE_TIMEOUT_MS
CLAUDE_STREAM_IDLE_TIMEOUT_MS
CLAUDE_TMPDIR  str
CLAUDE_TRUSTED_DEVICE_TOKEN  ?
CLAUDE_WORKFLOW_NAME_ONLY  bool
DEBUG  ?
DEBUG_AUTH
DEBUG_CLAUDE_AGENT_SDK  ?
DEBUG_SDK  ?
DEVPOD
DEVPOD_WORKSPACE_UID
DISABLE_AUTOUPDATER  bool
DISABLE_AUTO_COMPACT  bool
DISABLE_BRIEF_MODE_STOP_HOOK  bool
DISABLE_BUG_COMMAND  bool
DISABLE_COMPACT
DISABLE_COST_WARNINGS  bool
DISABLE_DOCTOR_COMMAND  bool
DISABLE_ERROR_REPORTING  bool
DISABLE_EXTRA_USAGE_COMMAND  bool
DISABLE_FEEDBACK_COMMAND  bool
DISABLE_GROWTHBOOK  bool
DISABLE_INSTALLATION_CHECKS
DISABLE_INSTALL_GITHUB_APP_COMMAND  bool
DISABLE_INTERLEAVED_THINKING  bool
DISABLE_LOGIN_COMMAND  bool
DISABLE_LOGOUT_COMMAND  bool
DISABLE_PROMPT_CACHING  bool
DISABLE_PROMPT_CACHING_FABLE  bool
DISABLE_PROMPT_CACHING_HAIKU  bool
DISABLE_PROMPT_CACHING_MYTHOS  bool
DISABLE_PROMPT_CACHING_OPUS  bool
DISABLE_PROMPT_CACHING_SONNET  bool
DISABLE_TELEMETRY  bool
DISABLE_UPDATES  bool
DISABLE_UPGRADE_COMMAND  bool
ENABLE_BETA_TRACING_DETAILED  bool
ENABLE_CLAUDEAI_MCP_SERVERS  triBool
ENABLE_ENHANCED_TELEMETRY_BETA  bool
ENABLE_LOCKLESS_UPDATES  bool
ENABLE_LSP_TOOL  bool
ENABLE_MCP_LARGE_OUTPUT_FILES  triBool
ENABLE_PID_BASED_VERSION_LOCKING  triBool
ENABLE_PROMPT_CACHING_1H  bool
ENABLE_PROMPT_CACHING_1H_BEDROCK  bool
ENABLE_SESSION_BACKGROUNDING  bool
ENABLE_SESSION_PERSISTENCE  bool
ENABLE_TOOL_SEARCH  str
FORCE_AUTOUPDATE_PLUGINS  bool
FORCE_CODE_TERMINAL  bool
FORCE_COLOR
FORCE_PROMPT_CACHING_5M  bool
IS_A_SYMLINK
IS_DEMO
IS_SANDBOX
MAX_MCP_OUTPUT_TOKENS
MAX_STRUCTURED_OUTPUT_RETRIES
MAX_THINKING_TOKENS
MCP_CLIENT_SECRET  ?
MCP_CONNECTION_NONBLOCKING  triBool
MCP_CONNECT_TIMEOUT_MS  int
MCP_DISCOVERY_CACHE  triBool
MCP_DISCOVERY_CACHE_MAX_STALE_S  int({min:1})
MCP_DISCOVERY_CACHE_STRIKES  int({min:1})
MCP_DISCOVERY_CACHE_TTL_S  int({min:1})
MCP_OAUTH_CALLBACK_PORT  int({min:1})
MCP_OAUTH_CLIENT_METADATA_URL  str
MCP_PROTOCOL_NEGOTIATION  str
MCP_REMOTE_SERVER_CONNECTION_BATCH_SIZE  int({min:1})
MCP_SDK_GENERATION  str
MCP_SERVER_CONNECTION_BATCH_SIZE  int({min:1})
MCP_TIMEOUT  int
MCP_TOOL_TIMEOUT  int({min:1})
MCP_TREE_ID
MCP_TRUNCATION_PROMPT_OVERRIDE  str
MCP_XAA_IDP_CLIENT_SECRET  ?
OTEL_ATTRIBUTE_VALUE_LENGTH_LIMIT  ?
OTEL_EXPORTER_OTLP_ENDPOINT  ?
OTEL_EXPORTER_OTLP_HEADERS  ?
OTEL_EXPORTER_OTLP_LOGS_ENDPOINT  ?
OTEL_EXPORTER_OTLP_LOGS_HEADERS  ?
OTEL_EXPORTER_OTLP_LOGS_PROTOCOL  ?
OTEL_EXPORTER_OTLP_LOGS_TIMEOUT  ?
OTEL_EXPORTER_OTLP_METRICS_ENDPOINT  ?
OTEL_EXPORTER_OTLP_METRICS_HEADERS  ?
OTEL_EXPORTER_OTLP_METRICS_PROTOCOL  ?
OTEL_EXPORTER_OTLP_METRICS_TEMPORALITY_PREFERENCE  ?
OTEL_EXPORTER_OTLP_METRICS_TIMEOUT  ?
OTEL_EXPORTER_OTLP_PROTOCOL  ?
OTEL_EXPORTER_OTLP_TIMEOUT  ?
OTEL_EXPORTER_OTLP_TRACES_ENDPOINT  ?
OTEL_EXPORTER_OTLP_TRACES_HEADERS  ?
OTEL_EXPORTER_OTLP_TRACES_PROTOCOL  ?
OTEL_EXPORTER_OTLP_TRACES_TIMEOUT  ?
OTEL_EXPORTER_PROMETHEUS_HOST
OTEL_LOGRECORD_ATTRIBUTE_VALUE_LENGTH_LIMIT  ?
OTEL_LOGS_EXPORTER  ?
OTEL_LOGS_EXPORT_INTERVAL  ?
OTEL_LOG_ASSISTANT_RESPONSES  ?
OTEL_LOG_MANAGED_SETTINGS  ?
OTEL_LOG_RAW_API_BODIES  ?
OTEL_LOG_TOOL_CONTENT  ?
OTEL_LOG_TOOL_DETAILS  ?
OTEL_LOG_USER_PROMPTS  ?
OTEL_METRICS_EXPORTER  ?
OTEL_METRIC_EXPORT_INTERVAL  ?
OTEL_RESOURCE_ATTRIBUTES  ?
OTEL_RESOURCE_INCLUDE_HOST  ?
OTEL_SPAN_ATTRIBUTE_VALUE_LENGTH_LIMIT  ?
OTEL_TRACES_EXPORTER  ?
OTEL_TRACES_EXPORT_INTERVAL  ?
SELF_HOSTED_RUNNER_AGENT_PROXY_URL  ?
SELF_HOSTED_RUNNER_BASE_DIR
SELF_HOSTED_RUNNER_CHECKOUT_HOOK_TIMEOUT_MS
SELF_HOSTED_RUNNER_CLIENT_LABEL
SELF_HOSTED_RUNNER_CONFIGURE_GIT
SELF_HOSTED_RUNNER_CONFINE_REPO_SETTINGS
SELF_HOSTED_RUNNER_DEBUG_DIR
SELF_HOSTED_RUNNER_DEBUG_TOKEN_DIR
SELF_HOSTED_RUNNER_DEFER_SHUTDOWN_MAX_MS
SELF_HOSTED_RUNNER_DIFF_FINDS_NESTED_REPOSITORY
SELF_HOSTED_RUNNER_DRAIN_GRACE_MS
SELF_HOSTED_RUNNER_DRAIN_MARKER_FILE
SELF_HOSTED_RUNNER_DRAIN_WAIT_MS
SELF_HOSTED_RUNNER_ENVIRONMENT_SECRET
SELF_HOSTED_RUNNER_EXEC_PATH
SELF_HOSTED_RUNNER_HEALTH_PORT
SELF_HOSTED_RUNNER_HOLD_IDLE_FILE
SELF_HOSTED_RUNNER_HOOKS_DIR
SELF_HOSTED_RUNNER_HOST_CONFIG_DIR
SELF_HOSTED_RUNNER_HOST_CONFIG_SNAPSHOT
SELF_HOSTED_RUNNER_IDLE_SHUTDOWN_MS
SELF_HOSTED_RUNNER_LOCK_TO_ACCOUNT
SELF_HOSTED_RUNNER_LOG_FILE
SELF_HOSTED_RUNNER_MAX_HOLD_MS
SELF_HOSTED_RUNNER_MAX_LIFETIME_MS
SELF_HOSTED_RUNNER_NESTED_MODEL_ACCESS
SELF_HOSTED_RUNNER_NESTED_MODEL_ALLOW
SELF_HOSTED_RUNNER_NESTED_MODEL_CALL_BUDGET
SELF_HOSTED_RUNNER_NO_AGENT_PROXY_SESSION_TOKENS  ?
SELF_HOSTED_RUNNER_POOL_SECRET
SELF_HOSTED_RUNNER_POST_SESSION_HOOK_TIMEOUT_MS
SELF_HOSTED_RUNNER_PUSH_OUTCOME_ON_RELEASE
SELF_HOSTED_RUNNER_REMOVE_SESSION_STATE
SELF_HOSTED_RUNNER_REPOSITORY_FOLDER
SELF_HOSTED_RUNNER_RETIRE_AT
SELF_HOSTED_RUNNER_SERVER_AUTO_MODE_LISTS
SELF_HOSTED_RUNNER_SESSION_IDLE_MS
SELF_HOSTED_RUNNER_SESSION_STOP_GRACE_MS
SELF_HOSTED_RUNNER_SIGKILL_TIMEOUT_MS
SELF_HOSTED_RUNNER_SKIP_AGENT_PROXY_CHECK
SELF_HOSTED_RUNNER_STARTUP_TIMEOUT_MS
SELF_HOSTED_RUNNER_START_DIR
SELF_HOSTED_RUNNER_TRUST_WORKSPACE
SELF_HOSTED_RUNNER_USE_ANTHROPIC_GH
SLASH_COMMAND_TOOL_CHAR_BUDGET  int({min:1})
USE_API_CONTEXT_MANAGEMENT  bool
USE_BUILTIN_RIPGREP
USE_LOCAL_OAUTH  ?
USE_STAGING_OAUTH  ?
```

## 12. Open points

| Topic | Status |
|---|---|
| Array de-duplication when merging sources | From the bundle only; no live observable found |
| Managed settings (files, drop-ins, MDM, remote, policy helper) | From the bundle only; nothing was written outside the scratchpad, so `/etc/claude-code` was not exercised |
| Migration of old `.claude.json` display preferences into `settings.json` | Not exercised |
| Which sources may set `ANTHROPIC_BASE_URL` / credentials through `env` | Partly traced; depends on host, login and `allowedProviders` state |
| apiKeyHelper behaviour on HTTP 401 | Cache-reset function exists; caller not traced |
| `/config` rows marked unverified in 9.2 (`Auto-compact window`, `Auto-update channel`, plugin option row) | Storage inferred |
| Flags listed "help only" in 2.2 | Not run |
| Interactive behaviour of `claude config` at a real terminal | Not run; the bundle suggests the word becomes the first prompt |
