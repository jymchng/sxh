. $T/cases/fix.sh
S=$T/srv/srv.py
J() { echo "{\"command\":\"python3\",\"args\":[\"$S\"],\"env\":{\"SRV_MODE\":\"toolsonly\",\"SRV_INIT_SLEEP\":\"$1\"}}"; }
H="{\"command\":\"python3\",\"args\":[\"$S\"],\"env\":{\"SRV_MODE\":\"hang\"}}"
show() { python3 -c "
import json,sys,time
t0=time.time()
for line in sys.stdin:
    try: d=json.loads(line)
    except Exception: print(line.rstrip()[:200]); continue
    dt=round(time.time()-t0)
    if d.get('type')=='system' and d.get('subtype')=='init': print('init:', ' '.join(s['name']+'='+s['status'] for s in d.get('mcp_servers')))
    elif d.get('type')=='result': print('result', d.get('subtype'))
"; }
i() { echo "\$ $N -p hi: $1"; $P -p 'hi there' --output-format stream-json --verbose </dev/null 2>&1 | show; }
for d in 0 0.3 0.6 1 1.5 2 3; do $P mcp add-json "d${d/./_}" "$(J $d)" >/dev/null; done
i 'local servers that answer initialize after 0 to 3 s'
i 'again'
i 'again'
export MCP_CONNECTION_NONBLOCKING=false
i 'MCP_CONNECTION_NONBLOCKING=false'
unset MCP_CONNECTION_NONBLOCKING; export MCP_CONNECT_TIMEOUT_MS=10000
i 'MCP_CONNECT_TIMEOUT_MS=10000'
