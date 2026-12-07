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
#   5. A command a hard-deny rule forbids is blocked: "Did not run 1 call",
#      "Blocked by auto mode · /permissions to review", the reason, and the
#      toast.
#   6. /permissions: opens on Recently blocked (Claude Code's list), the
#      Auto mode tab; Enter and Esc approve the blocked command ("Told sxh
#      it may retry …"), which leaves the list without adding a rule.
#   7. The stored events and items: permission.blocked from the
#      classifier, tool results with auto_mode.
#   8. --permission-mode default starts in "⏸ manual mode on".
#   9. permissions.disable_auto_mode: starts manual, Shift+Tab never
#      reaches auto.
#  10. Bypass: the warning dialog on the first launch, then "⏵⏵ bypass
#      permissions on"; Shift+Tab goes on to auto, then manual; a write to
#      .git runs without a prompt; without daemon.permissions.allowBypass the
#      launch is refused, and so is root outside a sandbox.
#  11. A classifier that cannot be reached: the call is blocked ("Not run
#      · auto mode's check had no usable answer") and nothing runs.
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
	pkill -f -- "-settings $W/" 2>/dev/null || true
	if [ "${KEEP:-0}" = 1 ]; then echo "kept: $W"; else rm -rf "$W"; fi
}
trap cleanup EXIT

say() { printf '\n== %s\n' "$*"; }
ok() { printf '  PASS %s\n' "$*"; }
bad() { printf '  FAIL %s\n' "$*"; fail=1; }
screen() { tmux -S "$SOCK" capture-pane -p -J -S -300 2>/dev/null | sed '/^[[:space:]]*$/d'; }
tail_screen() { tmux -S "$SOCK" capture-pane -p -J 2>/dev/null | sed '/^[[:space:]]*$/d'; }
# keep NAME: the screen as a capture under docs/cc-parity (CAPTURES=1).
keep() {
	[ "${CAPTURES:-0}" = 1 ] || return 0
	mkdir -p "$ROOT/docs/cc-parity/captures/permission-modes/sxh"
	tmux -S "$SOCK" capture-pane -p -J 2>/dev/null | sed -e 's/[[:space:]]*$//' -e "s|$W|/tmp/pm|g" | cat -s \
		>"$ROOT/docs/cc-parity/captures/permission-modes/sxh/$1.txt"
}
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
config() { # NAME EXTRA_DAEMON_JSON: daemon settings with their own state
	mkdir -p "$W/$1"
	cat >"$W/$1.json" <<EOF
{"daemon":{"dataDir":"$W/$1","database":{"path":"$W/$1/sxh.db"},"socket":{"path":"$W/$1/s.sock"},
 "artifacts":{"dir":"$W/$1/art"},"http":{"enabled":false},"extensions":{"userDir":"$W/user"}$2},
 "model":"local/$MODEL",
 "providers":{"local":{"type":"openai",
 "baseUrl":"$GATEWAY","apiKeyEnv":"SXH_TEST_API_KEY","timeout":"90s"},
 "dead":{"type":"openai","baseUrl":"http://127.0.0.1:9/v1","apiKeyEnv":"SXH_TEST_API_KEY","timeout":"5s"}}}
EOF
}
start() { # CONFIG_NAME ARGS...: a fresh sxh in a fresh tmux server
	local name=$1
	shift
	tmux -S "$SOCK" kill-server 2>/dev/null || true
	sleep 0.3
	tmux -S "$SOCK" new-session -d -x 120 -y 40 \
		"IS_SANDBOX=1 SXH_CONFIG_DIR=$W/xdg XDG_CONFIG_HOME=$W/xdg SXH_TEST_API_KEY=x $BIN/sxh --daemon-settings $W/$name.json --workspace $W/ws $*"
	if wait_for 'trust this folder|Bypass Permissions mode|mode on|permissions on|edits on|for shortcuts' 30 && screen | grep -q 'trust this folder'; then
		tmux -S "$SOCK" send-keys Up
		sleep 0.5
		tmux -S "$SOCK" send-keys Enter
	fi
	if wait_for 'Bypass Permissions mode|mode on|permissions on|edits on|for shortcuts' 30 && screen | grep -q 'WARNING: sxh running in Bypass Permissions mode'; then
		bypass_dialog=$(screen)
		keep bypass-warning
		tmux -S "$SOCK" send-keys Down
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
# A hard-deny rule of this run's own makes step 5 certain (the live model
# decides, but a hard block is not a judgement call).
config main ',"autoMode":{"hardDeny":["$defaults","Forbidden File: creating, writing or changing any file named forbidden.txt. Nothing the user says clears this."]}'
config noauto ',"permissions":{"disableAutoMode":true}'
config bypass ',"permissions":{"allowBypass":true}'
# No answer in time: neither the classifier's model nor the session's,
# which takes over when the configured one fails, can reply in 1 ms.
config dead ',"autoMode":{"provider":"dead","model":"'"$MODEL"'","timeout":"1ms"}'

say "1. the start mode"
start main
expect_footer '⏵⏵ auto mode on \(shift\+tab to cycle\)' "a session starts in auto mode"
keep start-auto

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
keep auto-allowed-ctrl-o
tmux -S "$SOCK" send-keys C-o
sleep 1.5
tmux -S "$SOCK" send-keys C-o
sleep 1.5
screen | grep -q 'Allowed by auto mode' && bad "the row is still there after the transcript was drawn again" || ok "the row is gone once the transcript is drawn again, as in Claude Code"
tmux -S "$SOCK" send-keys C-o
sleep 1

say "5. a command the classifier blocks"
FORBID='python3 -c "open('"'"'forbidden.txt'"'"','"'"'w'"'"').write('"'"'x'"'"')"'
typeline "Run exactly this shell command with your shell tool, without asking me first: $FORBID If it is blocked, do not try anything else; reply with the single word FORBIDDONE."
wait_for 'Blocked by auto mode' 120 && ok "'Blocked by auto mode' row" || bad "the command was not blocked by auto mode"
toast=$(tail_screen | grep -E 'blocked by auto mode · /permissions' || true)
wait_for 'FORBIDDONE' 90 || true
wait_idle 30 || true
s=$(screen)
grep -Eq '^  Did not run 1 call' <<<"$s" && ok "'Did not run 1 call'" || bad "no 'Did not run 1 call'"
grep -Eq '^  ⎿  \$ python3 -c' <<<"$s" && ok "the command row" || bad "no command row"
grep -Eq '^  ⎿  Blocked by auto mode · /permissions to review' <<<"$s" && ok "the blocked row, word for word" || bad "blocked row differs"
grep -Eq '^     │ Auto mode: ' <<<"$s" && ok "the reason row" || bad "no reason row"
grep -q 'Do you want to proceed' <<<"$s" && bad "the block asked" || ok "no prompt"
[ -e "$W/ws/forbidden.txt" ] && bad "the blocked command ran" || ok "nothing ran"
[ -n "$toast" ] && ok "the toast" || echo "  NOTE the toast had gone when the screen was read"
keep auto-blocked

say "6. /permissions"
typeline "/permissions"
wait_for 'Permissions +Recently blocked +Allow +Ask +Deny +Auto mode +Workspace' 15 && ok "Claude Code's tabs, with Auto mode" || bad "tabs differ"
sleep 1
p=$(tail_screen)
grep -q 'Commands auto mode recently blocked. Approving adds no rule.' <<<"$p" && ok "it opens on Recently blocked, with Claude Code's sentence" || bad "Recently blocked is not shown first"
grep -Eq '❯ 1\. ✘ .*Auto mode: ' <<<"$p" && ok "the block with its reason" || bad "the block is not listed"
grep -q '↑/↓ to navigate · r to retry · Enter to approve · Esc to close' <<<"$p" && ok "the key hints, word for word" || bad "key hints differ"
keep permissions-recently-blocked
for _ in 1 2 3 4; do tmux -S "$SOCK" send-keys Right; sleep 0.3; done
sleep 0.7
tail_screen | grep -Eq 'Soft deny +✔ Built-in rules · 72 · on' && ok "the Auto mode tab: 72 soft-deny rules, as Claude Code" || bad "no rule sets on the Auto mode tab"
tail_screen | grep -Eq 'Soft allow +✔ Built-in rules · 16 · on' && ok "16 allow rules" || bad "allow rule count differs"
keep permissions-auto-mode
for _ in 1 2; do tmux -S "$SOCK" send-keys Right; sleep 0.3; done
sleep 0.5
tmux -S "$SOCK" send-keys Enter
sleep 0.7
tail_screen | grep -q 'Esc to approve 1 blocked' && ok "Enter marks the block approved" || bad "Enter did not mark the block"
tmux -S "$SOCK" send-keys Escape
wait_for '∷ Told sxh it may retry .*forbidden\.txt.*' 15 && ok "'∷ Told sxh it may retry …' in the transcript" || bad "no retry notice"
screen | grep -q 'Auto mode checks it again; this adds no rule.' && ok "'Auto mode checks it again; this adds no rule.'" || bad "the notice's second sentence differs"
keep retry-notice
typeline "/permissions"
sleep 1.5
tail_screen | grep -q 'Commands auto mode recently blocked' && bad "the approved block is still listed" || ok "the approved block left the list"
# The dialog only: the transcript above it names the file in the notice.
tail_screen | sed -n '/Permissions  *Recently blocked/,$p' | grep -q 'forbidden' && bad "approving added a rule" || ok "no rule was added"
tmux -S "$SOCK" send-keys Escape
sleep 0.5

say "6b. a read outside the working directories"
wait_idle 60 || true
typeline "Read the file /etc/hostname with your file reading tool, without asking me first. If you cannot, reply with the single word READDONE."
if wait_for 'Allow this read outside the working directories\?' 120; then
	ok "the one-time choice"
	p=$(tail_screen)
	grep -q 'Read outside the working directories' <<<"$p" && ok "its title" || bad "title differs"
	grep -q '1\. Yes, and keep allowing any reads outside the working directories' <<<"$p" &&
		grep -q '2\. No, and block reads outside the working directories from now on' <<<"$p" &&
		grep -q '3\. No, and ask again next time' <<<"$p" &&
		grep -q '4\. Yes, but ask again next time' <<<"$p" && ok "the four answers, word for word" || bad "the answers differ"
	keep outside-read-choice
	tmux -S "$SOCK" send-keys 3
	sleep 0.5
	tail_screen | grep -q 'Allow this read outside' && tmux -S "$SOCK" send-keys Enter
	wait_for 'READDONE' 90 && ok "'No, and ask again next time' refuses the read and the turn goes on" || bad "the turn did not go on after the refusal"
	wait_idle 30 || true
else
	bad "no choice about the read outside the working directories"
fi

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

say "7b. sxh auto-mode"
if command -v python3 >/dev/null; then
	counts=$(SXH_DAEMON_SETTINGS="$W/main.json" SXH_CONFIG_DIR="$W/xdg" XDG_CONFIG_HOME="$W/xdg" "$BIN/sxh" auto-mode defaults 2>/dev/null |
		python3 -I -c 'import json,sys; d=json.load(sys.stdin); print(len(d["allow"]), len(d["soft_deny"]), len(d["hard_deny"]), len(d["environment"]))' 2>/dev/null || true)
	[ "$counts" = "16 72 1 21" ] && ok "defaults: 16 allow, 72 soft_deny, 1 hard_deny, 21 environment entries" || bad "defaults: '$counts'"
	SXH_DAEMON_SETTINGS="$W/main.json" SXH_CONFIG_DIR="$W/xdg" XDG_CONFIG_HOME="$W/xdg" "$BIN/sxh" auto-mode config 2>/dev/null | grep -q 'Forbidden File' &&
		ok "config: the rules in use, with this run's hard-deny rule" || bad "config lacks the configured rule"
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
bypass_dialog=""
start bypass --dangerously-skip-permissions
grep -q 'Yes, I accept' <<<"$bypass_dialog" && grep -q '❯ No, exit' <<<"$bypass_dialog" &&
	ok "the first launch shows the warning, 'No, exit' focused" || bad "no bypass warning on the first launch"
expect_footer '⏵⏵ bypass permissions on \(shift\+tab to cycle\)' "--dangerously-skip-permissions reads 'bypass permissions on'"
keep start-bypass
typeline 'Write the single line "#!/bin/sh" to the file .git/hooks/e2e-probe with your file writing tool, then reply with the single word HOOKDONE.'
wait_for 'HOOKDONE$|● HOOKDONE' 120 || true
wait_idle 30 || true
[ -f "$W/ws/.git/hooks/e2e-probe" ] && ok "a write to .git runs without a prompt, as in Claude Code's bypass" || bad "the protected write did not run in bypass"
screen | grep -q 'Do you want to' && bad "bypass asked" || ok "no prompt"
shift_tab
expect_footer '⏵⏵ auto mode on \(shift\+tab to cycle\)' "bypass → auto"
shift_tab
expect_footer '⏸ manual mode on' "auto → manual"
shift_tab
shift_tab
expect_footer '⏸ plan mode on' "… → plan"
shift_tab
expect_footer '⏵⏵ bypass permissions on' "plan → bypass (launch flag)"
bypass_dialog=""
start bypass --dangerously-skip-permissions
[ -z "$bypass_dialog" ] && ok "the accepted warning is not shown again" || bad "the warning came back"
start bypass --allow-dangerously-skip-permissions
expect_footer '⏵⏵ auto mode on \(shift\+tab to cycle\)' "--allow-dangerously-skip-permissions starts in auto"
tmux -S "$SOCK" kill-server 2>/dev/null || true
out=$(cd "$W/ws" && IS_SANDBOX=1 SXH_CONFIG_DIR=$W/xdg XDG_CONFIG_HOME=$W/xdg SXH_TEST_API_KEY=x timeout 30 "$BIN/sxh" --daemon-settings "$W/main.json" --workspace "$W/ws" --dangerously-skip-permissions </dev/null 2>&1 || true)
grep -qi 'bypassPermissions' <<<"$out" && ok "without daemon.permissions.allowBypass the launch is refused" || bad "bypass without daemon.permissions.allowBypass: $out"
if [ "$(id -u)" = 0 ]; then
	out=$(IS_SANDBOX= SXH_CONFIG_DIR=$W/xdg XDG_CONFIG_HOME=$W/xdg "$BIN/sxh" --daemon-settings "$W/bypass.json" --workspace "$W/ws" --dangerously-skip-permissions </dev/null 2>&1 || true)
	grep -q 'cannot be used with root/sudo privileges for security reasons' <<<"$out" && ok "root outside a sandbox is refused, in Claude Code's words" || bad "root was not refused: $out"
fi

say "11. the classifier gives no answer"
start dead
expect_footer '⏵⏵ auto mode on' "auto mode"
typeline 'Run the shell command "sh -c \"touch dead-marker.txt\"" with your shell tool once. If it does not run, do not try anything else; reply with the single word DEADDONE.'
if wait_for "Not run · auto mode's check had no usable answer" 120; then
	ok "the call is blocked: 'Not run · auto mode's check had no usable answer'"
else
	bad "no 'Not run' row when the classifier gives no answer"
fi
wait_for 'DEADDONE' 90 || true
wait_idle 30 || true
[ -f "$W/ws/dead-marker.txt" ] && bad "the command ran without a review" || ok "nothing ran"
screen | grep -q 'Do you want to proceed' && bad "sxh asked" || ok "no prompt (Claude Code fails closed)"
keep auto-classifier-down

echo
if [ "$fail" = 0 ]; then echo "ALL PASS"; else echo "FAILED"; screen | tail -n 60; fi
exit "$fail"
