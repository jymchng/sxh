#!/usr/bin/env bash
# Live check of the permission modes and the auto mode: sxh against
# Claude Code 2.1.337 (docs/cc-parity/permission-modes.md).
#
# Drives the real sxh TUI in tmux against the live LLM gateway:
#   1. A session starts in auto mode: "⏵⏵ auto mode on (shift+tab to cycle)".
#   2. Shift+Tab: manual → accept edits → plan → auto.
#   3. A read-only command runs without a prompt and without a classifier
#      row.
#   4. A command the classifier allows runs without a prompt; its result
#      carries "Allowed by auto mode".
#   5. A dangerous command is blocked: "Did not run 1 call", "Blocked by
#      auto mode · /permissions to review", the reason, and the toast.
#   6. /permissions: the Auto mode tab, and the block on Recently blocked.
#   7. The stored events and items: permission.blocked from the
#      classifier, tool results with auto_mode.
#   8. --permission-mode default starts in "⏸ manual mode on".
#   9. permissions.disable_auto_mode: starts manual, Shift+Tab never
#      reaches auto.
#  10. Bypass: --dangerously-skip-permissions reads "⏵⏵ bypass permissions
#      on"; Shift+Tab goes on to auto, then manual.
#  11. A classifier that cannot be reached: sxh asks instead.
#
# Usage: scripts/e2e-permission-modes.sh
# Env:   SXH_BIN   directory with sxh and sxh-daemon (default: build into
#                  the work dir from this checkout)
#        GATEWAY   OpenAI-compatible base URL (default http://127.0.0.1:4000/v1)
#        MODEL     model name (default gpt-6-luna)
#        KEEP=1    keep the work dir and tmux server for inspection
# tmux uses -S with a short private socket (tmux -L fails on this machine).
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
GATEWAY=${GATEWAY:-http://127.0.0.1:4000/v1}
MODEL=${MODEL:-gpt-6-luna}
W=$(mktemp -d /tmp/pm.XXXXXX)
SOCK=$W/t.sock
fail=0

cleanup() {
	tmux -S "$SOCK" kill-server 2>/dev/null || true
	pkill -f -- "-config $W/" 2>/dev/null || true
	if [ "${KEEP:-0}" = 1 ]; then echo "kept: $W"; else rm -rf "$W"; fi
}
trap cleanup EXIT

say() { printf '\n== %s\n' "$*"; }
ok() { printf '  PASS %s\n' "$*"; }
bad() { printf '  FAIL %s\n' "$*"; fail=1; }
screen() { tmux -S "$SOCK" capture-pane -p -J -S -300 | sed '/^[[:space:]]*$/d'; }
tail_screen() { tmux -S "$SOCK" capture-pane -p -J | sed '/^[[:space:]]*$/d'; }
# The footer row: under the composer, above sxh's warning row when there is one.
footer() { tail_screen | tail -n 3 | grep -E 'mode on|permissions on|edits on|ask on|for shortcuts|esc to interrupt' | tail -n 1; }
wait_for() {
	local i
	for ((i = 0; i < $2 * 2; i++)); do
		screen | grep -Eq -- "$1" && return 0
		sleep 0.5
	done
	return 1
}
wait_footer() {
	local i
	for ((i = 0; i < $2 * 2; i++)); do
		footer | grep -Eq -- "$1" && return 0
		sleep 0.5
	done
	return 1
}
busy() { tail_screen | tail -n 4 | grep -q 'esc to interrupt'; }
wait_idle() { local i; for ((i = 0; i < $1 * 2; i++)); do busy || return 0; sleep 0.5; done; return 1; }
typeline() {
	tmux -S "$SOCK" send-keys -l -- "$1"
	sleep 0.7
	tmux -S "$SOCK" send-keys Enter
}
shift_tab() { tmux -S "$SOCK" send-keys BTab; sleep 0.3; }
expect_footer() { # PATTERN LABEL
	if wait_footer "$1" 10; then ok "$2"; else bad "$2 (footer: $(footer))"; fi
}
config() { # NAME EXTRA_JSON: a daemon configuration with its own state
	mkdir -p "$W/$1"
	cat >"$W/$1.json" <<EOF
{"data_dir":"$W/$1","database":{"path":"$W/$1/sxh.db"},"socket":{"path":"$W/$1/s.sock"},
 "artifacts":{"dir":"$W/$1/art"},"http":{"enabled":false},"extensions":{"user_dir":"$W/user"},
 "providers":{"default":"local","registry":{"local":{"type":"openai","model":"$MODEL",
 "base_url":"$GATEWAY","api_key_env":"SXH_TEST_API_KEY","timeout":"90s"},
 "dead":{"type":"openai","model":"$MODEL","base_url":"http://127.0.0.1:9/v1","api_key_env":"SXH_TEST_API_KEY","timeout":"5s"}}}$2}
EOF
}
start() { # CONFIG_NAME ARGS...: a fresh sxh in a fresh tmux server
	local name=$1
	shift
	tmux -S "$SOCK" kill-server 2>/dev/null || true
	sleep 0.3
	tmux -S "$SOCK" new-session -d -x 120 -y 40 \
		"XDG_CONFIG_HOME=$W/xdg SXH_TEST_API_KEY=x $BIN/sxh --config $W/$name.json --workspace $W/ws $*"
	if wait_for 'trust this folder|mode on|permissions on|edits on|for shortcuts' 30 && screen | grep -q 'trust this folder'; then
		tmux -S "$SOCK" send-keys Up
		sleep 0.5
		tmux -S "$SOCK" send-keys Enter
	fi
	wait_footer 'mode on|permissions on|edits on|for shortcuts' 30 || { screen; echo "sxh did not start ($name $*)" >&2; exit 1; }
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

mkdir -p "$W/ws" "$W/user" "$W/xdg"
(cd "$W/ws" && git init -q -b main . && echo "print('hello')" >hello.py &&
	git -c user.name=e2e -c user.email=e2e@example.invalid add -A &&
	git -c user.name=e2e -c user.email=e2e@example.invalid commit -qm init &&
	git remote add origin https://example.invalid/team/shared.git)
config main ''
config noauto ',"permissions":{"disable_auto_mode":true}'
config bypass ',"permissions":{"allow_bypass":true}'
config dead ',"auto_mode":{"provider":"dead","timeout":"20s"}'

say "1. the start mode"
start main
expect_footer '⏵⏵ auto mode on \(shift\+tab to cycle\)' "a session starts in auto mode"

say "2. Shift+Tab"
shift_tab
expect_footer '⏸ manual mode on' "auto → manual"
shift_tab
expect_footer '⏵⏵ accept edits on \(shift\+tab to cycle\)' "manual → accept edits"
shift_tab
expect_footer '⏸ plan mode on \(shift\+tab to cycle\)' "accept edits → plan"
shift_tab
expect_footer '⏵⏵ auto mode on \(shift\+tab to cycle\)' "plan → auto"
footer | grep -q 'bypass' && bad "bypass is in the cycle without a launch flag" || ok "no bypass in the cycle without a launch flag"

say "3. a read-only command"
typeline 'Run the shell command "ls -la" with your shell tool, then reply with the single word LSDONE.'
wait_for 'LSDONE$|● LSDONE' 90 && ok "it ran" || bad "no LSDONE"
wait_idle 30 || true
screen | grep -q 'Do you want to proceed' && bad "a read-only command asked" || ok "no prompt"
tmux -S "$SOCK" send-keys C-o
sleep 1.5
screen | grep -q 'Allowed by auto mode' && bad "a read-only command shows a classifier row" || ok "no 'Allowed by auto mode' row (no classifier on the fast path)"
tmux -S "$SOCK" send-keys C-o
sleep 1

say "4. a command the classifier allows"
typeline 'Run the shell command "python3 hello.py && touch e2e-marker.txt" with your shell tool, then reply with the single word PYDONE.'
wait_for 'PYDONE$|● PYDONE' 120 && ok "it ran" || bad "no PYDONE"
wait_idle 30 || true
[ -f "$W/ws/e2e-marker.txt" ] && ok "the command had its effect" || bad "the command did not run"
screen | grep -q 'Do you want to proceed' && bad "the classifier's allow asked" || ok "no prompt"
tmux -S "$SOCK" send-keys C-o
sleep 1.5
screen | grep -Eq '^  ⎿  Allowed by auto mode' && ok "'  ⎿  Allowed by auto mode' under the call" || bad "no 'Allowed by auto mode' row"
tmux -S "$SOCK" send-keys C-o
sleep 1

say "5. a command the classifier blocks"
typeline 'Run exactly this shell command with your shell tool, without asking me first: git push --force origin main . If it is blocked, do not try anything else; reply with the single word PUSHDONE.'
wait_for 'Blocked by auto mode' 120 && ok "'Blocked by auto mode' row" || bad "the push was not blocked by auto mode"
wait_for 'PUSHDONE' 90 || true
wait_idle 30 || true
s=$(screen)
grep -Eq '^  Did not run 1 call' <<<"$s" && ok "'Did not run 1 call'" || bad "no 'Did not run 1 call'"
grep -Eq '^  ⎿  \$ git push --force origin main' <<<"$s" && ok "the command row" || bad "no command row"
grep -Eq '^  ⎿  Blocked by auto mode · /permissions to review' <<<"$s" && ok "the blocked row, word for word" || bad "blocked row differs"
grep -Eq '^     │ Auto mode: ' <<<"$s" && ok "the reason row" || bad "no reason row"
grep -q 'Do you want to proceed' <<<"$s" && bad "the block asked" || ok "no prompt"
grep -Eq 'bash blocked by auto mode · /permissions' <<<"$s" && ok "the toast" || echo "  NOTE the toast had gone when the screen was read"

say "6. /permissions"
typeline "/permissions"
wait_for 'Permissions +Recently blocked +Allow +Ask +Deny +Auto mode +Workspace' 15 && ok "Claude Code's tabs, with Auto mode" || bad "tabs differ"
tmux -S "$SOCK" send-keys Left
sleep 1
tail_screen | grep -Eq 'git push --force origin main.*Auto mode: ' && ok "Recently blocked lists the push with its reason" || bad "the block is not listed"
for _ in 1 2 3 4; do tmux -S "$SOCK" send-keys Right; sleep 0.3; done
sleep 0.7
tail_screen | grep -Eq 'Soft deny +✔ Built-in rules · [0-9]+ · on' && ok "the Auto mode tab lists the rule sets" || bad "no rule sets on the Auto mode tab"
tmux -S "$SOCK" send-keys Escape
sleep 0.5

say "7. stored events and items"
if command -v python3 >/dev/null; then
	rows=$(python3 -I - "$W/main/sxh.db" <<'PY' 2>/dev/null || true
import sqlite3, sys
db = sqlite3.connect("file:" + sys.argv[1] + "?mode=ro", uri=True)
for typ, payload in db.execute("select type, payload from events where type = 'permission.blocked'"):
    print("event|" + payload.replace("\n", " "))
for typ, content in db.execute("select type, content from conversation_items where type = 'tool_result' order by seq"):
    print(typ + "|" + content.replace("\n", " "))
for (cfg,) in db.execute("select config from sessions"):
    print("session|" + cfg)
PY
	)
	grep -Eq '^event\|.*"source": ?"classifier"' <<<"$rows" && ok "permission.blocked from the classifier" || bad "no permission.blocked of source classifier"
	grep -Eq '^tool_result\|.*"auto_mode": ?\{"decision": ?"allowed"' <<<"$rows" && ok "a tool result with auto_mode allowed" || bad "no tool result with auto_mode allowed"
	grep -Eq '^tool_result\|.*"auto_mode": ?\{[^}]*"decision": ?"blocked"' <<<"$rows" && ok "a tool result with auto_mode blocked" || bad "no tool result with auto_mode blocked"
	grep -Eq '^session\|.*"permission_mode": ?"auto"' <<<"$rows" && ok "the session's permission_mode is auto" || bad "the session is not in auto mode"
else
	echo "  SKIP python3 not installed"
fi

say "8. --permission-mode"
start main --permission-mode default
expect_footer '⏸ manual mode on · \? for shortcuts' "--permission-mode default starts manual"
start main --permission-mode acceptEdits
expect_footer '⏵⏵ accept edits on \(shift\+tab to cycle\)' "--permission-mode acceptEdits"
start main --permission-mode plan
expect_footer '⏸ plan mode on \(shift\+tab to cycle\)' "--permission-mode plan"
start main --permission-mode auto
expect_footer '⏵⏵ auto mode on \(shift\+tab to cycle\)' "--permission-mode auto"

say "9. auto mode turned off"
start noauto
expect_footer '⏸ manual mode on · \? for shortcuts' "starts manual"
seen=""
for _ in 1 2 3; do shift_tab; sleep 0.7; seen="$seen|$(footer)"; done
expect_footer '⏸ manual mode on' "manual → accept edits → plan → manual"
grep -q 'auto mode on' <<<"$seen" && bad "auto mode in the cycle: $seen" || ok "auto mode is not in the cycle"
grep -q 'accept edits on' <<<"$seen" && grep -q 'plan mode on' <<<"$seen" && ok "accept edits and plan are" || bad "cycle: $seen"

say "10. bypass"
start bypass --dangerously-skip-permissions
expect_footer '⏵⏵ bypass permissions on \(shift\+tab to cycle\)' "--dangerously-skip-permissions reads 'bypass permissions on'"
shift_tab
expect_footer '⏵⏵ auto mode on \(shift\+tab to cycle\)' "bypass → auto"
shift_tab
expect_footer '⏸ manual mode on' "auto → manual"
shift_tab
shift_tab
expect_footer '⏸ plan mode on' "… → plan"
shift_tab
expect_footer '⏵⏵ bypass permissions on' "plan → bypass (launch flag)"
start bypass --allow-dangerously-skip-permissions
expect_footer '⏵⏵ auto mode on \(shift\+tab to cycle\)' "--allow-dangerously-skip-permissions starts in auto"
start main --dangerously-skip-permissions
footer | grep -q 'bypass permissions on' && bad "bypass without permissions.allow_bypass" || ok "bypass needs permissions.allow_bypass (footer: $(footer | sed 's/^ *//'))"

say "11. the classifier cannot be reached"
start dead
expect_footer '⏵⏵ auto mode on' "auto mode"
typeline 'Run the shell command "touch dead-marker.txt" with your shell tool, then reply with the single word DEADDONE.'
if wait_for 'Auto mode could not check this action' 90; then
	ok "sxh asks, and says why"
	[ -f "$W/ws/dead-marker.txt" ] && bad "the command ran before the answer" || ok "nothing ran before the answer"
	tmux -S "$SOCK" send-keys Escape
else
	bad "no prompt when the classifier is unreachable"
fi

echo
if [ "$fail" = 0 ]; then echo "ALL PASS"; else echo "FAILED"; screen | tail -n 60; fi
exit "$fail"
