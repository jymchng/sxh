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
    if d.get('type')=='system' and d.get('subtype')=='init': print('init after about %ds'%dt, json.dumps(d.get('mcp_servers')))
    elif d.get('type')=='result': print('result after about %ds'%dt, d.get('subtype'))
"; }
i() { echo "\$ $N -p hi: $1"; $P -p 'hi there' --output-format stream-json --verbose </dev/null 2>&1 | show; }
$P mcp add-json s3 "$(J 3)" >/dev/null
i 'local: init after 3 s'
$P mcp remove s3 >/dev/null; $P mcp add-json s8 "$(J 8)" >/dev/null
i 'local: init after 8 s'
$P mcp add-json s0 "$(J 0)" >/dev/null
i 'local: init after 8 s, and a fast one'
$P mcp remove s8 >/dev/null; $P mcp add-json hang "$H" >/dev/null
i 'local: hanging, and a fast one'
$P mcp remove s0 >/dev/null
i 'local: hanging only'
$P mcp add-json s3 "$(J 3)" >/dev/null
i 'local: hanging, and init after 3 s'
$P mcp add-json -s user u6 "$(J 6)" >/dev/null
i 'local: hanging, init after 3 s; user: init after 6 s'
