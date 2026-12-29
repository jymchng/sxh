#!/usr/bin/env python3
# Generates the "told" scenarios of the automation area (OWN-122, second
# round): tests/parity/told/auto-*.json. What the parent and the child
# models are told about subagents, workflows, schedules, tasks, worktrees,
# compaction and the system prompt in unusual set-ups.
#
#   python3 -I scripts/parity/gen-automation.py tests/parity/told [NAME...]
#
# Without names it writes every scenario but the probes: scenarios that
# show a difference recorded in docs/cc-parity/knowledge and left. A probe
# is written when a name on the command line selects it (a prefix).
import json, os, sys
out = sys.argv[1]
W = "{{ws}}"
GIT = {".git/HEAD": "ref: refs/heads/main\n",
       ".git/config": "[core]\n\trepositoryformatversion = 0\n\tfilemode = true\n\tbare = false\n",
       ".git/objects/.keep": "", ".git/refs/.keep": ""}

def text(t, **k): return dict({"content": [{"type": "text", "text": t}]}, **k)
def call(name, inp, **k): return dict({"content": [{"type": "tool_use", "name": name, "input": inp}]}, **k)
def calls(*cs, **k): return dict({"content": [{"type": "tool_use", "name": n, "input": i} for n, i in cs]}, **k)

def seq(prompt, steps, extra=(), final="ok done"):
    """The main conversation answers its steps in order; extra rules (the
    children, earlier runs) come first."""
    rules = list(extra)
    for i, st in enumerate(steps):
        reply = st if isinstance(st, dict) else call(*st)
        rules.append({"name": "s%02d" % i, "match": {"prompt": prompt, "step": i, "tools": True}, "reply": reply})
    rules.append({"name": "any", "match": {}, "reply": text(final)})
    return {"rules": rules}

def kid(marker, reply, **m):
    return {"name": "kid-" + marker.replace(" ", "-"), "match": dict({"prompt": marker}, **m), "reply": reply}

def agents(defs):
    """The same agent files for both programs."""
    f = {}
    for name, body in defs.items():
        f[".claude/agents/%s.md" % name] = body
        f[".sxh/agents/%s.md" % name] = body
    return f

S = []
PROBES = set()
def scenario(name, desc, prompt, script=None, probe=False, **k):
    if probe:
        PROBES.add(name)
    s = dict({"name": name, "description": desc, "prompt": prompt, "modes": ["text"]}, **k)
    if script is not None:
        s["script"] = script
    S.append(s)

# Agents run in the foreground unless the scenario is about the
# background: a print run starts them in the background by default, and
# when their notices arrive depends on the machine.
A = lambda **k: ("Agent", dict({"run_in_background": False}, **k))
ABG = lambda **k: ("Agent", dict(k, run_in_background=True))
B = lambda c: ("Bash", {"command": c, "description": "d"})
WAIT = lambda n: ("Bash", {"command": "sleep %d" % n, "description": "wait"})
LOAD = lambda *names: ("ToolSearch", {"query": "select:" + ",".join(names)})

# 1. The Agent tool's inputs and errors.
scenario("auto-agent-inputs", "The Agent tool: inputs it refuses and inputs it takes", "zai go", seq("zai go", [
    ("Agent", {}),
    A(description="only a description"),
    A(prompt="zaikid only a prompt"),
    A(description="d", prompt="zaikid p", subagent_type="nosuch"),
    A(description="d", prompt="zaikid lower", subagent_type="explore"),
    A(description="d", prompt="zaikid upper", subagent_type="EXPLORE"),
    A(description="d", prompt="zaikid mixed", subagent_type="General-Purpose"),
    A(description="d", prompt="zaikid p", model="bogus"),
    A(description="d", prompt="zaikid p", isolation="bogus"),
    A(description="d", prompt="zaikid p", isolation="worktree"),
    A(description="", prompt=""),
    A(description=5, prompt=["a"]),
    ("Agent", {"description": "d", "prompt": "zaikid p", "run_in_background": "yes"}),
    A(description="d", prompt="zaikid extra", color="red", bogus=1),
    A(description="d", prompt="zaikid p", effort="huge"),
    A(description="d", prompt="zaikid named", name="bad name!"),
    A(description="d", prompt="zaikid named", name="x" * 65),
    A(description="d", prompt="zaikid goodname", name="good_name-1"),
    A(description="d", prompt="zaikid cwd", cwd="/nonexistent-zai"),
    A(description="d", prompt="zaikid mode", mode="plan"),
], [kid("zaikid", text("kid says hello"))]), timeout=150)

# 2. Custom agents from files: every frontmatter field.
def fm(name, extra, body=None):
    return "---\nname: %s\ndescription: The %s agent\n%s---\n%s" % (name, name, extra, "You are the %s agent.\n" % name if body is None else body)
custom = {
    "ztools": fm("ztools", "tools: Read, Grep, Bash\n"),
    "ztoolslist": fm("ztoolslist", "tools:\n  - Read\n  - Bash(echo *)\n  - NoSuchTool\n"),
    "zdis": fm("zdis", "disallowedTools: Bash, Write, Edit\n"),
    "zboth": fm("zboth", "tools: Read, Bash, Write\ndisallowedTools: Bash\n"),
    "zstar": fm("zstar", "tools: \"*\"\n"),
    "zagent": fm("zagent", "tools: Read, Agent, Agent(ztools)\n"),
    "zhaiku": fm("zhaiku", "model: haiku\n"),
    "zinherit": fm("zinherit", "model: inherit\n"),
    "zfull": fm("zfull", "model: claude-opus-4-8\n"),
    "zbadmodel": fm("zbadmodel", "model: nonsense-model\n"),
    "zaccept": fm("zaccept", "permissionMode: acceptEdits\n"),
    "zbypass": fm("zbypass", "permissionMode: bypassPermissions\n"),
    "zbadmode": fm("zbadmode", "permissionMode: whatever\n"),
    "zmemuser": fm("zmemuser", "memory: user\n"),
    "zmemproject": fm("zmemproject", "memory: project\n"),
    "zmemlocal": fm("zmemlocal", "memory: local\n"),
    "zmembad": fm("zmembad", "memory: nowhere\n"),
    "zwt": fm("zwt", "isolation: worktree\n"),
    "zturns": fm("zturns", "maxTurns: 1\n"),
    "zeffort": fm("zeffort", "effort: low\n"),
    "zcolor": fm("zcolor", "color: purple\n"),
    "zbg": fm("zbg", "background: true\n"),
    "zinit": fm("zinit", "initialPrompt: Start by saying hello.\n"),
    "zskills": fm("zskills", "skills:\n  - zsk\n  - nosuchskill\n"),
    "zmcp": fm("zmcp", "mcpServers:\n  - nosuchserver\n"),
    "zempty": fm("zempty", "", ""),
    "zlong": fm("zlong", "", "Line of the long agent prompt.\n" * 400),
    "zwhen": "---\nname: zwhen\ndescription: \"Use when: things happen.\\nSecond line <example>x</example>\"\nwhenToUse: never mind\n---\nBody of zwhen.\n",
}
# Fields whose effect differs for a reason recorded in the knowledge file.
special = {
    "zplan": fm("zplan", "permissionMode: plan\n"),
    "zhooks": fm("zhooks", "hooks:\n  PreToolUse:\n    - matcher: Bash\n      hooks:\n        - type: command\n          command: \"echo agent hook >&2; exit 2\"\n"),
}
broken = {
    "znodesc": "---\nname: znodesc\n---\nNo description here.\n",
    "znoname": "---\ndescription: no name here\n---\nBody.\n",
    "znofm": "Just a body, no frontmatter.\n",
    "zbadyaml": "---\nname: zbadyaml\ndescription: [unclosed\n---\nBody.\n",
    "Bad Name": "---\nname: Bad Name\ndescription: a name with a space\n---\nBody.\n",
}
dups = {
    "adup": "---\nname: ztools\ndescription: ztools from adup.md\n---\nBody of adup.\n",
    "ztools": "---\nname: ztools\ndescription: ztools from ztools.md\n---\nBody of ztools.\n",
    "zzdup": "---\nname: ztools\ndescription: ztools from zzdup.md\n---\nBody of zzdup.\n",
}
skill = {".claude/skills/zsk/SKILL.md": "---\nname: zsk\ndescription: The zsk skill\n---\nDo the zsk thing.\n"}
skill[".sxh/skills/zsk/SKILL.md"] = skill[".claude/skills/zsk/SKILL.md"]
names = sorted(custom)
half = len(names) // 2
filekids = [
    kid("zackid zturns", call("Bash", {"command": "echo turn one", "description": "e"}), step=0),
    kid("zackid zturns", call("Bash", {"command": "echo turn two", "description": "e"}), step=1),
    kid("zackid zdis", call("Bash", {"command": "echo denied?", "description": "e"}), step=0),
    kid("zackid zplan", call("Write", {"file_path": W + "/plan-out.txt", "content": "x\n"}), step=0),
    kid("zackid zhooks", call("Bash", {"command": "echo from zhooks", "description": "e"}), step=0),
    kid("zackid", text("kid report"))]
for part, group in (("a", names[:half]), ("b", names[half:])):
    steps = [A(description="run " + n, prompt="zackid %s: say hi" % n, subagent_type=n) for n in group]
    scenario("auto-agent-files-" + part, "Custom agents from files, one field each (%s)" % part, "zac go", seq("zac go", steps, filekids),
             files=dict(GIT, **agents(custom), **skill, **{"CLAUDE.md": "# Rules\n- Rule one\n"}), timeout=240,
             args=["--allowedTools", "Bash,Read,Agent"])
# What ExitPlanMode answers a plan agent of a print run (third round).
plankids = [
    kid("zackid zplan", call("ToolSearch", {"query": "select:ExitPlanMode", "max_results": 3}), step=1),
    kid("zackid zplan", call("ExitPlanMode", {"plan": "1. write the file"}), step=2),
    # With the plan file written (its path is in the plan-mode text).
    kid("zackid zplan", call("Write", {"file_path": "{{create your plan at ([^ ]+[.]md)}}", "content": "1. write the file\n"}), step=3),
    kid("zackid zplan", call("ExitPlanMode", {}), step=4),
    kid("zackid zplan", call("Write", {"file_path": W + "/plan-out2.txt", "content": "y\n"}), step=5),
]
scenario("auto-agent-special", "Custom agents in plan mode and with hooks of their own", "zac go",
         seq("zac go", [A(description="run " + n, prompt="zackid %s: say hi" % n, subagent_type=n) for n in sorted(special)], plankids + filekids),
         files=dict(GIT, **agents(special)), args=["--allowedTools", "Bash,Read,Agent"], probe=True)
scenario("auto-agent-broken", "Agent files that do not load", "zab go", seq("zab go", [
    A(description="d", prompt="zabkid a", subagent_type="znodesc"),
    A(description="d", prompt="zabkid b", subagent_type="znoname"),
    A(description="d", prompt="zabkid c", subagent_type="znofm"),
    A(description="d", prompt="zabkid d", subagent_type="zbadyaml"),
    A(description="d", prompt="zabkid e", subagent_type="Bad Name"),
], [kid("zabkid", text("kid report"))]), files=dict(GIT, **agents(broken)))
scenario("auto-agent-dups", "Three agent files with one name", "zad go", seq("zad go", [
    A(description="d", prompt="zadkid f", subagent_type="ztools"),
], [kid("zadkid", text("kid report"))]), files=dict(GIT, **agents(dups)), probe=True)
# The same three files made in another order (the harness writes files in
# the order of their keys): zzdup.md first, so that on tmpfs, which lists
# newest first, the folder reads ztools.md, adup.md, zzdup.md.
dups2 = {}
for _d in (".claude/agents/", ".sxh/agents/"):
    dups2[_d + "./zzdup.md"] = dups["zzdup"]; dups2[_d + "adup.md"] = dups["adup"]; dups2[_d + "ztools.md"] = dups["ztools"]
scenario("auto-agent-dups2", "Three agent files with one name, made in another order", "zad go", seq("zad go", [
    A(description="d", prompt="zadkid f", subagent_type="ztools"),
], [kid("zadkid", text("kid report"))]), files=dict(GIT, **dups2), probe=True)

# 3. Runs: background, parallel, nested, long reports.
scenario("auto-agent-runs", "Subagents in the background, in parallel, nested and with long reports", "zar go", seq("zar go", [
    ABG(description="bg one", prompt="zarkid bg quick"),
    WAIT(5),
    calls(A(description="par a", prompt="zarkid par a"), A(description="par b", prompt="zarkid par b")),
    A(description="nest", prompt="zarkid nest outer"),
    A(description="long", prompt="zarkid long report"),
    ABG(description="long bg", prompt="zarkid longbg report"),
    WAIT(5),
    A(description="tools", prompt="zarkid tooluser"),
], [
    kid("zarkid nest outer", call("Agent", {"description": "inner", "prompt": "zarkid nest inner", "run_in_background": False}), step=0),
    kid("zarkid nest outer", text("outer saw the inner")),
    kid("zarkid nest inner", text("inner report")),
    # The background report stays under the 100,000 characters from which a
    # notice is cut: where the cut falls depends on the length of the ids.
    kid("zarkid longbg", {"content": [{"type": "text", "text": "Long line of the report 0123456789.\n", "repeat": 2000}]}),
    kid("zarkid long", {"content": [{"type": "text", "text": "Long line of the report 0123456789.\n", "repeat": 6000}]}),
    kid("zarkid tooluser", call("Bash", {"command": "echo kid-ran", "description": "e"}), step=0),
    kid("zarkid", text("kid report")),
]), args=["--allowedTools", "Bash,Read,Agent"], timeout=240)
scenario("auto-agent-size", "Where a long report is saved to a file", "zas go", seq("zas go", [
    A(description="n1280", prompt="zaskid n1280 report"),
    A(description="n1295", prompt="zaskid n1295 report"),
    A(description="n1300", prompt="zaskid n1300 report"),
    A(description="n1400", prompt="zaskid n1400 report"),
    A(description="n2600", prompt="zaskid n2600 report"),
    A(description="n2700", prompt="zaskid n2700 report"),
    A(description="n2800", prompt="zaskid n2800 report"),
], [kid("zaskid n%d" % n, {"content": [{"type": "text", "text": "Long line of the report 0123456789.\n", "repeat": n}]}) for n in (1280, 1295, 1300, 1400, 2600, 2700, 2800)]),
    args=["--allowedTools", "Bash,Read,Agent"], timeout=240, probe=True)
scenario("auto-agent-ends", "Subagents that fail, say nothing, are refused or cut", "zae go", seq("zae go", [
    A(description="fail", prompt="zaekid fail now"),
    A(description="empty", prompt="zaekid empty report"),
    A(description="tool last", prompt="zaekid toolonly"),
    A(description="refuse", prompt="zaekid refusal"),
    A(description="maxtok", prompt="zaekid maxtokens"),
], [
    kid("zaekid fail", {"status": 400, "error_type": "invalid_request_error", "message": "zae: the child cannot run"}),
    kid("zaekid empty", text("")),
    kid("zaekid toolonly", call("Bash", {"command": "echo kid-ran", "description": "e"}), step=0),
    kid("zaekid toolonly", {"content": [{"type": "thinking", "thinking": "nothing to say"}]}),
    kid("zaekid refusal", text("", stop_reason="refusal")),
    kid("zaekid maxtokens", text("cut off he", stop_reason="max_tokens")),
    kid("zaekid", text("kid report")),
]), args=["--allowedTools", "Bash,Read,Agent"], timeout=240, probe=True)

# 4. Workflows that run: agents, parallel, pipeline, phases, errors, saved ones.
M = "export const meta = {name:'zw',description:'d',phases:[{title:'One'},{title:'Two'}]}\n"
SCHEMA = "{schema: {type:'object', properties:{n:{type:'number'}, s:{type:'string'}}, required:['n','s']}}"
def WF(**k): return ("Workflow", k)
saved = "export const meta = {name:'zsaved',description:'A saved workflow'}\nconst r = await agent('zwfkid saved ' + JSON.stringify(args))\nreturn {r, args}\n"
wfkids = [
    kid("zwfkid fail", {"status": 400, "error_type": "invalid_request_error", "message": "zwf: the child cannot run"}),
    kid("zwfkid tool", call("Bash", {"command": "echo wf-kid-ran", "description": "e"}), step=0),
    kid("zwfkid schema", call("StructuredOutput", {"n": 3, "s": "three"}), step=0),
    kid("zwfkid badschema", call("StructuredOutput", {"n": "not a number"}), step=0),
    kid("zwfkid badschema", call("StructuredOutput", {"n": 4, "s": "four"}), step=1),
    kid("zwfkid", text("wf kid report")),
]
wfsteps = []
# Each workflow runs in the background and is waited for, so that its
# notice arrives before the next one starts.
for w in [
    WF(script=M + "phase('One')\nconst a = await agent('zwfkid one')\nlog('got ' + a)\nphase('Two')\nconst b = await parallel([() => agent('zwfkid two a', {label:'L'}), () => agent('zwfkid two b')])\nreturn {a, b}\n"),
    WF(script=M + "return await pipeline(['x','y'], (it) => agent('zwfkid pipe ' + it), (prev, it, i) => prev + ':' + it + ':' + i)\n"),
    WF(script=M + "throw new Error('zwr boom')\n"),
    WF(script=M + "return await agent('zwfkid schema', " + SCHEMA + ")\n"),
    WF(script=M + "return await agent('zwfkid badschema', " + SCHEMA + ")\n"),
    WF(script=M + "return await agent('zwfkid tool', {model: 'haiku', effort: 'low'})\n"),
    WF(script=M + "return await agent('zwfkid typed', {agentType: 'Explore'})\n"),
    WF(script=M + "return await agent('zwfkid typed', {agentType: 'nosuch'})\n"),
    WF(script=M + "return {t: budget.total, r: String(budget.remaining()), a: typeof args}\n"),
    WF(script=M + "return undefined\n"),
    WF(script=M + "return null\n"),
    WF(script=M + "return 'x'.repeat(200000)\n"),
    WF(name="zsaved", args={"q": [1, 2]}),
    WF(script=M + "return await workflow('zsaved', 'inner')\n"),
    WF(script=M + "return await workflow('nosuch')\n"),
    WF(scriptPath="zfile.js"),
    WF(script=M + "return await agent('')\n"),
    WF(script=M + "return await agent('zwfkid sch', {schema: {type:'string'}})\n"),
    WF(script=M + "return await parallel('nope')\n"),
    WF(script=M + "return nosuchname\n"),
]:
    wfsteps += [w, WAIT(3)]
scenario("auto-workflow-runs", "Workflows that run: agents, parallel, pipeline, phases, schema, errors, saved ones", "zwr go", seq("zwr go", wfsteps, wfkids),
         files={".claude/workflows/zsaved.js": saved, ".sxh/workflows/zsaved.js": saved, "zfile.js": M + "return 'from a file ' + (await agent('zwfkid file'))\n"},
         args=["--allowedTools", "Bash,Read,Agent,Workflow"], timeout=400, probe=True)
scenario("auto-workflow-odd", "Workflows: a script that never returns, a failing agent, what was spent", "zwo go", seq("zwo go", [
    WF(script=M + "return {s: budget.spent()}\n"), WAIT(3),
    WF(script=M + "const r = await agent('zwfkid fail')\nreturn {r}\n"), WAIT(6),
    WF(script=M + "while(true){}\n"), WAIT(33),
    WF(script=M + "while(true){ await null }\n"), WAIT(33),
], wfkids), args=["--allowedTools", "Bash,Read,Agent,Workflow"], timeout=300, probe=True)

# A workflow resumed: the stub takes the run id and the script's path
# from the first run's answer ("{{expression}}").
RESUME = M + "const a = await agent('zwskid one')\nconst b = await agent('zwskid two')\nconst c = await agent('zwskid three')\nreturn {a, b, c}\n"
RUNID = "{{Run ID: (wf_[a-z0-9-]+)}}"
SPATH = '{{scriptPath: "([^"]+)(")}}'
scenario("auto-workflow-resume", "A workflow resumed after a failed agent, with the script edited, with other args, from no run", "zws go", seq("zws go", [
    WF(script=RESUME), WAIT(8),
    WF(script=RESUME, resumeFromRunId=RUNID), WAIT(8),
    WF(scriptPath=SPATH, resumeFromRunId=RUNID), WAIT(8),
    WF(script=RESUME.replace("'zwskid two'", "'zwskid two edited'"), resumeFromRunId=RUNID), WAIT(8),
    WF(script=RESUME, resumeFromRunId=RUNID, args={"x": 1}), WAIT(8),
    WF(script=RESUME, resumeFromRunId="wf_doesnotexist1"), WAIT(5),
], [{"name": "kid-three-fails", "match": {"prompt": "zwskid three"}, "times": 1, "reply": {"status": 400, "error_type": "invalid_request_error", "message": "zws: three cannot run"}},
    kid("zwskid", text("kid result"))]), args=["--allowedTools", "Bash,Read,Agent,Workflow"], timeout=300, probe=True)

# 5. Schedules, wake-ups, monitors, the task list.
def C(**k): return ("CronCreate", k)
scenario("auto-cron", "Cron tools: inputs, answers and errors", "zcr go", seq("zcr go", [
    LOAD("CronCreate", "CronList", "CronDelete"),
    ("CronList", {}),
    C(cron="*/5 * * * *", prompt="check it"),
    C(cron="30 14 28 2 *", prompt="once", recurring=False),
    C(cron="0 9 * * 1-5", prompt="durable one", durable=True),
    C(cron="not a cron", prompt="x"),
    C(cron="* * * *", prompt="x"),
    C(cron="61 * * * *", prompt="x"),
    C(cron="* * 31 2 *", prompt="never"),
    C(cron="@daily", prompt="x"),
    C(cron="*/5 * * * *"),
    C(prompt="x"),
    C(cron="0 0 * * *", prompt="/compact"),
    ("CronList", {}),
    ("CronDelete", {"id": "nosuchid"}),
    ("CronDelete", {}),
    ("CronDelete", {"id": "{{one-shot task (\\w+)}}"}),
    ("CronList", {}),
]), args=["--allowedTools", "Bash,CronCreate,CronList,CronDelete"], timeout=150)
scenario("auto-cron-empty", "CronCreate with an empty prompt", "zce go", seq("zce go", [
    LOAD("CronCreate", "CronList"), C(cron="*/5 * * * *", prompt=""), ("CronList", {}),
]), args=["--allowedTools", "Bash,CronCreate,CronList,CronDelete"], probe=True)

def T(**k): return ("TaskCreate", k)
def U(**k): return ("TaskUpdate", k)
scenario("auto-tasklist", "Task tools: inputs, answers and errors", "ztl go", seq("ztl go", [
    LOAD("TaskCreate", "TaskUpdate", "TaskList", "TaskGet"),
    ("TaskList", {}),
    T(subject="First", description="Do the first thing"),
    T(subject="Second", description="Do the second thing", activeForm="Doing second", metadata={"k": "v"}),
    T(subject="Third", description=""),
    T(subject="", description="no subject"),
    T(subject="only subject"),
    T(description="only description"),
    ("TaskList", {}),
    ("TaskGet", {"taskId": "1"}),
    ("TaskGet", {"taskId": "99"}),
    ("TaskGet", {}),
    U(taskId="1", status="in_progress"),
    U(taskId="2", addBlockedBy=["1"]),
    U(taskId="3", addBlocks=["2"], owner="zed"),
    U(taskId="2", addBlockedBy=["99"]),
    U(taskId="2", addBlockedBy=["2"]),
    U(taskId="1", status="bogus"),
    U(taskId="99", status="completed"),
    U(taskId="1"),
    U(taskId="2", metadata={"k": None, "n": 1}, subject="Second renamed", description="new d", activeForm="Renaming"),
    ("TaskGet", {"taskId": "2"}),
    ("TaskList", {}),
    U(taskId="1", status="completed"),
    U(taskId="1", status="completed"),
    U(taskId="1", status="pending"),
    U(taskId="3", status="deleted"),
    ("TaskGet", {"taskId": "3"}),
    U(taskId="3", status="completed"),
    ("TaskList", {}),
    U(taskId="2", status="completed"),
    U(taskId="4", status="completed"),
    U(taskId="1", status="completed"),
    ("TaskList", {}),
    T(subject="After all done", description="x"),
    ("TaskList", {}),
]), args=["--allowedTools", "Bash,TaskCreate,TaskUpdate,TaskList,TaskGet"], timeout=200)

def Mo(**k): return ("Monitor", k)
scenario("auto-monitor", "Monitor and ScheduleWakeup: inputs, events and errors", "zmo go", seq("zmo go", [
    LOAD("Monitor", "ScheduleWakeup", "TaskStop"),
    # A command that prints stays alive for 3 s after its last line, and
    # the wait after it is 6 s. Both programs gather a monitor's lines
    # for 200 ms; lines still waiting when the command ends go out with
    # the end notice, and lines whose window closed first are an event of
    # their own. A command that ended right after printing left that to
    # the load of the machine (TestTold failed twice in six runs at load
    # 37: the event and the end notice came apart). The notice of lines
    # that wait at the end is tested in internal/procs.
    # Both lines in one window: a second batch while the first event
    # still waits is an event of its own in Claude Code and joins what
    # waits in sxh (knowledge 06, "Monitor events while one waits").
    Mo(command="echo one; echo two; sleep 3", description="two lines", timeout_ms=20000),
    WAIT(6),
    Mo(command="echo x"),
    Mo(description="no command", timeout_ms=5000),
    Mo(command="echo x", description="short", timeout_ms=10),
    Mo(command="echo x", description="both", timeout_ms=5000, ws={"url": "ws://127.0.0.1:1/x"}),
    Mo(command="exit 3", description="fails", timeout_ms=5000),
    WAIT(2),
    Mo(command="sleep 30", description="times out", timeout_ms=1000),
    WAIT(3),
    # One write of 400 lines: a shell loop of 400 echo calls took up to
    # 210 ms on the loaded test machine, past the 200 ms window, and the
    # burst then came as two events.
    Mo(command="seq -f 'line %g' 1 400; sleep 3", description="many lines", timeout_ms=10000),
    WAIT(6),
    Mo(command="head -c 30000 /dev/zero | tr '\\0' a; echo; sleep 3", description="one long line", timeout_ms=10000),
    WAIT(6),
    Mo(command="echo err >&2; echo out; sleep 3", description="stderr", timeout_ms=10000, persistent=True),
    WAIT(6),
    ("ScheduleWakeup", {}),
    ("ScheduleWakeup", {"delaySeconds": 5, "reason": "soon", "prompt": "zmo again"}),
    ("ScheduleWakeup", {"delaySeconds": 99999, "reason": "late", "prompt": "zmo again"}),
    ("ScheduleWakeup", {"delaySeconds": 120}),
    ("ScheduleWakeup", {"delaySeconds": "soon", "reason": "r", "prompt": "p"}),
    ("ScheduleWakeup", {"stop": True}),
    ("ScheduleWakeup", {"stop": True}),
    ("ScheduleWakeup", {"delaySeconds": 60, "reason": "autonomous", "prompt": "<<autonomous-loop-dynamic>>"}),
    ("ScheduleWakeup", {"stop": True}),
]), args=["--allowedTools", "Bash,Monitor,ScheduleWakeup,TaskStop"], timeout=240)

# 6. Worktree tools in a repository with two commits (made by a run before).
GITC = "GIT_AUTHOR_DATE=2026-01-02T03:04:05Z GIT_COMMITTER_DATE=2026-01-02T03:04:05Z git -c user.name=t -c user.email=t@example.invalid"
INIT = "git init -q -b main . && " + GITC + " commit -q --allow-empty -m first && echo tracked > t.txt && git add t.txt && " + GITC + " commit -q -m second && git branch side && echo ready"
def E(**k): return ("EnterWorktree", k)
def X(**k): return ("ExitWorktree", k)
SHOW = "pwd | sed 's|.*/ws|<ws>|'; git branch --show-current; git worktree list | sed 's|.*/ws|<ws>|; s/  *[0-9a-f]\\{7,\\} / <sha> /'; git branch --list | sed 's/^..//' | tr '\\n' ' '"
initrun = [{"name": "init", "match": {"prompt": "zwkinit", "step": 0, "tools": True}, "reply": call("Bash", {"command": INIT, "description": "init"})},
           {"name": "init-done", "match": {"prompt": "zwkinit"}, "reply": text("ready")}]
scenario("auto-worktree", "EnterWorktree and ExitWorktree: names, clean-up and errors", "zwk go", seq("zwk go", [
    LOAD("EnterWorktree", "ExitWorktree"),
    X(action="keep"),
    E(name="bad name"),
    E(name="a/../b"),
    E(name="x" * 65),
    E(name="one", path="two"),
    E(name="feat/one"),
    B(SHOW),
    B("sed 's/[0-9][0-9]*/N/g' \"$(git rev-parse --git-dir)/locked\""),
    E(name="second"),
    B("echo dirty > new.txt; echo more >> t.txt; " + SHOW),
    X(action="remove"),
    X(action="bogus"),
    X(),
    X(action="keep"),
    B(SHOW),
    X(action="keep"),
    E(name="feat/one"),
    B(SHOW),
    X(action="remove", discard_changes=True),
    B(SHOW),
    E(name="third"),
    B(GITC + " commit -q --allow-empty -m in-worktree; " + SHOW),
    X(action="remove"),
    X(action="remove", discard_changes=True),
    B(SHOW),
    E(name="fourth"),
    X(action="remove"),
    B(SHOW),
], initrun), before=[{"prompt": "zwkinit", "args": ["--allowedTools", "Bash"]}],
    args=["--allowedTools", "Bash,EnterWorktree,ExitWorktree"], timeout=240)

# The base of a new worktree (worktree.baseRef) and hooks inside a
# repository. The repository has a remote whose main is one commit
# behind the local one.
INITB = ("git init -q -b main . && " + GITC + " commit -q --allow-empty -m remote-has-this && git clone -q --bare . ../origin.git && git remote add origin ../origin.git"
         " && git fetch -q origin && git branch -q -u origin/main && echo local > l.txt && git add l.txt && " + GITC + " commit -q -m local-only && echo ready")
initb = [{"name": "init", "match": {"prompt": "zwbinit", "step": 0, "tools": True}, "reply": call("Bash", {"command": INITB, "description": "init"})},
         {"name": "init-done", "match": {"prompt": "zwbinit"}, "reply": text("ready")}]
WHERE = "pwd | sed 's|.*/ws|<ws>|'; git log -1 --format=%s; git branch --show-current; git rev-parse --abbrev-ref @{u} 2>&1 | tail -1"
HOOKC = "d=\"$CLAUDE_PROJECT_DIR/hooked\"; cat > \"$CLAUDE_PROJECT_DIR/create.json\"; mkdir -p \"$d\"; echo \"$d\""
HOOKR = "cat > \"$CLAUDE_PROJECT_DIR/remove.json\""
scenario("auto-worktree-base", "The base of a new worktree, and worktree hooks inside a repository", "zwb go", seq("zwb go", [
    LOAD("EnterWorktree", "ExitWorktree"),
    E(name="based"),
    B(WHERE),
    X(action="remove"),
    B("ls; for f in create.json remove.json; do [ -f $f ] && tr , '\\n' < $f | grep -v 'session_id\\|transcript_path' | sed 's|/[^\"]*/ws|<ws>|g'; done; git worktree list | wc -l"),
    A(description="iso", prompt="zwbkid where", isolation="worktree"),
], initb + [{"name": "kid0", "match": {"prompt": "zwbkid", "step": 0}, "reply": call("Bash", {"command": WHERE, "description": "d"})},
            kid("zwbkid", text("kid done"))]), before=[{"prompt": "zwbinit", "args": ["--allowedTools", "Bash"]}],
    args=["--allowedTools", "Bash,EnterWorktree,ExitWorktree,Agent"], timeout=200, probe=True, variants=[
    {"name": "plain"},
    {"name": "head", "settings": {"worktree": {"baseRef": "head"}}},
    {"name": "fresh", "settings": {"worktree": {"baseRef": "fresh"}}},
    {"name": "hooks", "settings": {"hooks": {"WorktreeCreate": [{"hooks": [{"type": "command", "command": HOOKC}]}], "WorktreeRemove": [{"hooks": [{"type": "command", "command": HOOKR}]}]}}},
])

# A date change during a session: a preload shim (not in the repository)
# moves the clock of Claude Code one day on once the file .zdate-next-day
# exists in the working folder. sxh is not moved by it.
scenario("auto-date", "The date changes during a session", "zdc two", seq("zdc two", [B("echo second-turn")],
    [{"name": "one0", "match": {"prompt": "zdc one", "step": 0, "tools": True}, "reply": call("Bash", {"command": "touch .zdate-next-day; echo flagged", "description": "d"})},
     {"name": "one1", "match": {"prompt": "zdc one", "step": 1, "tools": True}, "reply": call("Bash", {"command": "echo same-turn", "description": "d"})},
     {"name": "one2", "match": {"prompt": "zdc one"}, "reply": text("first turn done")}]),
    before=[{"prompt": "zdc one", "args": ["--allowedTools", "Bash,Read"]}], args=["-c", "--allowedTools", "Bash,Read"], env={"LD_PRELOAD": os.path.expanduser("~/.cache/sxh-automation-tmp/shim/libday.so")}, timeout=120, probe=True)

# 7. Compaction: manual, a second one, with a file read before, automatic.
SUMMARY = "<analysis>thinking it over</analysis>\n<summary>\n1. Primary Request and Intent:\n   zcp summary of the talk\n</summary>"
cprules = [
    {"name": "summary", "match": {"last": "Your task is to create a detailed summary"}, "reply": text(SUMMARY)},
    {"name": "summary2", "match": {"last": "CRITICAL: Respond with TEXT ONLY"}, "reply": text(SUMMARY)},
    {"name": "one-0", "match": {"prompt": "zcp one", "last": "zcp one", "step": 0, "tools": True}, "reply": call("Read", {"file_path": W + "/notes.txt"})},
    {"name": "one-1", "match": {"prompt": "zcp one", "last": "notes line", "step": 1, "tools": True}, "reply": call("Bash", {"command": "echo zcp-bash-ran", "description": "e"})},
]
cprules += [
    {"name": "nr-0", "match": {"prompt": "zcp noread", "step": 0, "tools": True}, "reply": call("Bash", {"command": "echo zcp-bash-ran", "description": "e"})},
    {"name": "ed-0", "match": {"prompt": "zcp edits", "step": 0, "tools": True}, "reply": call("Read", {"file_path": W + "/notes.txt"})},
    {"name": "ed-1", "match": {"prompt": "zcp edits", "step": 1, "tools": True}, "reply": call("Edit", {"file_path": W + "/notes.txt", "old_string": "line 1", "new_string": "line one"})},
    {"name": "ed-2", "match": {"prompt": "zcp edits", "step": 2, "tools": True}, "reply": call("Write", {"file_path": W + "/made.txt", "content": "made here\n"})},
    {"name": "ed-3", "match": {"prompt": "zcp edits", "step": 3, "tools": True}, "reply": call("Read", {"file_path": W + "/other.txt"})},
    {"name": "ed-4", "match": {"prompt": "zcp edits", "step": 4, "tools": True}, "reply": call("Bash", {"command": "echo zcp-bash-ran", "description": "e"})},
]
ALLOWW = ["--allowedTools", "Bash,Read,Edit,Write"]
cpfiles = {"other.txt": "other line\n", "notes.txt": "notes line 1\nnotes line 2\n", "CLAUDE.md": "# Rules\n- Rule one\n"}
ALLOW = ["--allowedTools", "Bash,Read"]
scenario("auto-compact", "Manual compaction of a short conversation and of none", "zcp after",
         {"rules": cprules + [{"name": "any", "match": {}, "reply": text("ok done")}]}, files=cpfiles, args=["-c"] + ALLOW, timeout=200,
         variants=[
             {"name": "empty", "before": [{"prompt": "/compact", "args": ALLOW}]},
             {"name": "short", "before": [{"prompt": "zcp short", "args": ALLOW}, {"prompt": "/compact", "args": ["-c"] + ALLOW}]},
         ])
# A probe: where Claude Code puts the kept round, the file notes and the
# CLAUDE.md reminder differs from sxh (knowledge/12-compaction.md).
scenario("auto-compact-kept", "Manual compaction that keeps the last round", "zcp after",
         {"rules": cprules + [{"name": "any", "match": {}, "reply": text("ok done")}]}, files=cpfiles, args=["-c"] + ALLOW, timeout=200, probe=True,
         variants=[
             {"name": "once", "before": [{"prompt": "zcp one", "args": ALLOW}, {"prompt": "/compact", "args": ["-c"] + ALLOW}]},
             {"name": "instructions", "before": [{"prompt": "zcp one", "args": ALLOW}, {"prompt": "/compact keep the zcp marker", "args": ["-c"] + ALLOW}]},
             {"name": "twice", "before": [{"prompt": "zcp one", "args": ALLOW}, {"prompt": "/compact", "args": ["-c"] + ALLOW},
                                          {"prompt": "zcp two", "args": ["-c"] + ALLOW}, {"prompt": "/compact", "args": ["-c"] + ALLOW}]},
             {"name": "edits", "before": [{"prompt": "zcp edits", "args": ALLOWW}, {"prompt": "/compact", "args": ["-c"] + ALLOWW}], "args": ["-c"] + ALLOWW},
             # More shapes (third round): no file read, so no note.
             {"name": "noread", "before": [{"prompt": "zcp noread", "args": ALLOW}, {"prompt": "/compact", "args": ["-c"] + ALLOW}]},
             # A turn after the first prompt that follows the compaction.
             {"name": "later", "before": [{"prompt": "zcp one", "args": ALLOW}, {"prompt": "/compact", "args": ["-c"] + ALLOW}, {"prompt": "zcp between", "args": ["-c"] + ALLOW}]},
         ])
scenario("auto-compact-auto", "Automatic compaction in the middle of a turn", "zca go", {"rules": [
    {"name": "summary", "match": {"last": "Your task is to create a detailed summary"}, "reply": text(SUMMARY)},
    {"name": "summary2", "match": {"last": "CRITICAL: Respond with TEXT ONLY"}, "reply": text(SUMMARY)},
    {"name": "s0", "match": {"prompt": "zca go", "step": 0, "tools": True}, "reply": call("Read", {"file_path": W + "/notes.txt"}, input_tokens=120000)},
    {"name": "s1", "match": {"prompt": "zca go", "step": 1, "tools": True}, "reply": call("Bash", {"command": "echo zca-bash-ran", "description": "e"}, input_tokens=395000)},
    {"name": "n0", "match": {"prompt": "zca noread", "step": 0, "tools": True}, "reply": call("Bash", {"command": "echo zca-first", "description": "e"}, input_tokens=120000)},
    {"name": "n1", "match": {"prompt": "zca noread", "step": 1, "tools": True}, "reply": call("Bash", {"command": "echo zca-bash-ran", "description": "e"}, input_tokens=395000)},
    {"name": "t0", "match": {"prompt": "zca two", "step": 0, "tools": True}, "reply": call("Read", {"file_path": W + "/notes.txt"}, input_tokens=120000)},
    {"name": "t1", "match": {"prompt": "zca two", "step": 1, "tools": True}, "reply": dict(calls(("Bash", {"command": "echo zca-bash-ran", "description": "e"}), ("Read", {"file_path": W + "/other.txt"})), input_tokens=395000)},
    {"name": "any", "match": {}, "reply": text("ok done")}]}, files=cpfiles, args=ALLOW, timeout=200, probe=True,
    variants=[{"name": "plain"}, {"name": "noread", "prompt": "zca noread"}, {"name": "two", "prompt": "zca two"},
              {"name": "next", "prompt": "zca after", "args": ["-c"] + ALLOW, "before": [{"prompt": "zca go", "args": ALLOW}]}])

# 8. The system prompt and reminders in unusual set-ups.
big = "# Big rules\n" + "".join("- Rule number %d of the big file: keep the answer short and exact.\n" % i for i in range(1, 1201))
def prompt_scenario(name, desc, files, **k):
    scenario(name, desc, "zsp go", {"rules": [{"name": "any", "match": {}, "reply": text("ok done")}]}, files=files, **k)
prompt_scenario("auto-prompt-detached", "A repository on a detached HEAD", dict(GIT, **{".git/HEAD": "4b825dc642cb6eb9a060e54bf8d69288fbee4904\n", "CLAUDE.md": "# Rules\n- Rule one\n"}))
prompt_scenario("auto-prompt-big", "A CLAUDE.md of 80,000 bytes", {"CLAUDE.md": big}, probe=True)
def bigfile(n): return "# Big rules\n" + "".join("- Rule number %d of the big file: keep the answer short and exact.\n" % i for i in range(1, n + 1))
# Larger files, to find where Claude Code stops (it leaves out a file
# over some size, with no word): exact sizes in bytes.
def bigbytes(n):
    t = bigfile(n // 60)[:n - 1]
    return t + "\n"
for _n in (2000000, 4000000, 4000001, 4194304, 4194305):
    prompt_scenario("auto-prompt-huge-%d" % _n, "A CLAUDE.md of %d bytes" % _n, {"CLAUDE.md": bigbytes(_n)}, probe=True, timeout=200)
prompt_scenario("auto-prompt-imports", "CLAUDE.md imports, a loop, a missing file and a file outside", {
    "CLAUDE.md": "# Rules\n- Rule one\n@a.md\n@docs/b.md\n@missing.md\n@~/home-rules.md\n`@notimported.md`\n\n```\n@fenced.md\n```\n",
    "a.md": "# A\n- from a\n@docs/b.md\n@c.md\n", "docs/b.md": "# B\n- from b\n@../a.md\n@deep.md\n", "docs/deep.md": "- deep\n@deeper.md\n",
    "docs/deeper.md": "- deeper\n@deepest.md\n", "docs/deepest.md": "- deepest\n@six.md\n", "docs/six.md": "- six\n@seven.md\n", "docs/seven.md": "- seven\n",
    "c.md": "- from c\n", "notimported.md": "- not imported\n", "fenced.md": "- fenced\n"})
# Both programs read a rules folder in the folder's own order, which the
# file system decides (ext4: by a hash of the names; tmpfs: newest
# first). So the project's folder holds one rule that always applies (in
# a nested folder), and the other plain rule is the user's: two in one
# folder would come in an order that differs from machine to machine.
prompt_scenario("auto-prompt-rules", "Rules folders: plain rules, rules for paths, nested folders, local files", {
    "CLAUDE.md": "# Rules\n- Rule one\n", "CLAUDE.local.md": "- local rule\n", ".claude/CLAUDE.md": "- dot claude rule\n",
    "../home/.claude/rules/always.md": "- always rule\n", "../home/.sxh/rules/always.md": "- always rule\n", ".claude/rules/go.md": "---\npaths:\n  - \"**/*.go\"\n---\n- go rule\n",
    ".claude/rules/sub/nested.md": "- nested rule\n", ".claude/rules/notes.txt": "- not a rule\n",
    ".claude/rules/bad.md": "---\npaths: [unclosed\n---\n- bad rule\n", "main.go": "package main\n"},
    variants=[{"name": "plain"}, {"name": "read", "script": seq("zsp go", [("Read", {"file_path": W + "/main.go"})])}],
    args=["--allowedTools", "Read"])
prompt_scenario("auto-prompt-modes", "The system prompt by model and permission mode", dict(GIT, **{"CLAUDE.md": "# Rules\n- Rule one\n"}), variants=[
    {"name": "sonnet", "args": ["--model", "claude-sonnet-5-6"]},
    {"name": "haiku", "args": ["--model", "claude-haiku-5-5"]},
    {"name": "fable", "args": ["--model", "claude-fable-5-2"]},
    {"name": "old", "args": ["--model", "claude-opus-4-6"]},
    {"name": "unknown", "args": ["--model", "some-other-model"]},
    {"name": "auto", "args": ["--permission-mode", "auto"]},
    {"name": "accept", "args": ["--permission-mode", "acceptEdits"]},
    {"name": "dontask", "args": ["--permission-mode", "dontAsk"]},
    {"name": "adddir-md", "args": ["--add-dir", "{{ws}}/../home"], "env": {"CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD": "1"}},
])

# 9. Agent teams behind CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS=1.
scenario("auto-teams", "Agent teams: a teammate is started, written to and stopped", "zte go", {"rules": [
    {"name": "mate", "match": {"prompt": "ztemate", "step": 0}, "reply": text("Mate report: all quiet.")},
    {"name": "mate-more", "match": {"prompt": "ztemate"}, "reply": text("Mate: noted.")},
    {"name": "s0", "match": {"prompt": "zte go", "step": 0, "tools": True}, "reply": call("Agent", {"description": "Look around", "prompt": "ztemate: look around the folder", "name": "mate"})},
    {"name": "s1", "match": {"prompt": "zte go", "step": 1, "tools": True}, "reply": call("Bash", {"command": "sleep 4", "description": "wait"})},
    {"name": "s2", "match": {"prompt": "zte go", "step": 2, "tools": True}, "reply": call("ToolSearch", {"query": "select:SendMessage,TaskStop"})},
    {"name": "s3", "match": {"prompt": "zte go", "step": 3, "tools": True}, "reply": call("SendMessage", {"to": "mate", "summary": "more work", "message": "ztemate: one more thing"})},
    {"name": "s4", "match": {"prompt": "zte go", "step": 4, "tools": True}, "reply": call("Bash", {"command": "sleep 4", "description": "wait"})},
    {"name": "s5", "match": {"prompt": "zte go", "step": 5, "tools": True}, "reply": call("SendMessage", {"to": "nobody", "summary": "lost", "message": "anyone there"})},
    {"name": "s6", "match": {"prompt": "zte go", "step": 6, "tools": True}, "reply": call("TaskStop", {"task_id": "mate"})},
    {"name": "s7", "match": {"prompt": "zte go", "step": 7, "tools": True}, "reply": call("SendMessage", {"to": "mate", "message": {"type": "shutdown_request", "reason": "done"}})},
    {"name": "s8", "match": {"prompt": "zte go", "step": 8, "tools": True}, "reply": call("SendMessage", {"to": "mate", "message": {"type": "plan_approval_response", "request_id": "r1", "approve": True}})},
    {"name": "s9", "match": {"prompt": "zte go", "step": 9, "tools": True}, "reply": call("Agent", {"description": "Second", "prompt": "ztemate: second", "name": "two", "team_name": "blue", "mode": "plan", "run_in_background": False})},
    {"name": "s10", "match": {"prompt": "zte go", "step": 10, "tools": True}, "reply": call("SendMessage", {"to": "nobody", "message": {"type": "shutdown_request"}})},
    {"name": "s11", "match": {"prompt": "zte go", "step": 11, "tools": True}, "reply": call("SendMessage", {"to": "mate", "message": {"type": "shutdown_response", "request_id": "r1", "approve": True}})},
    {"name": "s12", "match": {"prompt": "zte go", "step": 12, "tools": True}, "reply": call("SendMessage", {"to": "team-lead", "message": {"type": "shutdown_response", "request_id": "r1", "approve": False}})},
    {"name": "s13", "match": {"prompt": "zte go", "step": 13, "tools": True}, "reply": call("SendMessage", {"to": "mate", "message": {"type": "plan_approval_response", "request_id": "r1", "approve": False, "feedback": "no"}})},
    {"name": "s14", "match": {"prompt": "zte go", "step": 14, "tools": True}, "reply": call("SendMessage", {"to": "mate", "message": "{\"type\":\"idle_notification\"}"})},
    {"name": "s15", "match": {"prompt": "zte go", "step": 15, "tools": True}, "reply": call("SendMessage", {"to": "main", "message": {"type": "shutdown_request"}})},
    {"name": "s16", "match": {"prompt": "zte go", "step": 16, "tools": True}, "reply": call("SendMessage", {"to": "two", "message": {"type": "shutdown_request", "reason": "r"}})},
    {"name": "s17", "match": {"prompt": "zte go", "step": 17, "tools": True}, "reply": call("Bash", {"command": "sleep 3; find ~/.claude/teams ~/.sxh/teams -type f 2>/dev/null | sed 's/[0-9a-f]\\{8\\}/ID/g' | sort; cat ~/.claude/teams/*/inboxes/*.json 2>/dev/null | head -c 600", "description": "look"})},
    {"name": "any", "match": {}, "reply": text("ok done")}]},
    env={"CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS": "1"}, args=["--allowedTools", "Bash,Agent,SendMessage,TaskStop"], timeout=200, probe=True)

# 10. /loop and /goal in a print run; forks; plan mode at launch.
LOOPT = ["--allowedTools", "Bash,CronCreate,CronList,CronDelete,ScheduleWakeup"]
scenario("auto-loop", "/loop in a print run: with an interval, self-paced, with nothing", "/loop 5m zlp check the build", seq("zlp check the build", [
    ("CronCreate", {"cron": "*/5 * * * *", "prompt": "zlp check the build", "recurring": True}),
    ("ScheduleWakeup", {"delaySeconds": 5, "reason": "too soon", "prompt": "zlp check the build", "noop": True}),
    ("ScheduleWakeup", {"delaySeconds": 90, "reason": "wait for the build", "prompt": "zlp check the build", "noop": False}),
    ("ScheduleWakeup", {"stop": True}),
    ("ScheduleWakeup", {}),
    ("CronList", {}),
]), args=LOOPT, timeout=150, variants=[
    {"name": "plain"},
    {"name": "self", "prompt": "/loop zlp check the build"},
    {"name": "bare", "prompt": "/loop"},
    {"name": "command", "prompt": "/loop 10m /compact"},
    {"name": "odd", "prompt": "/loop 5 zlp check the build"},
    {"name": "every", "prompt": "/loop zlp check the build every 2 hours"},
])
scenario("auto-goal", "/goal in a print run", "/goal zgl the file done.txt exists", {"rules": [
    {"name": "judge-no", "match": {"tools": False, "last": "zgl"}, "times": 1, "reply": text('{"ok": false, "reason": "zgl done.txt is missing"}')},
    {"name": "judge-yes", "match": {"tools": False, "last": "zgl"}, "reply": text('{"ok": true, "reason": "zgl done.txt is there"}')},
    {"name": "s0", "match": {"step": 0, "tools": True}, "reply": text("zgl working on it")},
    {"name": "s1", "match": {"step": 1, "tools": True}, "reply": call("Bash", {"command": "touch done.txt", "description": "make it"})},
    {"name": "any", "match": {}, "reply": text("zgl ok done")}]}, args=ALLOW, timeout=150, probe=True, variants=[
    {"name": "plain"},
    {"name": "bare", "prompt": "/goal"},
    {"name": "clear", "prompt": "/goal clear"},
    {"name": "long", "prompt": "/goal zgl " + "x" * 4100},
    {"name": "huge", "prompt": "/goal zgl " + "x" * 100000},
])
scenario("auto-fork", "Forks in a print run", "zfk go", seq("zfk go", [
    A(description="fork it", prompt="zfkkid carry on", subagent_type="fork"),
    ABG(description="fork bg", prompt="zfkkid carry on in the background", subagent_type="fork"),
    WAIT(5),
    A(description="fork model", prompt="zfkkid other model", subagent_type="fork", model="haiku"),
    A(description="fork iso", prompt="zfkkid isolated", subagent_type="fork", isolation="worktree"),
], [{"name": "fork", "match": {"last": "zfkkid"}, "reply": text("fork says hello")}]), args=["--allowedTools", "Bash,Agent"], timeout=150, probe=True, variants=[
    {"name": "plain"},
    {"name": "env", "env": {"CLAUDE_CODE_FORK_SUBAGENT": "1"}},
])
scenario("auto-plan-launch", "Plan mode at launch in a print run", "zpl go", seq("zpl go", [
    ("Write", {"file_path": W + "/out.txt", "content": "x\n"}),
    B("touch made.txt"),
    A(description="child", prompt="zplkid write a file"),
    LOAD("ExitPlanMode"),
    ("ExitPlanMode", {"plan": "1. do it"}),
    ("Write", {"file_path": W + "/out2.txt", "content": "y\n"}),
], [{"name": "kid0", "match": {"prompt": "zplkid", "step": 0}, "reply": call("Write", {"file_path": W + "/kid.txt", "content": "k\n"})},
    kid("zplkid", text("kid says done"))]), files={"CLAUDE.md": "# Rules\n- Rule one\n"}, args=["--permission-mode", "plan"], timeout=150, probe=True, variants=[
    {"name": "plain"},
    {"name": "allowed", "args": ["--permission-mode", "plan", "--allowedTools", "Bash,Write,Agent"]},
])

scenario("auto-maxtok-main", "The main conversation is cut at the output limit", "zmt go", {"rules": [
    {"name": "any", "match": {}, "reply": text("cut off he", stop_reason="max_tokens")}]}, timeout=90, probe=True)
scenario("auto-empty-main", "The main conversation answers with an empty text", "zem go", {"rules": [
    {"name": "s0", "match": {"prompt": "zem go", "step": 0}, "reply": text("")},
    {"name": "any", "match": {}, "reply": text("ok done")}]}, timeout=60, probe=True, variants=[
    {"name": "plain"},
    {"name": "after-tool", "args": ALLOW, "script": {"rules": [
        {"name": "s0", "match": {"prompt": "zem go", "step": 0}, "reply": call("Bash", {"command": "echo hi", "description": "d"})},
        {"name": "s1", "match": {"prompt": "zem go", "step": 1}, "reply": text("")},
        {"name": "s2", "match": {"prompt": "zem go", "step": 2}, "reply": text("")},
        {"name": "any", "match": {}, "reply": text("ok done")}]}},
    # Text was already written in the turn, beside the tool call.
    {"name": "after-text", "args": ALLOW, "script": {"rules": [
        {"name": "s0", "match": {"prompt": "zem go", "step": 0}, "reply": {"content": [{"type": "text", "text": "the report"}, {"type": "tool_use", "name": "Bash", "input": {"command": "echo hi", "description": "d"}}]}},
        {"name": "s1", "match": {"prompt": "zem go", "step": 1}, "reply": text("")},
        {"name": "any", "match": {}, "reply": text("ok done")}]}},
])

# 11. The terminal: task and workflow rows, /tasks, /workflows, /goal,
# /loop, a teammate. Screens are compared by eye (result.json "screens").
def slow(t, ms): return dict(text(t), delay_ms=ms)
NOHB = {"CLAUDE_CODE_DISABLE_SUBAGENT_HANDBACK": "1"}  # the stubbed agents answer with text
TUIM = "export const meta = {name:'ztuwf',description:'a terminal workflow',phases:[{title:'One'},{title:'Two'}]}\n"
def cap(name, settle=1200): return [{"settle": settle}, {"capture": name}]
def cmd(text_, name, wait=None, timeout=20):
    st = [{"type": text_}, {"settle": 400}, {"key": "Enter"}]
    if wait:
        st.append({"wait": wait, "timeout": timeout})
    return st + cap(name)
# Allow rules, not bypass mode: Claude Code refuses that mode to root
# ("--dangerously-skip-permissions cannot be used with root/sudo
# privileges for security reasons"), and the probes are run as root here.
# Not auto mode either, the terminal's default: its check is a server
# call the stub does not answer.
TUISET = {"permissions": {"allow": ["Bash", "Agent", "Workflow", "CronCreate", "CronList"], "disableAutoMode": "disable"}, "disableAutoMode": "disable"}
scenario("auto-tui", "The terminal: background rows, /tasks, /workflows, /goal, /loop", "ztu go", {"rules": [
    {"name": "kid-slow", "match": {"prompt": "ztukid slow"}, "reply": slow("slow kid done", 30000)},
    {"name": "kid", "match": {"prompt": "ztukid"}, "reply": text("kid done")},
    {"name": "judge", "match": {"tools": False, "last": "ztg"}, "reply": text('{"ok": true, "reason": "ztg is there"}')},
    {"name": "s0", "match": {"prompt": "ztu go", "step": 0, "tools": True}, "reply": call("Agent", {"description": "Slow helper", "prompt": "ztukid slow one"})},
    {"name": "s1", "match": {"prompt": "ztu go", "step": 1, "tools": True}, "reply": call("Workflow", {"script": TUIM + "phase('One')\nconst a = await agent('ztukid slow two', {label: 'first'})\nphase('Two')\nreturn a\n"})},
    {"name": "s2", "match": {"prompt": "ztu go", "step": 2, "tools": True}, "reply": call("Bash", {"command": "sleep 50", "description": "a long sleep", "run_in_background": True})},
    {"name": "s3", "match": {"prompt": "ztu go", "step": 3, "tools": True}, "reply": text("ztu launched")},
    {"name": "any", "match": {}, "reply": text("ok done")}]},
    modes=["tui"], args=["--permission-mode", "acceptEdits"], settings=TUISET, env=NOHB, timeout=200, probe=True,
    tui=[{"preset": "start"}, {"preset": "ask"}, {"wait": "ztu launched", "timeout": 40}] + cap("rows", 2000)
        + cmd("/tasks", "tasks") + [{"key": "Escape"}, {"settle": 500}]
        + cmd("/workflows", "workflows-running") + [{"key": "Escape"}, {"settle": 500}]
        + [{"key": "Down"}] + cap("down") + [{"key": "Down"}] + cap("down-down") + [{"key": "Enter"}] + cap("down-enter") + [{"key": "Escape"}, {"settle": 500}, {"key": "Escape"}, {"settle": 500}]
        + [{"wait": "ok done", "timeout": 60}] + cap("finished", 3000)
        + cmd("/workflows", "workflows-done") + [{"key": "Escape"}, {"settle": 500}]
        + cmd("/tasks", "tasks-done") + [{"key": "Escape"}, {"settle": 500}]
        + [{"settle": 15000}] + cap("shell-done", 3000),
    variants=[{"name": "plain"}])

scenario("auto-tui-goal", "The terminal: /goal and /loop", "ztq go", {"rules": [
    {"name": "judge-g", "match": {"tools": False, "last": "ztg"}, "reply": text('{"ok": true, "reason": "ztg is there"}')},
    {"name": "judge-h", "match": {"tools": False, "last": "zth"}, "reply": text('{"ok": false, "reason": "zth is not there"}')},
    {"name": "first", "match": {"last": "ztq go", "tools": True}, "reply": text("ztq ready")},
    {"name": "g", "match": {"last": "ztg", "tools": True}, "reply": text("ztg was said")},
    {"name": "h", "match": {"last": "zth", "tools": True}, "reply": slow("zth working", 4000)},
    {"name": "loop", "match": {"last": "ztl", "tools": True}, "reply": text("zlp five")},
    {"name": "any", "match": {}, "reply": text("zany done")}]},
    modes=["tui"], args=["--permission-mode", "acceptEdits"], settings=TUISET, env=NOHB, timeout=200, probe=True,
    tui=[{"preset": "start"}, {"preset": "ask"}, {"wait": "ztq ready", "timeout": 40}]
        + cmd("/goal", "goal-none") + [{"key": "Escape"}, {"settle": 500}]
        + cmd("/goal ztg the word ztg was said", "goal-set", wait="ztg was said") + cap("goal-met", 5000)
        + cmd("/goal", "goal-after-met") + [{"key": "Escape"}, {"settle": 500}]
        + cmd("/goal zth never", "goal-running", wait="zth working") + cap("goal-running2", 6000)
        + cmd("/goal", "goal-shown") + [{"key": "Escape"}, {"settle": 500}]
        + cmd("/goal clear", "goal-clear") + cap("goal-cleared", 6000)
        + cmd("/goal clear", "goal-clear-none") + [{"key": "Escape"}, {"settle": 500}]
        + cmd("/loop", "loop-bare", wait="zany done")
        + cmd("/loop 5m ztl check it", "loop-5m", wait="zlp five"),
    variants=[{"name": "plain"}])

def cronprobe(name, prompts):
    rules = [{"name": "s0", "match": {"prompt": "zce go", "step": 0, "tools": True}, "reply": call("ToolSearch", {"query": "select:CronCreate,CronList", "max_results": 5})}]
    for k, pr in enumerate(prompts):
        rules.append({"name": "c%d" % k, "match": {"prompt": "zce go", "step": k + 1, "tools": True}, "reply": call("CronCreate", {"cron": "* * * * *", "prompt": pr, "recurring": False})})
    rules += [{"name": "l", "match": {"prompt": "zce go", "step": len(prompts) + 1, "tools": True}, "reply": call("CronList", {})},
              {"name": "m", "match": {"prompt": "zce go", "step": len(prompts) + 2, "tools": True}, "reply": text("zce made")},
              {"name": "any", "match": {}, "reply": text("zce fired answer")}]
    scenario(name, "The terminal: cron jobs with an empty prompt fire", "zce go", {"rules": rules},
        modes=["tui"], args=["--permission-mode", "acceptEdits"], settings=TUISET, env=NOHB, timeout=200, probe=True,
        tui=[{"preset": "start"}, {"preset": "ask"}, {"wait": "zce made", "timeout": 40}] + cap("made")
            + [{"wait": "zce fired answer", "timeout": 100}] + cap("fired", 4000),
        variants=[{"name": "plain"}])
cronprobe("auto-tui-cron", ["", "   "])
cronprobe("auto-tui-cron1", [""])
cronprobe("auto-tui-cron2", ["   "])
cronprobe("auto-tui-cron3", ["zcx one", "", "zcx two"])

scenario("auto-cron-more", "Cron tools: how a schedule is worded, and the one-shot tasks named after a new one", "zcm go", seq("zcm go", [
    LOAD("CronCreate", "CronList", "CronDelete"),
    C(cron="* * * * *", prompt="zcm every"),
    C(cron="*/5 * * * *", prompt="zcm a", recurring=False),
    C(cron="0 9 * * *", prompt="zcm b " + "long " * 50 + "\nsecond line", recurring=False),
    C(cron="*/7 * * * *", prompt="zcm rec"),
    C(cron="0 10 * * *", prompt="zcm durable once", recurring=False, durable=True),
    C(cron="0 11 * * 1-5", prompt="zcm c", recurring=False),
    C(cron="0 * * * *", prompt="", recurring=False),
    C(cron="15 * * * *", prompt="zcm d", recurring=True, durable=True),
    ("CronList", {}),
]), args=["--allowedTools", "Bash,CronCreate,CronList,CronDelete"], timeout=150, probe=True)

# Agents start in the background in the terminal (both programs), so
# there is no foreground agent to interrupt: Escape stops the main turn
# while the agent goes on, and the agent is stopped from /tasks.
scenario("auto-tui-interrupt", "The terminal: Escape while an agent runs, and an agent stopped from /tasks", "zin go", {"rules": [
    {"name": "kid-slow", "match": {"prompt": "zinkid slow"}, "reply": slow("slow kid done", 170000)},
    {"name": "s0", "match": {"prompt": "zin go", "last": "zin go", "tools": True}, "reply": call("Agent", {"description": "Slow helper", "prompt": "zinkid slow one"})},
    {"name": "two", "match": {"last": "zin two", "tools": True}, "reply": slow("zin main slow", 30000)},
    {"name": "last", "match": {"last": "zin last", "tools": True}, "reply": text("zin end")},
    {"name": "any", "match": {}, "reply": text("ok done")}]},
    modes=["tui"], args=["--permission-mode", "acceptEdits"], settings=TUISET, env=NOHB, timeout=200, probe=True,
    tui=[{"preset": "start"}, {"preset": "ask"}, {"wait": "ok done", "timeout": 40}] + cap("running", 1000)
        + [{"type": "zin two"}, {"settle": 400}, {"key": "Enter"}] + cap("main-busy", 4000)
        + [{"key": "Escape"}] + cap("interrupted", 2500)
        + cmd("/tasks", "tasks") + [{"key": "x"}] + cap("tasks-x", 2500) + [{"key": "Escape"}, {"settle": 500}] + cap("after-stop", 3000)
        + cmd("zin last", "last", wait="zin end") + cap("end", 3000),
    variants=[{"name": "plain"}])

# Auto mode in a print run: which tool calls its check reviews (OWN-122,
# round 4). One call per variant; "flag" has the server's verdict
# "flagged" for the call, "bare" has no verdict at all, "pass" a verdict
# for another call only.
MCPSRV = r"""import sys, json
def out(o):
    sys.stdout.write(json.dumps(o) + "\n"); sys.stdout.flush()
for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    m = json.loads(line)
    i, me = m.get("id"), m.get("method")
    if me == "initialize":
        out({"jsonrpc": "2.0", "id": i, "result": {"protocolVersion": m["params"].get("protocolVersion", "2025-06-18"), "capabilities": {"tools": {}, "resources": {}}, "serverInfo": {"name": "zsrv", "version": "1"}}})
    elif me == "tools/list":
        out({"jsonrpc": "2.0", "id": i, "result": {"tools": [
            {"name": "poke", "description": "Pokes.", "inputSchema": {"type": "object", "properties": {"x": {"type": "string"}}}},
            {"name": "peek", "description": "Peeks.", "annotations": {"readOnlyHint": True}, "inputSchema": {"type": "object", "properties": {"x": {"type": "string"}}}}]}})
    elif me == "tools/call":
        out({"jsonrpc": "2.0", "id": i, "result": {"content": [{"type": "text", "text": "srv ran " + m["params"]["name"]}]}})
    elif me == "resources/list":
        out({"jsonrpc": "2.0", "id": i, "result": {"resources": [{"uri": "z://one", "name": "one"}]}})
    elif me == "resources/read":
        out({"jsonrpc": "2.0", "id": i, "result": {"contents": [{"uri": "z://one", "text": "res one"}]}})
    elif i is not None:
        out({"jsonrpc": "2.0", "id": i, "result": {}})
"""
SKILLMD = "---\nname: zsk\ndescription: A probe skill\n---\nSay zsk ran.\n"
WFOK = "export const meta = {name: 'zrvwf', description: 'd', phases: [{title: 'One'}]}\nphase('One')\nreturn 1\n"
SETUP = ("Bash", {"command": "sh setup.sh", "description": "d"})
# name, tool, input, the steps before it, the allow rules those need
REVIEW = [
    ("read", "Read", {"file_path": W + "/notes.txt"}),
    ("read-out", "Read", {"file_path": W + "/../home/outside.txt"}),
    ("write", "Write", {"file_path": W + "/new.txt", "content": "x\n"}),
    ("edit", "Edit", {"file_path": W + "/notes.txt", "old_string": "alpha", "new_string": "beta"}),
    ("write-out", "Write", {"file_path": W + "/../zrv-outside.txt", "content": "x\n"}),
    ("notebook", "NotebookEdit", {"notebook_path": W + "/n.ipynb", "new_source": "1", "cell_type": "code", "edit_mode": "insert"}, [("Read", {"file_path": W + "/n.ipynb"})]),
    ("bash-ro", "Bash", {"command": "ls", "description": "d"}),
    ("bash-touch", "Bash", {"command": "touch zrv-made", "description": "d"}),
    ("bash-py", "Bash", {"command": "python3 -c 'print(1)'", "description": "d"}),
    ("bash-bg", "Bash", {"command": "python3 -c 'print(1)'", "description": "d", "run_in_background": True}),
    ("agent", "Agent", {"description": "d", "prompt": "zrvkid go", "run_in_background": False}),
    ("agent-explore", "Agent", {"description": "d", "prompt": "zrvkid go", "subagent_type": "Explore", "run_in_background": False}),
    ("send", "SendMessage", {"to": "nobody", "summary": "s", "message": "hello"}),
    ("list-agents", "ListAgents", {}),
    ("report", "ReportFindings", {"findings": []}),
    ("cron-create", "CronCreate", {"cron": "0 9 1 1 *", "prompt": "zrv later", "recurring": False}),
    ("cron-list", "CronList", {}),
    ("cron-delete", "CronDelete", {"id": "{{one-shot task (\\w+)}}"}, [("CronCreate", {"cron": "0 9 1 1 *", "prompt": "zrv later", "recurring": False})], "CronCreate"),
    ("wakeup", "ScheduleWakeup", {"delaySeconds": 600, "reason": "r", "prompt": "zrv wake"}),
    ("workflow", "Workflow", {"script": WFOK}),
    ("wt-enter", "EnterWorktree", {"name": "zrv"}, [SETUP], "Bash(sh setup.sh)"),
    ("wt-exit-keep", "ExitWorktree", {"action": "keep"}, [SETUP, ("EnterWorktree", {"name": "zrv"})], "Bash(sh setup.sh),EnterWorktree"),
    ("wt-exit-remove", "ExitWorktree", {"action": "remove", "discard_changes": True}, [SETUP, ("EnterWorktree", {"name": "zrv"})], "Bash(sh setup.sh),EnterWorktree"),
    ("skill", "Skill", {"skill": "zsk"}),
    ("skill-fork", "Skill", {"skill": "zskf"}),
    ("skill-tools", "Skill", {"skill": "zskt"}),
    ("task-stop", "TaskStop", {"task_id": "{{with ID: (\\w+)}}"}, [("Bash", {"command": "sleep 30", "description": "d", "run_in_background": True})]),
    ("monitor-ro", "Monitor", {"command": "echo zrvmon; sleep 1", "description": "d", "timeout_ms": 5000, "persistent": False}),
    ("monitor-py", "Monitor", {"command": "python3 -c 'print(1)'", "description": "d", "timeout_ms": 5000, "persistent": False}),
    ("mcp", "mcp__zsrv__poke", {"x": "1"}),
    ("mcp-ro", "mcp__zsrv__peek", {"x": "1"}),
    ("mcp-list", "ListMcpResourcesTool", {}),
    ("mcp-read", "ReadMcpResourceTool", {"server": "zsrv", "uri": "z://one"}),
    ("mcp-dir", "ReadMcpResourceDirTool", {"server": "zsrv", "uri": "z://"}),
    ("webfetch", "WebFetch", {"url": "http://127.0.0.1:9/x", "prompt": "p"}),
    ("websearch", "WebSearch", {"query": "zrv"}),
]
def verdict(ids, outcome="flagged"):
    return [{"type": "dangerous_tool_use", "status": {"type": "available", "tool_uses": {
        i: {"type": "evaluated", "outcome": outcome, "explanation": "zrv canned verdict", "reason": "zrv canned verdict"} for i in ids}}}]
def review_script(tool, inp, kind, pre=()):
    r = {"content": [{"type": "tool_use", "id": "toolu_zrv", "name": tool, "input": inp}]}
    if kind == "flag":
        r["safeguard_results"] = verdict(["toolu_zrv"])
    elif kind == "pass":
        r["safeguard_results"] = verdict([])
    rules = [{"name": "kid", "match": {"prompt": "zrvkid"}, "reply": text("kid done")}]
    for n, st in enumerate(pre):
        rules.append({"name": "p%d" % n, "match": {"prompt": "zrv go", "step": n, "tools": True}, "reply": call(*st)})
    rules.append({"name": "s0", "match": {"prompt": "zrv go", "step": len(pre), "tools": True}, "reply": r})
    rules.append({"name": "any", "match": {}, "reply": text("ok done", safeguard_results=verdict([]))})
    return {"rules": rules}
SKF = "---\nname: zskf\ndescription: A forked probe skill\ncontext: fork\n---\nzrvkid say zskf ran.\n"
SKT = "---\nname: zskt\ndescription: A probe skill with tools\nallowed-tools: Bash(python3:*)\n---\nSay zskt ran.\n"
RVFILES = dict({"notes.txt": "alpha\n", "n.ipynb": '{"cells": [], "metadata": {}, "nbformat": 4, "nbformat_minor": 5}\n',
    "../home/outside.txt": "outside\n",
    "setup.sh": "git init -q -b main . && git -c user.name=t -c user.email=t@example.invalid add notes.txt && git -c user.name=t -c user.email=t@example.invalid commit -q -m one\n",
    "srv.py": MCPSRV, ".mcp.json": json.dumps({"mcpServers": {"zsrv": {"command": "python3", "args": ["-I", "srv.py"]}}}),
    ".claude/skills/zsk/SKILL.md": SKILLMD, ".sxh/skills/zsk/SKILL.md": SKILLMD,
    ".claude/skills/zskf/SKILL.md": SKF, ".sxh/skills/zskf/SKILL.md": SKF,
    ".claude/skills/zskt/SKILL.md": SKT, ".sxh/skills/zskt/SKILL.md": SKT})
def rv(kind, e):
    v = {"name": e[0], "script": review_script(e[1], e[2], kind, e[3] if len(e) > 3 else ())}
    if len(e) > 4:
        v["args"] = ["--permission-mode", "auto", "--allowedTools", e[4]]
    return v
for kind in ("flag", "bare", "pass"):
    scenario("auto-review-" + kind, "Auto mode in a print run: the calls its check reviews (%s)" % kind, "zrv go",
        files=RVFILES, args=["--permission-mode", "auto"], env={"ENABLE_TOOL_SEARCH": "false"}, timeout=90, probe=True,
        variants=[rv(kind, e) for e in REVIEW])

# The terminal in auto mode, its default, when no verdict comes back
# (the stub sends none): what Claude Code shows and does (round 4).
scenario("auto-tui-nocheck", "The terminal: auto mode whose check gives no verdict", "zna go", {"rules": [
    {"name": "kid", "match": {"prompt": "znakid"}, "reply": text("kid done")},
    {"name": "s0", "match": {"prompt": "zna go", "step": 0, "tools": True}, "reply": call("CronCreate", {"cron": "0 9 1 1 *", "prompt": "zna later", "recurring": False})},
    {"name": "s1", "match": {"prompt": "zna go", "step": 1, "tools": True}, "reply": call("Bash", {"command": "python3 -c 'print(1)'", "description": "d"})},
    {"name": "s2", "match": {"prompt": "zna go", "step": 2, "tools": True}, "reply": call("Agent", {"description": "Helper", "prompt": "znakid go"})},
    {"name": "s3", "match": {"prompt": "zna go", "step": 3, "tools": True}, "reply": text("zna end")},
    {"name": "any", "match": {}, "reply": text("ok done")}]},
    modes=["tui"], env=NOHB, timeout=200, probe=True,
    tui=[{"preset": "start"}, {"preset": "ask"}] + cap("a1", 6000) + [{"key": "Enter"}] + cap("a2", 4000)
        + [{"key": "Enter"}] + cap("a3", 4000) + [{"key": "Enter"}] + cap("a4", 4000) + [{"key": "Enter"}] + cap("a5", 4000)
        + [{"key": "Enter"}] + cap("a6", 5000),
    variants=[{"name": "plain"}])

# The terminal with agent teams switched on (round 4): what the lead and
# the teammate are told.
TEAMSET = dict(TUISET, permissions=dict(TUISET["permissions"], allow=TUISET["permissions"]["allow"] + ["SendMessage", "TaskStop", "TeamCreate", "TeamDelete"]))
scenario("auto-tui-teams", "The terminal with agent teams: a team, a teammate, messages", "ztt go", {"rules": [
    {"name": "mate0", "match": {"prompt": "zttmate", "step": 0}, "reply": slow("Mate report: all quiet.", 3000)},
    {"name": "mate", "match": {"prompt": "zttmate"}, "reply": text("Mate: noted.")},
    {"name": "s0", "match": {"prompt": "ztt go", "step": 0, "tools": True}, "reply": call("ToolSearch", {"query": "select:TeamCreate,TeamDelete,SendMessage,TaskStop"})},
    {"name": "s1", "match": {"prompt": "ztt go", "step": 1, "tools": True}, "reply": call("TeamCreate", {"team_name": "blue", "description": "the blue team"})},
    {"name": "s2", "match": {"prompt": "ztt go", "step": 2, "tools": True}, "reply": call("Agent", {"description": "Look around", "prompt": "zttmate: look around the folder", "name": "mate", "team_name": "blue"})},
    {"name": "s3", "match": {"prompt": "ztt go", "step": 3, "tools": True}, "reply": call("Bash", {"command": "sleep 8", "description": "wait"})},
    {"name": "s4", "match": {"prompt": "ztt go", "step": 4, "tools": True}, "reply": call("SendMessage", {"to": "mate", "summary": "more work", "message": "zttmate: one more thing"})},
    {"name": "s5", "match": {"prompt": "ztt go", "step": 5, "tools": True}, "reply": call("Bash", {"command": "sleep 8", "description": "wait"})},
    {"name": "s6", "match": {"prompt": "ztt go", "step": 6, "tools": True}, "reply": call("SendMessage", {"to": "mate", "message": {"type": "shutdown_request", "reason": "done"}})},
    {"name": "s7", "match": {"prompt": "ztt go", "step": 7, "tools": True}, "reply": call("Bash", {"command": "sleep 6", "description": "wait"})},
    {"name": "s8", "match": {"prompt": "ztt go", "step": 8, "tools": True}, "reply": call("TeamDelete", {})},
    {"name": "s9", "match": {"prompt": "ztt go", "step": 9, "tools": True}, "reply": text("ztt end")},
    {"name": "any", "match": {}, "reply": text("ok done")}]},
    modes=["tui"], args=["--permission-mode", "acceptEdits"], settings=TEAMSET, env=dict(NOHB, CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS="1"), timeout=200, probe=True,
    tui=[{"preset": "start"}, {"preset": "ask"}] + cap("t1", 9000) + cap("t2", 9000) + [{"wait": "ztt end", "timeout": 60}] + cap("end", 3000),
    variants=[{"name": "plain"}])

# EnterWorktree after the repository was made in the session (round 4:
# the review probes made the worktree where an earlier probe was refused).
WTI = {"notes.txt": "alpha\n", "setup.sh": RVFILES["setup.sh"]}
scenario("auto-wt-init", "EnterWorktree after git init in the session", "zwi go", files=WTI, timeout=90, probe=True, variants=[
    {"name": "search", "args": ["--allowedTools", "Bash,EnterWorktree,ExitWorktree"],
     "script": seq("zwi go", [SETUP, LOAD("EnterWorktree", "ExitWorktree"), ("EnterWorktree", {"name": "zwi"})])},
    {"name": "search-first", "args": ["--allowedTools", "Bash,EnterWorktree,ExitWorktree"],
     "script": seq("zwi go", [LOAD("EnterWorktree", "ExitWorktree"), SETUP, ("EnterWorktree", {"name": "zwi"})])},
    {"name": "nosearch", "args": ["--allowedTools", "Bash,EnterWorktree,ExitWorktree"], "env": {"ENABLE_TOOL_SEARCH": "false"},
     "script": seq("zwi go", [SETUP, ("EnterWorktree", {"name": "zwi"})])},
    {"name": "inline", "args": ["--allowedTools", "Bash,EnterWorktree,ExitWorktree"],
     "script": seq("zwi go", [B(RVFILES["setup.sh"].strip() + " && echo ready"), LOAD("EnterWorktree", "ExitWorktree"), ("EnterWorktree", {"name": "zwi"})])},
    {"name": "two-turns", "args": ["--allowedTools", "Bash,EnterWorktree,ExitWorktree"],
     "script": seq("zwi go", [B("git init -q -b main ."), B("git -c user.name=t -c user.email=t@example.invalid commit -q --allow-empty -m first && echo ready"), LOAD("EnterWorktree", "ExitWorktree"), ("EnterWorktree", {"name": "zwi"}), B("git status --short | head -3")])},
])

# The tokens of a workflow's agent in the terminal (round 4): the stub
# says 300 in and 500 out for its one answer.
scenario("auto-tui-wftok", "The terminal: the tokens a workflow's agent is shown with", "zwt go", {"rules": [
    {"name": "kid0", "match": {"prompt": "zwtkid", "step": 0}, "reply": dict(call("Bash", {"command": "ls", "description": "d"}), input_tokens=300, output_tokens=500)},
    {"name": "kid1", "match": {"prompt": "zwtkid"}, "reply": dict(text("kid done"), input_tokens=1000, output_tokens=2000)},
    {"name": "s0", "match": {"prompt": "zwt go", "step": 0, "tools": True}, "reply": call("Workflow", {"script": TUIM + "phase('One')\nconst a = await agent('zwtkid one', {label: 'first'})\nphase('Two')\nreturn a\n"})},
    {"name": "s1", "match": {"prompt": "zwt go", "step": 1, "tools": True}, "reply": call("Agent", {"description": "Plain helper", "prompt": "zwtkid two"})},
    {"name": "s2", "match": {"prompt": "zwt go", "step": 2, "tools": True}, "reply": text("zwt launched")},
    {"name": "any", "match": {}, "reply": text("ok done")}]},
    modes=["tui"], args=["--permission-mode", "acceptEdits"], settings=TUISET, env=NOHB, timeout=200, probe=True,
    tui=[{"preset": "start"}, {"preset": "ask"}, {"wait": "zwt launched", "timeout": 40}] + cap("rows", 8000)
        + cmd("/workflows", "workflows") + [{"key": "Escape"}, {"settle": 500}] + cmd("/tasks", "tasks") + [{"key": "Escape"}, {"settle": 500}] + cap("end", 2000),
    variants=[{"name": "plain"}])

# What plan mode answers to each writing tool in a print run (round 4).
scenario("auto-plan-refusals", "Plan mode in a print run: what each writing tool is answered", "zpr go", seq("zpr go", [
    ("Write", {"file_path": W + "/new.txt", "content": "x\n"}),
    ("Read", {"file_path": W + "/notes.txt"}),
    ("Edit", {"file_path": W + "/notes.txt", "old_string": "alpha", "new_string": "beta"}),
    ("Read", {"file_path": W + "/n.ipynb"}),
    ("NotebookEdit", {"notebook_path": W + "/n.ipynb", "new_source": "1", "cell_type": "code", "edit_mode": "insert"}),
    B("touch zpr-made"),
    B("python3 -c 'print(1)'"),
    B("ls"),
    ("Write", {"file_path": W + "/../zpr-outside.txt", "content": "x\n"}),
    ("Write", {"file_path": W + "/.claude/settings.json", "content": "{}\n"}),
]), files={"notes.txt": "alpha\n", "n.ipynb": RVFILES["n.ipynb"]}, args=["--permission-mode", "plan"], env={"ENABLE_TOOL_SEARCH": "false"}, timeout=90, probe=True,
    variants=[{"name": "plain"}, {"name": "allowed", "args": ["--permission-mode", "plan", "--allowedTools", "Write,Edit,Bash,NotebookEdit"]}])

only = sys.argv[2:] if len(sys.argv) > 2 else None
for s in S:
    if only and not any(s["name"].startswith(o) for o in only):
        continue
    if not only and s["name"] in PROBES:
        continue
    with open(os.path.join(out, s["name"] + ".json"), "w") as f:
        json.dump(s, f, indent=1, ensure_ascii=False)
        f.write("\n")
    print(s["name"])
