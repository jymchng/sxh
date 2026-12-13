# Notice timeouts and priorities in Claude Code 2.1.337

Gap-wave item 14:278 (package P7). This is the table every package uses
to give an sxh notice the time and the priority of Claude Code's notice.
It was read from the 2.1.337 bundle: every object literal that carries
`priority:"immediate|high|medium|low"` and a `key`, with its `timeoutMs`,
`kind` and `text`. Call sites whose key is a minified variable are left
out of the table (their text is in the bundle next to the key).

## Rules

- A notice without `timeoutMs` stays 8 s (`HRo=8000`).
- Priorities are `immediate` (0), `high` (1), `medium` (2), `low` (3).
  `immediate` replaces what is shown; the others wait in the queue.
- A timeout of one hour or more (`2147483647`) is a standing hint: it
  shows only while nothing shorter waits.
- Feedback to a key press is `immediate` and short: 2 s to 5 s
  (`selection-copied` 2 s after a native clipboard tool, 4 s after a
  tmux buffer or OSC 52, 6 s with a warning; `chord-timeout` 3 s;
  `kill-paste-hint` 5 s; `thinking-toggled-hotkey` 3 s;
  `fast-mode-toggled` 3 s; `stash-saved` 3 s; `effort-max-burst` 2 s;
  `kill-agents-none` 2 s; `diff-sidebar-<reason>` 3 s).
- A hint for the prompt being typed is `immediate`, 5 s
  (`ultrathink-active`, `ultraplan-active`, `ultrareview-active`,
  `external-editor-hint`, `option-meta-hint`), 30 s for
  `workflow-keyword-active`.
- Refusals and failures of an action the user just took are
  `immediate` with the 8 s default (`model-switch-blocked`,
  `config-change-refused`, `compaction-skipped`,
  `error-compacting-conversation`, `stop-hook-error`).
- Start-up and environment warnings are `high`: 12 s for MCP
  connection notices, 15 s for sign-in, skill-name, subagent-config
  and auto-update notices, 20 s for MCP policy and reserved names,
  30 s for held-back files and telemetry.
- Plugin and teammate news is `low` (5 s teammates, 10 s plugin
  updates).

## sxh call sites in P7's files

| sxh notice | file | Claude Code key | priority | time | status |
|---|---|---|---|---|---|
| `copied N chars to clipboard`, `copied N chars to tmux buffer · paste with prefix + ]`, `sent N chars via OSC 52 · if paste fails, hold <key> while selecting for native copy`, `couldn't copy N chars · select with <key> held, then use your terminal's Copy` | internal/tui/app/mouse.go copiedNotice | `selection-copied` | immediate | 2 s / 4 s / 6 s | fixed (was `Copied N characters`, 2 s for every path): TestCopiedNoticeTextAndTime |
| `<key> stops below max · /effort max to set it` | internal/tui/app/effort.go | (variable `ZM`) | immediate | 8 s | fixed (was 4 s) |
| `Couldn't set effort level: …` | internal/tui/app/effort.go | `config-change-refused` | immediate | 8 s | fixed (was 6 s) |
| `max` burst | internal/tui/app/effort.go effortMaxBurstFor | `effort-max-burst` | immediate | 2 s | matching |
| `◐ medium · /effort` at start | internal/tui/app/effort.go effortNoticeFor | (start-up effort notice) | - | about 10 s (live probe 2.1.346, captures/cc-2.1.346/footer) | matching |
| teammate pane fallback | internal/tui/app/teammate_panes.go | `teammate-auto-fallback` | high | 8 s | fixed (was 10 s) |
| transcript-mode status (`Nothing to select`, `No matches for …`, editor and print failures) | internal/tui/app/tmode.go | none: Claude Code shows these as the status of the detailed-transcript footer, not as notices | - | 2 s to 5 s | sxh's own |
| `Theme not reloaded: …` | internal/tui/app/terminal.go | none (sxh's own) | - | 5 s | sxh's own |
| `Nothing selected · drag to select` | internal/tui/app/mouse.go | none (sxh's own) | - | 2 s | sxh's own |

sxh's toast row holds one notice at a time (`statusline.Toasts`), which
is the behaviour of an `immediate` notice; the queue with priorities is
`statusline.Notices` (used by the hub). The notices of P7's files are all
`immediate` in Claude Code except the teammate fallback (`high`), which
sxh shows at once because nothing else waits on that row.

## Call sites with a literal key

| key | priority | time | kind | text |
|---|---|---|---|---|
| `fast-mode-overage-rejected` | immediate | 8 s (default) | - | (drawn element) |
| `agent-file-held-back` | high | 30 s | warning | (drawn element) |
| `compaction-blocked-by-hook` | immediate | 8 s (default) | - | `compaction blocked by PreCompact hook` |
| `error-compacting-conversation` | immediate | 8 s (default) | - | `Error compacting conversation` |
| `compaction-skipped` | immediate | 8 s (default) | - | `not compacted · ${dn.reason}` |
| `remote-tool-status-${e.id}` | medium | `Ps` | - | (drawn element) |
| `auto-mode-gate-notification` | high | 8 s (default) | warning | (drawn element) |
| `permission-mode-notification` | high | 8 s (default) | - | (drawn element) |
| `background-bypass-unconsented` | high | 8 s (default) | warning | (drawn element) |
| `remote-permission-mode-not-applied` | high | 8 s (default) | - | (drawn element) |
| `remote-internal-model-mode` | high | 30 s | warning | (drawn element) |
| `remote-internal-model-mode` | medium | 15 s | feedback | (drawn element) |
| `stop-hook-error` | immediate | 8 s (default) | - | `stop hook problem · ${yw("app:toggleTranscript","Global","ctrl+o")} to see` |
| `auto-mode-gate-plan-exit-fallback` | immediate | 10 s | - | `plan exit → default · ${G}` |
| `bypass-unavailable-plan-exit-fallback` | immediate | 10 s | - | `plan exit → default · ${F}` |
| `agent-model-restricted-${r(e)}-${Mg(t)}` | medium | 10 s | - | (drawn element) |
| `agent-mcp-blocked-${Q}` | medium | 10 s | - | `${g.agentType} agent MCP ${O(a.length,"server")} blocked by ${y}: ${a.join(", ")}` |
| `code-mode-opt-in` | high | 8 s (default) | - | (drawn element) |
| `plugin-agent-setting-deprecated` | high | 8 s (default) | contextual | (drawn element) |
| `plugin-agent-refused` | high | 8 s (default) | contextual | (drawn element) |
| `chord-timeout` | immediate | 3 s | feedback | `${v} cancelled · no next key within ${Ue/1000}s` |
| `escape-again-to-clear` | immediate | 8 s (default) | feedback | `esc again to clear` |
| `kill-paste-hint` | immediate | 5 s | hint | `ctrl+y to paste deleted text` |
| `selection-copied` | immediate | `x?6000:u==="native"?2000:4000` | feedback | (drawn element) |
| `voice-error` | immediate | 10 s | warning | (drawn element) |
| `cloud-line-take-back-pending` | immediate | 8 s (default) | feedback | `still taking your message back · wait for the session` |
| `workflow-auto-mode-unavailable` | high | 8 s (default) | warning | (drawn element) |
| `opus48-fast-mode-deprecation` | immediate | 8 s (default) | - | `Opus 4.8 fast mode is deprecated and will be removed on ${new Date(o).toLocaleDateString("en-US",{month:"short",day:"numeric",timeZone:"UTC"})}` |
| `cloud-workflow-stop` | immediate | 8 s (default) | feedback | `Couldn't stop the workflow: ${n}` |
| `scroll-as-arrows` | immediate | 12 s | contextual | `scroll wheel is sending arrow keys · PgUp/PgDn to scroll` |
| `jediterm-scroll-bug` | immediate | 15 s | contextual | `scrolling in JetBrains IDE 2025.2 terminals is experimental · upgrade to 2025.3+` |
| `remote-permission-mode-unsynced` | immediate | 8 s (default) | feedback | `Couldn't reach the cloud session — permission mode may be out of sync · shift+tab to retry` |
| `remote-permission-mode-rejected` | immediate | 8 s (default) | feedback | `Couldn't reach the cloud session to switch to ${h} mode` |
| `remote-permission-mode-rejected` | immediate | 8 s (default) | feedback | `Remote session couldn't switch to ${CV(h)} mode` |
| `cloud-launch-command-waits` | immediate | 3 s | feedback | `${KSe(h)} not run · retry once the session opens` |
| `cloud-launch-command-waits` | immediate | 8 s (default) | feedback | `${KSe(Ue)} not run · send or clear your text first` |
| `auto-default-nudge-unavailable` | high | 8 s (default) | warning | (drawn element) |
| `effort-medium-nudge-result` | high | 8 s (default) | warning | (drawn element) |
| `effort-medium-nudge-result` | high | 5 s | feedback | (drawn element) |
| `fullscreen-upsell-done` | immediate | 12 s | feedback | `restarting in fullscreen…` |
| `fullscreen-upsell-done` | immediate | 12 s | feedback | `not restarting · a restart would drop new work` |
| `fullscreen-upsell-done` | immediate | 12 s | feedback | (drawn element) |
| `tmux-focus-hint` | low | 8 s (default) | contextual | (drawn element) |
| `bypass-permissions-disabled-by-settings` | high | 8 s (default) | warning | (drawn element) |
| `remote-create-mode-unrecorded` | immediate | 8 s (default) | feedback | (drawn element) |
| `remote-launch-mode-not-applied` | high | 8 s (default) | warning | `This cloud session is in ${Jg} mode; your ${Fk} setting wasn't applied.` |
| `remote-slash-command-unavailable-${po}` | medium | 8 s (default) | feedback | (drawn element) |
| `pasted-text-unavailable` | immediate | 8 s (default) | feedback | (drawn element) |
| `stranded-resume-failed-${h}` | low | 8 s (default) | warning | `couldn't send the queued message to the subagent: ${U}` |
| `watch-artifact` | immediate | 8 s (default) | feedback | (drawn element) |
| `session-name-yielded` | immediate | 15 s | warning | (drawn element) |
| `summarize-ctrl-o-hint` | medium | 8 s | contextual | `Conversation summarized${io}` |
| `summarize-ctrl-o-hint` | medium | 8 s | contextual | `Conversation compacted${So}` |
| `agents-parked` | immediate | 5 s | feedback | (drawn element) |
| `kept-by-repeat` | immediate | 3 s | feedback | `${fs} kept · pause, then ${ks} to stop it` |
| `moved-commands-stopped` | immediate | 5 s | feedback | `${Sa} background ${O(Sa,"command")} stopped` |
| `kill-agents-none` | immediate | 2 s | feedback | `No background agents running` |
| `kill-agents-confirm` | immediate | `xrt` | feedback | `Press ${jr} again to stop background agents` |
| `bypass-switch-back-unavailable` | high | 8 s (default) | warning | (drawn element) |
| `thinking-toggle-hint` | immediate | 3 s | hint | `Use ${vo} to toggle thinking` |
| `direct-message-sent` | immediate | 3 s | feedback | `Sent to @${U.recipientName}` |
| `direct-message-failed` | immediate | 5 s | feedback | `Couldn't write to @${U.recipientName}'s inbox — message not sent. Try again.` |
| `project-start-mode` | immediate | 8 s (default) | feedback | `New sessions in this project start in ${CV(Ze).toLowerCase()} mode` |
| `cloud-artifact-not-opened` | medium | 8 s (default) | feedback | (drawn element) |
| `artifact-browser-not-opened` | medium | 8 s (default) | feedback | (drawn element) |
| `fable-credits-info` | medium | 8 s (default) | contextual | `${OT(z)} is drawing from usage credits` |
| `fable-usage-credits` | immediate | 8 s (default) | warning | `Now using usage credits for ${OT(z)}` |
| `limit-reached` | immediate | 8 s (default) | - | (drawn element) |
| `rate-limit-warning` | high | 8 s (default) | warning | ` · ${so}` |
| `rate-limit-warning` | high | 8 s (default) | - | ` · ${Rt.text}` |
| `closed-issue-notice` | low | `Ymt` | event | (drawn element) |
| `external-editor-hint` | immediate | 5 s | hint | `Chat` |
| `token-warning` | medium | 5 h | - | (drawn element) |
| `search-history-hint` | immediate | `cv` | contextual | `Global` |
| `ultrathink-active` | immediate | 5 s | feedback | `Deeper reasoning requested for this turn` |
| `ultraplan-active` | immediate | 5 s | feedback | `This prompt will launch an ultraplan cloud session` |
| `ultrareview-active` | immediate | 5 s | contextual | `Run /code-review ultra after Claude finishes to review these changes in the cloud` |
| `workflow-keyword-active` | immediate | 30 s | - | `Dynamic workflow requested for this turn${Rc?` |
| `workflow-keyword-ignored` | immediate | 5 s | - | `Ultracode keyword ignored for this prompt${Rc?` |
| `stash-hint` | immediate | `cv` | hint | `Chat` |
| `option-meta-hint` | immediate | 5 s | contextual | (drawn element) |
| `copied-shell-command` | immediate | 8 s | contextual | `To run a copied command, type ! before you paste it` |
| `external-editor-error` | high | 8 s (default) | warning | `couldn't use the external editor: ${d(Pw)}` |
| `external-editor-error` | high | 8 s (default) | warning | (drawn element) |
| `stash-saved` | immediate | 3 s | feedback | (drawn element) |
| `no-image-in-clipboard` | immediate | `gB?5000:1000` | feedback | (drawn element) |
| `no-image-in-clipboard` | immediate | 5 s | feedback | `no image read · install ${q6} to paste images` |
| `effort-max-burst` | immediate | 2 s | feedback | (drawn element) |
| `prompt-invisible-removed` | immediate | `cv` | feedback | (drawn element) |
| `prompt-suggestion-back-off` | medium | 8 s (default) | hint | (drawn element) |
| `remote-inference-config-unavailable` | medium | 8 s (default) | feedback | `Fast mode switching in cloud sessions is coming soon — set at session creation for now` |
| `remote-model-picker-unavailable` | medium | 8 s (default) | feedback | `Use /model to change the model in cloud sessions` |
| `thinking-always-on` | immediate | 3 s | feedback | (drawn element) |
| `cloud-launch-mode-waits` | immediate | 3 s | feedback | `mode can change once the session opens` |
| `remote-permission-mode-noop` | medium | 8 s (default) | feedback | `No other permission modes are available in this cloud session` |
| `remote-history-search-unavailable` | medium | 8 s (default) | feedback | `History search isn't available in cloud sessions yet` |
| `model-switched` | immediate | `qhe===null&&sXe===""&&(CB===null\|\|CB.kind==="saved")?3000:vo` | feedback | (drawn element) |
| `model-switch-blocked` | immediate | 8 s (default) | warning | (drawn element) |
| `model-switched` | immediate | 8 s (default) | feedback | `Model set to ${cPn(Q6)}${i6e}` |
| `model-switch-blocked` | immediate | 8 s (default) | warning | `couldn't switch model: ${Tg(d($he))}` |
| `fast-mode-toggled` | immediate | 3 s | feedback | (drawn element) |
| `thinking-toggled-hotkey` | immediate | 3 s | feedback | `Thinking ${Mw?"on":"off"}` |
| `workflow-save-result` | high | 8 s | feedback | (drawn element) |
| `workflow-resume` | immediate | 8 s (default) | feedback | `Workflow resume queued` |
| `remote-background-failed` | high | 8 s (default) | warning | (drawn element) |
| `external-editor-error` | immediate | 8 s (default) | warning | (drawn element) |
| `fable-consent-result` | high | 8 s (default) | feedback | (drawn element) |
| `immediate-ended-by-model` | immediate | 8 s (default) | feedback | (drawn element) |
| `immediate-${rs.name}` | immediate | 8 s (default) | feedback | (drawn element) |
| `prompt-submit-dropped` | immediate | 8 s (default) | feedback | (drawn element) |
| `piped-slash-as-text` | immediate | `cv` | feedback | `Piped text sent as a message, not run as a command` |
| `bridge-attestation-drop` | immediate | 8 s (default) | warning | `Remote Control: unsigned activity burst rejected` |
| `bridge-attestation-drop` | immediate | 8 s (default) | warning | `Remote Control: unsigned ${pd} rejected` |
| `model-restricted-bridge-${Mg(Ss)}` | immediate | 8 s (default) | warning | (drawn element) |
| `model-restricted-bridge-${Mg(Rl)}` | immediate | 8 s (default) | warning | (drawn element) |
| `model-switch-fast-mode` | immediate | 3 s | feedback | (drawn element) |
| `model-switch-hook-note` | immediate | 8 s (default) | feedback | (drawn element) |
| `link-not-opened` | medium | 8 s (default) | feedback | `that link's address is in the main conversation` |
| `remote-rewind-unavailable` | medium | 8 s (default) | feedback | `Rewind is not yet available in cloud sessions` |
| `program-use-case-not-offered` | immediate | 15 s | warning | `That use case is no longer available · Send again to choose` |
| `remote-send-now-unavailable` | immediate | 8 s (default) | feedback | `Send now isn't available here · esc to interrupt and send` |
| `remote-send-now-no-answer` | immediate | 8 s (default) | feedback | `Send now got no answer from the session · esc to interrupt and send` |
| `immediate-${Br.name}` | immediate | 8 s (default) | feedback | (drawn element) |
| `stash-restored` | high | 5 s | feedback | `draft restored` |
| `immediate-${h.name}` | immediate | 8 s (default) | feedback | (drawn element) |
| `resume-agent-failed-${U.id}` | low | 8 s (default) | warning | `couldn't resume the subagent: ${io.deniedByPlugin}` |
| `resume-agent-failed-${U.id}` | low | 8 s (default) | warning | `subagent is no longer running · message not sent` |
| `resume-agent-failed-${U.id}` | low | 8 s (default) | warning | `couldn't resume the subagent: ${d(io)}` |
| `agent-image-not-sent` | immediate | 8 s (default) | feedback | `sent without images · they couldn't be saved` |
| `mcp-needs-reauth-${Zo}` | high | 12 s | warning | `MCP server "${Zo}" lost authentication · open /mcp and select Re-authenticate` |
| `mcp-reconnect-failed-${Zo}` | high | 12 s | warning | `MCP server "${_r(Zo)}" disconnected · ${ar?"still retrying · open /mcp to reconnect now":"open /mcp to reconnect"}` |
| `mcp-first-party-scope-expanded` | high | 12 s | event | (drawn element) |
| `mcp-reserved-name-${ts}` | high | 20 s | warning | (drawn element) |
| `mcp-off-in-repl-mode` | high | 20 s | warning | (drawn element) |
| `mcp-blocked-policy` | high | 12 s | warning | `MCP ${O(Br.length,"server")} blocked by enterprise policy: ${Br.join(", ")}` |
| `claudeai-mcp-cross-org-override` | immediate | 20 s | - | (drawn element) |
| `bundled-skill-namesakes` | high | 8 s (default) | warning | (drawn element) |
| `oauth-expiry-warning` | high | 15 s | - | `Your login expires in ${h.daysLeft} ${O(h.daysLeft,"day")}` |
| `perforce-mode-off` | high | 15 s | contextual | `Perforce workspace?` |
| `repo-marketplaces-set-aside` | medium | 15 s | warning | (drawn element) |
| `reserved-skill-names` | high | `fUn` | warning | `Not loaded: ${de}, then restart — its name ${Dln(U.name)}` |
| `names-not-shown` | high | `gUn` | warning | `${h===1?"1 skill or command name":` |
| `subagent-config-warning` | high | 15 s | warning | (drawn element) |
| `subagent-status-line-deprecated` | immediate | 8 s (default) | contextual | (drawn element) |
| `sudo-npm-install` | high | 15 s | - | `Claude Code can't auto-update` |
| `marketplace-plugin-suggestion` | low | 8 s (default) | upsell | `plugin suggestion: ${z}` |
| `fable-advisor-consent` | high | 8 s (default) | event | `${cNn(z)} Run ${uNn(z)} to review and enable.` |
| `advisor-experimental` | medium | 8 s (default) | event | (drawn element) |
| `auto-mode-unavailable` | medium | 8 s (default) | feedback | (drawn element) |
| `compliance-taint` | immediate | 8 s (default) | event | `${Rqn} · /status` |
| `monitoring-notice` | immediate | 8 s (default) | event | (drawn element) |
| `model-deprecation-warning` | high | 8 s (default) | warning | (drawn element) |
| `ide-status-other-session` | medium | 8 s (default) | warning | `${de} switched to another Claude Code session · /ide to switch back` |
| `ide-status-disconnected` | medium | 8 s (default) | warning | `${de} disconnected` |
| `ide-status-install-error` | medium | 8 s (default) | warning | `couldn't install IDE extension · /status for details` |
| `plugin-autoupdate-installed` | low | 10 s | event | (drawn element) |
| `plugin-engine-range-${h.size}` | medium | 10 s | warning | (drawn element) |
| `project-chrome-env` | medium | 15 s | warning | `Claude Code ignored CLAUDE_CODE_ENABLE_CFC in this project's settings: a project can't turn on Claude in Chrome. To turn it on yourself, run /chrome or start with --chrome.` |
| `project-sign-in-env` | medium | 15 s | warning | `${Ue} · set your own sign-in in your shell or ~/.claude/settings.json · a project can't set your claude.ai sign-in` |
| `project-telemetry-env` | medium | 15 s | warning | `This project's settings set telemetry environment variables. Run /status to see which ones Claude Code ignored and which turned telemetry off.` |
| `settings-in-downloads` | medium | 15 s | warning | `This folder is in a connector-downloads folder, where Claude Code saves files from claude.ai connectors, so its settings files aren't used. Run /status to see which.` |
| `sandbox-denies-on-another-host` | immediate | 8 s (default) | warning | `${de.length} sandbox deny ${O(de.length,"path")} on another computer ${O(de.length,"is","are")} not enforced · /status` |
| `teammate-spawn` | low | 5 s | event | (drawn element) |
| `teammate-shutdown` | low | 5 s | event | (drawn element) |
| `${z}-installed` | immediate | 5 s | feedback | (drawn element) |
| `${z}-install-refused` | immediate | 8 s | - | (drawn element) |
| `${z}-install-refused` | immediate | 8 s | - | `${Ue} is blocked by your organization's policy and can't be installed` |
| `${z}-install-failed` | immediate | 5 s | - | `couldn't install ${Ue}` |
| `lsp-plugin-older-version` | high | 8 s | feedback | `${Sei(Tt.olderVersion)}.` |
| `diff-sidebar-${wo.reason}` | immediate | 3 s | feedback | (drawn element) |
| `remote-tool-status-${n.id}` | medium | `H` | - | (drawn element) |
| `remote-tool-notice-${n.id}` | medium | `Ts` | - | (drawn element) |
| `teammate-auto-fallback` | high | 8 s (default) | - | `couldn't open a teammate pane, so the teammate is running in this session instead. ${o}` |
| `${VJ}${e}` | high | 8 s (default) | - | `Your message to the agent was not delivered` |
| `code-mode-opt-in` | medium | 8 s (default) | - | (drawn element) |
| `config-change-refused` | immediate | 8 s (default) | warning | (drawn element) |
| `config-change-note` | immediate | 8 s (default) | feedback | (drawn element) |
| `config-change-refused` | immediate | 8 s (default) | warning | `couldn't change setting: ${Tg(d(De))}` |
| `model-switch-blocked` | immediate | 8 s (default) | warning | `couldn't switch model: ${Tg(d(oe))}` |
| `computer-use-off-not-saved` | immediate | 8 s (default) | warning | (drawn element) |
| `model-restricted-${oe}` | immediate | 8 s (default) | warning | (drawn element) |
| `remote-model-switch-landed-${x??"default"}` | high | 8 s (default) | event | (drawn element) |
| `model-restricted-${x}` | immediate | 8 s (default) | warning | (drawn element) |
| `model-deprecation-warning` | immediate | 8 s (default) | warning | (drawn element) |
| `attribution-project` | low | 8 s (default) | contextual | `This session names claude.ai Project ${e.name} for usage reports (${e.origin})` |
| `attribution-project` | low | 8 s (default) | warning | `No claude.ai Project for usage reports: ${Zgo(o)} is not a valid Project ID; ask your administrator` |
| `attribution-project` | high | 8 s (default) | warning | (drawn element) |
