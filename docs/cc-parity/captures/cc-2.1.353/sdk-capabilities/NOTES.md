# The three SDK capabilities new in 2.1.353

Made 2026-12-21 with the parity harness in its `sdk` mode
(`--permission-prompt-tool stdio`, stream-json in and out), offline,
against the scripted stub of `tests/parity/scenarios/sdk.json` (rules
`quick`, `slow` 8 s, `tool`, `fold`). The requests are those of
`tests/parity/scenarios/sdk353.json`, plus the ones below. Each line is
the control request and Claude Code 2.1.353's answer (`response`).
Uuids of its own messages are shortened to `<a1>`…; U1, U2, U3 are the
host's user message uuids.

Capability lists: `system/init` has 33 (2.1.351: 30); the new ones are
`mcp_set_servers_starts_in_v1` (after `ask_remote_control_permission_v1`),
`rewind_refuse_if_open_elsewhere_v1` (after `rewind_replaces_restart_v2`)
and `rewind_if_unanswered_v1` (last). The `initialize` answer lists the
three too (18 entries).

Bundle strings (bundle-2.1.353.js): "'rewind_refuse_if_open_elsewhere_v1'
= the rewind_conversation control request honors
refuse_if_open_elsewhere. 'rewind_if_unanswered_v1' = the
rewind_conversation control request honors if_unanswered."; "The servers
that this request started without waiting, and any other that it names
and that is still connecting. Read mcp_status for how each ends: one may
have connected or failed already. Never an in-process (sdk) server, and
never one in errors. Present, also when empty, only if the request set
connect_in_background and this CLI honors it."; log lines
"rewind_conversation refused: turn_running" and "rewind_conversation
refused: open_elsewhere"; "more than an unanswered message would be cut"
and `would_cut_more` (2.1.351: 0 occurrences each).

## mcp_set_servers, connect_in_background

`slow-mcp.py` is a stdio MCP server that answers after 4 s.

    mcp_set_servers {servers:{slowbg:stdio}, connect_in_background:true}
      -> {"added":["slowbg"],"removed":[],"errors":{},"pending":["slowbg"]}   (at once)
    mcp_status -> slowbg pending; 6 s later -> slowbg connected
    the same request again
      -> {"added":[],"removed":[],"errors":{},"pending":[]}
    mcp_set_servers {servers:{slowbg, bad:{command:/nonexistent/x}, calc2:{type:sdk}}, connect_in_background:true}
      -> {"added":["calc2","bad"],"removed":[],"errors":{},"pending":["bad"]}
    mcp_status 1.5 s later -> slowbg connected, bad failed, calc2 pending
    mcp_set_servers {servers:{slowfg:stdio}}            (no key)
      -> {"added":["slowfg"],"removed":["calc2","slowbg","bad"],"errors":{}}
    mcp_set_servers {servers:{slowfg}, connect_in_background:"yes"}
      -> {"added":[],"removed":[],"errors":{}}          (not the boolean: ignored)
    mcp_set_servers {servers:{}, connect_in_background:false}
      -> {"added":[],"removed":["slowfg"],"errors":{}}

## rewind_conversation

Every refusal is a success response `{"rewound":false,"prefillText":null,
"precedingAssistantUuid":null,"error":…,"reason":…}`.

    two answered turns U1, U2:
      {target:U1}                         -> "stale target" / stale_target
      {target:U2}                         -> rewound (lastKeptUuids [U1,<a1>])
      {target:U2, refuse_if_open_elsewhere:true}   (nothing else has the session open)
                                          -> rewound
      {target:U2, refuse_if_open_elsewhere:"yes"}  -> rewound (ignored)
    one answered turn U1:
      {target:U1, if_unanswered:true}     -> "more than an unanswered message would be cut" / would_cut_more
      {target:<unknown>, if_unanswered:true} -> "target not found" / target_not_found
      {target:U1, if_unanswered:"yes"}    -> rewound (ignored)
    while U1's turn runs (stub answers after 8 s):
      {target:U1}                         -> "turn running" / turn_running
      {target:U1, if_unanswered:true}     -> "turn running" / turn_running
    after that turn was interrupted before any assistant message:
      {target:U1, if_unanswered:true, refuse_if_open_elsewhere:true}
        -> {"rewound":true,"targetMessageUuid":U1,"prefillText":"parity sdk slow: one",
            "precedingAssistantUuid":null,"removedUserMessageUuids":[U1,<m1>],
            "firstRemovedUuids":[U1,<m1>],"lastKeptUuids":[]}
        (<m1> is the line of the stop; without if_unanswered
         removedUserMessageUuids is [U1] only)
    answered U1, then U2 interrupted before any assistant message:
      {target:U1, if_unanswered:true}     -> would_cut_more
      {target:U2, if_unanswered:false}    -> rewound
    answered U1, then U2 interrupted after a tool call ran (an assistant message exists):
      {target:U2, if_unanswered:true}     -> would_cut_more

`open_elsewhere` could not be produced offline (it needs another client
of the session, which a plain `-p` run does not have); its answer's
`error` text in sxh ("open elsewhere") follows the pattern of the other
refusals and is not captured.

## Also seen in these runs

- `mcp_status` lists a server set by `mcp_set_servers` with its `config`
  as given (`{"type":"stdio","command":"python3","args":["slow-mcp.py"]}`),
  `transport: stdio`, `scope` and `source` `dynamic`.
- With `--include-partial-messages` the result of a turn stopped before
  any response began has `"begun_message_ids":[]`; without the flag the
  key is absent.
