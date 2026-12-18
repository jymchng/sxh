# a-attribution: the environment message (attrib, 2026-12-18)

Probed offline with the side-by-side harness (scripts/parity/run.sh,
`PARITY_OUT` on disk): Claude Code 2.1.351 and sxh against the parity
stub, scratch HOME and config folder, dummy `ANTHROPIC_API_KEY`,
`HTTPS_PROXY` on a dead port, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`,
interactive runs in tmux (`tmux -S`, 120x40). The interactive runs start
in auto mode (the harness answers both trust dialogs).

Scenarios added for this: `guide.tui` (the Agent tool starts
claude-code-guide) and the `model/sonnet-tui`, `model/haiku-tui`,
`model/fable-tui` variants. Extra models were probed with temporary
variants of `model/id-tui` (`--model claude-opus-5`, `claude-opus-4-8`,
`claude-sonnet-5`, `claude-fable-5-1`, `claude-fable-5`,
`claude-mythos-5-1`, `claude-mythos-5-2`, `claude-opus-5-5-20261101`),
not kept as scenarios.

## Files

- `notices-by-model.md`: for each interactive model run, Claude Code's
  model line, whether its code-review listing has the filter sentence,
  and its auto-mode notice (extract of the main request).

## Findings

1. **The code-review listing.** In a terminal session the description
   ends with " On Fable and on Opus 5.5 or later, at every level but max,
   nits and bugs that predate the change are left out unless you pass
   --include-nits or --include-pre-existing." on every model probed
   (claude-sonnet-4-6, claude-sonnet-5, claude-sonnet-5-5,
   claude-haiku-5-5, claude-opus-4-8, claude-opus-5, claude-opus-5-5,
   claude-fable-5, claude-fable-5-1, claude-fable-5-2, claude-mythos-5-1,
   claude-mythos-5-2); a `-p` listing never has it. sxh listed it only on
   Fable and Opus 5.5+. The review itself (second look, filter) stays
   limited to those models.
2. **The auto-mode notice's Bash paragraph** depends on the model. The
   notice is "While auto mode is active:\n\nStop only the programs that
   you started, by their task or process id, unless the user asks you to
   stop another." and then:
   - claude-opus-5-5 (also dated): "You can do much of your work through
     the Bash tool when it is the simpler route: …";
   - claude-fable-5-1 and claude-mythos-5-1: "Do your work through the
     Bash tool wherever it can accomplish the job: read files with cat,
     head, or sed -n, search with grep and find, and make file changes
     with sed, heredocs, or short scripts, rather than using the
     dedicated Read, Edit, or Write tools. Fall back to a dedicated tool
     only when Bash genuinely cannot do the job.";
   - claude-sonnet-5-5, claude-haiku-5-5, claude-opus-5, claude-opus-4-8,
     claude-fable-5, claude-fable-5-2, claude-mythos-5-2: nothing more
     (the opus-5, opus-4-8 and fable-5-1 extracts were printed during the
     probe and are not in notices-by-model.md; their texts are the ones
     above). claude-sonnet-4-6 and claude-sonnet-5 take no
     mid-conversation system message and get the legacy "## Auto Mode
     Active" reminder.
   sxh sent the opus-5-5 paragraph to every model.
3. **claude-code-guide.** Its description lists a fifth domain ("; (5)
   `claude plugin eval` (writing and running plugin eval suites, its
   JSON/report, sandbox, CI) and the `/skill-doctor` report.") and its
   prompt spans five domains, has the guideline on plugin eval and ends
   with the "# Plugin eval and /skill-doctor (embedded offline
   reference)" section (in internal/ccprompt/guide_plugin_eval.md,
   verbatim). Offline its "In THIS session" line says plugin eval is
   available and /skill-doctor is not. The Claude API docs index is now
   https://platform.claude.com/docs/llms.txt.
4. **The model line** names the 1M context window of an older model:
   "You are powered by the model named Opus 4.6 (1M context). The exact
   model ID is claude-opus-4-6[1m]."
5. **Plan mode** (`--permission-mode plan`): with `--model opusplan` the
   environment says "Opus 5.5" / claude-opus-5-5 and the system prompt is
   Opus 5.5's; with `--model haiku` it says "Sonnet 5.5" /
   claude-sonnet-5-5, with Sonnet 5.5's prompt and no total-tokens
   reminder. sxh built the prompt for sonnet and haiku while calling the
   plan model.
