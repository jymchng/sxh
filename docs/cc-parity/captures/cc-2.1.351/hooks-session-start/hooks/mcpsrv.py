#!/usr/bin/env python3
# Minimal stdio MCP server: one tool "note" that returns plain text. Logs calls to $MCPLOG.
import sys, json, os, time
# MCPDELAY=<seconds>: wait that long before answering initialize (a slow-starting server)
log = os.environ.get("MCPLOG")
def w(o):
    sys.stdout.write(json.dumps(o) + "\n"); sys.stdout.flush()
for line in sys.stdin:
    line = line.strip()
    if not line: continue
    m = json.loads(line)
    if log: open(log, "a").write(line + "\n")
    i = m.get("id"); meth = m.get("method")
    if meth == "initialize":
        time.sleep(float(os.environ.get("MCPDELAY", "0")))
        w({"jsonrpc":"2.0","id":i,"result":{"protocolVersion":m["params"].get("protocolVersion","2025-06-18"),"capabilities":{"tools":{}},"serverInfo":{"name":"sgn","version":"1"}}})
    elif meth == "tools/list":
        w({"jsonrpc":"2.0","id":i,"result":{"tools":[{"name":"note","description":"returns a note","inputSchema":{"type":"object","properties":{"q":{"type":"string"}}}}]}})
    elif meth == "tools/call":
        mode = os.environ.get("MCPMODE", "plain")
        text = "SGN-MCP plain text for the prompt" if mode == "plain" else json.dumps({"hookSpecificOutput":{"hookEventName":"UserPromptSubmit","additionalContext":"SGN-MCP json context"}})
        w({"jsonrpc":"2.0","id":i,"result":{"content":[{"type":"text","text":text}]}})
    elif i is not None:
        w({"jsonrpc":"2.0","id":i,"result":{}})
