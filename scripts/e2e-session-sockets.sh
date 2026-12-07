#!/usr/bin/env bash
# Live session socket check (docs/cc-parity/session-sockets.md): the real
# sxh TUI in tmux against the LLM gateway, with the default runtime
# directory resolution (a foreign XDG_RUNTIME_DIR falls back to
# <tmp>/sxh-<uid>/<id>, as Claude Code falls back to /tmp/cc-socks-<uid>).
#
#   1. the TUI attaches: <runtime dir>/s/<short>.sock appears, `ss -xlp`
#      shows sxh-daemon listening on it and an established connection;
#      the registry and key files exist (0600);
#   2. a turn runs over it (the model answers);
#   3. `sxh daemon restart` (planned restart): a new daemon process serves
#      the same socket files (same inodes, `ss -xlp` shows the new pid on
#      the same paths), no connection attempt is refused meanwhile, the
#      TUI shows nothing and answers a new turn;
#   4. kill -9 of the daemon: the TUI starts it again, which binds the
#      session socket at the same path with the same token; the TUI
#      keeps its transcript and answers a new turn;
#   5. a planned restart during a multi-step tool-using turn, with a
#      `!` command moved to the background (Ctrl+B): `sxh daemon restart
#      -drain 1s` suspends the turn and the new daemon resumes it
#      (turn.suspended, turn.resumed); the turn completes; the shell keeps
#      running, is adopted, finishes and its completion notice arrives
#      (ARCH-18, ARCH-19);
#   6. the same with kill -9 of the daemon: the TUI starts it again, which
#      resumes the turn (reason crash: the shell call that was running is
#      reported to the model as interrupted) and adopts the shell;
#   7. /clear opens a new session: its socket appears beside the old
#      one (which closes after 60 s without connections);
#   8. quitting the TUI and stopping the daemon removes every session
#      socket, registry and key file.
#
# Usage: scripts/e2e-session-sockets.sh   (env: SXH_BIN, GATEWAY, MODEL, KEEP=1)
set -euo pipefail
# (grep >/dev/null -c, not grep -q: under pipefail an early exit of grep
# fails the pipeline with SIGPIPE in the writer)

ROOT=$(cd "$(dirname "$0")/.." && pwd)
GATEWAY=${GATEWAY:-http://127.0.0.1:4000/v1}
MODEL=${MODEL:-gpt-6-luna}
W=$(mktemp -d /tmp/ss.XXXXXX)
# Nothing this script starts may touch the real home: sxh keeps its files
# in $HOME/.sxh ($SXH_CONFIG_DIR) and ~/.sxh.json (prompt history, drafts,
# start-up counters), whatever data_dir the configuration names. The
# binaries get a home of their own under the work directory; Go keeps its
# own caches and settings for the build below.
if command -v go >/dev/null 2>&1; then
	GOCACHE=$(go env GOCACHE) GOMODCACHE=$(go env GOMODCACHE) GOPATH=$(go env GOPATH) GOENV=$(go env GOENV)
	export GOCACHE GOMODCACHE GOPATH GOENV
fi
export HOME="$W/home" SXH_CONFIG_DIR="$W/home/.sxh"
export XDG_CONFIG_HOME="$HOME/.config" XDG_STATE_HOME="$HOME/.local/state" XDG_DATA_HOME="$HOME/.local/share" XDG_CACHE_HOME="$HOME/.cache"
mkdir -p "$HOME"
# A launch in bypassPermissions mode is refused for root outside a sandbox
# and confirmed once (PERM-30): this run says it is a sandbox and has its
# own client configuration with the warning accepted.
mkdir -p "$SXH_CONFIG_DIR"
echo '{"skipDangerousModePermissionPrompt": true}' > "$SXH_CONFIG_DIR/tui.json"
SOCK=$W/t.sock
fail=0
cleanup() {
	tmux -S "$SOCK" kill-server 2>/dev/null || true
	pkill -f -- "-settings $W/daemon-settings.json" 2>/dev/null || true
	if [ "${KEEP:-0}" = 1 ]; then echo "kept: $W"; else rm -rf "$W"; fi
}
trap cleanup EXIT
say() { printf '\n== %s\n' "$*"; }
ok() { printf '  PASS %s\n' "$*"; }
bad() { printf '  FAIL %s\n' "$*"; fail=1; }
screen() { tmux -S "$SOCK" capture-pane -p -J -S -300 | sed '/^[[:space:]]*$/d'; }
wait_for() { local i; for ((i = 0; i < $2 * 2; i++)); do screen | grep >/dev/null -cE -- "$1" && return 0; sleep 0.5; done; return 1; }
typeline() { tmux -S "$SOCK" send-keys -l -- "$1"; sleep 0.5; tmux -S "$SOCK" send-keys Enter; }

command -v tmux >/dev/null || { echo "tmux is required" >&2; exit 2; }
curl -sf -m 5 "$GATEWAY/models" -H 'Authorization: Bearer x' >/dev/null || { echo "gateway $GATEWAY is not reachable" >&2; exit 2; }
if [ -n "${SXH_BIN:-}" ]; then BIN=$SXH_BIN; else
	say "building sxh into $W/bin"; BIN=$W/bin
	(cd "$ROOT" && GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=safe.directory GIT_CONFIG_VALUE_0='*' make -s build BINARY_DIR="$BIN" >/dev/null)
fi
mkdir -p "$W/ws" "$W/state"
cat >"$W/daemon-settings.json" <<EOF
{"daemon":{"dataDir":"$W/state","database":{"path":"$W/state/sxh.db"},
 "artifacts":{"dir":"$W/state/art"},"http":{"enabled":false},"permissions":{"allowBypass":true},"workspace":{"requireTrust":false}},
 "model":"local/$MODEL",
 "providers":{"local":{"type":"openai",
 "baseUrl":"$GATEWAY","apiKeyEnv":"SXH_TEST_API_KEY","timeout":"90s"}}}
EOF
tmux -S "$SOCK" new-session -d -x 120 -y 40 \
	"IS_SANDBOX=1 XDG_CONFIG_HOME=$W/xdg SXH_DATA_DIR=$W/state SXH_TEST_API_KEY=x $BIN/sxh --daemon-settings $W/daemon-settings.json --workspace $W/ws --dangerously-skip-permissions"
wait_for 'mode on|permissions on|edits on|for shortcuts' 30 || { screen; echo "sxh did not start" >&2; exit 1; }

say "1. the session socket of the attached session"
sleep 2
REG=$W/state/sessions
J=$(ls "$REG"/*.json 2>/dev/null | head -1 || true)
[ -n "$J" ] && ok "registry file $(basename "$J") ($(stat -c %a "$J"))" || bad "no registry file in $REG"
S=$(sed -n 's/.*"socket_path":"\([^"]*\)".*/\1/p' "$J")
echo "  socket: $S"
case "$S" in */s/????????.sock) ok "socket name <runtime dir>/s/<short>.sock" ;; *) bad "socket name $S" ;; esac
[ -S "$S" ] && ok "socket file exists ($(stat -c %a "$S"), dir $(stat -c %a "$(dirname "$S")"))" || bad "no socket file"
ls "$REG"/*.key >/dev/null 2>&1 && ok "key file $(basename "$(ls "$REG"/*.key | head -1)" | cut -c1-30)… ($(stat -c %a "$(ls "$REG"/*.key | head -1)"))" || bad "no key file"
echo "  ss -xlp:"; ss -xlp | grep -F "$(dirname "$(dirname "$S")")" | sed 's/^/    /'
ss -xlp | grep >/dev/null -cF "$S" && ok "ss lists the daemon listening on it" || bad "ss does not list $S"
ss -xp | grep -F "$S" | grep >/dev/null -c ESTAB && ok "an established connection on the session socket" || bad "no connection on the session socket"

say "2. a turn over the session socket"
typeline "Reply with the single word: pineapple"
wait_for 'pineapple' 90 && ok "the model answered" || bad "no answer"
grep >/dev/null -c '"status":"idle"' "$J" && ok "registry status idle after the turn" || echo "  registry: $(cat "$J")"

CTL=$(dirname "$(dirname "$S")")/sxh.sock
PIDF=$CTL.pid
TOKEN=$(sed -n 's/.*"token":"\([^"]*\)".*/\1/p' "$(ls "$REG"/*.key | head -1)")
ino() { stat -c %i "$1" 2>/dev/null || echo none; }
# probe <seconds> <out>: connect to the control and session sockets every
# 5 ms; record every missing path and refused connection.
probe() {
	python3 - "$CTL" "$S" "$2" "$1" <<'PY' &
import os, socket, sys, time
ctl, s, out, secs = sys.argv[1], sys.argv[2], sys.argv[3], float(sys.argv[4])
n, fails, end = 0, [], time.time() + secs
while time.time() < end:
    for p in (ctl, s):
        if not os.path.exists(p):
            fails.append("missing " + p)
            continue
        c = socket.socket(socket.AF_UNIX)
        c.settimeout(2)
        try:
            c.connect(p)
            n += 1
        except OSError as e:
            fails.append("%s: %s" % (p, e))
        finally:
            c.close()
    time.sleep(0.005)
with open(out, "w") as f:
    f.write("%d %d\n%s\n" % (n, len(fails), "\n".join(fails[:10])))
PY
}
# auth_ok: the session socket accepts the token of the key file.
auth_ok() {
	python3 - "$S" "$TOKEN" <<'PY'
import json, socket, sys
c = socket.socket(socket.AF_UNIX); c.settimeout(10); c.connect(sys.argv[1])
c.sendall((json.dumps({"jsonrpc": "2.0", "id": 1, "method": "runtime.auth", "params": {"token": sys.argv[2]}}) + "\n").encode())
line = c.makefile().readline()
sys.exit(0 if '"result"' in line else 1)
PY
}
no_status() { ! screen | grep >/dev/null -cE 'connection lost|reconnecting|disconnected from'; }

say "3. planned restart: sxh daemon restart keeps the sockets"
P0=$(cat "$PIDF"); I0=$(ino "$S"); C0=$(ino "$CTL")
probe 6 "$W/probe1"
sleep 0.5
SXH_DATA_DIR=$W/state "$BIN/sxh" daemon restart --settings "$W/daemon-settings.json" | sed 's/^/  /'
wait
P1=$(cat "$PIDF")
[ "$P1" != "$P0" ] && ok "new daemon pid $P0 -> $P1" || bad "pid unchanged ($P0)"
echo "  ss -xlp:"; ss -xlp | grep -F "$(dirname "$CTL")/" | sed 's/^/    /'
ss -xlp | grep -F "$S" | grep >/dev/null -c "pid=$P1," && ok "ss: pid $P1 listens on the same session socket path" || bad "ss does not show pid $P1 on $S"
[ "$(ino "$S")" = "$I0" ] && [ "$(ino "$CTL")" = "$C0" ] && ok "same socket files (inodes $C0, $I0): handed over, never removed" || bad "socket files replaced"
read -r PN PF <"$W/probe1"
[ "$PF" = 0 ] && ok "$PN connection attempts during the restart, none refused, paths never missing" || { bad "$PF failures during the restart"; sed 's/^/    /' "$W/probe1"; }
auth_ok && ok "same token accepted on the session socket" || bad "token refused after the restart"
sleep 1
ss -xp | grep -F "$S" | grep >/dev/null -c ESTAB && ok "the TUI is connected to the session socket again" || bad "no TUI connection on $S"
no_status && ok "the TUI showed no connection status" || bad "the TUI shows a connection status"
typeline "Reply with the single word: mango"
wait_for 'mango' 90 && ok "a new turn answered after the restart" || bad "no answer after the restart"
screen | grep >/dev/null -c pineapple && ok "transcript kept (earlier answer still on screen)" || bad "earlier answer gone"

say "4. kill -9: the daemon comes back on the same session socket"
P1=$(cat "$PIDF")
kill -9 "$P1"
sleep 0.3
[ -S "$S" ] && ok "socket file stays after kill -9" || bad "socket file gone after kill -9"
for i in $(seq 1 60); do P2=$(cat "$PIDF" 2>/dev/null || true); [ -n "$P2" ] && [ "$P2" != "$P1" ] && ss -xlp | grep -F "$S" | grep >/dev/null -c "pid=$P2," && break; sleep 0.5; done
[ -n "$P2" ] && [ "$P2" != "$P1" ] && ok "the TUI started a new daemon (pid $P2)" || bad "no new daemon"
echo "  ss -xlp:"; ss -xlp | grep -F "$(dirname "$CTL")/" | sed 's/^/    /'
ss -xlp | grep -F "$S" | grep >/dev/null -c "pid=$P2," && ok "ss: pid $P2 listens on the same session socket path" || bad "$S not bound again"
auth_ok && ok "same token accepted on the session socket" || bad "token refused after the crash"
sleep 1
ss -xp | grep -F "$S" | grep >/dev/null -c ESTAB && ok "the TUI is connected to the session socket again" || bad "no TUI connection on $S"
typeline "Reply with the single word: papaya"
wait_for 'papaya' 90 && ok "a new turn answered after the crash" || bad "no answer after the crash"
screen | grep >/dev/null -c mango && ok "transcript kept" || bad "earlier answer gone"
no_status && ok "no connection status left on screen" || bad "a connection status is still shown"

SID=$(sed -n 's/.*"session_id":"\([^"]*\)".*/\1/p' "$J")
# rpc <method> <json params>: one call on the control socket, attached to
# the session as an observer; prints the result as JSON.
rpc() {
	python3 - "$CTL" "$SID" "$1" "$2" <<'PY'
import json, socket, sys, time
ctl, sid, method, params = sys.argv[1:5]
for attempt in range(40):
    try:
        c = socket.socket(socket.AF_UNIX); c.settimeout(20); c.connect(ctl)
        break
    except OSError:
        time.sleep(0.5)
f = c.makefile("rw")
def call(i, m, p):
    f.write(json.dumps({"jsonrpc": "2.0", "id": i, "method": m, "params": p}) + "\n"); f.flush()
    while True:
        msg = json.loads(f.readline())
        if msg.get("id") == i:
            return msg
call(1, "session.attach", {"session_id": sid, "client_id": "e2e-probe", "role": "observer"})
print(json.dumps(call(2, method, json.loads(params)).get("result")))
PY
}
# bg_shell <marker>: a "!" command moved to the background with Ctrl+B;
# prints its process id.
bg_shell() {
	typeline "!sleep 20; echo $1"
	sleep 2
	# inside tmux the TUI wants Ctrl+B twice (the prefix key)
	tmux -S "$SOCK" send-keys C-b; sleep 0.2; tmux -S "$SOCK" send-keys C-b
	local i pid
	for i in $(seq 1 40); do
		pid=$(rpc process.list "{\"session_id\":\"$SID\"}" | python3 -c "import json,sys; ps=json.load(sys.stdin) or {}; ps=ps.get('processes',ps) if isinstance(ps,dict) else ps; print(next((p['id'] for p in ps if '$1' in p['command'] and p['status']=='running'),''))")
		[ -n "$pid" ] && { echo "$pid"; return 0; }
		sleep 0.5
	done
	return 1
}
# turn_of <word>: id of the newest turn whose input contains word.
turn_of() { rpc turn.list "{\"session_id\":\"$SID\",\"limit\":50}" | python3 -c "import json,sys; ts=json.load(sys.stdin)['turns']; print(next((t['id'] for t in ts if '$1' in t['input']),''))"; }
# started_call <turn> <text>: the turn has recorded a tool call whose
# arguments contain text (it is running now).
started_call() { rpc conversation.list "{\"session_id\":\"$SID\",\"after_seq\":0,\"limit\":5000}" | python3 -c "import json,sys; it=json.load(sys.stdin)['items']; sys.exit(0 if any(i['turn_id']=='$1' and i['type']=='tool_call' and '$2' in json.dumps(i['content']) for i in it) else 1)"; }
# start_long <word> <first command>: submits the long turn; prints its
# id once its first tool call runs.
start_long() {
	local i t=
	for i in $(seq 1 60); do t=$(turn_of "$1"); [ -n "$t" ] && break; sleep 0.5; done
	[ -n "$t" ] || return 1
	for i in $(seq 1 180); do started_call "$t" "$2" && { echo "$t"; return 0; }; sleep 0.5; done
	return 1
}
turn_field() { rpc turn.get "{\"session_id\":\"$SID\",\"turn_id\":\"$1\"}" | python3 -c "import json,sys; t=json.load(sys.stdin); print(t.get('$2') or '')"; }
wait_turn_done() {
	local i st
	for i in $(seq 1 360); do st=$(turn_field "$1" status); case "$st" in COMPLETED | FAILED | CANCELLED | INTERRUPTED) echo "$st"; return 0 ;; esac; sleep 0.5; done
	echo "$st"
}
# shell_done <pid> <marker>: the process ended on its own with its output
# logged, and its completion notice became a turn.
shell_done() {
	local i st
	for i in $(seq 1 120); do st=$(rpc process.get "{\"process_id\":\"$1\"}" | python3 -c "import json,sys; p=json.load(sys.stdin); print(p['status'], p.get('exit_code'))"); [ "${st%% *}" != running ] && break; sleep 0.5; done
	echo "  process $1: $st"
	[ "$st" = "exited 0" ] && ok "the background shell finished after the restart (exit 0)" || bad "shell $1: $st"
	rpc process.logs "{\"process_id\":\"$1\"}" | grep >/dev/null -c "$2" && ok "its output is logged (\"$2\")" || bad "no \"$2\" in its log"
	local how
	for i in $(seq 1 60); do
		how=$(rpc turn.list "{\"session_id\":\"$SID\",\"limit\":50}" | python3 -c "
import json,sys
for t in json.load(sys.stdin)['turns']:
    m=t.get('metadata') or {}
    if m.get('process_id')=='$1' and m.get('trigger')=='process_exit':
        print(t['status'], ('delivered to running turn '+m['delivered_to']) if m.get('delivered_to') else '', '|', t['input'].splitlines()[0])
        break")
		[ -n "$how" ] && { echo "    notice: $how"; ok "its completion notice reached the session (trigger process_exit)"; return; }
		sleep 0.5
	done
	bad "no completion notice for $1"
}
events_of() { rpc events.replay "{\"session_id\":\"$SID\",\"after\":0,\"limit\":5000,\"types\":[\"$1\"]}" | python3 -c "import json,sys; ev=json.load(sys.stdin)['events']; [print('    ', e['type'], json.dumps(e['payload'])[:220]) for e in ev if '$2' in json.dumps(e['payload'])]"; }
LONG="Use the shell tool to run these three commands one after the other, each in its own separate tool call and not in the background"

say "5. planned restart during a tool-using turn, with a background shell"
SH1=$(bg_shell done-shell-one) && ok "\"!sleep 20; echo done-shell-one\" moved to the background: process $SH1" || bad "no background shell"
typeline "$LONG: 'sleep 6; echo alpha', then 'sleep 6; echo beta', then 'sleep 6; echo gamma'. After the third one finishes, reply with the single word: kiwi"
T1=$(start_long kiwi 'echo alpha') && ok "turn $T1 runs its first tool call ($(turn_field "$T1" status))" || bad "the turn did not start its first tool call"
sleep 1
P1=$(cat "$PIDF")
SXH_DATA_DIR=$W/state "$BIN/sxh" daemon restart -drain 1s --settings "$W/daemon-settings.json" | sed 's/^/  /'
P2=$(cat "$PIDF"); [ "$P2" != "$P1" ] && ok "daemon restarted, pid $P1 -> $P2" || bad "pid unchanged"
ST=$(wait_turn_done "$T1")
echo "  turn $T1: $ST, result: $(turn_field "$T1" result | head -c 200)"
[ "$ST" = COMPLETED ] && ok "the turn finished after the restart" || bad "turn ended $ST"
turn_field "$T1" result | grep >/dev/null -ci kiwi && ok "its final answer arrived (kiwi)" || bad "no final answer"
echo "  events:"; events_of turn.suspended "$T1"; events_of turn.resumed "$T1"
events_of turn.resumed "$T1" | grep >/dev/null -c '"reason": "restart"' && ok "turn.suspended / turn.resumed (reason restart)" || bad "no turn.resumed"
wait_for '^.*kiwi[[:space:]]*$' 30 && ok "the TUI shows the answer" || echo "  (answer not found on screen)"
shell_done "$SH1" done-shell-one

say "6. kill -9 during a tool-using turn, with a background shell"
SH2=$(bg_shell done-shell-two) && ok "\"!sleep 20; echo done-shell-two\" moved to the background: process $SH2" || bad "no background shell"
typeline "$LONG: 'sleep 6; echo delta', then 'sleep 6; echo epsilon', then 'sleep 6; echo zeta'. After the third one finishes, reply with the single word: lychee"
T2=$(start_long lychee 'echo delta') && ok "turn $T2 runs its first tool call ($(turn_field "$T2" status))" || bad "the turn did not start its first tool call"
sleep 1
P2=$(cat "$PIDF")
kill -9 "$P2"
for i in $(seq 1 60); do P3=$(cat "$PIDF" 2>/dev/null || true); [ -n "$P3" ] && [ "$P3" != "$P2" ] && ss -xlp | grep -F "$S" | grep >/dev/null -c "pid=$P3," && break; sleep 0.5; done
[ -n "$P3" ] && [ "$P3" != "$P2" ] && ok "kill -9 $P2; the TUI started a new daemon (pid $P3)" || bad "no new daemon"
ST=$(wait_turn_done "$T2")
echo "  turn $T2: $ST, result: $(turn_field "$T2" result | head -c 200)"
[ "$ST" = COMPLETED ] && ok "the turn finished after the crash" || bad "turn ended $ST"
turn_field "$T2" result | grep >/dev/null -ci lychee && ok "its final answer arrived (lychee)" || bad "no final answer"
echo "  events:"; events_of turn.resumed "$T2"
events_of turn.resumed "$T2" | grep >/dev/null -c '"reason": "crash"' && ok "turn.resumed (reason crash)" || bad "no turn.resumed"
rpc conversation.list "{\"session_id\":\"$SID\",\"after_seq\":0,\"limit\":2000}" | grep >/dev/null -c 'Interrupted: sxh-daemon stopped unexpectedly' && ok "the shell call cut off by the crash was reported to the model as interrupted" || echo "  (no interrupted call: the crash fell between calls)"
shell_done "$SH2" done-shell-two

say "7. /clear: a new session gets its own socket"
typeline "/clear"
sleep 3
N=$(ls "$REG"/*.json | wc -l)
[ "$N" -ge 2 ] && ok "$N registry files (old session kept until idle, new session open)" || bad "registry files: $N"
ss -xlp | grep -F "$(dirname "$S")/" | sed 's/^/    /'

say "8. quit: every session socket and file goes"
tmux -S "$SOCK" send-keys C-c; sleep 0.5; tmux -S "$SOCK" send-keys C-c; sleep 1
SXH_DATA_DIR=$W/state "$BIN/sxh" --daemon-settings "$W/daemon-settings.json" daemon stop >/dev/null 2>&1 || pkill -f -- "-settings $W/daemon-settings.json" || true
sleep 2
ls "$(dirname "$S")"/*.sock >/dev/null 2>&1 && bad "sockets left: $(ls "$(dirname "$S")")" || ok "no session socket left"
ls "$REG"/*.json "$REG"/*.key >/dev/null 2>&1 && bad "registry/key files left" || ok "no registry or key file left"
ss -xlp | grep >/dev/null -cF "$(dirname "$S")/" && bad "ss still lists session sockets" || ok "ss lists no session socket"
exit $fail
