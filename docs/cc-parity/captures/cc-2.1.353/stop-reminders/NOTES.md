# Turns that start after the user's Stop, Claude Code 2.1.352 and 2.1.353 (D353-21)

Made 2026-12-21 as `../tool-call-markers` (offline, tmux, tests/parity's
stub). Each file lists the last request's tool calls, results and the
user text blocks that matter.

| file | what was done | result |
|---|---|---|
| `p10-352-…`, `p10-353-…` | a reply with a long Bash call (`../tool-call-markers/p1.json`); the prompt `also do the other thing` typed and queued while it ran; Esc | both versions run the queued prompt at once, after `[Request interrupted by user for tool use]`. 2.1.353 adds, after the prompt (whose text now ends in a newline), the block `<system-reminder>\nThe user sent their latest message while you were working, before they stopped you, and it waited until now. People press Stop both to end the work and to get a waiting message read at once, so let the message decide. …\n</system-reminder>`; 2.1.352 adds nothing |
| `p13.json`, `p13a-…` | the same with Esc while the model answered (reply held 30 s) | 2.1.353: `second\n`, `[Request interrupted by user]\n`, `also do the other thing\n`, the same reminder |
| `p11.json`, `p11-352-…`, `p11-353-…` | a background `sleep 12; echo bgdone`, then a long foreground Bash; Esc; the background command ends 5 s later | both versions start a turn for the report. 2.1.353 adds after the `<task-notification>` block: `<system-reminder>\nYou were stopped before you had finished, and the user has not written since. Do not start or go on with the stopped work in this turn; offer to, once. What their last message says about them, their limits and how they want replies still holds. If it shows that they are struggling or in danger, respond to that first, in full, and do not offer to do anything that could hurt them.\n</system-reminder>`; the block stays in the later requests |
| `p13b-…` | a background command, then a second prompt stopped with Esc before any answer | the stopped prompt goes back into the input box and out of the conversation; the report's turn carries no reminder |
| `p20.steps`, `p20-last-request.txt` | as p10 with two prompts queued (`queued one`, `queued two`) before Esc | 2.1.353 runs both in one turn: `[Request interrupted by user for tool use]\n`, `queued one\n`, `queued two\n`, then one reminder block (the "sent their latest message while you were working" text). Every text of that user message ends in a newline |

`No` at a permission prompt with a prompt queued gives no reminder
(`../tool-call-markers/p12-last-request.txt`).
