p = 'docs/tui/research/requirements.md'
s = open(p).read()
old = "Enter on an empty composer does nothing to the queue. Queued, submitted and executing states are always distinguishable. | PM2.2/28; UX §11.4; cap tui/21; PRD §7.2; CK §3.3 E2, E3, §4 |"
assert s.count(old) == 1
s = s.replace(old, "Enter on an empty composer does nothing to the queue. Only prompts the user submitted are queued messages: an input the daemon enqueues itself (a background subagent's completion notice, monitor and process notices, wakeups, inter-agent messages; `Turn.source` other than `user`) waits in the same queue but is never listed there, counted, hinted at, taken back, removed or sent now, and once delivered it never renders as a user prompt or enters the prompt history (AGENT-04, AGENT-05, BG-05). Queued, submitted and executing states are always distinguishable. | PM2.2/28; UX §11.4; cap tui/21; PRD §7.2; CK §3.3 E2, E3, §4, §8 |")
open(p, 'w').write(s)

p = 'docs/cc-parity/research/composer-keys.md'
s = open(p).read()
s += '''
## 8. Inputs that are not the user's

Claude Code keeps system-originated inputs (a background agent's
completion notice, poll events) in the same command queue as the user's
queued messages, but they are not *editable* queued messages.

| Fact | Evidence |
|---|---|
| Editable means: a mode other than `task-notification` and `poll-event`, not meta, and an origin that is absent, `human` or `auto-continuation`. | Code: `gOr=new Set(["task-notification","poll-event"]);function hOr(e){return!gOr.has(e)}`; `function Cft(e){return hOr(e.mode)&&!e.isMeta&&GC(e.origin)&&!Jkt(e)}`; `function GC(e){return e===void 0\\|\\|e.kind==="human"\\|\\|e.kind==="auto-continuation"}` |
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
'''
open(p, 'w').write(s)

p = '.ccq/patch5.py'
s = open(p).read()
old = "json.dump(d, open(p, 'w')"
assert s.count(old) == 1
s = s.replace(old, '''notice_tests = "internal/tui/app: TestQueuedNoticeIsNotAQueuedPrompt, TestQueuedNoticeBesideUserPrompt, TestQueuedNoticeSourceFromPayload, TestDeliveredNoticeIsNotAUserPrompt, TestGoldenScreens/queued-notice"
add('COMP-28',
    impl="state.Turn.Source/FromUser, Session.QueuedUserTurns; queue.go, view.go, cmd_steer.go, host.go use them",
    notes="COMP-Q (owner bug 2026-12-03, \\"system messages are queued\\"): inputs the daemon enqueues itself (Turn.source other than user) are no longer shown, counted, hinted at, taken back, removed or sent now; delivered ones never render as a user prompt (hub/rows.go fallback line) or enter the prompt history. No E2E: the scripted fake provider cannot finish a background subagent",
    tests=notice_tests)
for k in ('AGENT-04', 'AGENT-05', 'BG-05'):
    add(k, notes="COMP-Q: a queued notice is not a queued user prompt in the TUI (COMP-28)", tests=notice_tests)

''' + old)
open(p, 'w').write(s)
