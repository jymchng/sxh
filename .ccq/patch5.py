import json

p = 'docs/tui/traceability.json'
d = json.load(open(p))


def add(k, impl=None, notes=None, tests=None, status=None, replace=False):
    e = d.setdefault(k, {"impl": "", "notes": "", "status": "planned", "tests": ""})
    for field, val in (("impl", impl), ("notes", notes), ("tests", tests)):
        if val is None:
            continue
        e[field] = val if replace or not e[field] else e[field] + ("; " if field == "tests" else " | ") + val
    if status:
        e["status"] = status


add('COMP-05',
    impl="COMP-Q: internal/tui/composer/edges.go (UpEdge, DownEdge, OnFirstRow, OnLastRow), composer.go (caret at the end walking up, at the start walking down and on the restored draft)",
    notes="COMP-Q: aligned with Claude Code 2.1.335 (composer-keys.md rows U1, U2, U8, D1, D2, D4). Differences kept: the draft is saved on the first Up even when blank; no `ctrl+r search history` hint after the second Up",
    tests="internal/tui/composer: TestRowU1D1MenuOwnsArrows, TestRowU2D2CaretMovesInsideDraft, TestRowU2WrappedRows, TestRowU8HistoryUp, TestRowD4HistoryDownAndDraftRestore, TestEdgesNeedFreeArrows; tests/tui (pty): TestComposerHistoryWalkAndDraftRestore")
add('COMP-08',
    impl="COMP-Q: composer.ClearedDraftPending (the newest cleared draft comes back before the queue is touched)",
    notes="COMP-Q: row U3. sxh keeps ten cleared drafts in the history list; Claude Code holds one",
    tests="internal/tui/composer: TestRowU3ClearedDraftFirst; internal/tui/app: TestQueueRowU3ClearedDraftBeforeQueue")
add('COMP-28',
    impl="COMP-Q: internal/tui/app/queue.go (queuePlaceholder, syncQueuePlaceholder)",
    notes="COMP-Q: the placeholder follows Claude Code's hint logic (composer-keys.md §4); Enter on an empty composer leaves the queue alone (row E2). Gap: the hint is always shown (Claude Code retires it after three uses)",
    tests="internal/tui/app: TestQueueRowU4TakeAllAboveDraft, TestQueueRowE2EmptyEnter, TestQueueUpNotForObserversOrShellDrafts; tests/tui (pty): TestComposerQueueTakeAllBack")
add('COMP-29',
    impl="COMP-Q: internal/tui/app/queue.go (queueKeys, takeBack, unqueued): Up on the first row takes all queued prompts back above the draft, the caret keeps its place",
    notes="COMP-Q: rows U2, U4; the composer need not be empty. A turn that already started (turn.queue.remove fails) leaves the draft again with a toast. Prompts queued by another client are taken back like the client's own (the queue is the session's); a `!` shell draft is never merged",
    tests="internal/tui/app: TestQueueRowU4TakeAllAboveDraft, TestQueueRowU4EmptyComposer, TestQueueRowU2CaretBeforeQueue, TestQueueRowU4LocalQueueAboveDraft, TestQueueTakeBackConflict, TestQueueRowV1VimK; tests/tui (pty): TestComposerQueueTakeAllBack")
add('COMP-36',
    impl="internal/tui/app/queue.go (queueState.selectFlow, queueKeys, queueSelIndex, selectQueued), view.go liveArea (selected row); env SXH_KB_COHESION_FIXES",
    notes="Off by default, as in Claude Code 2.1.335 (CLAUDE_CODE_KB_COHESION_FIXES). Read from the bundled code only, not observed live",
    tests="internal/tui/app: TestQueueSelectRowsU5U6U7, TestQueueSelectedRowColour, TestQueueSelectRowE1EnterEdits, TestQueueSelectRowE1LocalQueue, TestQueueSelectRowD3Down, TestQueueSelectRowX1Esc, TestQueueSelectRowX2Edits, TestQueueSelectRowX3QueueChanges, TestQueueSelectRowS1SendNow, TestQueueSelectHintWithEnterSends, TestQueueRowV1VimK; tests/tui (pty): TestComposerQueueSelectAndEdit",
    status="done", replace=True)
add('COMP-37',
    impl="internal/tui/app/queue.go (queueState.enterSends, queueKeys → sendNow → turn.steer); env SXH_QUEUE_ENTER_SENDS",
    notes="Off by default (Claude Code: server flag tengu_jiggly_mochi, off in the binary; its run-time value is not known). Needs the turn_steer capability and a running turn; unit tests only",
    tests="internal/tui/app: TestQueueRowE2EmptyEnter, TestQueueSelectHintWithEnterSends",
    status="done", replace=True)
add('KEY-08',
    impl="COMP-Q: footerIntercept takes Down on the last row outside history, with or without text (composer-keys.md row D5); vim NORMAL `j` reaches it too",
    notes="COMP-Q: `ctrl+n` on the last row does not reach the footer (Down and vim `j` do)",
    tests="internal/tui/app: TestFooterRowD5DownWithDraft, TestFooterRowD6NothingToFocus; tests/tui (pty): TestComposerDownToFooterPill")
add('KEY-16',
    impl="internal/tui/composer/edges.go (vimEdge, vimEdgeKey), vim.go (vimHandle)",
    notes="Rows V1 to V5",
    tests="internal/tui/composer: TestRowV1VimKAtTop, TestRowV2VimJAtBottom, TestRowV4V5VimArrows; internal/tui/app: TestQueueRowV1VimK",
    status="done", replace=True)

notice_tests = "internal/tui/app: TestQueuedNoticeIsNotAQueuedPrompt, TestQueuedNoticeBesideUserPrompt, TestQueuedNoticeSourceFromPayload, TestDeliveredNoticeIsNotAUserPrompt, TestGoldenScreens/queued-notice"
add('COMP-28',
    impl="state.Turn.Source/FromUser, Session.QueuedUserTurns; queue.go, view.go, cmd_steer.go, host.go use them",
    notes="COMP-Q (owner bug 2026-12-03, \"system messages are queued\"): inputs the daemon enqueues itself (Turn.source other than user) are no longer shown, counted, hinted at, taken back, removed or sent now; delivered ones never render as a user prompt (hub/rows.go fallback line) or enter the prompt history. No E2E: the scripted fake provider cannot finish a background subagent",
    tests=notice_tests)
for k in ('AGENT-04', 'AGENT-05', 'BG-05'):
    add(k, notes="COMP-Q: a queued notice is not a queued user prompt in the TUI (COMP-28)", tests=notice_tests)

json.dump(d, open(p, 'w'), ensure_ascii=False, indent=2, sort_keys=True)
open(p, 'a').write('\n')
