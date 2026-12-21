import sys, json, time, threading
lock=threading.Lock()
def send(o):
    with lock:
        sys.stdout.write(json.dumps(o)+"\n"); sys.stdout.flush()
for line in sys.stdin:
    line=line.strip()
    if not line: continue
    m=json.loads(line); mid=m.get('id'); meth=m.get('method')
    if meth=='initialize':
        send({"jsonrpc":"2.0","id":mid,"result":{"protocolVersion":m['params'].get('protocolVersion','2025-03-26'),"capabilities":{"tools":{}},"serverInfo":{"name":"slow","version":"1"}}})
    elif meth=='tools/list':
        send({"jsonrpc":"2.0","id":mid,"result":{"tools":[
          {"name":"wait","description":"waits","inputSchema":{"type":"object","properties":{"s":{"type":"number"}}},"annotations":{"readOnlyHint":True}},
          {"name":"browser_wait_for","description":"waits","inputSchema":{"type":"object","properties":{"s":{"type":"number"}}},"annotations":{"readOnlyHint":True}},
          {"name":"stamp","description":"time","inputSchema":{"type":"object","properties":{}},"annotations":{"readOnlyHint":True}},
          {"name":"fail","description":"fails","inputSchema":{"type":"object","properties":{"s":{"type":"number"}}}},
          {"name":"act","description":"acts","inputSchema":{"type":"object","properties":{"s":{"type":"number"}}}}]}})
    elif meth=='tools/call':
        def run(m=m, mid=mid):
            p=m['params']; n=p['name']; a=p.get('arguments') or {}
            open('/scratch/mcp-calls.log','a').write('%f start %s\n'%(time.time(),n))
            if n!='stamp': time.sleep(float(a.get('s',30)))
            if n=='fail': send({"jsonrpc":"2.0","id":mid,"result":{"isError":True,"content":[{"type":"text","text":"it broke badly"}]}})
            else: send({"jsonrpc":"2.0","id":mid,"result":{"content":[{"type":"text","text":"%s at %f"%(n,time.time())}]}})
        threading.Thread(target=run).start()
    elif mid is not None:
        send({"jsonrpc":"2.0","id":mid,"result":{}})
