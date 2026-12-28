. $T/cases/fix.sh
cp -r $T/rt/md1/w/modp $T/rt/md1/w/badmod $W/
mkdir -p $W/nohook/.claude-plugin $W/nohook/hooks $W/tsmod/.claude-plugin $W/tsmod/hooks $W/str/.claude-plugin $W/str/hooks
printf '{ "name": "nohook", "version": "0.1.0", "description": "d" }\n' > $W/nohook/.claude-plugin/plugin.json
printf '{ "modules": ["./register.js"] }\n' > $W/nohook/hooks/hooks.json
printf 'export function register(on) {\n}\n' > $W/nohook/hooks/register.js
printf '{ "name": "str", "version": "0.1.0", "description": "d" }\n' > $W/str/.claude-plugin/plugin.json
printf '{ "modules": ["./register.js"] }\n' > $W/str/hooks/hooks.json
printf 'export function register(on) {\n  const a = "unterminated\n}\n' > $W/str/hooks/register.js
printf '{ "name": "tsmod", "version": "0.1.0", "description": "d" }\n' > $W/tsmod/.claude-plugin/plugin.json
printf '{ "modules": ["./register.ts"] }\n' > $W/tsmod/hooks/hooks.json
printf 'export function register(on: any) {\n  let x: = 3\n}\n' > $W/tsmod/hooks/register.ts
r plugin validate $W/nohook
r plugin validate $W/str
r plugin validate $W/tsmod
r plugin validate --json $W/modp
r plugin validate --json $W/badmod
echo '$ -p bad, stdout only'; $P -p 'SUFFIX bad' --plugin-dir $W/badmod </dev/null 2>/dev/null; echo "[exit $?]"
echo '$ -p bad, stderr only'; $P -p 'SUFFIX bad' --plugin-dir $W/badmod </dev/null 2>&1 >/dev/null; echo "[exit $?]"
echo '$ -p str, stderr only'; $P -p 'SUFFIX bad' --plugin-dir $W/str </dev/null 2>&1 >/dev/null; echo "[exit $?]"
echo '$ -p bad stream-json'; $P -p 'SUFFIX bad' --plugin-dir $W/badmod --output-format stream-json --verbose </dev/null 2>/dev/null | python3 -c '
import sys,json
for l in sys.stdin:
    try: d=json.loads(l)
    except Exception: print("RAW",l[:200]); continue
    if d.get("type")=="system" and d.get("subtype")=="init": print("init plugins",json.dumps(d.get("plugins")), "plugin_errors", json.dumps(d.get("plugin_errors")))
    elif d.get("type")=="result": print("result", json.dumps(d.get("result")), d.get("is_error"))
    else: print(d.get("type"), d.get("subtype"), json.dumps(d)[:300])
'
