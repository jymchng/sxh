# Esc / Ctrl+C decision table (14:79), Claude Code 2.1.346 live + 2.1.337 code

Live probe, 2026-12-13, 120x40, recording stub with a slow stream.

## 2.1.337 code (`avo`, first match wins; `JH(key, ctx)`, key `escape` or `ctrl_c`)

    pass                  escape: isEscapeTaken || isPluginFieldFocused || isViewingAgent
                          ctrl_c: isPluginFieldFocused && !isTurnRunning
    stop-viewed-agent     isViewingAgent
    stop-turn             isTurnRunning
    take-back-message     hasHeldMessage && !hasDraft
    edit-queued-prompts   hasQueuedPrompt
    cancel-loop-wakeup    hasDraft && ctrl_c && hasLoopWakeup && !ctrlCKeepsLoopWakeup
    cancel-limit-wait     ctrl_c && hasDraft && limitWaitActive && !(isRepeat && limitWait=="chosen")
    clear-draft           hasDraft
    stop-tool-call        hasDetachedToolCall
    ignore                ctrl_c && isRepeat && lastPressClearedDraft && limitWait!="none"
    stop-background-work  ctrl_c && hasBackgroundWork
    repeat                isRepeat && !(ctrl_c && hasLoopWakeup && !ctrlCKeepsLoopWakeup) && !(ctrl_c && limitWait=="automatic")
    drop-artifact-notice  ctrl_c && hasArtifactNotice
    cancel-loop-wakeup    hasLoopWakeup && (escape || !ctrlCKeepsLoopWakeup)
    cancel-limit-wait     limitWaitActive
    (else) nothing

limitWaitActive = limitWait=="automatic" || (limitWait=="chosen" && !hasLoopWakeup && !isTurnEnding).
isRepeat = a press within 1000 ms of the last acting press.

## Live 2.1.346

- Turn running + one queued prompt, Esc (a0, a1) or Ctrl+C (b1): the turn stops
  (`∷ Interrupted · What should Claude do instead?`) and the queued prompt is sent at
  once as the next turn. It is not put back into the composer.
- Turn running + a draft, Esc (b2): the turn stops, the draft stays. Esc again, idle (b3): nothing visible.
- Idle + a shell started with run_in_background (c0–c3): Esc nothing; Ctrl+C shows
  `ctrl+c again to exit` for under a second and the shell keeps running.
- Idle + a running background agent (d0–d2b): Esc nothing. Ctrl+C stops the agents:
  transcript row `∷ Background agents stopped`, panel row `stopped · 1m 10s · ↑ 462 tokens`,
  footer `ctrl+c again to exit` for the usual moment, then `↓ to resume subagent`.
  The model later gets `Background agent "Slow helper" was stopped by the user.`
- Viewing a running agent, composer focus (footer `esc to stop`; f0): Esc stops that
  agent only and the view stays (`∷ Interrupted · What should Claude do instead?` in
  its transcript, row `stopped`; f1). Esc again returns to main, which shows
  `● Agent "Slow helper" was stopped by user` (f2). With the panel list focused the
  first Esc only leaves the list (e1).
- Same with the main turn running (i0–i2): Esc stops only the viewed agent; the main
  turn goes on; the next Esc returns to main (`esc to interrupt` still shown).
- Viewing a running agent, Ctrl+C (g1): stops that agent and returns to main. Ctrl+C
  again: `ctrl+c again to exit` (g2).
- In 2.1.346 an Agent call without run_in_background is also drawn `Backgrounded agent`.
- Not reproduced live: take-back-message (cloud sessions only: `isCloudMessageHeld`),
  edit-queued-prompts while idle, stop-tool-call (detached tool calls), limit waits.
