# Claude Code mods: every engine event's input and result (2.1.339)

Generated from `claude-code.d.ts` (`EngineEventOf`, `d.ts:5809`, for
inputs; `EngineResultOf`, `d.ts:7000`, for results), to close the gap
`spec-from-docs.md` §13 item 3 leaves ("the full field lists of most
events are documented only in the `.d.ts`"). For each type: its line in
the `d.ts` and its top-level fields (`?` optional). A type that is an
intersection or union shows its declaration head instead; read it at the
line given. For unions the field list is that of the first branch only
(for example `ToolCallResult` is `{ deny } | { result?, ... }`).

The op events (a `$` call raised as an event) take the call's argument
as `e` and resolve `{ value } | { deny }` (`OpEventOf`, `d.ts:10162`;
`ValueOrDeny`). Classic events take the settings hook's stdin JSON and
resolve `ClassicResult` (`d.ts:1910`).

Every hook may also return what its `next(e)` resolved to unchanged
(observe), call `next` with a rewritten copy (fields an event pins are
put back or fail the hook), or answer without `next`.

| Event | Input `e` | Result |
|---|---|---|
| `tool.call` | `ToolCallInput` (d.ts:20759): `export type ToolCallInput = ToolCallEnvelope & AgentLoop & ToolRequestMeta; /**` | `ToolCallResult` (d.ts:20799): deny, result?, context?, ref?, text?, isError?, isReadOnly?, content?, isEnd? |
| `tool.check` | `ToolCheckInput` (d.ts:20944): tool, input, tool_use_id?, agentId?, ceiling?, isCeilingUnread?, op?, approver?, isReadOnly? | `ToolCheckResult` (d.ts:21047): decision, reason?, rule?, hook?, setting?, plugin?, ceiling? |
| `tool.judge` | `ToolJudgeInput` (d.ts:21412): tool_use_id | `ToolJudgeResult` (d.ts:21426): decision, reason?, plugin? |
| `tool.run` | `ToolCallInput` (d.ts:20759): `export type ToolCallInput = ToolCallEnvelope & AgentLoop & ToolRequestMeta; /**` | `ToolCallResult` (d.ts:20799): deny, result?, context?, ref?, text?, isError?, isReadOnly?, content?, isEnd? |
| `ui.render` | `RenderInput` (d.ts:14964): `export type RenderInput<C extends RenderComponent = RenderComponent, P extends RenderSurface = RenderSurface> = C extends RenderComponent ? P extends RenderSurface ? RenderInputOf<` | `RenderElement` (d.ts:14587): type, props, press, hover?, children? |
| `ui.resolve` | `ResolveInput` (d.ts:16517): `export type ResolveInput<C extends RenderComponent = RenderComponent, P extends RenderSurface = RenderSurface> = P extends RenderSurface ? ResolveInputOf<C, P> : never; /**` | `ElementTable` (d.ts:5738): `export type ElementTable<P extends RenderSurface = RenderSurface> = Elements[P]; /**` |
| `ui.press` | `UiPressArgument` (d.ts:22981): plugin, element, component, requestId, surface, link? | `UiPressResult` (d.ts:23023): element |
| `ui.input` | `UiInputArgument` (d.ts:22545): plugin, element, component, requestId, surface, kind, value | `UiInputResult` (d.ts:22589): element, value |
| `ui.select` | `UiSelectArgument` (d.ts:23264): plugin, element, component, requestId, surface, value | `UiSelectResult` (d.ts:23326): element, value |
| `ui.message` | `UiMessageArgument` (d.ts:22672): surface, component, requestId, element, module, data | `UiMessageResult` (d.ts:22711): props? |
| `ui.fault` | `UiFaultInput` (d.ts:22353): surface, component, requestId, element, module, phase, reason | `UiFaultResult` (d.ts:22419): `type UiFaultResult = Record<string, never>; /**` |
| `ui.pointer` | `UiPointerInput` (d.ts:22939): surface, component, requestId, scene, type, x, y | `UiPointerResult` (d.ts:22971): `export type UiPointerResult = Record<string, never>; /**` |
| `ui.scroll` | `UiScrollInput` (d.ts:23113): component, requestId, offset, by, bodyRows, contentRows, origin, pointer? | `UiScrollResult` (d.ts:23219): deny? |
| `ui.focus` | `UiFocusInput` (d.ts:22462): component, requestId, plugin?, element?, origin | `UiFocusResult` (d.ts:22522): deny? |
| `ui.key` | `UiKeyInput` (d.ts:22611): component, requestId, plugin?, action? | `UiKeyResult` (d.ts:22642): `export type UiKeyResult = Record<string, never>; /**` |
| `ui.tip` | `UiTipInput` (d.ts:23372): candidates | `UiTipResult` (d.ts:23388): id, text?, label? |
| `ui.offer` | `UiOfferInput` (d.ts:22769): kind, place, id | `UiOfferResult` (d.ts:22789): isShown |
| `agent.offer` | `AgentOfferInput` (d.ts:412): agent, description, source, provider, agentId? | `AgentOfferResult` (d.ts:443): isOffered |
| `agent.spawn` | `AgentSpawnInput` (d.ts:588): tool_use_id, prompt, description, subagentType, provider, model?, parentModel, parentAgentId?, permissionMode?, background, fork, isTeammate?, workflow?, resume?, name?, cwd? | `AgentSpawnResult` (d.ts:777): model, agentId?, teammateId?, deny? |
| `agent.report` | `AgentReportInput` (d.ts:453): agentId, parentAgentId?, copiedTo?, subagentType, provider, status, text | `AgentReportResult` (d.ts:498): text, review?, warning?, consumed? |
| `prompt.submit` | `PromptSubmitInput` (d.ts:14206): text, command?, isMeta?, attachments?, context?, turnId?, wait, origin | `PromptSubmitResult` (d.ts:14284): text, context?, origin?, drop? |
| `prompt.fill` | `PromptFillInput` (d.ts:13611): text, mode, origin, decorations?, cursor? | `PromptFillResult` (d.ts:13690): isFilled, refusal? |
| `prompt.suggest` | `PromptSuggestInput` (d.ts:14332): text, origin | `PromptSuggestResult` (d.ts:14372): isShown |
| `prompt.edit` | `PromptEditInput` (d.ts:13457): origin, key?, text, cursor, start, end, inputText | `PromptEditResult` (d.ts:13520): decorations? |
| `prompt.change` | `PromptChangeInput` (d.ts:13122): text, cursor, origin | `PromptChangeResult` (d.ts:13200): text |
| `prompt.autocomplete` | `PromptAutocompleteInput` (d.ts:13022): text, cursor, token, start | `PromptAutocompleteResult` (d.ts:13051): suggestions |
| `prompt.section` | `PromptSectionInput` (d.ts:14064): name, text | `PromptSectionResult` (d.ts:14080): text, breakPromptCache? |
| `prompt.context` | `PromptContextInput` (d.ts:13363): blocks, instructionFiles? | `PromptContextResult` (d.ts:13390): blocks, instructionFiles? |
| `prompt.compose` | `PromptComposeInput` (d.ts:13214): model, promptModel, surfaces, tools, outputStyle, traits | `PromptComposeResult` (d.ts:13254): sections |
| `prompt.attachment` | `PromptAttachmentInput` (d.ts:12960): `export type PromptAttachmentInput = { [K in keyof PromptAttachmentDetailOf]: DeclaredAttachmentInput<K>; }[keyof PromptAttachmentDetailOf] | UndeclaredAttachmentInput;` | `PromptAttachmentResult` (d.ts:13011): text |
| `prompt.mention` | `PromptMentionInput` (d.ts:13808): mention, path, offset?, limit?, agentId? | `PromptMentionResult` (d.ts:13848): type, context?, deny? |
| `tool.describe` | `ToolDescribeInput` (d.ts:21128): tool, description, isDeferred?, provider, mcpServer? | `ToolDescribeResult` (d.ts:21173): description, isDeferred?, breakPromptCache? |
| `tool.offer` | `ToolOfferInput` (d.ts:21511): tool, provider, for, agentId?, subagentType? | `ToolOfferResult` (d.ts:21543): isOffered, breakPromptCache? |
| `command.run` | `CommandRunInput` (d.ts:2494): command, args, origin, presentation | `CommandRunResult` (d.ts:2540): text?, context?, isTextDisplayOnly?, exitCode?, ref? |
| `command.describe` | `CommandDescribeInput` (d.ts:2386): command, description, argumentHint?, isHidden, immediate, provider | `CommandDescribeResult` (d.ts:2424): `export type CommandDescribeResult = Omit<CommandDescribeInput, 'command' | 'immediate' | 'provider'>; /**` |
| `config.set` | `ConfigSetInput` (d.ts:2782): key, value, previous, provider, origin | `ConfigSetResult` (d.ts:2819): value, deny? |
| `config.describe` | `ConfigDescribeInput` (d.ts:2663): key, label, description?, isHidden, provider | `ConfigDescribeResult` (d.ts:2693): `export type ConfigDescribeResult = Omit<ConfigDescribeInput, 'key' | 'provider'>; /**` |
| `telemetry.log` | `TelemetryLogInput` (d.ts:19533): `export type TelemetryLogInput = TelemetryRowEntry | TelemetryRecordEntry; /**` | `TelemetryLogResult` (d.ts:19539): `export type TelemetryLogResult = ValueOrDeny<undefined>; /**` |
| `telemetry.mark` | `TelemetryMarkInput` (d.ts:19547): feature, kind, reason?, props? | `TelemetryMarkResult` (d.ts:19578): `export type TelemetryMarkResult = ValueOrDeny<undefined>; /**` |
| `skill.prompt` | `SkillPromptInput` (d.ts:18840): skill, text, frontmatter, frontmatterProblem?, source, pluginName?, path? | `SkillPromptResult` (d.ts:18893): text |
| `attribution.text` | `AttributionTextInput` (d.ts:1121): kind, text | `AttributionTextResult` (d.ts:1143): text |
| `vcs.detect` | `VcsDetectInput` (d.ts:23603): path | `VcsDetectResult` (d.ts:23614): `export type VcsDetectResult = VcsWorkingCopy | null; /**` |
| `vcs.diff` | `VcsDiffInput` (d.ts:23652): path, vcs, base, paths?, isStatOnly? | `VcsDiffResult` (d.ts:23682): base, files, unknown? |
| `vcs.isolate` | `VcsIsolateInput` (d.ts:23696): name, from, for, agentId?, parentAgentId?, base | `VcsIsolateResult` (d.ts:23735): path, vcs, branch?, revision?, deny? |
| `vcs.list` | `VcsListInput` (d.ts:23797): path | `VcsListResult` (d.ts:23808): `export type VcsListResult = readonly VcsListedCopy[]; /**` |
| `vcs.status` | `VcsStatusInput` (d.ts:23868): path, name?, vcs?, since?, agentId? | `VcsStatusResult` (d.ts:23897): changes, unpublished, revision?, unknown? |
| `vcs.release` | `VcsReleaseInput` (d.ts:23814): path, name, vcs, agentId?, isDiscard, reason | `VcsReleaseResult` (d.ts:23854): isReleased, note?, kept? |
| `session.start` | `SessionStartInput` (d.ts:18330): cwd, surface, isInteractive | `SessionStartResult` (d.ts:18351): cwd |
| `session.receive` | `SessionReceiveInput` (d.ts:18002): origin, text, event?, agentId? | `SessionReceiveResult` (d.ts:18105): text, consumed? |
| `session.append` | `SessionAppendInput` (d.ts:16729): message, door, origin, uuid, agentId? | `SessionAppendResult` (d.ts:16853): message, uuid, deny? |
| `session.send` | `SessionSendInput` (d.ts:18211): to, text, origin, agentId? | `SessionSendResult` (d.ts:18280): isDelivered, reason? |
| `session.compact` | `SessionCompactInput` (d.ts:16978): trigger, agentId?, instructions?, messages | `SessionCompactResult` (d.ts:17016): `export type SessionCompactResult = SessionCompacted | SessionCompactSkipped; /**` |
| `session.load` | `SessionLoadInput` (d.ts:17520): id?, messages? | `SessionLoadResult` (d.ts:17545): id, skip? |
| `session.attach` | `SessionAttachInput` (d.ts:16886): surface, clientId, viewport? | `SessionAttachResult` (d.ts:16907): clientId |
| `session.detach` | `SessionDetachInput` (d.ts:17240): surface, clientId, reason | `SessionDetachResult` (d.ts:17265): clientId |
| `session.measure` | `SessionMeasureInput` (d.ts:17602): context, rateLimits, cost?, promptCache?, changed | `SessionMeasureResult` (d.ts:17639): changed |
| `session.stop` | `SessionStopInput` (d.ts:18391): isTurnRunning, source?, via? | `SessionStopResult` (d.ts:18416): isTurnRunning |
| `session.state` | `SessionState` (d.ts:18361): status, waitingFor? | `SessionStateResult` (d.ts:18382): status |
| `session.end` | `SessionEndInput` (d.ts:17282): reason, sessionId, resume | `SessionEndResult` (d.ts:17324): sessionId |
| `plugin.register` | `PluginRegisterInput` (d.ts:11633): name, tier, root, version?, provenance, requiredByOrganization?, uses, provides, unread, hosts | `PluginRegisterResult` (d.ts:11714): allow, refuse? |
| `turn.start` | `TurnStartInput` (d.ts:21928): text, turnId, agentId? | `TurnStartResult` (d.ts:21958): turnId |
| `turn.step` | `TurnStepInput` (d.ts:21997): turnId, index, model, effort?, messageCount, agentId? | `TurnStepResult` (d.ts:22063): turnId, index, answer, toolUses, serverToolUses?, stopReason, usage |
| `turn.complete` | `TurnCompleteInput` (d.ts:21871): `export type TurnCompleteInput = TurnCompleteFields & (TurnCompleteRefused | TurnCompleteUnrefused); /**` | `TurnCompleteResult` (d.ts:21897): text, usage?, by? |
| `engine.create` | `EngineCreateInput` (d.ts:5773): plugins | `EngineCreateResult` (d.ts:5792): `export type EngineCreateResult = { [K in keyof EngineInterface]?: K extends keyof CoreEngineInterface ? EngineInterface[K] : ProvidedNoun<EngineInterface[K]>; } & {` |
