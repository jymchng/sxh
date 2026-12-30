#!/usr/bin/env python3
"""Generates tests/parity/scenarios/oddend.json: the end of the input
while background work goes on that is not an agent or a command: a
Monitor, a workflow, an MCP call moved to the background, a scheduled
task (docs/cc-parity/knowledge/15-headless-and-sdk.md, "The end of the
input and background work").

Usage: python3 scripts/parity/gen-oddend.py tests/parity/scenarios [probe]
With "probe" it also writes oddendless.json: work that has no end (kept
out of the repository: its runs end at the harness's timeout).
"""
import json, sys

out = sys.argv[1]
N = "parity oddend"
SLOW = '''import sys, json, time
for line in sys.stdin:
    m = json.loads(line)
    if "id" not in m:
        continue
    if m["method"] == "initialize":
        r = {"protocolVersion": m["params"]["protocolVersion"], "capabilities": {"tools": {}}, "serverInfo": {"name": "slow", "version": "1"}}
    elif m["method"] == "tools/list":
        r = {"tools": [{"name": "ping", "description": "Ping", "inputSchema": {"type": "object", "properties": {}}},
                       {"name": "fail", "description": "Fail", "inputSchema": {"type": "object", "properties": {}}},
                       {"name": "die", "description": "Die", "inputSchema": {"type": "object", "properties": {}}}]}
    elif m["method"] == "tools/call":
        time.sleep(6)
        if m["params"]["name"] == "die":
            sys.exit(3)
        r = {"content": [{"type": "text", "text": "pong"}], "isError": m["params"]["name"] == "fail"}
    else:
        r = {}
    sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": m["id"], "result": r}) + "\\n")
    sys.stdout.flush()
'''
WF = "export const meta = {name: 'w', description: 'probe wf', phases: [{title:'one'}]}\nconst r = await agent('oddendwf: go', {label:'x'})\nreturn r"

# The same with phase() calls and two agents in turn.
WFP = "export const meta = {name: 'w2', description: 'probe phases', phases: [{title:'one'},{title:'two'}]}\nphase('one')\nawait agent('oddendwf: go', {label:'x'})\nphase('two')\nreturn await agent('oddendwf: go on', {label:'y'})"

# A phase that no agent follows.
WFE = "export const meta = {name: 'w3', description: 'probe last phase', phases: [{title:'one'},{title:'two'}]}\nphase('one')\nconst r = await agent('oddendwf: go', {label:'x'})\nphase('two')\nreturn r"

# Two agents of one prompt prefix: the second is queued until the first
# one's response begins (Claude Code 2.1.358), and says so. No phases: Claude
# Code may write them alone in a line first, a matter of the machine.
WFQ = "export const meta = {name: 'w4', description: 'probe queue'}\nreturn await parallel([() => agent('oddendwq: go', {label:'x'}), () => agent('oddendwf: go', {label:'y'})])"


def seq(tag, calls, final, **last):
    rules = []
    for i, (tool, inp) in enumerate(calls):
        rules.append({"name": "%s%02d" % (tag, i), "match": {"prompt": tag + ":", "step": i, "tools": True},
                      "reply": {"content": [{"type": "tool_use", "name": tool, "input": inp}]}})
    r = {"content": [{"type": "text", "text": final}]}
    r.update(last)
    rules.append({"name": tag + "-final", "match": {"prompt": tag + ":", "step": len(calls), "tools": True}, "reply": r})
    return rules


def sdk(*prompts, tail=()):
    steps = [{"send": {"type": "control_request", "request_id": "init", "request": {"subtype": "initialize"}}},
             {"wait": "\"request_id\":\"init\""}]
    for i, p in enumerate(prompts):
        steps.append({"send": {"type": "user", "message": {"role": "user", "content": p}, "parent_tool_use_id": None,
                               "session_id": "", "uuid": "11111111-1111-4111-8111-11111111111%d" % (i + 1)}})
        # The message's own end, after its result: a host that sends the
        # next one between the two races with the program's lines.
        steps.append({"wait": '"type":"result"', "timeout": 60})
        steps.append({"wait": '"type":"command_lifecycle".*"state":"completed"|"state":"completed".*"type":"command_lifecycle"', "timeout": 20})
    steps += list(tail)
    steps.append({"close": True})
    return steps


rules = [{"name": "notice", "match": {"last": "<task-notification>", "tools": True},
          "reply": {"content": [{"type": "text", "text": "Lead saw it."}]}},
         {"name": "fired", "match": {"last": "oddend fired", "tools": True},
          "reply": {"content": [{"type": "text", "text": "Lead ran the scheduled prompt."}]}}]
# The workflow's first line, the main answer (2 s) and an agent's end (4 s,
# below the 5 s that agents wait for their prefix) are 2 s apart, so that a
# slow machine keeps their order.
rules += seq("oddendwf", [], "Workflow agent report.", delay_ms=4000)
rules += seq("oddendwq", [], "Workflow report of the lead agent.", delay_ms=4000, chunk_delay_ms=300, chunk_chars=6)
rules += seq(N + " quick", [], "Quick answer.")
rules += seq(N + " mon", [("Monitor", {"command": "for i in 1 2 3; do echo tick$i; sleep 1; done", "description": "Watch ticks",
                                       "timeout_ms": 60000, "persistent": False})], "Monitor started.")
rules += seq(N + " monquiet", [("Monitor", {"command": "sleep 3", "description": "Watch nothing",
                                            "timeout_ms": 60000, "persistent": False})], "Quiet monitor started.")
# The late answers: the agent has begun by then, so that its first line
# has one place in both programs.
rules += seq(N + " wf", [("Workflow", {"script": WF})], "Workflow started.", delay_ms=2000)
rules += seq(N + " wfphase", [("Workflow", {"script": WFP})], "Phased workflow started.", delay_ms=2000)
rules += seq(N + " wfqueue", [("Workflow", {"script": WFQ})], "Queued workflow started.", delay_ms=2000)
rules += seq(N + " wflast", [("Workflow", {"script": WFE})], "Workflow with a last phase started.", delay_ms=2000)
rules += seq(N + " mcpdie", [("mcp__slow__die", {})], "Dying ping sent.")
rules += seq(N + " monpers", [("Monitor", {"command": "echo tick; sleep 300", "description": "Watch for good", "persistent": True})], "Persistent monitor started.")
rules += seq(N + " mcpfail", [("mcp__slow__fail", {})], "Failing ping sent.")
rules += seq(N + " mcp", [("mcp__slow__ping", {})], "Ping sent.")
rules += seq(N + " once", [("CronCreate", {"cron": "* * * * *", "prompt": "oddend fired: the reminder", "recurring": False})], "Scheduled once.")
rules += seq(N + " monlong", [("Monitor", {"command": "sleep 300", "description": "Watch for long",
                                           "timeout_ms": 3600000, "persistent": True})], "Long monitor started.")
rules += seq(N + " montimed", [("Monitor", {"command": "sleep 300", "description": "Watch until the deadline",
                                            "timeout_ms": 5000, "persistent": False})], "Timed monitor started.")
rules += seq(N + " rec", [("CronCreate", {"cron": "* * * * *", "prompt": "oddend fired: again", "recurring": True})], "Scheduled for every minute.")

ENV = {"CLAUDE_AUTO_BACKGROUND_TASKS": "1", "CLAUDE_CODE_MCP_AUTO_BACKGROUND_MS": "1500",
       # McpTaskCheck in print runs, a server flag of Claude Code (docs/differences-from-cc.md).
       "SXH_MCP_TASK_CHECK_PRINT": "1"}
ARGS = ["--mcp-config", "slow.json", "--allowedTools", "Bash,mcp__slow,Monitor,Workflow,CronCreate"]
FILES = {"slow.py": SLOW, "slow.json": json.dumps({"mcpServers": {"slow": {"command": "python3", "args": ["slow.py"]}}})}


def variants(tags):
    vs = []
    for t in tags:
        p = "%s %s: go" % (N, t)
        vs.append({"name": t, "prompt": p, "modes": ["stream-json"]})
        vs.append({"name": t + "-sdk", "prompt": p, "modes": ["sdk"], "sdk": sdk(p)})
    return vs


# The CI shape test runs one of each kind; the others are for the full
# comparison.
CI = {"montimed", "monquiet-sdk", "wfphase", "wfqueue", "mcp-earlier-sdk"}

s = {
    "name": "oddend",
    "description": "The end of the input with background work that is not an agent or a command: a Monitor, a workflow, an MCP call moved to the background (also one of an earlier turn), a task scheduled once.",
    "prompt": N + " mon: go", "modes": ["stream-json"], "args": ARGS, "env": ENV, "timeout": 170, "files": FILES,
    "script": {"rules": rules},
    "variants": variants(["mon", "monquiet", "montimed", "wf", "wfphase", "wfqueue", "mcp", "mcpfail", "once"]) + [
        {"name": "mcp-earlier-sdk", "prompt": N + " mcp: go", "modes": ["sdk"],
         "sdk": sdk(N + " mcp: go", N + " quick: go")},
    ],
}
for v in s["variants"]:
    v["ci"] = v["name"] in CI
with open("%s/oddend.json" % out, "w") as f:
    json.dump(s, f, indent=2)
    f.write("\n")
if len(sys.argv) > 2:
    s = dict(s, name="oddendless", timeout=100, variants=variants(["monlong", "rec"]) + [
        dict(v, name=v["name"] + "-ceil", env=dict(ENV, CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS="8000")) for v in variants(["monlong", "monpers"])] + variants(["wflast", "mcpdie"]),
             description="Probe only: background work that has no end.")
    with open("%s/oddendless.json" % out, "w") as f:
        json.dump(s, f, indent=2)
        f.write("\n")
