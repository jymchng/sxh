#!/usr/bin/env python3
"""Generates tests/parity/scenarios/sdkask.json: AskUserQuestion answered
by the SDK host (can_use_tool, --permission-prompt-tool stdio) in every
form Claude Code 2.1.358 accepts: all answers, some, none, notes, a
preview, a text of its own, an empty answer, marks of questions skipped
or dismissed, "[No preference]".

usage: gen-sdkask.py <scenarios dir>
"""
import json
import sys

QS = [{"question": "Which color?", "header": "Color", "options": [{"label": "Red", "description": "Warm", "preview": "RED PREVIEW"}, {"label": "Blue", "description": "Cool"}], "multiSelect": False},
      {"question": "Which sizes?", "header": "Size", "options": [{"label": "S", "description": "small"}, {"label": "L", "description": "large"}], "multiSelect": True},
      {"question": "Which shape?", "header": "Shape", "options": [{"label": "Round", "description": "r"}, {"label": "Square", "description": "s"}], "multiSelect": False}]
PROMPT = "parity sdkask: ask me"


def steps(answers, annotations=None):
    upd = {"questions": QS}
    if answers is not None:
        upd["answers"] = answers
    if annotations:
        upd["annotations"] = annotations
    return [{"answer": "can_use_tool", "response": {"behavior": "allow", "updatedInput": upd}},
            {"send": {"type": "control_request", "request_id": "init", "request": {"subtype": "initialize"}}}, {"wait": "\"request_id\":\"init\""},
            {"send": {"type": "user", "message": {"role": "user", "content": PROMPT}, "parent_tool_use_id": None, "session_id": "", "uuid": "55555555-5555-4555-8555-555555555555"}},
            {"wait": "\"type\":\"result\"", "timeout": 60}, {"wait": "\"state\":\"completed\"", "timeout": 10}, {"close": True}]


VARIANTS = [
    ("all", {"Which color?": "Blue", "Which sizes?": "S, L", "Which shape?": "Round"}, None),
    ("one", {"Which color?": "Blue"}, None),
    ("own", {"Which color?": "Blue", "Which shape?": "my own"}, {"Which color?": {"notes": "a note"}}),
    ("none", {}, None),
    ("nokey", None, None),
    ("preview", {"Which color?": "Red", "Which sizes?": "S"}, {"Which color?": {"preview": "RED PREVIEW", "notes": "n1"}, "Which shape?": {"notes": "only a note"}}),
    ("marks", {"Which color?": "Blue"}, {"Which sizes?": {"unanswered": "skipped"}, "Which shape?": {"unanswered": "dismissed"}}),
    ("empty", {"Which color?": "Blue", "Which sizes?": "S, other size", "Which shape?": ""}, None),
    ("nopref", {"Which color?": "[No preference]", "Which sizes?": "L", "Which shape?": "Square"}, None),
]

scenario = {
    "name": "sdkask",
    "description": "AskUserQuestion answered by the SDK host through can_use_tool: all the questions, one, a text of its own with a note, none (an empty answers, and no answers at all), a preview and a note without an answer, questions marked skipped and dismissed, an empty answer, [No preference]. The text the model reads, tool_use_result and the parts of tool_result_meta.",
    "modes": ["sdk"], "args": ["--permission-prompt-tool", "stdio"], "timeout": 120, "ci": True,
    "sdk": steps(*VARIANTS[0][1:]),
    "script": {"rules": [
        {"name": "ask", "match": {"prompt": "parity sdkask", "step": 0, "tools": True}, "reply": {"content": [{"type": "tool_use", "name": "AskUserQuestion", "input": {"questions": QS}}]}},
        {"name": "after", "match": {"prompt": "parity sdkask", "step": 1, "tools": True}, "reply": {"content": [{"type": "text", "text": "ok."}]}}]},
    "variants": [{"name": name, "sdk": steps(answers, notes)} for name, answers, notes in VARIANTS],
}
with open(sys.argv[1] + "/sdkask.json", "w") as f:
    json.dump(scenario, f, indent=1)
    f.write("\n")
