# Claude Code `/btw` panel: layout, scrolling, keys and footer

Date: 2026-12-03. Subject: Claude Code **2.1.335**, the build installed on
the research machine. This note feeds requirement CMD-26 in
`docs/tui/research/requirements.md`. It was written because the owner
reported that sxh's `/btw` answer cannot be scrolled: sxh cut a long answer
at `… +N lines` with no way to read the rest.

> **Update 2026-12-10 (Claude Code 2.1.341, live):** the panel is now a
> modal pane that replaces the prompt and the footer under a `▔` rule;
> every key goes to it; the footer says `tab to browse`; pages are half
> the box; the box is at most rows − 14 − the history rows; `↑`/`↓` mark
> more above or below. See docs/cc-parity/knowledge/14-tui.md, "The /btw
> pane", and requirement CMD-81. Where this note differs, that table wins.

## Sources and evidence tags

| Tag | Meaning |
|---|---|
| Code | The `/btw` panel component in the minified JavaScript bundle of the 2.1.335 executable, extracted with `strings`. It is the chunk that contains `forkOrigin:"btw",raisesAgentSpawn` (the panel function `Ne`, its key handler `Ct` and the command entry `jr`, exported as `call`). Quotes are exact; the minifier's identifiers are kept and explained in brackets. |
| Observed | Capture `docs/cc-parity/captures/claude-code/17-btw-overlay.txt` and journal row T-EDIT-01. |
| Inferred | A conclusion drawn from the code, not observed. |

No new interactive session was run for this note. The code describes what
2.1.335 does, but the scrolling was not watched happening.

## 1. Constants

```js
Pe=5,It=6,De=3,it=5
```

- `De=3`: rows per arrow-key scroll step.
- `it=5`: how many earlier exchanges the panel lists.
- `Pe=5`, `It=6`: rows kept for the rest of the screen when the answer box
  is sized (see §3).

## 2. Layout (Code)

The panel (`Ne`) is a column with `paddingLeft:2` and `marginTop:1`
(a blank row above it):

```js
se>0&&r(n,{dimColor:!0,children:["(+",se," earlier /btw)"]}),
Be.map((s,I)=>{let l=se+I;return r(n,{dimColor:J!==l,bold:J===l,children:["/btw ",Ee(s.question,rt)]},l)}),
r(n,{children:[z?e(n,{dimColor:!0,children:"/btw "}):e(IS,{children:"/btw "}),e(n,{dimColor:!0,children:Ee(i,rt)})]}),
e(g,{marginTop:1,marginLeft:2,maxHeight:ae,children:e(y0,{ref:P,flexDirection:"column",flexGrow:1,stickyScroll:!1,children: … })}),
r(g,{marginTop:1,children:[ … footer … ]})
```

In order, top to bottom:

1. `(+N earlier /btw)`, dimmed, when more than 5 exchanges came before the
   current one (`se` = the earlier exchanges not listed).
2. The last up to 5 earlier questions (`Be=q.slice(-it)`), each
   `/btw <question>`, dimmed; the one being browsed is bold instead.
3. The current question: `/btw ` bold in the default colour (`IS` renders
   bold text; its colour is undefined by default), then the question
   dimmed. While browsing, `/btw ` is dimmed too.
4. A blank row, then the answer box, indented 2 more columns (`marginLeft:2`,
   so 4 from the screen edge). It is a scroll box (`y0`) with
   `stickyScroll:!1` (it does not follow the bottom) and `maxHeight:ae`.
   It renders the answer as Markdown (`ju`); the browsed exchange's answer
   replaces the current one while browsing.
5. A blank row and the footer.

Question lines collapse whitespace and are cut to `rt=Math.max(20,kt-7)`
cells (`kt` = terminal columns): `Ee(i,a){return Dt(i.replace(/\s+/g," ").trim(),a)}`.

Observed (capture 17) for a one-line answer:

```
  /btw what is the project codeword?

    marmalade

  c to copy · f to fork · Esc to close
```

## 3. Answer box height (Code)

```js
ie=Be.length+(se>0?1:0),
Rt=j?Dp(Se-Pe-ie-1,De,5):5,
ae=Math.max(Rt,Se-Pe-It-ie)
```

- `Se` is the terminal rows, `ie` the history lines above the question.
- Outside fullscreen (`j` null) the box is `max(5, rows − 5 − 6 − ie)` rows
  tall at most. In fullscreen the minimum is `rows − 5 − ie − 1` clamped
  to 3…5.
- The box shrinks to its content, so a short answer takes only its rows.

## 4. Keys (Code)

The handler `Ct` runs on every key while the panel has focus:

| Key | Effect | Code |
|---|---|---|
| Esc, Enter, Space, Ctrl+C, Ctrl+D | close the panel | `s.key==="escape"\|\|s.key==="return"\|\|s.key===" "\|\|s.ctrl&&(s.key==="c"\|\|s.key==="d")` |
| `[` / `]` (without Ctrl) | browse to the older / newer exchange, stopping at the ends | `Ae(s.key==="["?"older":"newer")` |
| Tab / Shift+Tab | browse older / newer, wrapping around | `Ae(s.shift?"newer":"older",!0)` |
| Shift+← / Shift+→ (no Ctrl, Meta, Fn, Super) | browse older / newer | `Ae(s.name==="left"?"older":"newer")` |
| `x` (without Ctrl), when there are earlier exchanges | remove the earlier exchanges from the history, keep the current one | `v.replace(v.exchanges.filter((T)=>!l.has(T)))` |
| `c` (without Ctrl), when an answer is shown | copy the shown answer (the browsed one while browsing) | `cW(Ew(I))`, `tt((l)=>l+1)` |
| `f` (without Ctrl), on the current answer only | fork with the question, carrying the question and answer | `B&&!F&&!Ce&&L.current===null` |
| ↑ or Ctrl+P | scroll up 3 rows | `P.current?.scrollBy(-De)` |
| ↓ or Ctrl+N | scroll down 3 rows | `P.current?.scrollBy(De)` |
| PgUp / PgDn | scroll one box height (`ae`) | `scrollBy(s.name==="pageup"?-ae:ae)` |
| Home / End | top / bottom | `scrollTo(0)`, `scrollToBottom()` |

- PgUp, PgDn, Home and End are ignored with Ctrl, Meta or Shift, and in
  fullscreen, where the screen's own scroll handling takes them:
  `if(j||s.ctrl||s.meta||s.shift)return;`.
- In fullscreen the panel claims the screen's scroll box
  (`iHe(){return ye(By)?.claimScrollBox??null}`, `ye.attach(P.current)`),
  so the mouse wheel scrolls the answer.
- Browsing (`Ae`) and clearing reset the scroll to the top
  (`P.current?.scrollTo(0)`). `Ae` counts from the current exchange
  (0) back to at most 5 (`T=Math.min(l,it)`); non-cyclic moves clamp to
  0…T, cyclic moves wrap modulo T+1.
- While a fork runs, every key is swallowed; Esc or Ctrl+C aborts the fork.
- Plain ← / → are swallowed. In the agents view (fullscreen with background
  agents) a double ← steps aside back to the agents panel
  (`"Press ← again to go back to agents"`); that path is agent-view specific.

## 5. Footer (Code)

```js
ze?e(n,{dimColor:!0,children:"Forking…"}):Y?…:r(n,{dimColor:!0,children:[r(dt,{children:[
  vt&&!St&&e(Te,{chord:["up","down"],action:"scroll"}),
  q.length>0&&e(Te,{chord:["shift+left","shift+right"],format:{modCase:"glyph",modSep:"",arrowSep:"/"},action:"browse"}),
  (z||B)&&(we>0?e(n,{color:"success",children:"Copied to clipboard"}):e(Te,{chord:"c",action:"copy"})),
  B&&!F&&!Ce&&J===null&&e(Te,{chord:"f",action:"fork"}),
  q.length>0&&e(Te,{chord:"x",action:"clear history"}),
  e(Te,{chord:"escape",action:"close"})]}) … ]})
```

Dimmed, joined by ` · `, in this order:

1. `↑/↓ to scroll`, only when the content is taller than the box
   (`vt=(P.current?.getFreshScrollHeight()??0)>ae`);
2. `⇧←/→ to browse`, when there are earlier exchanges;
3. `c to copy`, when an answer is shown, replaced for 2 seconds after a
   copy by `Copied to clipboard` in the success colour
   (`wr(()=>tt(0),we?2000:null,[we])`);
4. `f to fork`, on the current answer (not while browsing, not for a
   synthetic answer, not on a remote viewer);
5. `x to clear history`, when there are earlier exchanges;
6. `Esc to close`.

While a fork runs the footer is `Forking…` instead.

## 6. Waiting and errors (Code)

- While the answer is pending the box shows a spinner with `Answering…`
  (`e(Nt,{message:"Answering…"})`, frame every 80 ms).
- When the API retries, the spinner turns to the warning colour with the
  status, then ` · retrying in Ns` (or ` · retrying…` at 0) and
  ` · attempt N/M`, dimmed.
- An error replaces the answer (`e(Ja,{error:H})`); `No response received`
  when the reply is empty.

## 7. History (Code)

- The history lives on the session (`c.session.btwHistory`) in memory. An
  answered, non-synthetic question is appended
  (`btwHistory.append(i,_.response,…)`).
- `/btw` with no question reopens the running question, or else the last
  exchange (`initialResponse:h.response`), or prints
  `Usage: /btw <your question>` when there is none.

## 8. What sxh does (decisions)

- The layout, box height formula, keys and footer follow §2–§5. sxh draws
  the answer box with its Markdown subset for panes
  (`dialogs.PaneMarkdown`).
- sxh has no daemon-side history of side questions
  (`docs/protocol/history.md` §6: a side query is not stored), so the TUI
  keeps the exchanges of this session in memory, per session id, for as
  long as it runs.
- The composer stays usable (requirement CMD-26): the panel takes its keys
  only while the draft is empty, as before. Capture 17 shows Claude Code
  hiding the prompt instead.
- sxh always runs in the alternate screen, so the wheel scrolls the answer
  when the pointer is over the panel, and PgUp/PgDn/Home/End are handled
  by the panel.
- Not implemented: the API retry countdown (the daemon does not stream
  retry progress for side queries), aborting a fork that has started (the
  fork is one daemon call; Esc closes the panel and the fork still lands),
  and the agents-view step-aside on ←.
