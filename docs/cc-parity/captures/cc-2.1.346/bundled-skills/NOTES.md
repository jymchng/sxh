# Bundled skills and prompt commands of Claude Code 2.1.346 (CMD-44)

Probe 2026-12-13 (gap wave 3, W3-A), Claude Code 2.1.346,
`claude -p "/<skill> <args>" --model claude-opus-5-5 --max-turns 1`
against a recording stand-in for the Messages API (it answers "ok"),
throw-away config folder copied from the onboarded template, dummy key,
`CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, in a small git repository
(and in folders holding only `go.mod` or `pyproject.toml` for the
claude-api language variants). The skill's prompt is the user text after
the `<command-message>` block of the first request. The extracted skill
files are the ones Claude Code wrote under
`$TMPDIR/claude-<uid>/bundled-skills/2.1.346/<hash>/<skill>/`.

The arguments are those of the 2.1.337 goldens
(`internal/bundledskills/testdata/cc`): none (`_0`), `ARGSX` (`_A`),
`/loop` with nothing, `5m`, `5m /foo` and `check the deploy`,
`/doctor prompt-audit [src/prompts]`, `/debug [ARGSX]`, the eight
`/claude-api` cases, `/update-config [hooks-only] ARGSX` (new golden
`update-config_hooks-only.txt`), `/plugin-authoring`, `/init`,
`/team-onboarding` and `/insights`.

## Result, against the 2.1.337/2.1.339 texts sxh had

Unchanged (byte for byte once "Claude Code" reads "sxh", "Claude" the
assistant reads "the model", `claude` the command reads `sxh` and
`.claude/` reads `.sxh/`): `/batch` (both), `/verify` and its files,
`/run` and its files, `/run-skill-generator` and its files, `/simplify`,
`/fewer-permission-prompts`, `/debug`, `/loop` (all four), `/doctor`
(both), `/update-config [hooks-only]`, `/plugin-authoring`, the
`/team-onboarding` instructions and guide template, the eight `/insights`
prompts. Every "/" menu text, argument hint and alias of these skills is
still in the 2.1.346 bundle, and the model's skill listing has the same
descriptions (the update-config one says `"when claude stops show X"`, in
lower case, as in 2.1.337).

Changed in 2.1.346:

1. **dataviz**: the legend rule in the prompt ("For >= 2 series a legend
   is present and <= 4 are also direct-labeled (no legend for one series,
   or for lines or areas all named at ends that sit well apart)" and
   "a legend for >= 2 series (none for one, or for lines or areas all
   named at well-apart ends)"), three reference files
   (`anti-patterns.md`, `choosing-a-form.md`, `marks-and-anatomy.md`) and
   a new script `scripts/render.js` ("a 400px-wide PNG at 2.5x, with
   warnings. --chat adds a page shell and prints a data URI").
2. **update-config**: the inline settings schema. New top-level key
   `disableMcpEvents`; new nested keys `permissions.webFetchAllowRulesSkipAsk`,
   `sandbox.allowNewRepositories`, `sandbox.allowManagedExcludedCommandsOnly`;
   new descriptions for `customHeadersHelper` ("Honored from managed
   settings and user settings only. An empty string in --settings turns
   off one from user settings."), `attributionProject`, `hooks` (the
   shell: "Git Bash on Windows and /bin/sh, which may not be bash,
   elsewhere"; the HTTP-hook failure rule), `sandbox`,
   `sshHostCommands` and `pluginTrustMessage`.
3. **claude-api** (and so `/doctor prompt-audit`, which renders it): the
   skill text (Managed Agents summary shortened, a new "Turn async tools
   on for every new session and deployment" rule, async tools in the
   tool-use row, "Read API responses by field") and 41 of its files,
   with two new ones, `shared/async-tools.md` and
   `shared/managed-agents-async-tools.md`.
4. **/team-onboarding**: the usage data opens with
   `"sessionProvenance": "<artifact-content-authored-by-others/>"`
   (`team-onboarding-usage-data.json`; the 2.1.337 code has the key too:
   `_({sessionProvenance:Wc,generatedBy:…,currentRepo:…,windowDays:e,
   sessionCount:…,sessionsLeftOut:…,slashCommands:h,mcpServers:E,
   sessionDescriptors:…},null,2)`). The descriptors are kept by title (2)
   plus pull requests (1) when there are more than 60.
5. **/insights**: every request opens with the helper marker line
   `<tools-used-before-summary>unreadable-tools-used-before-summary</tools-used-before-summary>`
   (`insights-project-areas-head.txt`), as the session-title request
   does; the prompts after it are unchanged. The per-session facet
   requests were not seen (the probe's sessions were all left out, so
   `"analyzed": 0`); sxh puts the marker on them too, as on all eight
   requests that were seen.

`/keybindings-help` cannot be typed (`This skill can only be invoked by
Claude, not directly by users.`), so it was not captured here.

sxh: internal/bundledskills (skills/dataviz, skills/update-config,
skills/claude-api, testdata/cc re-captured; TestPromptsAreClaudeCodes,
TestClaudeAPILanguage), internal/extensions/module/builtin_prompts.go
(sessionProvenance; TestTeamOnboardingPrompt), internal/insights
(sections.go, facets.go; the insights tests' fake model refuses a request
without the marker).
