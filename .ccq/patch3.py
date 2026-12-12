import re

p = 'docs/tui/research/requirements.md'
lines = open(p).read().split('\n')


def find(prefix):
    for i, l in enumerate(lines):
        if l.startswith(prefix):
            return i
    raise SystemExit('missing ' + prefix)


rows = {
    'COMP-05': "| COMP-05 | History. Up/Down (and Ctrl+P/Ctrl+N) first move the caret between the visual rows of the draft, wrapped rows included. Up on the first row walks to earlier prompts of this workspace across sessions, slash commands included, with the caret at the end of each entry; at the oldest entry nothing happens. Down on the last row walks back with the caret at the start of each entry, and from the newest entry restores the unsent draft exactly, caret at its start. Edits to a recalled entry are kept while browsing. Duplicates are collapsed. The top rule shows `History N/M`. An open completion menu owns the arrows. History persists across runs (where it is stored is an integration decision). | PM2.2/05; UX §11.3; FI §2.3; CK §3.1 U1, U2, U8, §3.2 D1, D2, D4 | observed | applicable | P0 | TUI |",
    'COMP-08': "| COMP-08 | Clearing and recovery. Ctrl+C on text clears the draft. Esc on text shows `esc again to clear` (0.8 s window), and a second Esc clears it. A cleared draft is saved, and Up on an empty composer recalls it (ten most recent). The newest cleared draft comes back before anything else Up does: before queued messages are taken back or selected (COMP-29, COMP-36) and before history. | PM2.2/08; UX §7; FI §2.3; AN#14; CK §3.1 U3 | observed | applicable (the ten-entry depth is documented only; Claude Code 2.1.335 holds one cleared draft) | P1 | TUI |",
    'COMP-28': "| COMP-28 | Queue while busy: Enter during a running turn queues the message. Queued messages show under the running activity, grey, with `⎿ Queued · ctrl+x ctrl+s to send now`, and the placeholder of the empty composer becomes `Press up to edit queued messages` (other hints with COMP-36 and COMP-37). Enter on an empty composer does nothing to the queue. Queued, submitted and executing states are always distinguishable. | PM2.2/28; UX §11.4; cap tui/21; PRD §7.2; CK §3.3 E2, E3, §4 | observed | applicable (whether the queue is TUI-local or daemon-durable is an integration decision; MSG §4 favours durable. Claude Code retires the hint after three uses; sxh always shows it) | P0 | both |",
    'COMP-29': "| COMP-29 | Take back queued input. Up on the first row of the composer moves **all** queued messages into the composer and removes them from the queue. They are placed above the current draft, one per line, and the caret keeps its place in the draft (after the messages when the composer was empty). The composer need not be empty; in a multi-line draft Up moves the caret until it is on the first row. A message whose turn already started stays sent and leaves the draft again, with a notice. Single entries can also be removed (`/unqueue`, or COMP-36). After Esc interrupts a turn, the remaining queued text is sent as the next message automatically. | PM2.2/29; UX §11.4; cap tui/21, tui/22; PRD §7.2; CK §3.1 U2, U4 | observed | applicable | P1 | both |",
    'KEY-08': "| KEY-08 | Footer navigation: Down on the last row of the composer, outside history, focuses the footer pill (`N background tasks · enter to view tasks`), with or without text in the composer, then the agent panel rows; Up goes back toward the composer. With no pill Down does nothing there. Enter opens and `x` stops; on a running agent row `f` foregrounds it. Esc returns to the composer and keeps the draft. Bare-letter keys act only while the footer or panel has focus and never type into the prompt. | PM2.4/08; T-MON-02; SUB A24, B9; UX §9.3; CK §3.2 D5, D6 | observed | applicable | P1 | TUI |",
}
for rid, row in rows.items():
    lines[find('| %s |' % rid)] = row

new_comp = [
    "| COMP-36 | Queued-message selection, an opt-in alternative to COMP-29 (Claude Code: environment variable `CLAUDE_CODE_KB_COHESION_FIXES`; sxh: `SXH_KB_COHESION_FIXES=1`). Up on the first row selects the newest queued message, Up again the next older one, and Up on the oldest leaves the selection and walks history. Down moves the selection toward the newest message and then leaves it. Enter takes the selected message back above the draft and removes it from the queue; nothing is submitted. Esc leaves the selection and does nothing else. Typing, or Backspace / Delete / Ctrl+K / Ctrl+U / Ctrl+W, leaves it. The selection follows its message when the queue changes and ends when the message has left. Send now with a selection sends the queued messages, not the draft. The selected row carries the prompt pointer in the selection colour and the other rows lose theirs. Placeholders: `Press up to select a queued message, then Enter to edit it`; `Press Enter to edit the selected message, or up again for an older one`; on the oldest `…, or up again for history`. | CK §2, §3.1 U5 to U7, §3.2 D3, §3.3 E1, X1 to X3, S1, §4, §5 | binary | adapted: off by default, as in Claude Code 2.1.335 | P2* | TUI |",
    "| COMP-37 | Enter on an empty composer sends the queued messages to the running turn now (COMP-30), an opt-in (Claude Code: feature flag `tengu_jiggly_mochi`, off in the binary; sxh: `SXH_QUEUE_ENTER_SENDS=1`). The placeholder then reads `Press up to edit queued messages, Enter to send them now`, or with COMP-36 `Press up to select a queued message to edit, or Enter to send them now`. Without a running turn that can be steered the key and the hint stay as in COMP-28. | CK §2, §3.3 E2, §4 | binary | adapted: off by default; needs the daemon's steer input | P3* | both |",
]
i = find('| COMP-35 |')
lines[i + 1:i + 1] = new_comp

new_key = "| KEY-16 | Vim NORMAL mode at the edges of the draft: with no count or operator pending, `k` on the first logical line acts as Up there (cleared draft, queued messages, history: COMP-05, COMP-08, COMP-29, COMP-36) and `j` on the last logical line acts as Down there (history, the draft, the footer: COMP-05, KEY-08). Elsewhere, or with a count, they are the vim motions. The arrow keys behave in NORMAL and INSERT as outside vim mode. | CK §3.4 | binary | applicable | P2* | TUI |"
i = find('| KEY-15 |')
lines.insert(i + 1, new_key)

i = find('| `EF §n` |')
lines.insert(i + 1, "| `CK §n` | `research/composer-keys.md` | section and decision-table row (Claude Code 2.1.335 composer keys study) |")

open(p, 'w').write('\n'.join(lines))

# ---- recount (§3) ----
text = open(p).read()
area_rows = {}
cls = {}
side = {}
total = 0
for l in text.split('\n'):
    m = re.match(r'\| ([A-Z0-9]+)-(\d+) \|', l)
    if not m:
        continue
    cells = [c.strip() for c in l.strip().strip('|').split('|')]
    # escaped pipes inside cells would break this; requirement rows use \| only in the text cell
    cells = [c.strip() for c in re.split(r'(?<!\\)\|', l.strip()[1:-1])]
    if len(cells) != 7:
        continue
    area = m.group(1)
    pri = cells[5].rstrip('*')
    appl = cells[4]
    kind = 'appl' if appl.startswith('applicable') else 'adapt' if appl.startswith('adapted') else 'na'
    if area == 'STANCE':
        kind = 'adapt'
    area_rows.setdefault(area, []).append((pri, kind))
    cls[cells[3]] = cls.get(cells[3], 0) + 1
    side[cells[6]] = side.get(cells[6], 0) + 1
    total += 1
print('total', total)
for a, rs in area_rows.items():
    out = []
    for pr in ['P0', 'P1', 'P2', 'P3']:
        sub = [k for (q, k) in rs if q == pr]
        out.append('%d/%d/%d' % (sub.count('appl'), sub.count('adapt'), sub.count('na')) if sub else '—')
    ks = [k for (_, k) in rs]
    print(a, out, '%d/%d/%d' % (ks.count('appl'), ks.count('adapt'), ks.count('na')), len(rs))
print(cls)
print(side)
allr = [x for rs in area_rows.values() for x in rs]
for pr in ['P0', 'P1', 'P2', 'P3']:
    sub = [k for (q, k) in allr if q == pr]
    print(pr, '%d/%d/%d' % (sub.count('appl'), sub.count('adapt'), sub.count('na')), len(sub))
