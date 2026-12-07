#!/usr/bin/env bash
# Live /goal parity check: sxh against Claude Code's behaviour.
#
# Drives the real sxh TUI in tmux against the live LLM gateway and checks
# the /goal behaviour Claude Code has (verified against Claude Code
# 2.1.336, 2026-12-04):
#   1. "Goal set: <condition>" is printed once, for the /goal prompt only;
#      a message queued during the goal's turn renders as the user's
#      prompt ("❯ <message>"), never as another "Goal set:" line.
#   2. Esc during a goal turn interrupts it but does NOT clear the goal:
#      the footer still shows "◎ /goal active" and no "Goal cleared" line
#      appears.
#   3. /goal clear prints "Goal cleared: <condition>" and the footer drops
#      the goal.
#   4. (verified against Claude Code 2.1.336, 2026-12-06) while background
#      work runs the goal is not evaluated: no "Continuing toward the
#      goal" row; an idle check-in "● Goal check-in: background work still
#      running" comes after goals.checkin_interval (1m here, Claude Code's
#      CLAUDE_CODE_GOAL_CHECKIN_MINUTES=1); the turn the work's completion
#      notice starts is evaluated ("Goal achieved"). DEFER=0 skips it.
# With CC=1 the same steps also run in Claude Code (`claude` on PATH,
# logged in) and both screens are printed side by side for comparison.
#
# Usage: scripts/e2e-goal-parity.sh            (sxh only)
#        CC=1 scripts/e2e-goal-parity.sh       (sxh, then Claude Code)
# Env:   SXH_BIN   directory with sxh and sxh-daemon (default: build into
#                  the work dir from this checkout)
#        GATEWAY   OpenAI-compatible base URL (default http://127.0.0.1:4000/v1)
#        MODEL     model name (default gpt-6-luna)
#        KEEP=1    keep the work dir and tmux servers for inspection
# tmux uses -S with a short private socket (tmux -L fails on this machine).
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
GATEWAY=${GATEWAY:-http://127.0.0.1:4000/v1}
MODEL=${MODEL:-gpt-6-luna}
W=$(mktemp -d /tmp/gp.XXXXXX)
# Nothing this script starts may touch the real home: sxh keeps its files
# in $HOME/.sxh ($SXH_CONFIG_DIR) and ~/.sxh.json (prompt history, drafts,
# start-up counters), whatever data_dir the configuration names. The
# binaries get a home of their own under the work directory; Go keeps its
# own caches and settings for the build below.
REAL_HOME=$HOME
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
CSOCK=$W/c.sock
fail=0

cleanup() {
	tmux -S "$SOCK" kill-server 2>/dev/null || true
	tmux -S "$CSOCK" kill-server 2>/dev/null || true
	tmux -S "$W/d.sock" kill-server 2>/dev/null || true
	# `sxh daemon stop` does not reach a daemon started with -socket/-settings
	# (no pid file), so stop it by its private settings path.
	pkill -f -- "-settings $W/daemon-settings.json" 2>/dev/null || true
	if [ "${KEEP:-0}" = 1 ]; then echo "kept: $W"; else rm -rf "$W"; fi
}
trap cleanup EXIT

say() { printf '\n== %s\n' "$*"; }
ok() { printf '  PASS %s\n' "$*"; }
bad() { printf '  FAIL %s\n' "$*"; fail=1; }
screen() { tmux -S "$1" capture-pane -p -J -S -200 | sed '/^[[:space:]]*$/d'; }

# wait_for SOCK REGEX SECONDS: wait until the screen matches.
wait_for() {
	local i
	for ((i = 0; i < $3 * 2; i++)); do
		screen "$1" | grep -Eq -- "$2" && return 0
		sleep 0.5
	done
	return 1
}

typeline() { # SOCK TEXT: type the text and submit it
	tmux -S "$1" send-keys -l -- "$2"
	sleep 0.5
	tmux -S "$1" send-keys Enter
}

command -v tmux >/dev/null || { echo "tmux is required" >&2; exit 2; }
curl -sf -m 5 "$GATEWAY/models" -H 'Authorization: Bearer x' >/dev/null ||
	{ echo "gateway $GATEWAY is not reachable" >&2; exit 2; }

if [ -n "${SXH_BIN:-}" ]; then
	BIN=$SXH_BIN
else
	say "building sxh into $W/bin"
	BIN=$W/bin
	(cd "$ROOT" && GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=safe.directory GIT_CONFIG_VALUE_0='*' \
		make -s build BINARY_DIR="$BIN" >/dev/null)
fi

mkdir -p "$W/ws" "$W/state"
cat >"$W/daemon-settings.json" <<EOF
{"daemon":{"dataDir":"$W/state","database":{"path":"$W/state/sxh.db"},"socket":{"path":"$W/state/s.sock"},
 "artifacts":{"dir":"$W/state/art"},"http":{"enabled":false},"permissions":{"allowBypass":true},"workspace":{"requireTrust":false},
 "goals":{"checkinInterval":"1m"}},
 "model":"local/$MODEL",
 "providers":{"local":{"type":"openai",
 "baseUrl":"$GATEWAY","apiKeyEnv":"SXH_TEST_API_KEY","timeout":"90s"}}}
EOF

GOAL='files a.txt b.txt c.txt exist in the workspace, each created by its own shell command that first runs sleep 8'
QUEUED='keep each file empty'

say "sxh: /goal, then a queued message during the goal's turn"
tmux -S "$SOCK" new-session -d -x 120 -y 50 \
	"IS_SANDBOX=1 XDG_CONFIG_HOME=$W/xdg SXH_TEST_API_KEY=x $BIN/sxh --daemon-settings $W/daemon-settings.json --workspace $W/ws --dangerously-skip-permissions"
wait_for "$SOCK" 'mode on|permissions on|edits on|for shortcuts' 30 || { screen "$SOCK"; echo "sxh did not start" >&2; exit 1; }
typeline "$SOCK" "/goal $GOAL"
wait_for "$SOCK" 'Goal set: files a.txt' 30 && ok "Goal set shown" || bad "no Goal set line"
wait_for "$SOCK" 'esc to interrupt' 30 || true
sleep 2
typeline "$SOCK" "$QUEUED"
# The queued message is taken at the next tool round (or after the turn).
if wait_for "$SOCK" "❯ $QUEUED" 60; then ok "queued message renders as the user's prompt"; else bad "queued message not shown as a prompt"; fi
sleep 3
n=$(screen "$SOCK" | grep -c 'Goal set:' || true)
[ "$n" = 1 ] && ok "exactly one Goal set line" || bad "Goal set lines: $n (want 1)"
screen "$SOCK" | grep -q "Goal set: $QUEUED" && bad "queued message rendered as Goal set" || ok "no Goal set: <queued message>"

say "sxh: Esc interrupts the turn but keeps the goal"
wait_for "$SOCK" 'esc to interrupt' 30 || true
tmux -S "$SOCK" send-keys Escape
wait_for "$SOCK" 'Interrupted' 15 && ok "turn interrupted" || bad "no Interrupted line"
sleep 2
s=$(screen "$SOCK")
if grep -q 'Goal cleared' <<<"$s"; then bad "goal cleared on interrupt"; else ok "no Goal cleared line"; fi
if grep -Eq '◎ /goal (active|paused)|Goal achieved' <<<"$s"; then ok "goal still active after Esc"; else bad "footer lost the goal after Esc"; fi
SXH_SCREEN_ESC=$s

say "sxh: /goal clear once the session is idle"
# The queued message may start its own turn after the interrupt; goal
# lines render under a finished turn, so wait for the session to go idle.
for ((i = 0; i < 180; i++)); do
	screen "$SOCK" | tail -n 4 | grep -q 'esc to interrupt' || break
	sleep 0.5
done
typeline "$SOCK" "/goal clear"
if wait_for "$SOCK" 'Goal cleared: |Goal achieved|No goal' 20; then ok "goal cleared by the user"; else bad "no Goal cleared line"; fi
sleep 1
screen "$SOCK" | tail -n 4 | grep -q '/goal active' && bad "footer still shows the goal" || ok "footer dropped the goal"
SXH_SCREEN_END=$(screen "$SOCK")

if [ "${DEFER:-1}" = 1 ]; then
	say "sxh: background work defers the goal evaluation (a fresh TUI and session)"
	DSOCK=$W/d.sock
	mkdir -p "$W/ws2"
	tmux -S "$DSOCK" new-session -d -x 120 -y 50 \
		"IS_SANDBOX=1 XDG_CONFIG_HOME=$W/xdg SXH_TEST_API_KEY=x $BIN/sxh --daemon-settings $W/daemon-settings.json --workspace $W/ws2 --dangerously-skip-permissions"
	wait_for "$DSOCK" 'mode on|permissions on|edits on|for shortcuts' 30 || { screen "$DSOCK"; echo "sxh did not start" >&2; exit 1; }
	typeline "$DSOCK" "Run this exact command in the background (execute_shell with run_in_background true): sleep 85; echo DONE > done.txt   Then end your turn at once without waiting or checking."
	wait_for "$DSOCK" 'esc to interrupt' 20 || true
	for ((i = 0; i < 120; i++)); do
		screen "$DSOCK" | tail -n 4 | grep -q 'esc to interrupt' || break
		sleep 0.5
	done
	typeline "$DSOCK" "/goal the file done.txt exists in the workspace and contains DONE"
	if wait_for "$DSOCK" 'Goal check-in: background work still running' 120; then
		ok "idle check-in shown while the background command runs"
	else
		bad "no Goal check-in row"
	fi
	if wait_for "$DSOCK" 'Goal achieved' 150; then ok "goal evaluated after the work reported back"; else bad "goal not achieved"; fi
	SXH_SCREEN_DEFER=$(screen "$DSOCK")
	if grep -Eq 'Goal not yet met|Continuing toward the goal' <<<"$SXH_SCREEN_DEFER"; then bad "a continuation was sent while background work ran"; else ok "no continuation while background work ran"; fi
	tmux -S "$DSOCK" kill-server 2>/dev/null || true
	say "sxh screen of the deferral"; printf '%s\n' "$SXH_SCREEN_DEFER" | tail -n 30
fi

if [ "${CC:-0}" = 1 ]; then
	command -v claude >/dev/null || { echo "CC=1 needs claude on PATH" >&2; exit 2; }
	say "Claude Code: the same steps"
	mkdir -p "$W/cc"
	CGOAL='files a.txt b.txt c.txt exist in this directory, each written with the Write tool, listing the directory before each'
	# Claude Code runs as the user: with the real home, where its sign-in is.
	tmux -S "$CSOCK" new-session -d -x 120 -y 50 -c "$W/cc" "env HOME='$REAL_HOME' claude --permission-mode acceptEdits"
	wait_for "$CSOCK" 'accept edits on' 40 || { screen "$CSOCK"; echo "claude did not start" >&2; exit 1; }
	typeline "$CSOCK" "/goal $CGOAL"
	wait_for "$CSOCK" 'Goal set:' 30 || true
	wait_for "$CSOCK" 'esc to interrupt' 30 || true
	sleep 2
	typeline "$CSOCK" "$QUEUED"
	sleep 6
	tmux -S "$CSOCK" send-keys Escape
	sleep 4
	CC_SCREEN_ESC=$(screen "$CSOCK")
	typeline "$CSOCK" "/goal clear"
	sleep 3
	CC_SCREEN_END=$(screen "$CSOCK")
	n=$(grep -c 'Goal set:' <<<"$CC_SCREEN_ESC" || true)
	echo "  Claude Code: Goal set lines: $n; after Esc: $(grep -Eo '◎ /goal [a-z]+' <<<"$CC_SCREEN_ESC" | tail -1); cleared on Esc: $(grep -c 'Goal cleared' <<<"$CC_SCREEN_ESC" || true)"
	say "Claude Code screen after Esc";  printf '%s\n' "$CC_SCREEN_ESC" | tail -n 20
	say "Claude Code screen after /goal clear"; printf '%s\n' "$CC_SCREEN_END" | tail -n 8
fi

say "sxh screen after Esc"; printf '%s\n' "$SXH_SCREEN_ESC" | tail -n 20
say "sxh screen after /goal clear"; printf '%s\n' "$SXH_SCREEN_END" | tail -n 8

if [ "$fail" = 0 ]; then say "goal parity: PASS"; else say "goal parity: FAIL"; fi
exit "$fail"
