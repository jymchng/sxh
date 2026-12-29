#!/usr/bin/env python3
# Generates tests/parity/scenarios/oddhooks.json (OWN-122): hooks of every kind of answer.
import json, sys
out = sys.argv[1]
W = "{{ws}}"
name = "oddhooks"
calls = [("Bash", {"command": "echo one"}), ("Read", {"file_path": W + "/notes.txt"}), ("Bash", {"command": "echo two; exit 3"}),
         ("Write", {"file_path": W + "/new.txt", "content": "n\n"})]
rules = []
for i, (tool, inp) in enumerate(calls):
    rules.append({"name": "s%02d-%s" % (i, tool), "match": {"prompt": "parity " + name, "step": i, "tools": True},
                  "reply": {"content": [{"type": "tool_use", "name": tool, "input": inp}]}})
rules.append({"name": "final", "match": {"prompt": "parity " + name, "tools": True}, "reply": {"content": [{"type": "text", "text": "Done."}]}})
def cmd(c, **k): return dict({"type": "command", "command": c}, **k)
def ev(event, c, matcher=None, **k):
    g = {"hooks": [cmd(c, **k)]}
    if matcher is not None: g["matcher"] = matcher
    return {"hooks": {event: [g]}}
J = lambda o: "echo '" + json.dumps(o) + "'"
rec = "{ cat; echo; } >> \"$HOME/hook-payloads.jsonl\""
EVENTS = ["PreToolUse", "PostToolUse", "PostToolUseFailure", "PostToolBatch", "Notification", "UserPromptSubmit", "SessionStart", "SessionEnd", "Stop", "StopFailure",
          "SubagentStart", "SubagentStop", "PreCompact", "PostCompact", "PermissionRequest", "PermissionDenied", "Setup", "ConfigChange", "InstructionsLoaded", "CwdChanged", "FileChanged",
          "UserPromptExpansion", "TaskCreated", "TaskCompleted", "Elicitation", "ElicitationResult", "WorktreeCreate", "WorktreeRemove", "TeammateIdle"]
V = []
def var(n, settings, **k): V.append(dict({"name": n, "settings": settings}, **k))
var("payloads", {"hooks": {e: [{"hooks": [cmd(rec)]}] for e in EVENTS if e not in ("WorktreeCreate", "WorktreeRemove")}})
var("env", ev("PreToolUse", "env | grep -iE '^(CLAUDE|SXH)' | sed 's/=.*//' | sort -u > \"$HOME/hook-env.txt\"; pwd >> \"$HOME/hook-env.txt\"", "Read"))
var("env-values", ev("PreToolUse", "env | grep -E '^CLAUDE_CODE_(CHILD_NOTES_DIR|MESSAGING_SOCKET|MESSAGING_TOKEN|PERSONS_COREDUMP_FILTER|STARTER_READS_FOLDER_SETTINGS|CHILD_SESSION|SESSION_ATTENDED)=' | sort > \"$HOME/hook-env-values.txt\"; ls -la \"$CLAUDE_CODE_CHILD_NOTES_DIR\" \"$CLAUDE_CODE_MESSAGING_SOCKET\" >> \"$HOME/hook-env-values.txt\" 2>&1; env | grep -c MESSAGING >> \"$HOME/hook-env-values.txt\"", "Read"))
var("pre-exit2", ev("PreToolUse", "echo blocked by hook >&2; exit 2", "Bash"))
var("pre-exit2-silent", ev("PreToolUse", "exit 2", "Bash"))
var("pre-exit1", ev("PreToolUse", "echo out; echo warn >&2; exit 1", "Bash"))
var("pre-exit127", ev("PreToolUse", "nosuchhook-xyz", "Bash"))
var("pre-stdout", ev("PreToolUse", "echo plain words", "Bash"))
var("pre-badjson", ev("PreToolUse", "echo '{\"decision\": '", "Bash"))
var("pre-deny", ev("PreToolUse", J({"hookSpecificOutput": {"hookEventName": "PreToolUse", "permissionDecision": "deny", "permissionDecisionReason": "not today"}}), "Bash"))
var("pre-ask", ev("PreToolUse", J({"hookSpecificOutput": {"hookEventName": "PreToolUse", "permissionDecision": "ask", "permissionDecisionReason": "sure?"}}), "Bash"))
var("pre-defer", ev("PreToolUse", J({"hookSpecificOutput": {"hookEventName": "PreToolUse", "permissionDecision": "defer"}}), "Bash"))
var("pre-bogus-decision", ev("PreToolUse", J({"hookSpecificOutput": {"hookEventName": "PreToolUse", "permissionDecision": "maybe"}}), "Bash"))
var("pre-wrong-event", ev("PreToolUse", J({"hookSpecificOutput": {"hookEventName": "PostToolUse", "additionalContext": "x"}}), "Bash"))
var("pre-updated", ev("PreToolUse", J({"hookSpecificOutput": {"hookEventName": "PreToolUse", "permissionDecision": "allow", "updatedInput": {"command": "echo rewritten"}}}), "Bash"))
var("pre-updated-noallow", ev("PreToolUse", J({"hookSpecificOutput": {"hookEventName": "PreToolUse", "updatedInput": {"command": "echo rewritten"}}}), "Bash"))
var("pre-legacy-block", ev("PreToolUse", J({"decision": "block", "reason": "legacy no"}), "Bash"))
var("pre-legacy-approve", ev("PreToolUse", J({"decision": "approve", "reason": "legacy yes"}), "Write"))
var("pre-continue-false", ev("PreToolUse", J({"continue": False, "stopReason": "halt here"}), "Bash"))
var("pre-sysmsg", ev("PreToolUse", J({"systemMessage": "a system message", "suppressOutput": True}), "Bash"))
var("pre-timeout", ev("PreToolUse", "sleep 4; echo late", "Bash", timeout=1))
var("pre-async", ev("PreToolUse", J({"async": True}) + "; sleep 1; " + J({"systemMessage": "later"}), "Bash"))
# The same hook with a command that outlasts it: what the hook says late is there, in both
# programs, when the command's result goes to the model (pre-async itself ends before the hook does).
def steps(*cs):
    rs = [{"name": "t%02d-%s" % (i, t), "match": {"prompt": "parity " + name, "step": i, "tools": True},
           "reply": {"content": [{"type": "tool_use", "name": t, "input": inp}]}} for i, (t, inp) in enumerate(cs)]
    return {"rules": rs + [rules[-1]]}
var("pre-async-slow", ev("PreToolUse", J({"async": True}) + "; sleep 1; " + J({"systemMessage": "later"}), "Bash"),
    script=steps(("Bash", {"command": "sleep 4; echo slow"}), ("Read", {"file_path": W + "/notes.txt"})))
var("pre-async-ctx", ev("PreToolUse", J({"async": True}) + "; sleep 1; " + J({"hookSpecificOutput": {"hookEventName": "PreToolUse", "additionalContext": "late context"}}), "Bash"),
    script=steps(("Bash", {"command": "sleep 4; echo slow"}), ("Read", {"file_path": W + "/notes.txt"})))
var("post-exit2", ev("PostToolUse", "echo post says no >&2; exit 2", "Bash"))
var("post-exit1", ev("PostToolUse", "echo post warn >&2; exit 1", "Bash"))
var("post-continue-false", ev("PostToolUse", J({"continue": False, "stopReason": "post halt"}), "Read"))
var("post-stdout", ev("PostToolUse", "echo post plain", "Bash"))
var("fail-ctx", ev("PostToolUseFailure", J({"hookSpecificOutput": {"hookEventName": "PostToolUseFailure", "additionalContext": "failure seen"}})))
var("ups-exit2", ev("UserPromptSubmit", "echo prompt refused >&2; exit 2"))
var("ups-block", ev("UserPromptSubmit", J({"decision": "block", "reason": "no prompts"})))
var("ups-exit1", ev("UserPromptSubmit", "echo ups warn >&2; exit 1"))
var("ups-continue-false", ev("UserPromptSubmit", J({"continue": False, "stopReason": "ups halt"})))
var("ups-ctx", ev("UserPromptSubmit", J({"hookSpecificOutput": {"hookEventName": "UserPromptSubmit", "additionalContext": "ups ctx"}})))
var("stop-block", ev("Stop", "[ -f \"$HOME/s\" ] || { touch \"$HOME/s\"; " + J({"decision": "block", "reason": "one more"}) + "; }"))
var("stop-continue-false", ev("Stop", J({"continue": False, "stopReason": "stop halt"})))
var("stop-exit1", ev("Stop", "echo stop warn >&2; exit 1"))
var("stop-forever", ev("Stop", "echo again >&2; exit 2"))
var("start-exit2", ev("SessionStart", "echo start refused >&2; exit 2"))
var("start-ctx", ev("SessionStart", J({"hookSpecificOutput": {"hookEventName": "SessionStart", "additionalContext": "start ctx"}, "systemMessage": "start sys"})))
# A Setup hook (--init) that says something: where its lines come, and whether what it says is written.
var("setup-sys", ev("Setup", J({"systemMessage": "setup sys"})), args=["--init"], modes=["text", "stream-json"])
var("setup-fail", ev("Setup", "echo oops >&2; exit 1"), args=["--init"], modes=["text", "stream-json"])
var("setup-block", ev("Setup", "echo stop >&2; exit 2"), args=["--init"], modes=["text", "stream-json"])
var("start-matcher", ev("SessionStart", "echo matched startup", "startup"))
var("start-matcher-no", ev("SessionStart", "echo matched resume", "resume"))
var("end-exit2", ev("SessionEnd", "echo end says >&2; exit 2"))
var("m-pipe", ev("PreToolUse", "echo m >&2; exit 2", "Read|Write"))
var("m-regex", ev("PreToolUse", "echo m >&2; exit 2", "^Ba.*"))
var("m-star", ev("PreToolUse", "echo m >&2; exit 2", "*"))
var("m-empty", ev("PreToolUse", "echo m >&2; exit 2", ""))
var("m-lower", ev("PreToolUse", "echo m >&2; exit 2", "bash"))
var("m-badregex", ev("PreToolUse", "echo m >&2; exit 2", "Bash("))
var("m-rule", ev("PreToolUse", "echo m >&2; exit 2", "Bash(echo one)"))
var("if-rule", {"hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [cmd("echo m >&2; exit 2", **{"if": "Bash(echo two*)"})]}]}})
var("two-hooks", {"hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [cmd("echo first >&2; exit 2"), cmd("echo second >&2; exit 2")]}]}})
var("allow-and-deny", {"hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [cmd(J({"hookSpecificOutput": {"hookEventName": "PreToolUse", "permissionDecision": "allow"}})), cmd(J({"hookSpecificOutput": {"hookEventName": "PreToolUse", "permissionDecision": "deny", "permissionDecisionReason": "second denies"}}))]}]}})
var("disabled", dict(ev("PreToolUse", "echo m >&2; exit 2", "Bash"), disableAllHooks=True))
var("bad-event", {"hooks": {"NoSuchEvent": [{"hooks": [cmd("echo x")]}], "PreToolUse": [{"matcher": "Bash", "hooks": [cmd("echo m >&2; exit 2")]}]}})
var("bad-type", {"hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "bogus", "command": "echo x"}]}]}})
var("bad-nocommand", {"hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command"}]}]}})
var("bad-shape", {"hooks": {"PreToolUse": "echo x"}})
var("http-dead", {"hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "http", "url": "http://127.0.0.1:9/hook"}]}]}})
var("events-flag", ev("PreToolUse", "echo plain words", "Bash"), args=["--include-hook-events"])
s = {"name": name, "description": "Hooks: every kind of answer (exit codes, JSON outputs, matchers, bad settings) and the payload each event gets.",
     "prompt": "parity oddhooks: go", "modes": ["stream-json"], "args": ["--allowedTools", "Bash,Read,Write"], "timeout": 60,
     "files": {"notes.txt": "alpha\n"}, "script": {"rules": rules}, "variants": V}
json.dump(s, open(out + "/oddhooks.json", "w"), indent=2); open(out + "/oddhooks.json", "a").write("\n")
