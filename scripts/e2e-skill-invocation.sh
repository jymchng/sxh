#!/usr/bin/env bash
# Live check of running a skill and a custom command as "/name args":
# sxh against Claude Code 2.1.337 (docs/cc-parity/skill-invocation.md).
#
# Drives the real sxh TUI in tmux against the live LLM gateway:
#   1. "/my-skill Blackbeard the Great": the transcript shows that line
#      and the answer, never the SKILL.md body; the answer proves the
#      model got the body with the arguments substituted.
#   2. Ctrl+O (detailed transcript): still no body.
#   3. "/my-sk" + Enter runs the highlighted skill without arguments.
#   4. A custom command, "/x banana split".
#   5. The skill typed while a turn runs is queued as its line and runs
#      after the turn.
#   6. The stored conversation: the user_message is the line with
#      slash_command, the prompt is a context item of source "command".
#
# Usage: scripts/e2e-skill-invocation.sh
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
W=$(mktemp -d /tmp/sk.XXXXXX)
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
tail_screen() { tmux -S "$SOCK" capture-pane -p -J | sed '/^[[:space:]]*$/d'; }
wait_for() {
	local i
	for ((i = 0; i < $2 * 2; i++)); do
		screen | grep -Eq -- "$1" && return 0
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
no_body() { # LABEL: the screen never shows the skill's prompt
	if screen | grep -Eq 'Base directory for this skill|Follow these steps|command-message'; then
		bad "$1: the prompt is on screen"
	else
		ok "$1: no prompt on screen"
	fi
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

mkdir -p "$W/ws/.sxh/skills/my-skill" "$W/ws/.sxh/commands" "$W/state" "$W/user"
cat >"$W/ws/.sxh/skills/my-skill/SKILL.md" <<'EOF'
---
name: my-skill
description: Greets a target in pirate style (test skill)
---

# My Skill

Follow these steps exactly:

1. Reply with one short pirate greeting.
2. Mention the target: $ARGUMENTS
3. End the reply with the word SKILLMARK.

Do not use any tools.
EOF
cat >"$W/ws/.sxh/commands/x.md" <<'EOF'
---
description: Custom command x (test)
---
Reply with exactly one line: XMARK $ARGUMENTS

Do not use any tools.
EOF
cat >"$W/daemon-settings.json" <<EOF
{"daemon":{"dataDir":"$W/state","database":{"path":"$W/state/sxh.db"},"socket":{"path":"$W/state/s.sock"},
 "artifacts":{"dir":"$W/state/art"},"http":{"enabled":false},"permissions":{"allowBypass":true},"workspace":{"requireTrust":true},
 "extensions":{"userDir":"$W/user"}},
 "model":"local/$MODEL",
 "providers":{"local":{"type":"openai",
 "baseUrl":"$GATEWAY","apiKeyEnv":"SXH_TEST_API_KEY","timeout":"90s"}}}
EOF

tmux -S "$SOCK" new-session -d -x 120 -y 40 \
	"IS_SANDBOX=1 XDG_CONFIG_HOME=$W/xdg SXH_TEST_API_KEY=x $BIN/sxh --daemon-settings $W/daemon-settings.json --workspace $W/ws --dangerously-skip-permissions"
# The project's skills and commands load only in a trusted workspace:
# the config asks for a trust decision, answered here.
wait_for 'trust' 30 || { screen; echo "no trust prompt" >&2; exit 1; }
tmux -S "$SOCK" send-keys Up # "Yes, I trust this folder" (the default is "No, exit")
sleep 0.5
tmux -S "$SOCK" send-keys Enter
wait_for 'mode on|permissions on|edits on|for shortcuts' 30 || { screen; echo "sxh did not start" >&2; exit 1; }

say "1. /my-skill with arguments"
typeline "/my-skill Blackbeard the Great"
wait_for '❯ /my-skill Blackbeard the Great' 15 && ok "the command line is the user row" || bad "no command line row"
wait_for 'SKILLMARK' 60 && ok "the model followed the skill" || bad "no SKILLMARK in the answer"
wait_idle 30 || true
screen | grep -q 'Blackbeard' && ok "the arguments reached the model" || bad "arguments missing"
no_body "after the turn"

say "2. Ctrl+O"
tmux -S "$SOCK" send-keys C-o
sleep 1.5
no_body "detailed transcript"
screen | grep -q '/my-skill Blackbeard the Great' && ok "the command line stays" || bad "command line missing in the detailed transcript"
tmux -S "$SOCK" send-keys C-o
sleep 1

say "3. Enter on the menu row"
tmux -S "$SOCK" send-keys -l -- "/my-sk"
sleep 1
tail_screen | grep -Eq '/my-skill +Greets a target' && ok "menu row" || bad "no menu row for /my-skill"
tmux -S "$SOCK" send-keys Enter
wait_for '^❯ /my-skill$' 15 && ok "Enter ran /my-skill" || bad "Enter did not run the skill"
wait_idle 60 || true
[ "$(screen | grep -c 'SKILLMARK')" -ge 2 ] && ok "second answer" || bad "no second answer"

say "4. custom command"
typeline "/x banana split"
wait_for 'XMARK banana split' 60 && ok "the model got the command's prompt" || bad "no XMARK answer"
wait_idle 30 || true
screen | grep -q '❯ /x banana split' && ok "the command line is the user row" || bad "no /x row"
screen | grep -q 'Reply with exactly' && bad "the command's prompt is on screen" || ok "no prompt on screen"

say "5. typed while a turn runs"
typeline 'Run the shell command "sleep 8 && echo seven" in the foreground, then reply with one short sentence.'
sleep 3
typeline "/my-skill Queued Quentin"
wait_for '❯ /my-skill Queued Quentin' 10 && ok "queued as its line" || bad "not shown as queued"
tail_screen | grep -q 'Queued' && ok "Queued row" || bad "no Queued row"
wait_for 'Quentin.*SKILLMARK|SKILLMARK.*Quentin|Quentin' 90 || true
wait_idle 90 || true
sleep 2
wait_idle 60 || true
[ "$(screen | grep -c 'SKILLMARK')" -ge 3 ] && ok "it ran after the turn" || bad "the queued skill did not run"
no_body "after the queued run"

say "6. stored conversation"
if command -v python3 >/dev/null; then
	rows=$(python3 -I - "$W/state/sxh.db" <<'PY' 2>/dev/null || true
import sqlite3, sys
db = sqlite3.connect("file:" + sys.argv[1] + "?mode=ro", uri=True)
for typ, content in db.execute("select type, content from conversation_items order by seq"):
    print(typ + "|" + content.replace("\n", " "))
PY
	)
	grep -Eq '^user_message\|.*"slash_command": ?\{"name": ?"my-skill", ?"args": ?"Blackbeard the Great"\}' <<<"$rows" &&
		ok "user_message keeps the line and the command" || bad "user_message without slash_command"
	grep -Eq '^context\|.*"source": ?"command"' <<<"$rows" && ok "the prompt is a context item" || bad "no context item of source command"
	grep -Eq '^user_message\|.*Base directory for this skill' <<<"$rows" && bad "a user_message holds the prompt" || ok "no user_message holds the prompt"
else
	echo "  SKIP python3 not installed"
fi

echo
if [ "$fail" = 0 ]; then echo "ALL PASS"; else echo "FAILED"; screen | tail -n 60; fi
exit "$fail"
