. $T/cases/fix.sh
# SSE, streamable HTTP and WebSocket servers on localhost (mcpstub).
$T/bin/mcpstub -addr-file $W/addr -log $T/out/mc11.$PROG.stub.log >/dev/null 2>&1 &
hp=$!; trap "kill $hp" EXIT
rm -f $T/out/mc11.$PROG.stub.log
for i in $(seq 50); do [ -s $W/addr ] && break; sleep 0.1; done
A=$(cat $W/addr)
sc() { sed -E "s/$A/127.0.0.1:PORT/g"; }
rr() { echo "\$ $N $*"; $P "$@" </dev/null 2>&1 | sc; echo "[exit $?]"; }
rr mcp add --transport sse ssesrv http://$A/sse
rr mcp add --transport http httpsrv http://$A/mcp
rr mcp add --transport ws wsbad ws://$A/ws
rr mcp add-json wssrv "{\"type\":\"ws\",\"url\":\"ws://$A/ws\"}"
rr mcp add-json deadsse "{\"type\":\"sse\",\"url\":\"http://127.0.0.1:9/sse\"}"
rr mcp add-json deadws "{\"type\":\"ws\",\"url\":\"ws://127.0.0.1:9/ws\"}"
rr mcp list
rr mcp get ssesrv
rr mcp get wssrv
rr mcp get deadws
q() { echo "\$ $N -p '$1'"; $P -p "$1" --allowedTools "mcp__ssesrv,mcp__httpsrv,mcp__wssrv" --output-format ${2:-text} ${2:+--verbose} </dev/null 2>&1 | sc; echo "[exit $?]"; }
q 'hi there' stream-json
for t in SSE HTTP WS SSEADD WSADD; do q "do T_$t"; done
echo "--- stub log"; sed -E 's/^[0-9:.]+ //; s/session=[0-9]+/session=N/' $T/out/mc11.$PROG.stub.log | sc | sort | uniq -c
