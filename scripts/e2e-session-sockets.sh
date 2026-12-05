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
#   5. /clear opens a new session: its socket appears beside the old
#      one (which closes after 60 s without connections);
#   6. quitting the TUI and stopping the daemon removes every session
#      socket, registry and key file.
#
# Usage: scripts/e2e-session-sockets.sh   (env: SXH_BIN, GATEWAY, MODEL, KEEP=1)
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
GATEWAY=${GATEWAY:-http://127.0.0.1:4000/v1}
MODEL=${MODEL:-gpt-6-luna}
W=$(mktemp -d /tmp/ss.XXXXXX)
SOCK=$W/t.sock
fail=0
cleanup() {
	tmux -S "$SOCK" kill-server 2>/dev/null || true
	pkill -f -- "-config $W/config.json" 2>/dev/null || true
	if [ "${KEEP:-0}" = 1 ]; then echo "kept: $W"; else rm -rf "$W"; fi
}
trap cleanup EXIT
say() { printf '\n== %s\n' "$*"; }
ok() { printf '  PASS %s\n' "$*"; }
bad() { printf '  FAIL %s\n' "$*"; fail=1; }
screen() { tmux -S "$SOCK" capture-pane -p -J -S -300 | sed '/^[[:space:]]*$/d'; }
wait_for() { local i; for ((i = 0; i < $2 * 2; i++)); do screen | grep -Eq -- "$1" && return 0; sleep 0.5; done; return 1; }
typeline() { tmux -S "$SOCK" send-keys -l -- "$1"; sleep 0.5; tmux -S "$SOCK" send-keys Enter; }

command -v tmux >/dev/null || { echo "tmux is required" >&2; exit 2; }
curl -sf -m 5 "$GATEWAY/models" -H 'Authorization: Bearer x' >/dev/null || { echo "gateway $GATEWAY is not reachable" >&2; exit 2; }
if [ -n "${SXH_BIN:-}" ]; then BIN=$SXH_BIN; else
	say "building sxh into $W/bin"; BIN=$W/bin
	(cd "$ROOT" && GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=safe.directory GIT_CONFIG_VALUE_0='*' make -s build BINARY_DIR="$BIN" >/dev/null)
fi
mkdir -p "$W/ws" "$W/state"
cat >"$W/config.json" <<EOF
{"data_dir":"$W/state","database":{"path":"$W/state/sxh.db"},
 "artifacts":{"dir":"$W/state/art"},"http":{"enabled":false},"permissions":{"allow_bypass":true},
 "providers":{"default":"local","registry":{"local":{"type":"openai","model":"$MODEL",
 "base_url":"$GATEWAY","api_key_env":"SXH_TEST_API_KEY","timeout":"90s"}}}}
EOF
tmux -S "$SOCK" new-session -d -x 120 -y 40 \
	"SXH_DATA_DIR=$W/state SXH_TEST_API_KEY=x $BIN/sxh --config $W/config.json --workspace $W/ws --dangerously-skip-permissions"
wait_for 'for shortcuts' 30 || { screen; echo "sxh did not start" >&2; exit 1; }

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
ss -xlp | grep -qF "$S" && ok "ss lists the daemon listening on it" || bad "ss does not list $S"
ss -xp | grep -F "$S" | grep -q ESTAB && ok "an established connection on the session socket" || bad "no connection on the session socket"

say "2. a turn over the session socket"
typeline "Reply with the single word: pineapple"
wait_for 'pineapple' 90 && ok "the model answered" || bad "no answer"
grep -q '"status":"idle"' "$J" && ok "registry status idle after the turn" || echo "  registry: $(cat "$J")"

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
no_status() { ! screen | grep -Eq 'connection lost|reconnecting|disconnected from'; }

say "3. planned restart: sxh daemon restart keeps the sockets"
P0=$(cat "$PIDF"); I0=$(ino "$S"); C0=$(ino "$CTL")
probe 6 "$W/probe1"
sleep 0.5
SXH_DATA_DIR=$W/state "$BIN/sxh" daemon restart --config "$W/config.json" | sed 's/^/  /'
wait
P1=$(cat "$PIDF")
[ "$P1" != "$P0" ] && ok "new daemon pid $P0 -> $P1" || bad "pid unchanged ($P0)"
echo "  ss -xlp:"; ss -xlp | grep -F "$(dirname "$CTL")/" | sed 's/^/    /'
ss -xlp | grep -F "$S" | grep -q "pid=$P1," && ok "ss: pid $P1 listens on the same session socket path" || bad "ss does not show pid $P1 on $S"
[ "$(ino "$S")" = "$I0" ] && [ "$(ino "$CTL")" = "$C0" ] && ok "same socket files (inodes $C0, $I0): handed over, never removed" || bad "socket files replaced"
read -r PN PF <"$W/probe1"
[ "$PF" = 0 ] && ok "$PN connection attempts during the restart, none refused, paths never missing" || { bad "$PF failures during the restart"; sed 's/^/    /' "$W/probe1"; }
auth_ok && ok "same token accepted on the session socket" || bad "token refused after the restart"
sleep 1
ss -xp | grep -F "$S" | grep -q ESTAB && ok "the TUI is connected to the session socket again" || bad "no TUI connection on $S"
no_status && ok "the TUI showed no connection status" || bad "the TUI shows a connection status"
typeline "Reply with the single word: mango"
wait_for 'mango' 90 && ok "a new turn answered after the restart" || bad "no answer after the restart"
screen | grep -q pineapple && ok "transcript kept (earlier answer still on screen)" || bad "earlier answer gone"

say "4. kill -9: the daemon comes back on the same session socket"
P1=$(cat "$PIDF")
kill -9 "$P1"
sleep 0.3
[ -S "$S" ] && ok "socket file stays after kill -9" || bad "socket file gone after kill -9"
for i in $(seq 1 60); do P2=$(cat "$PIDF" 2>/dev/null || true); [ -n "$P2" ] && [ "$P2" != "$P1" ] && ss -xlp | grep -F "$S" | grep -q "pid=$P2," && break; sleep 0.5; done
[ -n "$P2" ] && [ "$P2" != "$P1" ] && ok "the TUI started a new daemon (pid $P2)" || bad "no new daemon"
echo "  ss -xlp:"; ss -xlp | grep -F "$(dirname "$CTL")/" | sed 's/^/    /'
ss -xlp | grep -F "$S" | grep -q "pid=$P2," && ok "ss: pid $P2 listens on the same session socket path" || bad "$S not bound again"
auth_ok && ok "same token accepted on the session socket" || bad "token refused after the crash"
sleep 1
ss -xp | grep -F "$S" | grep -q ESTAB && ok "the TUI is connected to the session socket again" || bad "no TUI connection on $S"
typeline "Reply with the single word: papaya"
wait_for 'papaya' 90 && ok "a new turn answered after the crash" || bad "no answer after the crash"
screen | grep -q mango && ok "transcript kept" || bad "earlier answer gone"
no_status && ok "no connection status left on screen" || bad "a connection status is still shown"

say "5. /clear: a new session gets its own socket"
typeline "/clear"
sleep 3
N=$(ls "$REG"/*.json | wc -l)
[ "$N" -ge 2 ] && ok "$N registry files (old session kept until idle, new session open)" || bad "registry files: $N"
ss -xlp | grep -F "$(dirname "$S")/" | sed 's/^/    /'

say "6. quit: every session socket and file goes"
tmux -S "$SOCK" send-keys C-c; sleep 0.5; tmux -S "$SOCK" send-keys C-c; sleep 1
SXH_DATA_DIR=$W/state "$BIN/sxh" --config "$W/config.json" daemon stop >/dev/null 2>&1 || pkill -f -- "-config $W/config.json" || true
sleep 2
ls "$(dirname "$S")"/*.sock >/dev/null 2>&1 && bad "sockets left: $(ls "$(dirname "$S")")" || ok "no session socket left"
ls "$REG"/*.json "$REG"/*.key >/dev/null 2>&1 && bad "registry/key files left" || ok "no registry or key file left"
ss -xlp | grep -qF "$(dirname "$S")/" && bad "ss still lists session sockets" || ok "ss lists no session socket"
exit $fail
