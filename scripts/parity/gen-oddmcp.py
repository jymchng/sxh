#!/usr/bin/env python3
# Generates tests/parity/scenarios/oddmcp.json, oddnames.json and oddsend.json (OWN-122).
#   oddmcp: one MCP server whose tools answer in every shape (several blocks, images, audio,
#     resources, links, structured content, _meta, failures), one call a step, so that what the
#     model reads, the stream's content, tool_use_result, tool_result_meta and tool_use_meta of
#     each can be compared; and calls by names no tool has.
#   oddnames: calls by other spellings of the built-in tools' names (the API's own names of the
#     web tools, other cases), with tool search on and off.
#   oddsend: SendMessage with every form of input (a name nobody has, a broadcast, an object as
#     the message, no recipient, no message, "main", an agent's id), allowed by a rule: the
#     input the stream echoes and each result.
#   python3 scripts/parity/gen-oddmcp.py tests/parity/scenarios
import json, sys
out = sys.argv[1]

SERVER = r'''import sys, json
PLAIN = ["get_file_info", "readFile", "list-items", "UPPER", "x", "get__x", "CamelCaseTool", "snake_Case_MIX", "a1_b2", "x-y_z", "_lead", "trail_", "dot.name"]
SHAPED = ["multi", "img", "structured", "both", "fail", "empty", "res", "link", "rpcerr", "failimg", "failstruct", "imgonly", "twoimg", "linkonly", "blobres",
          "audio", "structnull", "structarr", "midempty", "meta", "allempty", "ws", "f1", "f2", "blobimg", "failempty", "structmeta", "linkmeta", "emptymeta", "textres"]
SCHEMA = {"type": "object", "properties": {}}
PNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
def text(s):
    return {"type": "text", "text": s}
def image():
    return {"type": "image", "data": PNG, "mimeType": "image/png"}
def call(n):
    return {
        "multi": {"content": [text("first"), text("second\nline"), text("")]},
        "img": {"content": [text("before"), image(), text("after")]},
        "structured": {"content": [], "structuredContent": {"n": 7, "s": "x"}},
        "both": {"content": [text("txt")], "structuredContent": {"n": 7}},
        "fail": {"content": [text("bad one"), text("bad two")], "isError": True},
        "empty": {"content": []},
        "res": {"content": [{"type": "resource", "resource": {"uri": "file:///x.txt", "mimeType": "text/plain", "text": "embedded text"}}, text("tail")]},
        "link": {"content": [{"type": "resource_link", "uri": "file:///y.txt", "name": "y.txt", "description": "a link"}, text("tail")]},
        "failimg": {"content": [text("bad"), image()], "isError": True},
        "failstruct": {"content": [text("bad")], "structuredContent": {"e": 1}, "isError": True},
        "imgonly": {"content": [image()]},
        "twoimg": {"content": [image(), image()]},
        "linkonly": {"content": [{"type": "resource_link", "uri": "file:///y.txt", "name": "y.txt"},
                                 {"type": "resource_link", "uri": "https://example.com/z", "name": "z", "title": "Zed", "mimeType": "text/html", "description": "d"}]},
        "blobres": {"content": [{"type": "resource", "resource": {"uri": "file:///b.bin", "mimeType": "application/octet-stream", "blob": "AAEC"}}]},
        "audio": {"content": [{"type": "audio", "data": "AAEC", "mimeType": "audio/wav"}]},
        "structnull": {"content": [text("txt")], "structuredContent": None},
        "structarr": {"content": [text("txt")], "structuredContent": {"list": [1, 2, {"a": "b c"}], "t": "\u00e9"}},
        "midempty": {"content": [text(""), text("after empty")]},
        "meta": {"content": [text("with meta")], "_meta": {"k": "v"}},
        "allempty": {"content": [text("")]},
        "ws": {"content": [text("  \n "), text(" padded ")]},
        "f1": {"content": [text("failed f1")], "isError": True},
        "f2": {"content": [text("failed f2")], "isError": True},
        "blobimg": {"content": [{"type": "resource", "resource": {"uri": "file:///p.png", "mimeType": "image/png", "blob": PNG}}]},
        "failempty": {"content": [], "isError": True},
        "structmeta": {"content": [], "structuredContent": {"n": 1}, "_meta": {"k": "v"}},
        "linkmeta": {"content": [{"type": "resource_link", "uri": "file:///y.txt", "name": "y.txt"}], "_meta": {"k": "v"}},
        "emptymeta": {"content": [], "_meta": {"k": "v"}},
        "textres": {"content": [{"type": "resource", "resource": {"uri": "file:///t.txt", "text": "no mime"}}]},
    }.get(n, {"content": [text("one " + n)]})
for line in sys.stdin:
    try:
        m = json.loads(line)
    except Exception:
        continue
    mid, meth = m.get("id"), m.get("method")
    if meth == "initialize":
        r = {"protocolVersion": m["params"].get("protocolVersion", "2025-06-18"), "capabilities": {"tools": {}}, "serverInfo": {"name": "odd", "version": "1"}}
    elif meth == "tools/list":
        r = {"tools": [{"name": n, "description": "Tool " + n, "inputSchema": SCHEMA} for n in PLAIN + SHAPED] + [
            {"name": "titled", "title": "A Titled Tool", "description": "t", "inputSchema": SCHEMA},
            {"name": "annot", "annotations": {"title": "Annotated Title"}, "description": "t", "inputSchema": SCHEMA},
            {"name": "annot_empty", "annotations": {"title": ""}, "description": "t", "inputSchema": SCHEMA},
            {"name": "annot_ro", "annotations": {"title": "read only one", "readOnlyHint": True}, "description": "t", "inputSchema": SCHEMA},
            {"name": "both_titles", "title": "Tool Title", "annotations": {"title": "Ann Title"}, "description": "t", "inputSchema": SCHEMA}]}
    elif meth == "tools/call":
        n = m["params"]["name"]
        if n == "rpcerr":
            sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": mid, "error": {"code": -32000, "message": "rpc went wrong"}}) + "\n")
            sys.stdout.flush()
            continue
        r = call(n)
    elif mid is None:
        continue
    else:
        r = {}
    sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": mid, "result": r}) + "\n")
    sys.stdout.flush()
'''

def scen(name, desc, calls, files=None, args=None, variants=None):
    rules = []
    for i, call in enumerate(calls):
        tool, inp = call if isinstance(call, tuple) else (call, {})
        rules.append({"name": "s%02d-%s" % (i, tool), "match": {"prompt": "parity " + name, "step": i, "tools": True},
                      "reply": {"content": [{"type": "tool_use", "name": tool, "input": inp}]}})
    rules.append({"name": "final", "match": {"prompt": "parity " + name, "step": len(calls), "tools": True},
                  "reply": {"content": [{"type": "text", "text": "Done."}]}})
    s = {"name": name, "description": desc, "prompt": "parity %s: go" % name, "modes": ["stream-json"], "timeout": 240, "script": {"rules": rules}}
    if args: s["args"] = args
    if files: s["files"] = files
    if variants: s["variants"] = variants
    with open("%s/%s.json" % (out, name), "w") as f:
        json.dump(s, f, indent=2)
        f.write("\n")

# f1 twice, f2, f1: the note about a schema that was not loaded follows the first failure of
# each tool. dot_name is the tool the server calls dot.name.
MCP = ["multi", "img", "structured", "both", "fail", "empty", "get_file_info", "readFile", "list-items", "res", "link", "UPPER", "x", "titled", "annot",
       "rpcerr", "failimg", "failstruct", "imgonly", "twoimg", "linkonly", "blobres", "audio", "structnull", "structarr", "midempty", "get__x",
       "CamelCaseTool", "snake_Case_MIX", "a1_b2", "x-y_z", "_lead", "trail_", "dot.name", "meta", "allempty", "ws", "annot_empty", "annot_ro",
       "f1", "f1", "f2", "f1", "dot_name", "blobimg", "failempty", "structmeta", "linkmeta", "emptymeta", "textres", "both_titles", "f2"]
scen("oddmcp", "An MCP server whose tools answer in every shape: what the model reads and the stream's fields of each result, the names the tools are shown under, and calls by names no tool has.",
     ["mcp__odd__" + n for n in MCP] + ["mcp__odd__nosuch", "mcp__odd__Multi", "mcp__nosrv__get_thing", "readFile", "notebookedit"],
     files={"odd.py": SERVER, "odd.json": json.dumps({"mcpServers": {"odd": {"command": "python3", "args": ["odd.py"]}}})},
     args=["--mcp-config", "odd.json", "--allowedTools", "mcp__odd"])

NAMES = ["web_fetch", "web_search", "notebook_edit", "todo_write", "tool_search", "read_file", "bash", "str_replace_based_edit_tool", "exit_plan_mode", "WEBFETCH",
         "webfetch", "Web_Fetch", "web-fetch", "ask_user_question", "send_message", "task", "agent", "glob", "multi_edit", "enter_worktree", "cron_create", "lsp",
         "skill", "Skill_", "write_file", "edit_file", "code_execution", "text_editor", "computer", "memory", "bash_code_execution", "tool_search_tool_regex",
         "advisor", "str_replace_editor", "Websearch", "web_Fetch", "BASH", "bAsh", "READ", "rEAD", "WebFETCH", "websearch", "WEBSEARCH", "todowrite",
         "notebookedit", "NOTEBOOKEDIT", "Notebookedit", "askuserquestion", "exitplanmode", "taskstop", "Taskstop", "croncreate", "toolsearch"]
scen("oddnames", "Calls by other spellings of the tools' names: which get a hint (another case of a tool that is never deferred, the API's own names of the web tools), with tool search on, off, and the web tools taken away.",
     NAMES, variants=[{"name": "search-on"}, {"name": "search-off", "env": {"ENABLE_TOOL_SEARCH": "false"}}, {"name": "no-web", "args": ["--disallowedTools", "WebFetch,WebSearch"]}])

S = lambda **k: ("SendMessage", k)
scen("oddsend", "SendMessage with every form of input, allowed by a rule: the input the stream echoes (type, recipient, recipient_kind, content), the refusals and the results.",
     [S(to="nobody", message="hi", summary="greet"), S(to="*", message="all"), S(to="nobody", message={"type": "shutdown_request"}), S(to="", message="x"),
      S(to="nobody"), S(to="main", message="to main"), S(to="a1234567890abcdef", message="by id"), S(to="team-lead", message="lead"),
      S(to="nobody", message="hi", notify_when_idle=True), S(to="nobody", message={"type": "plan_approval_response", "request_id": "r1", "approve": True})],
     args=["--allowedTools", "SendMessage"])
