# Claude Code 2.1.337: Ctrl+C in the output view interrupts the job: back in the list, the job reads `stopped`, the footer `That session was stopped`
```

 ▐▛███▛█   Claude Code v2.1.337
▝▜██████▀  New sessions: gpt-6-luna · high effort · /tmp/hp/cc
 ▝▝   ▝▝   1 awaiting input · 12 completed

  Needs input
  ✻ six-step bash loop  approve Bash: for i in 1 2 3 4 5 6; do echo step $i; sleep 3; done                            9m

  Completed
❯ ∙ for i in…           stopped                                                                                       8s
  ✻ bash sleep command  finished                                                                                     57s
  ✻ pong response       pong                                                                                         10s
  ∙ read x; echo…       end                                                                                          26s
  ∙ ls                  README.md                                                                                     1s
  ∙ read x; echo…       got abc                                                                                      14s
  ∙ sleep 1; kill…      stopped                                                                                       1s
  ∙ kill -TERM $$       SIGTERM (143)                                                                                 1s
  ∙ kill -INT $$        stopped                                                                                       1s
  ∙ for i in…           stopped                                                                                       1m
  ∙ sleep 60            (no output)                                                                                   1m
  ∙ for i in…           tick 8 1796629493.893202576                                                                  10s

────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
❯ describe a task for a new session
────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
  That session was stopped
```
