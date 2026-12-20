# Bundled skills of Claude Code 2.1.353, against 2.1.351 (2026-12-20)

Rows: [../../../diff-2.1.351-2.1.353.md](../../../diff-2.1.351-2.1.353.md).
The method is that of
[../../cc-2.1.346/bundled-skills/NOTES.md](../../cc-2.1.346/bundled-skills/NOTES.md).

## How the captures were made

- The linux-x64 binaries of 2.1.351 and 2.1.353, one run per case:
  `claude -p "/<skill> <args>" --model claude-opus-5-5 --max-turns 1
  --output-format stream-json --verbose`.
- `env -i` with a fresh HOME and CLAUDE_CONFIG_DIR per run (an onboarded
  `.claude.json`, an empty `settings.json`), a TMPDIR of its own, a dummy
  API key, `ANTHROPIC_BASE_URL` on a local recording stand-in for the
  Messages API (it answers `ok`), `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`,
  a dead `HTTPS_PROXY` with `NO_PROXY=127.0.0.1,localhost`. Never logged in.
- The working folder is a git repository with one committed file; for the
  claude-api language cases it is a folder holding only `go.mod`,
  `pyproject.toml` or `Cargo.toml` (and the marker files of the Rust
  precedence probes).
- The skill's prompt is the text of the first request's first user message
  after the `<system-reminder>` blocks and the `<command-message>` block.
  The skill's files are those written under
  `$TMPDIR/claude-<uid>/bundled-skills/<version>/<hash>/<skill>/`.
- Cases: the argument cases of `internal/bundledskills/testdata/cc` (40
  goldens), plus `/init`, `/team-onboarding`, `/code-review` (none and
  `ARGSX`), `/deep-research ARGSX`, `/workflow-authoring`, a plain `say hi`
  (the model's skill listing and the init message) and `/claude-api` in a
  `Cargo.toml` folder.
- In the files here, the run's folders read `{{WS}}` (working folder),
  `{{HOME}}` (config folder), `{{DIR}}` (the extracted skill files) and
  `{{SID}}` (session id). No home path, host name, key or e-mail address is
  in them (`sk-ant-admin...` in the claude-api diff is the skill's own
  text about key prefixes).

## Result: 2.1.351 → 2.1.353

The init message lists the same `skills`, `slash_commands`, `agents`,
`tools` and built-in plugins in both versions: no bundled skill was added
or removed.

Prompts that are byte-identical in both versions: `/batch` (both),
`/dataviz` (both), `/fewer-permission-prompts`, `/loop` (nothing, `5m`,
`5m /foo`, `check the deploy`), `/plugin-authoring` (both), `/run`,
`/simplify` (both), `/update-config [hooks-only]`, `/verify` (both),
`/init`, `/team-onboarding`, `/deep-research`, `/workflow-authoring`.

Changed:

1. **The model's skill listing** (`skill-listing-351-vs-353.diff`): the
   descriptions of `update-config` (adds `auto mode ("where do I manage
   approvals")`, reads "or any change to
   settings.json/settings.local.json.", drops the example "move
   permission to user settings"), `code-review` (two new sentences, on
   `--include-nits`/`--include-pre-existing` and on `--stack`) and
   `claude-api` (first line `Reference for the Claude API, SDKs, model
   migration and the `ant` CLI, which manages the user's account.`; the
   TRIGGER line adds `the task touches their Claude Platform account;`).
2. **/claude-api** (`claude-api_0-351-vs-353.diff`, `files-351-vs-353.txt`):
   Rust is a language (2.1.352 changelog). `*.rs` or `Cargo.toml` at the
   top of the working folder detects it, after every other language
   (probed: `Cargo.toml` with `composer.json` gives php, with `x.csproj`
   csharp, with `go.mod` go, with `Gemfile` ruby; `Cargo.lock` alone,
   `src/main.rs` alone and `a.kt` detect nothing). The language question
   now has four options (Python, TypeScript, Java, Go) and says the
   others can be typed. New texts on the Tool Runner (all languages but
   Rust), on removing an old beta header (`shared/beta-header-migration.md`),
   on SDK helpers, on the Admin API. 67 of the skill's files changed and
   there are new ones: `csharp/managed-agents/`, `ruby/claude-api/batches.md`,
   `ruby/claude-api/files-api.md`, `rust/`, `shared/beta-header-migration.md`.
   `/doctor prompt-audit [path]`, which renders this skill, changes with it.
3. **/doctor** (`doctor_0-351-vs-353.diff`, `doctor-machine-checks.txt`,
   `doctor-machine-checks-slow-shell.txt`): a new section
   `## Machine checks` before `## Report format` (2.1.352 changelog:
   warnings when the shell is slow to start even without its startup
   files, and for macOS's file-watching service), and a sentence added to
   the report format's Warnings item: ` Start this section with the
   machine checks. Give each one that has a Fix with its whole Fix, and
   mention it in the summary too. The rest share one line.` On Linux the
   section has one line, `- Shell start, without startup files: <N> ms
   (fastest of 3 runs of <shell> --version)`. The shell is the session's
   (`/usr/bin/bash` here; with `SHELL` set to a wrapper script, that
   script's path). Probed with wrappers that sleep before `exec bash`:
   119, 298, 394, 458 and 486 ms give the plain line; 505, 527, 615 and
   1220 ms add `. That command normally takes under 150 ms. Slow starts
   delay the commands and hooks that Claude Code runs. Fix: Check again
   when this machine is idle. If the command is still slow, show this to
   your IT team. A common cause is security software that scans every new
   process.` So the limit is 500 ms. Other strings of the 2.1.353 bundle,
   not seen live: `Shell start: not timed. To time it, run claude doctor
   in a project folder you've trusted`, `Memory used by macOS's
   file-watching service (fseventsd): ` (from `/usr/bin/top`,
   `^fseventsd +(\d+)([BKMG])`).
4. **/debug** (`debug_0-351-vs-353.diff`): the log section's last
   sentence gains `For what a local MCP server printed, grep for "Server
   stderr:" and read those lines.` (2.1.353 changelog: the debug log
   missed the stderr of connected stdio MCP servers).
5. **/run-skill-generator** (`run-skill-generator_A-351-vs-353.diff`): a
   paragraph after the unit choice: `If the unit isn't the directory where
   you ran step 0, **repeat step 0 from inside the unit** - that probe
   only looks upward. Prefer a match in the unit to one above it.`
   (2.1.353 changelog, anthropics/claude-code#81842).
6. **/update-config** (`update-config-head-351-vs-353.diff`,
   `update-config-schema-keys-351-vs-353.txt`): a new `### Auto Mode`
   section in the text, and in the inline settings schema one new key,
   `pluginRedirects` (2.1.352 changelog), and new texts for
   `permissions`, `sandbox` (`network.allowLocalPorts` among them) and
   `fastMode`.
7. **/code-review** (`code-review_0.txt`, `code-review_A.txt`, their
   diffs): a broken REVIEW.md rule gets the category `review-md`; `Beside
   the list, write only the lines that these instructions ask for: no
   summary, no counts and no findings that are not on it.`; then, with no
   target, `Only if you could not get the diff, put this line for the user
   above the list: "Couldn't get the diff. Reviewed <what> instead."`,
   and with a path target, `Where the review target has no diff, there is
   no change for a bug to predate: grade its bugs `important` or `nit`.`
   Only the default level on claude-opus-5-5 was captured.
8. **plugin-authoring files**: `reference.md` and
   `types/claude-code.d.ts` changed (the mods API of 2.1.353); the prompt
   did not.

The `ScheduleWakeup` tool's `prompt` parameter was reworded in 2.1.352
(`The /loop input to fire on wake-up, exactly as /loop's instructions or
the latest loop reminder gives it. Required unless `stop` is true.`), but
the `/loop` prompts and both sentinels (`<<autonomous-loop-dynamic>>`,
`<<autonomous-loop>>`) are unchanged.

## What sxh had, and what changed in it

sxh's prompts for these skills equalled the 2.1.351 captures up to the
documented substitutions, except where sxh was still on 2.1.346 text,
which 2.1.347 to 2.1.351 had changed without a re-capture: the dataviz
prompt and five of its files (2.1.351 also ships `scripts/package.json`),
one paragraph of the plugin-authoring prompt (`Outside the terminal a
tree draws as app UI…`) and four of its files, 20 claude-api files and
two lines of its prompt, and eight keys of the update-config schema
(`inferenceIdpOidc` was missing).

Now (internal/bundledskills): every prompt of the 40 golden cases, plus a
new `claude-api_rust` golden, equals the 2.1.353 capture once "Claude
Code" reads "sxh", `.claude` reads `.sxh`, the `claude` command reads
`sxh` and "Claude" the assistant reads "the model" where the goldens
already said so (checked mechanically over all 41 files). The files of
claude-api, dataviz, plugin-authoring and verify are 2.1.353's byte for
byte; those of run and run-skill-generator did not change. /doctor's
machine checks come from the session (`MachineFacts`; `ShellStartCheck`
times the shell).

## Skills that were not captured

`commit`, `pr`, `explain-usage`, `setup-claude` and `eval-builder` are off
without a server flag or a Cowork entry point; `keybindings-help` cannot
be typed; the `/loop` tick reminders and file variants need a running
loop; `artifact-design`, `artifact-diagramming` and `design-sync` load
with the Artifact and DesignSync tools. They were compared in the
binaries instead:

- The string tables (`.cc-bundles/bundle-2.1.351.js`, `bundle-2.1.353.js`):
  of the 6,474 lines of 50 characters or more in sxh's copies of these
  skills, 939 are in the 2.1.351 string table and the same 939 are in
  2.1.353's (`grep -a -F -o -f`, each line also tried with sxh's
  substitutions undone). None left. That covers commit, pr,
  explain-usage, setup-claude, the loop reminders and variants, /init
  and artifact-diagramming.
- The embedded files. Both binaries hold files as zstd frames (names
  such as `/$bunfs/root/SKILL-788ae4ea.md.zst`; 4,019 and 4,024 frame
  starts, 178 and 183 distinct texts; found by the frame magic
  `28 b5 2f fd` and decompressed with `zstd -dc`). 113 texts are the
  same in both. Of the ones that match an sxh skill file, three changed
  in 2.1.353:
  - `artifact-design/SKILL.md`: the calendar sentences of the paragraph
    that sends the model to the `artifact-capabilities` skill (`…of that
    event's series, from every page of results, matched by its id…`,
    `Where the results have no series id (as in Outlook), it syncs on the
    owner's visits only, by exact title…`). sxh's copy has no such
    paragraph: it describes the artifact database instead
    (internal/bundledskills/artifacts.go), so nothing changes.
  - `design-sync/package-build.mjs` and `design-sync/storybook/SKILL.md`:
    `an artifact doesn't take files over 32 MiB` and `an artifact takes
    at most 32 MiB a file` (was 15 MiB; the Artifact tool's limit rose to
    32 MiB in 2.1.352). sxh's copies name the local design store's
    upload limit instead (TestDesignSyncIsClaudeCode351), so nothing
    changes there either.
  `eval-builder`, the other design-sync scripts and
  `design-sync/non-storybook/SKILL.md` are identical in both versions.
- `keybindings-help` is generated from sxh's own key table and has no
  Claude Code text to compare.
