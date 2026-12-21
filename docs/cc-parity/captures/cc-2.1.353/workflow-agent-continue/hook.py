import sys, json, re, os, glob
S = '/var/tmp/cc353/f2/wfstate'
d = json.load(sys.stdin)
ev = d.get('hook_event_name'); tool = d.get('tool_name'); ti = d.get('tool_input') or {}
n = len(glob.glob(S + '/*.json'))
json.dump(d, open('%s/%03d-%s-%s.json' % (S, n, ev, tool), 'w'))
if ev == 'PreToolUse':
    blob = ''
    for f in sorted(glob.glob(S + '/*PostToolUse-Workflow.json')):
        blob += open(f).read()
    out = None
    if tool == 'TaskStop':
        m = re.search(r'"taskId": "(\w+)"', blob)
        if m: out = dict(ti, task_id=m.group(1))
    elif tool == 'Workflow' and ti.get('resumeFromRunId'):
        m = re.search(r'"runId": "(wf_[0-9a-z-]+)"', blob)
        if m: out = dict(ti, resumeFromRunId=m.group(1))
    if out:
        print(json.dumps({"hookSpecificOutput": {"hookEventName": "PreToolUse", "permissionDecision": "allow", "updatedInput": out}}))
if ev == 'PostToolUse' and tool == 'Bash' and ti.get('command') == 'sleep 20':
    import shutil
    for f in sorted(glob.glob(S + '/*PostToolUse-Workflow.json'))[:1]:
        td = json.load(open(f))['tool_response']['transcriptDir']
        link = os.path.join(os.path.dirname(td), 'wf_00000000-000')
        if not os.path.lexists(link):
            shutil.copytree(td, link)
