import sys, json
sys.stderr.write("probe-stderr: starting up\n"); sys.stderr.flush()
for line in sys.stdin:
    try: msg = json.loads(line)
    except Exception: continue
    if "id" not in msg: continue
    m = msg.get("method")
    if m == "initialize":
        res = {"protocolVersion": msg["params"].get("protocolVersion", "2025-03-26"), "capabilities": {"tools": {}}, "serverInfo": {"name": "errsrv", "version": "1"}}
        sys.stderr.write("probe-stderr: initialize seen\nprobe-stderr: second line  with  spaces\n"); sys.stderr.flush()
    elif m == "tools/list":
        res = {"tools": [{"name": "hello", "description": "Says hello", "inputSchema": {"type": "object", "properties": {}}}]}
    elif m == "tools/call":
        sys.stderr.write("probe-stderr: tool called\nprobe-stderr: partial"); sys.stderr.flush()
        res = {"content": [{"type": "text", "text": "hello"}]}
    else:
        sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": msg["id"], "error": {"code": -32601, "message": "no"}}) + "\n"); sys.stdout.flush(); continue
    sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": msg["id"], "result": res}) + "\n"); sys.stdout.flush()
