#!/usr/bin/env python3
# Generates tests/parity/scenarios/oddcli2.json (OWN-122, second round): -p
# with flags and values that oddcli does not cover.
#   python3 scripts/parity/gen-oddcli2.py tests/parity/scenarios
import json, sys
out = sys.argv[1]
W = "{{ws}}"
P = "parity oddcli2"
rules = [{"name": "tool", "match": {"prompt": P, "step": 0, "tools": True}, "reply": {"content": [{"type": "text", "text": "Working."}, {"type": "tool_use", "name": "Bash", "input": {"command": "echo hi"}}]}},
         {"name": "final", "match": {"prompt": P, "tools": True}, "reply": {"content": [{"type": "text", "text": "{\"answer\": 42}"}]}}]
V = []
def var(n, args, modes=None, **k):
    v = dict({"name": n, "args": args}, **k)
    if modes: v["modes"] = modes
    V.append(v)
A = ["--allowedTools", "Bash"]
T, J, SJ = ["text"], ["json"], ["stream-json"]
U = "11111111-2222-4333-8444-555555555555"
SCHEMA = '{"type":"object","properties":{"answer":{"type":"number"}},"required":["answer"]}'
var("out-bogus", ["--output-format", "bogus"], T)
var("in-bogus", ["--input-format", "bogus"], T)
var("in-stream-text", ["--input-format", "stream-json"], T)
var("in-text", A + ["--input-format", "text"], J)
var("prompt-tool-bogus", ["--permission-prompt-tool", "nosuch"], J)
# When the missing tool is found out: a call that needs no prompt, and a run with no call.
var("prompt-tool-bogus-allowed", A + ["--permission-prompt-tool", "nosuch"], J)
var("prompt-tool-bogus-text", ["--permission-prompt-tool", "nosuch"], J, script={"rules": [rules[-1]]})
var("prompt-tool-stdio", ["--permission-prompt-tool", "stdio"], J)
var("thinking-1000", A + ["--max-thinking-tokens", "1000"], SJ)
var("thinking-abc", A + ["--max-thinking-tokens", "abc"], T)
var("thinking-0", A + ["--max-thinking-tokens", "0"], J)
var("append-ok", A + ["--append-system-prompt", "Extra line."], J)
var("sysprompt-file-ok", A + ["--system-prompt-file", W + "/notes.txt"], J)
var("fallback-other", A + ["--fallback-model", "sonnet"], J)
var("session-id-resume", ["--session-id", U, "--resume", U], T)
var("session-id-continue", ["--session-id", U, "--continue"], T)
var("continue-fork", ["--continue", "--fork-session"], T)
var("replay-json", A + ["--replay-user-messages"], J)
var("hook-events-json", A + ["--include-hook-events"], J)
var("schema-stream", A + ["--json-schema", SCHEMA], SJ)
var("effort-max", A + ["--effort", "max"], J)
var("effort-low", A + ["--effort", "low"], J)
var("effort-upper", A + ["--effort", "HIGH"], T)
var("strict-alone", A + ["--strict-mcp-config"], J)
var("no-slash", A + ["--disable-slash-commands"], J)
var("tools-case", ["--tools", "bash"] + A, J)
var("allowed-comma-space", ["--allowedTools", "Bash(echo hi), Read"], J)
var("allowed-twice", ["--allowedTools", "Read", "--allowedTools", "Bash"], J)
var("mode-auto", ["--permission-mode", "auto"], J)
var("mode-upper", ["--permission-mode", "AcceptEdits"], T)
var("max-turns-twice", A + ["--max-turns", "5", "--max-turns", "1"], J)
var("budget-neg", A + ["--max-budget-usd", "-1"], T)
var("print-long", A + ["--print"], T)
# Model notices (third round): retired, soon retired, remapped, unknown.
var("model-retired", A + ["--model", "claude-3-5-haiku-20241022"], T + J)
var("model-soon", A + ["--model", "claude-opus-4-5"], T)
var("model-remap", A + ["--model", "claude-opus-4-1"], T + J)
var("model-opus4", A + ["--model", "claude-opus-4"], T)
var("model-claude3", A + ["--model", "claude-3-haiku-20240307"], T)
var("model-unknown-stream", A + ["--model", "gpt-4"], SJ)
var("model-unknown-claude", A + ["--model", "claude-opus-5-7"], T + J)
var("model-dated", A + ["--model", "claude-opus-5-6-20261001"], T)
# Rules of unknown tools in the settings (third round).
DENY = {"permissions": {"deny": ["NoSuch", "LS", "Read(x)"], "ask": ["Zed"], "allow": ["Nope", "Bash"]}}
var("deny-settings", [], T + J, settings=DENY)
var("deny-settings-cli", ["--disallowedTools", "NoSuch", "Other"], T, settings=DENY)
var("deny-flag-settings", ["--settings", json.dumps({"permissions": {"deny": ["NoSuch2"]}})], T)
var("disallowed-unknown-json", ["--disallowedTools", "NoSuch", "Bash(echo"], J)
# Third round: the budget line over several requests, MCP servers that
# fail in other ways, --verbose with text output.
var("budget-big", A + ["--max-budget-usd", "5"], J)
var("mcp-dead-http", A + ["--mcp-config", json.dumps({"mcpServers": {"h": {"type": "http", "url": "http://127.0.0.1:9/mcp"}}})], SJ)
var("mcp-dead-exit", A + ["--mcp-config", json.dumps({"mcpServers": {"e": {"command": "false"}}})], SJ)
var("verbose-text", A + ["--verbose"], T)
# CLAUDE_CODE_ENABLE_CHAPTERS: the MarkChapter tool, called by the stub.
CP = "parity chapters"
CH = {"rules": [{"name": "mark", "match": {"prompt": CP, "step": 0, "tools": True}, "reply": {"content": [{"type": "text", "text": "Marking."}, {"type": "tool_use", "name": "MarkChapter", "input": {"title": "Setting up", "summary": "First steps of the work"}}]}},
                {"name": "mark2", "match": {"prompt": CP, "step": 1, "tools": True}, "reply": {"content": [{"type": "tool_use", "name": "MarkChapter", "input": {"title": "A title that is far longer than the forty characters the schema asks for"}}, {"type": "tool_use", "name": "MarkChapter", "input": {"summary": "no title"}}]}},
                {"name": "done", "match": {"prompt": CP, "tools": True}, "reply": {"content": [{"type": "text", "text": "Chapters marked."}]}}]}
CE = {"CLAUDE_CODE_ENABLE_CHAPTERS": "1"}
var("chapters-on", [], T + SJ, prompt=CP + ": go", env=CE, script=CH)
var("chapters-off", [], SJ, prompt=CP + ": go", script=CH)
var("chapters-tui", [], ["tui"], prompt=CP + ": go", env=CE, script=CH,
    tui=[{"preset": "start"}, {"preset": "ask"}, {"wait": "Chapters marked", "timeout": 60}, {"settle": 1500}, {"capture": "marked"}])
# @file mentions: two files, a directory, and the terminal.
var("at-two", A, SJ, prompt=P + ": read @notes.txt and @b.txt")
var("at-dir", A, SJ, prompt=P + ": list @sub")
var("at-file-tui", A, ["tui"], prompt=P + ": read @notes.txt",
    tui=[{"preset": "start"}, {"type": P + ": read @notes.txt "}, {"settle": 800}, {"key": "Enter"}, {"wait": "answer", "timeout": 60}, {"settle": 1500}, {"capture": "read"}])
var("deny-malformed", [], T, settings={"permissions": {"deny": ["bash(ls)", "Bash(", "NoSuch"], "allow": ["read"]}})
# The same with json output (Claude Code is silent; sxh names the deny
# and ask rules it skipped), and from --settings.
var("deny-malformed-json", [], J, settings={"permissions": {"deny": ["bash(ls)", "Bash(", "NoSuch"], "allow": ["read"]}})
var("deny-malformed-flag", ["--settings", json.dumps({"permissions": {"deny": ["read"], "ask": ["Edit("]}})], T)
START = [{"preset": "start"}, {"settle": 2000}, {"capture": "start"}]
for n, m in (("retired", "claude-3-5-haiku-20241022"), ("soon", "claude-opus-4-5"), ("remap", "claude-opus-4-1"), ("unknown-claude", "claude-opus-5-7")):
    var("model-" + n + "-tui", ["--model", m], ["tui"], tui=START)
s = {"name": "oddcli2", "description": "Print mode with more unusual flags and values (second round).",
     "prompt": P + ": go", "modes": ["text"], "timeout": 60,
     "files": {"notes.txt": "alpha\n", "b.txt": "beta\n", "sub/one.txt": "1\n"}, "script": {"rules": rules}, "variants": V}
json.dump(s, open(out + "/oddcli2.json", "w"), indent=2); open(out + "/oddcli2.json", "a").write("\n")
