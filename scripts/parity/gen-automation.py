#!/usr/bin/env python3
# Generates the "told" scenarios of the automation area (OWN-122, second
# round): tests/parity/told/auto-*.json. What the parent and the child
# models are told about subagents, workflows, schedules, tasks, worktrees,
# compaction and the system prompt in unusual set-ups.
#
#   python3 -I scripts/parity/gen-automation.py tests/parity/told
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
    children) come first."""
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
def scenario(name, desc, prompt, script=None, **k):
    s = dict({"name": name, "description": desc, "prompt": prompt, "modes": ["text"]}, **k)
    if script is not None:
        s["script"] = script
    S.append(s)

A = lambda **k: ("Agent", k)

# 1. The Agent tool's inputs and errors.
scenario("auto-agent-inputs", "The Agent tool: inputs it refuses", "zai go", seq("zai go", [
    A(),
    A(description="only a description"),
    A(prompt="zaikid only a prompt"),
    A(description="d", prompt="zaikid p", subagent_type="nosuch"),
    A(description="d", prompt="zaikid p", subagent_type="explore"),
    A(description="d", prompt="zaikid p", model="bogus"),
    A(description="d", prompt="zaikid p", isolation="bogus"),
    A(description="d", prompt="zaikid p", isolation="worktree"),
    A(description="", prompt=""),
    A(description=5, prompt=["a"]),
    A(description="d", prompt="zaikid p", run_in_background="yes"),
    A(description="d", prompt="zaikid extra", color="red", bogus=1),
    A(description="d", prompt="zaikid p", effort="huge"),
    A(description="d", prompt="zaikid named", name="bad name!"),
    A(description="d", prompt="zaikid fork", subagent_type="fork"),
    A(description="d", prompt="zaikid team", team_name="nosuchteam", name="mate"),
    A(description="d", prompt="zaikid cwd", cwd="/nonexistent-zai"),
    A(description="d", prompt="zaikid mode", mode="plan"),
], [kid("zaikid", text("kid says hello"))]), timeout=150)

# 2. Custom agents from files: every frontmatter field.
fm = lambda name, extra, body="You are the %s agent.\n": "---\nname: %s\ndescription: The %s agent\n%s---\n%s" % (name, name, extra, body % name if "%s" in body else body)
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
    "zplan": fm("zplan", "permissionMode: plan\n"),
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
    "zhooks": fm("zhooks", "hooks:\n  PreToolUse:\n    - matcher: Bash\n      hooks:\n        - type: command\n          command: \"echo agent hook >&2; exit 2\"\n"),
    "zmcp": fm("zmcp", "mcpServers:\n  - nosuchserver\n"),
    "zempty": fm("zempty", "", ""),
    "zlong": fm("zlong", "", "Line of the long agent prompt.\n" * 400),
    "zwhen": "---\nname: zwhen\ndescription: \"Use when: things happen.\\nSecond line <example>x</example>\"\nwhenToUse: never mind\n---\nBody of zwhen.\n",
}
broken = {
    "znodesc": "---\nname: znodesc\n---\nNo description here.\n",
    "znoname": "---\ndescription: no name here\n---\nBody.\n",
    "znofm": "Just a body, no frontmatter.\n",
    "zbadyaml": "---\nname: zbadyaml\ndescription: [unclosed\n---\nBody.\n",
    "Bad Name": "---\nname: Bad Name\ndescription: a name with a space\n---\nBody.\n",
    "zdup": "---\nname: ztools\ndescription: a second ztools\n---\nBody of the second.\n",
}
skill = {".claude/skills/zsk/SKILL.md": "---\nname: zsk\ndescription: The zsk skill\n---\nDo the zsk thing.\n"}
skill[".sxh/skills/zsk/SKILL.md"] = skill[".claude/skills/zsk/SKILL.md"]
names = sorted(custom)
half = len(names) // 2
for part, group in (("a", names[:half]), ("b", names[half:])):
    steps = [A(description="run " + n, prompt="zackid %s: say hi" % n, subagent_type=n) for n in group]
    scenario("auto-agent-files-" + part, "Custom agents from files, one field each (%s)" % part, "zac go",
             seq("zac go", steps, [
                 kid("zackid zhooks", call("Bash", {"command": "echo from zhooks", "description": "e"}), step=0),
                 kid("zackid zturns", call("Bash", {"command": "echo turn one", "description": "e"}), step=0),
                 kid("zackid zturns", call("Bash", {"command": "echo turn two", "description": "e"}), step=1),
                 kid("zackid zplan", call("Write", {"file_path": W + "/plan-out.txt", "content": "x\n"}), step=0),
                 kid("zackid zdis", call("Bash", {"command": "echo denied?", "description": "e"}), step=0),
                 kid("zackid", text("kid report"))]),
             files=dict(GIT, **agents(custom), **skill, **{"CLAUDE.md": "# Rules\n- Rule one\n"}), timeout=240,
             args=["--allowedTools", "Bash,Read,Agent"])
scenario("auto-agent-broken", "Agent files that do not load", "zab go", seq("zab go", [
    A(description="d", prompt="zabkid a", subagent_type="znodesc"),
    A(description="d", prompt="zabkid b", subagent_type="znoname"),
    A(description="d", prompt="zabkid c", subagent_type="znofm"),
    A(description="d", prompt="zabkid d", subagent_type="zbadyaml"),
    A(description="d", prompt="zabkid e", subagent_type="Bad Name"),
    A(description="d", prompt="zabkid f", subagent_type="ztools"),
], [kid("zabkid", text("kid report"))]), files=dict(GIT, **agents(dict(broken, ztools=custom["ztools"]))))

# 3. Runs: background, parallel, nested, failed, long reports, stopped.
scenario("auto-agent-runs", "Subagents in the background, in parallel, nested, failed and with long reports", "zar go", seq("zar go", [
    A(description="bg one", prompt="zarkid bg quick", run_in_background=True),
    ("Bash", {"command": "sleep 3", "description": "wait"}),
    calls(A(description="par a", prompt="zarkid par a"), A(description="par b", prompt="zarkid par b")),
    calls(A(description="bg a", prompt="zarkid bga", run_in_background=True), A(description="bg b", prompt="zarkid bgb", run_in_background=True)),
    ("Bash", {"command": "sleep 4", "description": "wait"}),
    A(description="nest", prompt="zarkid nest outer"),
    A(description="fail", prompt="zarkid fail now"),
    A(description="fail bg", prompt="zarkid fail later", run_in_background=True),
    ("Bash", {"command": "sleep 3", "description": "wait"}),
    A(description="long", prompt="zarkid long report"),
    A(description="long bg", prompt="zarkid longbg report", run_in_background=True),
    ("Bash", {"command": "sleep 3", "description": "wait"}),
    A(description="empty", prompt="zarkid empty report"),
    A(description="tool last", prompt="zarkid toolonly"),
    A(description="refuse", prompt="zarkid refusal"),
    A(description="maxtok", prompt="zarkid maxtokens"),
], [
    kid("zarkid nest outer", call("Agent", {"description": "inner", "prompt": "zarkid nest inner"}), step=0),
    kid("zarkid nest outer", text("outer saw the inner")),
    kid("zarkid nest inner", text("inner report")),
    kid("zarkid fail", {"status": 400, "error_type": "invalid_request_error", "message": "zar: the child cannot run"}),
    kid("zarkid long", {"content": [{"type": "text", "text": "Long line of the report 0123456789.\n", "repeat": 6000}]}),
    kid("zarkid empty", text("")),
    kid("zarkid toolonly", call("Bash", {"command": "echo kid-ran", "description": "e"}), step=0),
    kid("zarkid toolonly", {"content": [{"type": "thinking", "thinking": "nothing to say"}]}),
    kid("zarkid refusal", text("", stop_reason="refusal")),
    kid("zarkid maxtokens", text("cut off he", stop_reason="max_tokens")),
    kid("zarkid", text("kid report")),
]), args=["--allowedTools", "Bash,Read,Agent"], timeout=240)


# 4. Workflows that run: agents, parallel, pipeline, phases, errors, saved ones, resume.
M = "export const meta = {name:'zw',description:'d',phases:[{title:'One'},{title:'Two'}]}\n"
WF = lambda **k: ("Workflow", k)
saved = "export const meta = {name:'zsaved',description:'A saved workflow',whenToUse:'when asked'}\nconst r = await agent('zwfkid saved ' + JSON.stringify(args))\nreturn {r, args}\n"
wfkids = [
    kid("zwfkid fail", {"status": 400, "error_type": "invalid_request_error", "message": "zwf: the child cannot run"}),
    kid("zwfkid tool", call("Bash", {"command": "echo wf-kid-ran", "description": "e"}), step=0),
    kid("zwfkid schema", call("StructuredOutput", {"n": 3, "s": "three"}), step=0),
    kid("zwfkid badschema", call("StructuredOutput", {"n": "not a number"}), step=0),
    kid("zwfkid badschema", call("StructuredOutput", {"n": 4, "s": "four"}), step=1),
    kid("zwfkid", text("wf kid report")),
]
scenario("auto-workflow-runs", "Workflows that run: agents, parallel, pipeline, phases, schema, errors, saved ones", "zwr go", seq("zwr go", [
    WF(script=M + "phase('One')\nconst a = await agent('zwfkid one')\nlog('got ' + a)\nphase('Two')\nconst b = await parallel([() => agent('zwfkid two a', {label:'L'}), () => agent('zwfkid two b')])\nreturn {a, b}\n"),
    WF(script=M + "return await pipeline(['x','y'], (it) => agent('zwfkid pipe ' + it), (prev, it, i) => prev + ':' + it + ':' + i)\n"),
    WF(script=M + "throw new Error('zwr boom')\n"),
    WF(script=M + "const r = await agent('zwfkid fail')\nreturn {r}\n"),
    WF(script=M + "return await agent('zwfkid schema', {schema: {type:'object', properties:{n:{type:'number'}, s:{type:'string'}}, required:['n','s']}})\n"),
    WF(script=M + "return await agent('zwfkid badschema', {schema: {type:'object', properties:{n:{type:'number'}, s:{type:'string'}}, required:['n','s']}})\n"),
    WF(script=M + "return await agent('zwfkid tool', {model: 'haiku', effort: 'low'})\n"),
    WF(script=M + "return await agent('zwfkid typed', {agentType: 'Explore'})\n"),
    WF(script=M + "return await agent('zwfkid typed', {agentType: 'nosuch'})\n"),
    WF(script=M + "return {t: budget.total, s: budget.spent(), r: String(budget.remaining()), a: typeof args}\n"),
    WF(script=M + "return undefined\n"),
    WF(script=M + "return 'x'.repeat(200000)\n"),
    WF(name="zsaved", args={"q": [1, 2]}),
    WF(script=M + "return await workflow('zsaved', 'inner')\n"),
    WF(script=M + "return await workflow('nosuch')\n"),
    WF(scriptPath="zfile.js"),
    WF(script=M + "while(true){}\n"),
    WF(script=M + "return await agent('')\n"),
    WF(script=M + "return await agent('zwfkid sch', {schema: {type:'string'}})\n"),
    WF(script=M + "return await parallel('nope')\n"),
    WF(script=M + "return require('fs')\n"),
], wfkids), files={".claude/workflows/zsaved.js": saved, ".sxh/workflows/zsaved.js": saved, "zfile.js": M + "return 'from a file ' + (await agent('zwfkid file'))\n"},
    args=["--allowedTools", "Bash,Read,Agent,Workflow"], timeout=300)

# 5. Schedules, wake-ups, monitors, the task list.
LOAD = lambda *names: ("ToolSearch", {"query": "select:" + ",".join(names)})
C = lambda **k: ("CronCreate", k)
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
    C(cron="*/5 * * * *", prompt=""),
    C(cron="*/5 * * * *"),
    C(prompt="x"),
    C(cron="0 0 * * *", prompt="/compact"),
    ("CronList", {}),
    ("CronDelete", {"id": "nosuchid"}),
    ("CronDelete", {}),
    ("CronDelete", {"id": "{{with ID (\\w+)|job (\\w+)}}"}),
    ("CronList", {}),
    ("Bash", {"command": "cat .claude/scheduled_tasks.json .sxh/scheduled_tasks.json 2>/dev/null | sed -E 's/\"(id|createdAt|created_at)\": *[^,}]*/\"\\1\": X/g'", "description": "show"}),
]), args=["--allowedTools", "Bash,CronCreate,CronList,CronDelete"], timeout=150)

T = lambda **k: ("TaskCreate", k)
U = lambda **k: ("TaskUpdate", k)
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

Mo = lambda **k: ("Monitor", k)
scenario("auto-monitor", "Monitor and ScheduleWakeup: inputs, events and errors", "zmo go", seq("zmo go", [
    LOAD("Monitor", "ScheduleWakeup", "TaskStop"),
    Mo(command="echo one; sleep 1; echo two", description="two lines", timeout_ms=20000),
    ("Bash", {"command": "sleep 3", "description": "wait"}),
    Mo(command="echo x"),
    Mo(description="no command", timeout_ms=5000),
    Mo(command="echo x", description="short", timeout_ms=10),
    Mo(command="echo x", description="both", timeout_ms=5000, ws={"url": "ws://127.0.0.1:1/x"}),
    Mo(description="ws", timeout_ms=5000, ws={"url": "ws://127.0.0.1:1/x"}),
    ("Bash", {"command": "sleep 2", "description": "wait"}),
    Mo(command="exit 3", description="fails", timeout_ms=5000),
    ("Bash", {"command": "sleep 2", "description": "wait"}),
    Mo(command="sleep 30", description="times out", timeout_ms=1000),
    ("Bash", {"command": "sleep 3", "description": "wait"}),
    Mo(command="for i in $(seq 1 400); do echo line $i; done", description="many lines", timeout_ms=10000),
    ("Bash", {"command": "sleep 3", "description": "wait"}),
    Mo(command="head -c 30000 /dev/zero | tr '\\0' a; echo", description="one long line", timeout_ms=10000),
    ("Bash", {"command": "sleep 3", "description": "wait"}),
    Mo(command="echo err >&2; echo out", description="stderr", timeout_ms=10000, persistent=True),
    ("Bash", {"command": "sleep 2", "description": "wait"}),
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

# 6. Worktree tools in a repository with one commit.
INIT = "git init -q -b main . && git -c user.name=t -c user.email=t@example.invalid commit -q --allow-empty -m first && echo tracked > t.txt && git add t.txt && git -c user.name=t -c user.email=t@example.invalid commit -q -m second && git branch side && echo ready"
E = lambda **k: ("EnterWorktree", k)
X = lambda **k: ("ExitWorktree", k)
B = lambda c: ("Bash", {"command": c, "description": "d"})
PWD = "pwd | sed 's|.*/ws|<ws>|'; git branch --show-current; git worktree list | sed 's|.*/ws|<ws>|; s/ [0-9a-f]\\{7,\\} / <sha> /'"
scenario("auto-worktree", "EnterWorktree and ExitWorktree: names, clean-up and errors", "zwk go", seq("zwk go", [
    LOAD("EnterWorktree", "ExitWorktree"),
    X(action="keep"),
    E(name="abc"),
    B("git init -q 2>&1 | head -1; echo no repo yet"),
    B(INIT),
    E(name="bad name"),
    E(name="a/../b"),
    E(name="x" * 65),
    E(name="one", path="two"),
    E(path="/nonexistent-zwk"),
    E(name="feat/one"),
    B(PWD),
    E(name="second"),
    B("echo dirty > new.txt; echo more >> t.txt; " + PWD),
    X(action="remove"),
    X(action="bogus"),
    X(),
    X(action="keep"),
    B(PWD),
    X(action="keep"),
    E(name="feat/one"),
    E(path=".claude/worktrees/feat+one"),
    E(path=".sxh/worktrees/feat+one"),
    B(PWD),
    X(action="remove", discard_changes=True),
    B(PWD + "; git branch --list | sed 's/^..//'"),
    E(),
    B("git -c user.name=t -c user.email=t@example.invalid commit -q --allow-empty -m in-worktree; pwd | sed 's|.*/worktrees/|<wt>/|; s|/[a-z0-9-]*$|/<name>|'"),
    X(action="remove"),
    X(action="remove", discard_changes=True),
    B(PWD + " | sed 's/worktree-[a-z0-9-]*/worktree-<name>/'"),
]), args=["--allowedTools", "Bash,EnterWorktree,ExitWorktree"], timeout=240)

only = sys.argv[2:] if len(sys.argv) > 2 else None
for s in S:
    if only and not any(s["name"].startswith(o) for o in only):
        continue
    with open(os.path.join(out, s["name"] + ".json"), "w") as f:
        json.dump(s, f, indent=1, ensure_ascii=False)
        f.write("\n")
    print(s["name"])
