# Claude Code composer keys: Up, Down, Enter and Esc, with and without queued messages

Date: 2026-12-03. Subject: Claude Code **2.1.335**, the build installed on
the research machine. This note feeds the requirement rows COMP-05, COMP-08, COMP-30, COMP-31,
COMP-28, COMP-29, COMP-36, COMP-37, KEY-08 and KEY-16 in
`docs/tui/research/requirements.md`.

## Sources and evidence tags

| Tag | Meaning |
|---|---|
| Code | A fragment of the minified JavaScript bundle inside the 2.1.335 executable, extracted with `strings -n 6`. Quotes are exact; identifiers are the minifier's and are renamed in brackets where it helps. Offsets are not given because they depend on the dump. |
| Observed | Seen in a live session earlier: `ux-research.md` §11.3 and §11.4, capture `captures/tui/21-queued-input.txt`. |
| Inferred | A conclusion drawn from the code, not observed. |

No interactive `claude` session was run for this note. Everything below is
read from the code of the installed version, so it describes what that
version does, but none of it was watched happening.

## 1. Summary

- **Up and Down belong to the caret first.** They move it between the
  visual rows of the draft, wrapped rows included. Only on the first row
  (Up) or the last row (Down) do they leave the draft.
- **Up on the first row** tries, in this order: restore a just-cleared
  draft (empty composer only); take queued messages back; walk to the
  older history entry.
- **Down on the last row**: the newer history entry, then the saved draft,
  and outside history the first footer item, whatever the draft holds.
- **Queued messages, default flow.** Up takes **all** editable queued
  messages back at once. They land above the current draft, one per line,
  and the caret keeps its place in the draft. The composer does not have
  to be empty. Enter on an empty composer does nothing.
- **Queued messages, selection flow.** Up selects the newest queued
  message, Up again an older one, Up on the oldest goes on to history;
  Enter takes the selected message back; Esc or an edit leaves the
  selection. This flow exists in 2.1.335 but is **off by default**: it is
  behind the environment variable `CLAUDE_CODE_KB_COHESION_FIXES`.
- **Enter sends the queue now** on an empty composer only behind the
  feature flag `tengu_jiggly_mochi`, whose built-in default is off.
- The earlier observation (UX §11.4: Up pulls every queued message back as
  one draft) is the default flow and still holds.

## 2. Gates

| Behaviour | Gate | Default | Evidence (Code) |
|---|---|---|---|
| Queued-message selection | environment variable `CLAUDE_CODE_KB_COHESION_FIXES` | off | `function KK(){if(s.CLAUDE_CODE_KB_COHESION_FIXES)return!0;return!1}` |
| Enter on an empty composer sends the queue now | feature flag `tengu_jiggly_mochi` | off in the binary | `function p2o(){return S("tengu_jiggly_mochi",!1)}` |
| The `Press up to …` hint | shown while the counter `queuedCommandUpHintCount` is below 3 | shown | `var GBo=3` and `if((Se().queuedCommandUpHintCount||0)<GBo)return At?…` |

A feature flag's value comes from the server at run time. The research
machine's `~/.claude.json` holds no cached value for `tengu_jiggly_mochi`,
so the built-in default is the only value known.

## 3. Decision table

Keys: Up is `up` and `ctrl+p` (`history:previous`); Down is `down` and
`ctrl+n` (`history:next`). "First row" and "last row" are visual rows.
Rows are tried top to bottom; the first that matches wins.

### 3.1 Up

| # | State | Claude Code behaviour | Evidence (Code) |
|---|---|---|---|
| U1 | A suggestion menu is open | The menu selection moves; the draft and the queue are untouched. | `if($w.length>1){return}` in the Up handler (`$w` is the suggestion list); the text input gets `disableCursorMovementForUpDownKeys:Ife` with `Ife=$w.length>0\|\|Ao` |
| U2 | Caret below the first visual row (multi-line or wrapped draft; caret on a middle or the last line) | The caret moves up one visual row. Nothing else. | Text input: `if(M&&(S?S.rowOf(I.offset)<=S.rowOf(q.length):…))return At(),M(),I;let K=Ln("up");if(!K.equals(I))return K` (`M` is `onHistoryUp`). Prompt: `let nI=z.value.indexOf("\n");if(nI!==-1&&z.cursorOffset>nI){return}` |
| U3 | First row, empty draft, a cleared draft is held | The cleared draft comes back, caret at its end. Queue and history are not touched. | `if(z.restoreCleared()){Tr(LR(z.value));return}`; `restoreCleared=()=>{let h=this.#D;if(h===null\|\|this.#p.value!=="")return!1;…` |
| U4 | First row, messages queued, default flow (any draft: empty, single-line, multi-line with the caret on the first row, a history entry) | **All** editable queued messages leave the queue and are placed above the draft, joined by newlines, with one newline before the old draft. The caret stays where it was in the old draft (at the end when the draft was empty). | `else if(Vr.length>0\|\|fs.getSnapshot().editable.length>0){if(vv("all")\|\|!Vw()){return}}`; join: `lh.map((Lh)=>Lh.text).filter(Boolean).join("\n")`; merge: ``return{text:`${e}\n${n}`,cursorOffset:e.length+1+r}`` and `if(!n)return{text:e,cursorOffset:e.length+r}` |
| U5 | First row, messages queued, selection flow, nothing selected | The **newest** queued message is selected. The draft is unchanged. | `if(KK()){let Yb=Vo.getState().queueEditIndex;let rI=t_n(…).length;if(Yb===null&&rI>0){cs(rI-1);return}` |
| U6 | Selection flow, a message other than the oldest is selected | The next **older** message is selected. | `if(Yb!==null){if(Yb>0)cs(Yb-1);…` |
| U7 | Selection flow, the oldest message is selected | The selection ends and Up continues to history (row U8). | `…else cs(null),$R();return}` |
| U8 | First row, nothing queued (or U7) | History: the next older prompt is shown with the caret at its **end**. On the first step the draft is saved if it is not blank. At the oldest entry nothing happens. Edits to a recalled entry are kept while browsing. | `if(Zo>=zt.current.length)return;if(Zo===0){if(In&&Uo.trim()!=="")At.current={display:Uo,…}}…if(io.current=Ln,We(Ln),Ao(Zo,"end"))yo.current=Ln` |

### 3.2 Down

| # | State | Claude Code behaviour | Evidence (Code) |
|---|---|---|---|
| D1 | A suggestion menu is open | The menu selection moves. | as U1 (`if($w.length>1){return}` opens the Down handler too) |
| D2 | Caret above the last visual row | The caret moves down one visual row. | Text input: `if(N&&(S?S.rowOf(I.offset)>=S.lastRow():…))return At(),N(),I;let K=Ln("down");if(!K.equals(I))return K`. Prompt: `let PX=z.value.lastIndexOf("\n");if(PX!==-1&&z.cursorOffset<=PX){return}` |
| D3 | Selection flow, a queued message is selected | The next **newer** message is selected; from the newest the selection ends. History and the footer are not reached. | `if(KK()){let BF=Vo.getState().queueEditIndex;if(BF!==null){…if(BF<AX-1)cs(BF+1);else cs(null);return}}` |
| D4 | Last row, a history entry is shown | The next newer entry is shown with the caret at its **start**. From the newest entry the saved draft comes back (or an empty composer), caret at the start. | `if(Qn>1){if(io.current=Qn-1,We(Qn-1),Ao(Qn-2,"start"))yo.current=Qn-1}else if(Qn===1)io.current=0,We(0),$o(),yo.current=0`; `$o`: `if(Zo)Co(Zo.display,Zo.mode,Zo.pastedContents??{},"start");else Co("",go.current??"prompt",{},"start")` |
| D5 | Last row, not in history, a footer item exists (background tasks, agents) | The first footer item gets the focus. The draft may hold text. | `if(bv())Lo()` where `bv` (`onHistoryDown`) returns `Uo<=0&&!Zo` (true when no history entry was shown) and `Lo` is `onHistoryDownPastEnd`: `RR=()=>{let Fw=Pa[0];if(Fw===void 0){return}if(yc(Fw),…` |
| D6 | Last row, not in history, no footer item | Nothing. Queued messages do not change Down in the default flow. | as D5 (`if(Fw===void 0){return}`) |

### 3.3 Enter, Esc, edits and send-now

| # | State and key | Claude Code behaviour | Evidence (Code) |
|---|---|---|---|
| E1 | Selection flow, a queued message is selected, Enter | That one message leaves the queue and is placed above the draft (as U4 for one message). Nothing is submitted. | submit starts with `if(KK()&&hm.queueEditIndex!==null&&iw()){return}`; `iw`: `let dy=t_n(Il,Ga.getSnapshot().editable)[Mg];…Ga.take(dy,we,…)`; `popEditableAt` ends in the same merge as U4 |
| E2 | Empty composer, messages queued, a turn running, Enter | **Nothing** by default. With `tengu_jiggly_mochi`: the queued messages are sent now. | empty submit: `if(th.trim()===""&&!Cp){if(we.renewDialogHold(),!(rP&&WR&&!xh&&at()))c("prompt_submit_empty");return}`; `case"empty_enter":return p2o()&&N1e(h,kt,"input_send_queued_now",void 0)` |
| E3 | Text in the composer, a turn running, Enter | The draft is queued (unchanged; COMP-28). | Observed (UX §11.4) |
| X1 | Selection flow, a queued message is selected, Esc | The selection ends. The key is consumed: it does not interrupt the turn or clear the draft. | `function yU({store:h,clearQueueSelection:F,…}){if(h.getState().queueEditIndex!==null)return F(),!0;…`; the interrupt path treats Esc as taken: `is.isEscapeTaken\|\|Kt.getState().queueEditIndex!==null` |
| X2 | Selection flow, a queued message is selected, the draft changes or Backspace / Delete / Ctrl+K / Ctrl+U / Ctrl+W is pressed | The selection ends; the key acts as usual. | `if(_Ae(tp)&&Vo.getState().queueEditIndex!==null)cs(null)` with `_Ae(h){return zmt(h)\|\|h.ctrl&&/^[kuw]$/.test(h.shortcutKey)}`; and on a draft change `if(Vo.getState().queueEditIndex!==null)cs(null)` |
| X3 | Selection flow, the queue changes | The selection follows its message; it ends when the message has left the queue. | `let b=u.findIndex((v)=>v.key===h.key);return b===-1?null:b` |
| S1 | Send now (`ctrl+x ctrl+s`, `ctrl+enter`) | With text and no selection: the draft is sent now. With an empty composer **or a selection**: the queued messages are sent now. "Sent now" does not cancel the turn: running shells and subagents move to the background so the queued messages reach the model at once inside the turn; only when nothing can move is the turn interrupted (§9.7). | `if(!yI\|\|ps.getState().queueEditIndex!==null){if(bI\|\|r0)Iv(TP,hy);return}` (`Iv` is `sendQueuedNow`); `yQt`: `case"key":{…we=()=>h.lowLatency.sendQueuedNow(le);return le===void 0?uGt({...hQt(h,z),deliverWithoutCancel:we}):…}` |

### 3.4 Vim mode

| # | State and key | Claude Code behaviour | Evidence (Code) |
|---|---|---|---|
| V1 | NORMAL, no count or operator pending, `k`, caret on the first **logical** line | As Up on the first row (U3 to U8). | `if(a.key==="k"){let j=m.text.indexOf("\n");if(j===-1\|\|m.offset<=j){g?.(),a.preventDefault();return}}` (`g` is `onHistoryUp`) |
| V2 | NORMAL, no count or operator pending, `j`, caret on the last logical line | As Down on the last row (D3 to D6). | `if(a.key==="j"){let j=m.text.lastIndexOf("\n");if(j===-1\|\|m.offset>j){x?.(),a.preventDefault();return}}` |
| V3 | NORMAL, `k` or `j` elsewhere, or with a count | The vim motion. | the fragments above fall through to the motion parser |
| V4 | NORMAL, arrow Up or Down | As outside vim mode (visual rows). | `if(l.command.type==="idle"&&!a.shift&&(a.name==="up"\|\|a.name==="down"\|\|…)){d.handleKeyDown(a);return}` |
| V5 | INSERT | As outside vim mode. | the INSERT branch passes the key to the base input |

### 3.5 The cases asked for

| Composer state | Up, nothing queued | Up, messages queued (default) | Down |
|---|---|---|---|
| Empty | U8 history | U4 take all back | D5 footer, else D6 nothing |
| Empty, a cleared draft held | U3 restore it | U3 restore it; the next Up is U4 | D5 / D6 |
| Single-line draft | U8 history (draft saved) | U4: queued messages above the draft | D5 / D6 |
| Multi-line, caret on the first row | U8 history | U4 | D2 caret down |
| Multi-line, caret on a middle row | U2 caret up | U2 caret up | D2 caret down |
| Multi-line, caret on the last row | U2 caret up | U2 caret up | D5 / D6 |
| A history entry shown | U2 inside the entry, then U8 older | U4 (unreachable in one client: submitting ends browsing) | D2 inside the entry, then D4 newer or the draft |
| Background tasks present | no effect on Up | no effect on Up | D5 focuses the first footer item |

## 4. Placeholder hints

The hint is the composer placeholder, so it shows only while the composer
is empty. Code (`[editable]` is the list of queued messages this client may
take back):

```
if(_e.length>0){
  if(et!=="none")return et==="oldest"
    ?"Press Enter to edit the selected message, or up again for history"
    :"Press Enter to edit the selected message, or up again for an older one";
  let At=KK();
  if(p2o())return At
    ?"Press up to select a queued message to edit, or Enter to send them now"
    :"Press up to edit queued messages, Enter to send them now";
  if((Se().queuedCommandUpHintCount||0)<GBo)return At
    ?"Press up to select a queued message, then Enter to edit it"
    :"Press up to edit queued messages"}
```

| State | Default flow | Selection flow |
|---|---|---|
| Messages queued, nothing selected | `Press up to edit queued messages` | `Press up to select a queued message, then Enter to edit it` |
| The same, with Enter-sends-now (`tengu_jiggly_mochi`) | `Press up to edit queued messages, Enter to send them now` | `Press up to select a queued message to edit, or Enter to send them now` |
| A message other than the oldest is selected | n/a | `Press Enter to edit the selected message, or up again for an older one` |
| The oldest message is selected | n/a | `Press Enter to edit the selected message, or up again for history` |

The strings table of the executable shows one of them with a trailing
colon (`…Enter to send them now:`). The code above has no colon; the extra
character belongs to the table's encoding.

## 5. The queue view with a selection

The selected queued message carries the prompt pointer and both are drawn
in the `suggestion` colour. The other queued messages lose their pointer
while a selection exists. Without a selection every queued message has a
grey pointer.

Code: `w=p?.selectionHighlight==="on"`; `p?.selectionHighlight==="off"?e(n,{children:"  "}):r(n,{"aria-label":w?"selected:":"you:",color:w?"suggestion":"inactive",children:[Be.pointer," "]})`;
text colour `w?"suggestion":x?"inactive":"text"`.

## 6. Not settled from the binary

- **`tengu_jiggly_mochi` at run time.** The server may turn it on for an
  account. Only the built-in default (off) is known.
- **When the `Press up to …` hint stops.** The limit is 3, but the code
  that raises `queuedCommandUpHintCount` was not found in the dump.
- **How long a cleared draft is held** (row U3). The code that drops it
  was not traced. Its text goes to the prompt history when dropped
  (`Bsd({display:F,…},h.clearedAt)`).
- **Nothing here was observed live** in 2.1.335. The default flow matches
  the earlier capture (`captures/tui/21-queued-input.txt`); the selection
  flow and rows D4 (caret at the start) and D5 (footer with text in the
  composer) rest on the code alone.
- `Taking your message back…` and `still taking your message back · wait
  for the session` belong to remote (cloud) sessions and were not studied.

## 7. Mapping to sxh

| Rows | sxh requirement | sxh behaviour |
|---|---|---|
| U1, U2, U8, D1, D2, D4 | COMP-05 | The same. `History N/M` stays in the top rule. |
| U3 | COMP-08 | The newest cleared draft comes back first on an empty composer, also while messages are queued. sxh keeps the ten most recent cleared drafts at the top of the history list (Claude Code holds one). |
| U4, E3 | COMP-28, COMP-29 | The same. Taking back is `turn.queue.remove` per daemon-queued turn; a turn that already started stays sent, leaves the draft again and a toast says so. The queue is the session's: prompts queued by another client are listed and taken back like the client's own, and the daemon decides a race. |
| U5 to U7, D3, E1, X1 to X3, S1, §4, §5 | COMP-36 | Opt-in with `SXH_KB_COHESION_FIXES=1`, as in Claude Code. |
| E2 | COMP-37 | Opt-in with `SXH_QUEUE_ENTER_SENDS=1` (Claude Code: a server flag). It uses `turn.steer`, so it needs the `turn_steer` capability and a running turn. |
| D5, D6 | KEY-08 | The same: Down on the last row outside history focuses the footer pill, with or without text. |
| V1 to V5 | KEY-16 | The same. |

Differences kept in sxh:

- The `Press up to …` hint is always shown while messages are queued;
  sxh has no counter that retires it.
- A draft in `!` shell mode is never merged with queued prompts: Up walks
  history instead.
- `ctrl+n` on the last row does not reach the footer; Down and vim `j` do.
- The draft is saved on the first Up even when it is blank.
- The `ctrl+r search history` hint that Claude Code shows after the
  second Up in a row is not shown.

## 8. Inputs that are not the user's

Claude Code keeps system-originated inputs (a background agent's
completion notice, poll events) in the same command queue as the user's
queued messages, but they are not *editable* queued messages.

| Fact | Evidence |
|---|---|
| Editable means: a mode other than `task-notification` and `poll-event`, not meta, and an origin that is absent, `human` or `auto-continuation`. | Code: `gOr=new Set(["task-notification","poll-event"]);function hOr(e){return!gOr.has(e)}`; `function Cft(e){return hOr(e.mode)&&!e.isMeta&&GC(e.origin)&&!Jkt(e)}`; `function GC(e){return e===void 0\|\|e.kind==="human"\|\|e.kind==="auto-continuation"}` |
| The `Press up …` hints need at least one editable message. | Code: `if(_e.length>0){…}` where `_e` is `editable` (§4) |
| Up, the selection and Enter work on the editable list only. | Code: `editable:b.filter(I0)` and `let j=a.getCommandQueue().filter(I0)` in `take`; `popAllEditable` filters with `iQt` |
| A subagent notice shows as a transcript row only (`● Agent "<description>" finished · 16s` with `⎿ <result line>`, or `… is waiting on its own background work · 1m 16s`). It never shows as a queued user message and cannot be selected, edited, removed or sent now; the model gets it at the next turn boundary. | Observed by the integration owner in a live 2.1.335 session on 2026-12-03 (reported to this study, not captured by it) |

The queue preview code can list `task-notification` entries through the
message renderer (`function dua(e,n){let r=e.origin?.kind;if(r==="task-notification"&&…)return!0;…}`,
collapsed beyond a limit by `M7t`), so they are never drawn as the user's
text. The live observation above showed none in the preview.

sxh: `Turn.source` (turn metadata `source`, also in the `turn.queued` and
`turn.started` payloads; `docs/protocol/processes.md` "Delivery to the
agent") tells the sources apart. The TUI treats only `user` turns as
queued messages (COMP-28): the others are not in the preview, the hint,
the count, Up, the selection, `/unqueue` or send-now, and a delivered one
renders as its notice row, never as a `❯` prompt, and stays out of the
prompt history.

## 9. Mid-turn delivery

Added 2026-12-03 after an owner report: in a real session a prompt sat as
`❯ spawn 7 reviewers later ⎿ Queued · ctrl+x ctrl+s to send now` while the
model ran tool after tool. In sxh a queued prompt waited for the end of
the turn. Claude Code 2.1.335 does not wait: it hands queued prompts to
the model **inside the running turn**, after each tool batch. Everything
below is read from the code of the installed binary (tag Code); none of
it was watched happening.

### 9.1 When the queue is drained

| Fact | Evidence (Code) |
|---|---|
| After a tool batch has run and its results are collected, and before the next model call, the query loop reads the queue. Telemetry brackets the step: `tengu_query_before_attachments` before, `tengu_query_after_attachments` after. | `l("tengu_query_before_attachments",{messagesForQueryCount:V.length,assistantMessagesCount:xe.length,toolResultsCount:St.length,…})` … `l("tengu_query_after_attachments",{totalToolResultsCount:St.length,…})` |
| It takes the commands of priority `now` and `next` (typed prompts are `next`); `later` ones (most task notifications) wait. | `ci=(O=[])=>o6(M.messageQueue.getCommandsByMaxPriority("next").concat(…),{isMainThread:de,currentAgentId:M.agentId,isWords:GS})` |
| This happens at **every** tool boundary of the turn, not only the first. A response without tool calls ends the turn before this step; the queue then runs as the next turn. | the step sits in the tool-result branch of the loop, before `Wk("query_recursive_call")` |
| The main thread takes the commands addressed to it; a subagent loop takes only task notifications addressed to its own agent id, never the user's prompts. | `function o6(e,{isMainThread:n,currentAgentId:r,isWords:g}){let h=e.filter((y)=>{if(y.waitsOutStop===!0\|\|y.startsStopped===!0\|\|mae(y)&&g?.(y)!==!0)return!1;if(n&&_u(y))return!0;if(n&&!Bro())return!1;return(y.mode==="task-notification"\|\|…)&&y.agentId===r});…}` with `function _u(e){return e.agentId===lt()}` |
| Taken commands are consumed (reason `absorbed_mid_turn`), logged as delivered `mid_turn`, and their lifecycle moves to `started`. | `M.messageQueue.consume(Dt,{reason:"absorbed_mid_turn"}),SLt(Dt,"mid_turn",{calls:ao,replies:xe})` … `yield{type:"command_lifecycle",uuid:ut.uuid,state:"started"}` |
| A command that could not become an attachment stays queued; a partial emission is logged as an error. | `[query] queued_command attachments degraded to 0 for ${Dt.length} consumed command(s) — leaving them queued instead of dropping them`; `[query] partial queued_command emission: ${O}/${Dt.length} — removing commands that were not all delivered` |

### 9.2 Which inputs wait for the end of the turn

| Input | Mid-turn? | Evidence (Code) |
|---|---|---|
| A typed prompt (`mode: "prompt"`) | yes | `var y4i=new Set(["prompt","task-notification"]);…function qFt(e){return y4i.has(e.mode)}`; the loop keeps `st=$r.filter(qFt)` |
| A slash command (`/name …`), custom commands and skills included | no: it runs through the command processor after the turn | `function mae(e){return Zh(e.value)&&!e.skipSlashCommands}`, excluded by `o6`. The exception `isWords` lets a `/word` that names no command through, for some models only: `IPo` … `"slashWordsTakenBy: the command look-up threw, so this slash line waits for the turn's end"` |
| `!` bash mode | no | mode `bash` is not in `y4i` |
| Task notifications (a background agent or shell finished) | only those queued with priority `next`; most are `later` and arrive at the turn boundary (§8) | `getCommandsByMaxPriority("next")` |
| Anything, once Esc interrupted the turn | no: while the abort signal is set only poll events are taken; prompts stay queued and run after | `Be.abortController.signal.aborted?ci().filter(ow):pm()`; `[query] abort/suspension during mid-turn absorption — leaving ${Dt.length} command(s) queued` |

### 9.3 What the model receives

Each taken prompt becomes a `queued_command` attachment
(`getQueuedCommandAttachments`) pushed after the batch's tool results
(`St.push(Ut)`), so it travels in the same user message as the results
("often alongside the next tool result"). For a person's prompt (origin
absent or `human`) the text is:

```
function Bur(e){return`${Vxt}${e}${Ynt}`}
Vxt=`The user sent a new message while you were working:\n`
Ynt=`\nThis is how Claude Code surfaces messages the user sends mid-turn — within the running turn, often alongside the next tool result, rather than as a separate conversation turn. Address the message above as you continue this turn.`
```

It is wrapped in a system reminder: the normaliser's
`case"queued_command"` passes the message through `Hf`, which maps each
text through `function Ei(e){return`${kS}\n${e}\n${qR}`}` with
`kS="<system-reminder>",qR="</system-reminder>"`. The role is `user` and
the message is not meta (`de={}` for a human origin). Images pasted with
the prompt follow as image blocks. The telemetry classifier recognises
the prefix as `queued_user` (`if(e.startsWith(Vxt,r))return"queued_user"`).

### 9.4 What the transcript shows

The attachment is yielded into the message list where it was taken
(`yield Ut`), after the tool results of the batch, and the command leaves
the queue (`consume`). The `Queued` row under the spinner goes away and
the prompt appears as the user's message between the tool rows while the
turn goes on. (Inferred: the rendering component was not traced.)

### 9.5 Interactions

| Case | Behaviour | Evidence |
|---|---|---|
| Esc | The turn is cancelled; it absorbs nothing more (§9.2) and the queued prompts run after it. | as §9.2 |
| Send now (`ctrl+x ctrl+s`) | Delivers without cancelling (`deliverWithoutCancel`, on by default): running shells and subagents move to the background, the queued prompts are delivered at the boundary that follows at once; the turn is interrupted only when nothing can move or the model is answering. See §9.7. Mid-turn delivery is what happens without the key. | `function uGt(h){let F=Jxn();if(F&&cGt(h)&&h.deliverWithoutCancel())return c("input_send_now_key"),!0;switch(pGt(h)){…}}`; `function Jxn(){return S("tengu_velvet_panda",!0)}` |
| Up (take back) | Only prompts still queued can be taken back; an absorbed one is part of the turn. | `consume` removes them from `getCommandQueue()` |
| Plan mode | No mode check in the drain: a queued prompt is delivered mid-turn in plan mode too. | Inferred: none of the filters reads the permission mode |
| UserPromptSubmit hooks | A queued prompt carries the result of its submit hooks (`promptSubmitted`); their output is added after the attachment. | `md(Ot?.promptSubmitted,Be,…)`; partly inferred |

### 9.6 sxh

Row COMP-31. The daemon is authoritative (`docs/protocol/turns.md`
"Mid-turn delivery"):

- At every tool-round boundary after the first model call, the running
  agent turn takes every QUEUED turn of its session whose source is
  `user`, whose kind is the plain agent turn, and that was not submitted
  with `delivery: "turn_end"`. Each becomes a `user_message` item of the
  running turn `{text, delivered: "mid_turn", queued_turn_id}`; the
  queued turn ends `CANCELLED` with error `delivered_mid_turn`; durable
  `message.created`, `turn.cancelled` and `turn.queued_delivered` are
  committed in one transaction on the session actor, so every client
  drops the `Queued` row and shows the prompt where it was taken.
- The model sees the wrapper above inside `<system-reminder>`, with
  "Claude Code" replaced by "sxh" (`agent.MidTurnText`); history rebuilt
  later wraps it the same way.
- UserPromptSubmit hooks run for each prompt before it is delivered
  (block: the queued turn ends `CANCELLED`, `blocked: …`; context: a
  context item after the prompt).
- The TUI submits the prompts its slash commands produce with
  `delivery: "turn_end"`; `!` input never enters the turn queue. Inputs
  the daemon queued itself (monitors, messages, schedules, subagent
  notices) keep waiting for the turn's end, like Claude Code's `later`
  notifications.
- Nothing is delivered while the turn is being cancelled or the daemon
  shuts down: those prompts stay queued.

Differences kept:

- Send now is `turn.send_now` (§9.7); `turn.steer` stays for clients
  that steer a turn with new text (steered input is not wrapped).
- Claude Code also folds queued prompts into the first request of a new
  turn and sends several queued prompts as one batch; sxh starts queued
  turns one by one and delivers mid-turn only after the first model call.
- The per-turn effort of a queued prompt (`turn.submit {effort}`) does not
  apply when it is delivered mid-turn.

### 9.7 Send now

Ctrl+X Ctrl+S (and Ctrl+Enter) while a turn runs and messages are queued.
The key handler is `yQt`; for the main agent it calls `uGt` with
`deliverWithoutCancel` set to `lowLatency.sendQueuedNow()`.

| Step | Behaviour | Evidence (Code) |
|---|---|---|
| Gate | `Jxn()` (`tengu_velvet_panda`) is **on** by default: the key delivers without cancelling. Off, it would cancel the turn (`pGt`). | `function Jxn(){return S("tengu_velvet_panda",!0)}` |
| Nothing to send | Not a prompt-mode composer, no active turn or an empty queue: the key does nothing. | `function cGt(h){return(h.mode??"prompt")==="prompt"&&h.turn.guard.isActive&&aQt(h.queue)}`; `case"nothing_to_send":return!1` |
| Raise | The queued prompts of the agent are marked (`#M`, outcome `undecided`) and a check runs at once, then every 200 ms (1000 ms for agent messages) until they are delivered or the turn ends. | `class _Yt{…sendQueuedNow=()=>(this.#t=null,this.#_(I0))…}`; `#T(0)`; `#g(){if(this.#e.size>0)this.#T(this.#r?te:ne)}` with `ne=200,te=1000` |
| Decision | `ie(e)` on each check: a dialog is up: wait; movable holders run: **background**; compacting: wait; moved calls not back yet: wait (at most 8 checks); an unmovable call runs: wait two checks (longer for some tools during the first 5 s), then **interrupt** (or cancel when backgrounding is disabled); the model is answering (`isMainRequestInFlight`): **interrupt**; otherwise wait (`not_sampling`). | `function ie(e){…if(e.isHeldByDialog)return{action:"wait",reason:"held_by_dialog"};…if(e.holderCount>e.unmovableHolderCount)return{action:"background"};if(e.isCompacting)…;if(e.isAwaitingMovedResult)…;if(e.holderCount>0\|\|e.isExecuting){if(!e.isUnmovableGraceOver)return{action:"wait",reason:"unmovable_grace"};return e.isBackgroundingDisabled?{action:"cancel"}:{action:"interrupt"}}if(!e.isMainRequestInFlight)return{action:"wait",reason:"not_sampling"};return{action:"interrupt"}}`; `q=2`, `oe=8`, `se=5000` |
| Background | `moveHolders` / `J(...)` moves the running shells (`$Gr`) and the running subagents and forked skills (`GNe`) to the background without stopping them; the tool calls return, the round ends and the queued prompts are delivered at its boundary (§9.1). Outcome `delivered_early`. | `case"background":{let S=l.outcome;l.outcome="delivered_early";let v=J(A,G,d,…)…}`; `function J(e,n,r,s){return[...$Gr(e,r,s).map(H),...n.filter((d)=>GNe(d.id,r)).map((d)=>d.toolUseId)]}` |
| Interrupt | `#w` raises the head prompt to priority `now` (`promoteToNow`); the session aborts the running request with reason `interrupt` when a `now` command is queued (`_abortOnNowPriorityCommand` → `fgr`), and the prompt runs at once. | `#w(e,n,r){…if(!this.#n.messageQueue.promoteToNow(n))e.raisedFrom=null;…}`; `_abortOnNowPriorityCommand(){…if(F&&h.some((z)=>z.priority==="now")){…fgr(F,h)}}`; `function fgr(e,n){if(S("tengu_cuddly_reef",!1)&&n.every(uu))WVd(e);else e.abort(Ac("interrupt"))}` |
| Fallback | When `deliverWithoutCancel` cannot start (nothing raised), `pGt` interrupts the turn (`interruptForSubmit`, `tengu_cancel` source `queued_send_now`) and the queue runs next: outcome `fell_back_to_cancel`. | `case"cancelled":if(F)a("input_send_now_key","fell_back_to_cancel")…`; `interruptForSubmit=()=>{…h.abort(MO("user-cancel",kae)),!0}` |
| Empty Enter | Behind `tengu_jiggly_mochi` (off): `dGt` takes the cancel path `pGt` directly. | `function dGt(h){if(!p2o())return!1;switch(pGt(h)){case"cancelled":return c("input_send_queued_now"),!0;…}}` |
| Notice | None for the key: the outcomes are telemetry (`input_low_latency_submit`, `input_send_now_key`). The wording Claude Code shows when a send moves work is in its agent-message path: "Moved N running tool call(s) to the background without stopping it/them, so that round no longer waits for it/them." A remote session without the capability says "Send now isn't available here · esc to interrupt and send". | `` ` Moved ${y} running ${P(y,"tool call")} to the background without stopping ${P(y,"it","them")}, so that round no longer waits for ${P(y,"it","them")}.` ``; `text:"Send now isn't available here \xB7 esc to interrupt and send"` |

sxh (row COMP-30; `docs/protocol/turns.md` "Send now"): the TUI queues the
draft (if any), then calls `turn.send_now`. The daemon raises the session's
queued user prompts and re-checks every 200 ms with the same decision:
an approval or question pending waits; a running `execute_shell` call is
promoted to a managed background process (BG-06) and a foreground `task`
child is moved to the background (`agent.background`), both without
stopping; a moved call that has not returned waits up to 8 checks; any
other running call waits two checks (a shell or task call that has not
registered yet up to 5 s) and then interrupts; a model call in flight
interrupts. Interrupting is `turn.cancel`; the queue then runs as the next
turn. Progress is the ephemeral `turn.send_now` event; on `moved` the TUI
shows Claude Code's sentence above as a notice. Empty Enter
(`SXH_QUEUE_ENTER_SENDS=1`) calls `turn.send_now {interrupt: true}`.
Differences: sxh has no forked skills to move; `turn.steer` remains for
the old path (daemons without `turn_send_now`) and for clients that steer
with new text.
