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
#   3. /clear opens a new session: its socket appears beside the old
#      one (which closes after 60 s without connections);
#   4. quitting the TUI and stopping the daemon removes every session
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

say "3. /clear: a new session gets its own socket"
typeline "/clear"
sleep 3
N=$(ls "$REG"/*.json | wc -l)
[ "$N" -ge 2 ] && ok "$N registry files (old session kept until idle, new session open)" || bad "registry files: $N"
ss -xlp | grep -F "$(dirname "$S")/" | sed 's/^/    /'

say "4. quit: every session socket and file goes"
tmux -S "$SOCK" send-keys C-c; sleep 0.5; tmux -S "$SOCK" send-keys C-c; sleep 1
SXH_DATA_DIR=$W/state "$BIN/sxh" --config "$W/config.json" daemon stop >/dev/null 2>&1 || pkill -f -- "-config $W/config.json" || true
sleep 2
ls "$(dirname "$S")"/*.sock >/dev/null 2>&1 && bad "sockets left: $(ls "$(dirname "$S")")" || ok "no session socket left"
ls "$REG"/*.json "$REG"/*.key >/dev/null 2>&1 && bad "registry/key files left" || ok "no registry or key file left"
ss -xlp | grep -qF "$(dirname "$S")/" && bad "ss still lists session sockets" || ok "ss lists no session socket"
exit $fail
