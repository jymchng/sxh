. fix.sh
S=$T/srv/srv.py
python3 $S --http 0 $W/port >/dev/null 2>&1 &
hp=$!; trap "kill $hp" EXIT
for i in $(seq 50); do [ -s $W/port ] && break; sleep 0.1; done
PORT=$(cat $W/port)
r mcp add srv -- python3 $S
r mcp add --transport http web http://127.0.0.1:$PORT/mcp
r mcp list
q() { echo "\$ $N -p '$1'"; $P -p "$1" --allowedTools "mcp__srv,mcp__web,ListMcpResourcesTool,ReadMcpResourceTool" --output-format ${2:-text} ${2:+--verbose} </dev/null 2>&1 | sed -E "s/127.0.0.1:$PORT/127.0.0.1:PORT/g"; echo "[exit $?]"; }
q 'hi there' stream-json
for t in ECHO ADD IMAGE FAIL BOOM LONG PROGRESS ASK GROW MIXED STRUCT EMPTY ODD CRASH BADARG NOTOOL LISTRES HTTP DESTROY; do q "do T_$t"; done
q '/mcp__srv__greet Bob happy'
q '/mcp__srv__plain'
q '/mcp__srv__greet'
q '/mcp'
