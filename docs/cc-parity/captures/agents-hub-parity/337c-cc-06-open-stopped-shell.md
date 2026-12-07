# Claude Code 2.1.337: Enter on a stopped job opens nothing: the footer reads `Output no longer available — this shell command has exited`
```

 ▐▛███▛█   Claude Code v2.1.337
▝▜██████▀  New sessions: gpt-6-luna · high effort · /tmp/hp/cc
 ▝▝   ▝▝   8 completed

  Completed
  ∙ ls              README.md                                                                                         1s
  ∙ read x; echo…   got abc                                                                                          14s
❯ ∙ sleep 1; kill…  stopped                                                                                           1s
  ∙ kill -TERM $$   SIGTERM (143)                                                                                     1s
  ∙ kill -INT $$    stopped                                                                                           1s
  ∙ for i in…       stopped                                                                                           1m
  ∙ sleep 60        (no output)                                                                                       1m
  ∙ for i in…       tick 8 1796629493.893202576                                                                      10s

────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
❯ describe a task for a new session
────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
  Output no longer available — this shell command has exited
```
