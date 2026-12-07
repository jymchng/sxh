#!/usr/bin/env bash
# Live mid-turn queue and send-now check: sxh against Claude Code 2.1.336
# (docs/cc-parity/midturn-queue.md).
#
# Drives the real sxh TUI in tmux against the live LLM gateway:
#   1. A prompt typed while a tool runs shows as "❯ <text>" with the
#      Queued row and is taken by the running turn (no Queued row left).
#   2. /context and "!echo" typed mid-turn are queued ("❯ /context",
#      "! echo …") and run after the turn.
#   3. /goal typed mid-turn sets the goal at once ("◎ /goal active") and
#      its "❯ Goal set: …" prompt reaches the running turn.
#   4. Send now (Ctrl+X Ctrl+S) during a foreground shell: the prompt is
#      delivered at once, the shell keeps running in the background, and
#      no "Moved …" notice shows.
#   5. Esc with two prompts queued: the turn stops and both prompts run
#      as one next turn.
#   6. "!" on an idle session: `! cmd`, `⎿ output`, then a model answer
#      with no prompt row (Claude Code's respondToBashCommands).
#   7. Esc while a "!" command runs: it stops, nothing is recorded, the
#      command is back in the composer.
#   8. Two "!" commands queued while a turn runs: each runs after the
#      turn, alone, and is answered before the next.
#   9. Ctrl+B (twice in tmux) on a running "!" command: the hint shows,
#      the command moves to the background with Claude Code's report, no
#      answer follows at once; when it ends the exit notice row shows and
#      the model answers (midturn-queue.md §7).
#  10. "!" with more than 30000 characters of output: the output is saved
#      to a file and the rows show "Output too large (106.3KB). Full
#      output saved to: …"; the model answers.
#  11. A saved output followed by another "!" command: only the latest
#      shows whole; the older one is collapsed to its first rows and "… +N lines" (Claude Code's
#      latestBashOutputUUID rule); ctrl+o shows both whole.
#  12. A "!" command moved to the background: the model is given Claude
#      Code's <task-notification> (read back from the daemon's database)
#      and can read the output file it names (outside the workspace).
#
# Usage: scripts/e2e-midturn-queue.sh
# Env:   SXH_BIN   directory with sxh and sxh-daemon (default: build into
#                  the work dir from this checkout)
#        GATEWAY   OpenAI-compatible base URL (default http://127.0.0.1:4000/v1)
#        MODEL     model name (default gpt-6-luna)
#        KEEP=1    keep the work dir and tmux server for inspection
#        STEPS     space-separated step numbers to run (default: all)
# tmux uses -S with a short private socket (tmux -L fails on this machine).
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
GATEWAY=${GATEWAY:-http://127.0.0.1:4000/v1}
MODEL=${MODEL:-gpt-6-luna}
W=$(mktemp -d /tmp/mq.XXXXXX)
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
	# `sxh daemon stop` does not reach a daemon started with -socket/-settings
	# (no pid file), so stop it by its private settings path.
	pkill -f -- "-settings $W/daemon-settings.json" 2>/dev/null || true
	if [ "${KEEP:-0}" = 1 ]; then echo "kept: $W"; else rm -rf "$W"; fi
}
trap cleanup EXIT

run_step() { [ -z "${STEPS:-}" ] || [[ " $STEPS " == *" $1 "* ]]; }
say() { printf '\n== %s\n' "$*"; }
ok() { printf '  PASS %s\n' "$*"; }
bad() { printf '  FAIL %s\n' "$*"; fail=1; }
screen() { tmux -S "$SOCK" capture-pane -p -J -S -300 | sed '/^[[:space:]]*$/d'; }
screen_all() { tmux -S "$SOCK" capture-pane -p -J -S - | sed '/^[[:space:]]*$/d'; }
tail_screen() { tmux -S "$SOCK" capture-pane -p -J | sed '/^[[:space:]]*$/d'; }

# wait_for REGEX SECONDS: wait until the screen matches.
wait_for() {
	local i
	for ((i = 0; i < $2 * 2; i++)); do
		screen | grep -Eq -- "$1" && return 0
		sleep 0.5
	done
	return 1
}
# wait_gone REGEX SECONDS: wait until the visible screen no longer matches.
wait_gone() {
	local i
	for ((i = 0; i < $2 * 2; i++)); do
		tail_screen | grep -Eq -- "$1" || return 0
		sleep 0.5
	done
	return 1
}
busy() { tail_screen | tail -n 4 | grep -q 'esc to interrupt'; }
wait_busy() { local i; for ((i = 0; i < $1 * 2; i++)); do busy && return 0; sleep 0.5; done; return 1; }
wait_idle() { local i; for ((i = 0; i < $1 * 2; i++)); do busy || return 0; sleep 0.5; done; return 1; }
typeline() { # TEXT: type the text and submit it
	tmux -S "$SOCK" send-keys -l -- "$1"
	sleep 0.5
	tmux -S "$SOCK" send-keys Enter
}
# wait_tool SECONDS: wait until a shell tool call is on screen.
wait_tool() { wait_for 'Bash\(|Running|sleep [0-9]+' "$1"; }
reset_screen() { typeline "/clear"; wait_idle 20 || true; sleep 1; }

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
 "artifacts":{"dir":"$W/state/art"},"http":{"enabled":false},"permissions":{"allowBypass":true},"workspace":{"requireTrust":false}},
 "model":"local/$MODEL",
 "providers":{"local":{"type":"openai",
 "baseUrl":"$GATEWAY","apiKeyEnv":"SXH_TEST_API_KEY","timeout":"90s"}}}
EOF

tmux -S "$SOCK" new-session -d -x 120 -y 50 \
	"IS_SANDBOX=1 XDG_CONFIG_HOME=$W/xdg SXH_TEST_API_KEY=x $BIN/sxh --daemon-settings $W/daemon-settings.json --workspace $W/ws --dangerously-skip-permissions"
wait_for 'mode on|permissions on|edits on|for shortcuts' 30 || { screen; echo "sxh did not start" >&2; exit 1; }

SLOW='Run the shell command "sleep 12 && echo seven" in the foreground, then reply with one short sentence.'

if run_step 1; then
say "1. a prompt queued while a tool runs is taken by the running turn"
typeline "$SLOW"
wait_tool 30 || true
typeline "queued plain P: also reply with the letter P"
wait_for '❯ queued plain P' 10 && ok "queued prompt drawn as ❯ <text>" || bad "queued prompt not drawn"
wait_for 'Queued · ctrl\+x ctrl\+s to send now' 5 && ok "Queued row with the send-now hint" || bad "no Queued row"
wait_idle 90 || true
s=$(screen)
grep -q 'Queued ·' <<<"$(tail_screen)" && bad "Queued row stayed" || ok "Queued row gone after delivery"
n=$(grep -c '❯ queued plain P' <<<"$s" || true)
[ "$n" -ge 1 ] && ok "delivered prompt in the transcript" || bad "delivered prompt missing"
reset_screen
fi

if run_step 2; then
say "2. /context and !echo typed mid-turn wait for the turn"
typeline "$SLOW"
wait_tool 30 || true
typeline "/context"
typeline "!echo queued-bang"
wait_for '❯ /context' 10 && ok "❯ /context queued" || bad "/context not shown as queued"
wait_for '! echo queued-bang' 5 && ok "! echo queued" || bad "! echo not shown as queued"
busy && ! tail_screen | grep -q 'Context usage' && ok "/context did not run mid-turn" || bad "/context ran mid-turn"
wait_for 'Context usage' 90 && ok "/context ran after the turn" || bad "/context never ran"
tmux -S "$SOCK" send-keys Escape
wait_for '⎿ +queued-bang' 20 && ok "!echo ran after /context" || bad "!echo never ran"
wait_idle 30 || true
reset_screen
fi

if run_step 3; then
say "3. /goal typed mid-turn"
typeline "$SLOW"
wait_tool 30 || true
typeline "/goal the word seven has been printed by a shell command"
wait_for '◎ /goal' 10 && ok "goal set at once" || bad "goal indicator missing"
wait_for '❯ Goal set: the word seven' 30 && ok "❯ Goal set: shown" || bad "no ❯ Goal set: row"
grep -q '❯ /goal the word' <<<"$(screen)" && bad "a ❯ /goal row was drawn" || ok "no ❯ /goal row"
wait_for 'Goal achieved|Goal cleared|/goal active' 120 || true
wait_idle 120 || true
typeline "/goal clear"
wait_idle 20 || true
reset_screen
fi

if run_step 4; then
say "4. send now during a foreground shell"
typeline 'Run the shell command "sleep 25 && echo late" in the foreground, then say done.'
wait_tool 30 || true
sleep 3
tmux -S "$SOCK" send-keys -l -- "send-now H: reply with the letter H"
sleep 0.5
tmux -S "$SOCK" send-keys C-x C-s
t0=$(date +%s)
if wait_gone 'Queued ·' 15; then ok "send-now prompt delivered in $(($(date +%s) - t0))s"; else bad "send-now prompt still queued"; fi
grep -q 'Moved [0-9]+ running' <<<"$(screen)" && bad "a Moved notice showed" || ok "no Moved notice"
grep -q 'What should the agent do instead' <<<"$(screen)" && bad "interrupt question shown after send now" || ok "no interrupt question"
wait_idle 90 || true
reset_screen
fi

if run_step 5; then
say "5. Esc with two prompts queued"
typeline "$SLOW"
wait_tool 30 || true
typeline "queued one: reply with C"
typeline "queued two: reply with D"
wait_for '❯ queued two' 10 || true
tmux -S "$SOCK" send-keys Escape
wait_for 'Interrupted' 15 && ok "turn interrupted" || bad "no Interrupted row"
wait_idle 90 || true
s=$(screen)
grep -q '❯ queued one' <<<"$s" && grep -q '❯ queued two' <<<"$s" && ok "both prompts sent" || bad "a queued prompt is missing"
n=$(grep -cE '(Worked|for [0-9]+s · done)' <<<"$s" || true)
echo "  turn summaries after Esc: $n"
SXH_SCREEN_ESC=$s
reset_screen
fi

if run_step 6; then
say "6. ! on an idle session is answered by the model"
typeline "!echo IDLE-c"
wait_for '⎿ +IDLE-c' 20 && ok "! output shown" || bad "no ! output"
wait_for '● ' 60 && ok "the model answered the command" || bad "no answer after !"
wait_idle 60 || true
s=$(screen)
grep -q '❯ ! echo\|❯ <bash' <<<"$s" && bad "the answer drew a prompt row" || ok "no prompt row for the answer"
[ "$(grep -c '! echo IDLE-c' <<<"$s")" = 1 ] && ok "one ! row" || bad "the ! row is repeated"
reset_screen
fi

if run_step 7; then
say "7. Esc while a ! command runs"
typeline "!sleep 20; echo SLEPT"
wait_for 'Running' 10 && ok "Running row" || bad "no Running row"
tmux -S "$SOCK" send-keys Escape
wait_gone 'Running' 10 && ok "the command stopped" || bad "the command kept running"
sleep 1
tail_screen | grep -q 'sleep 20; echo SLEPT' && ok "the command is back in the composer" || bad "the command was not restored"
grep -q '⎿ *SLEPT' <<<"$(screen)" && bad "output of the stopped command" || ok "nothing recorded"
tmux -S "$SOCK" send-keys C-u Escape
sleep 0.5
reset_screen
fi

if run_step 8; then
say "8. two ! commands queued while a turn runs"
typeline "$SLOW"
wait_tool 30 || true
typeline "!echo Q1-out"
typeline "!echo Q2-out"
wait_for '! echo Q2-out' 10 && ok "both queued" || bad "the ! commands were not queued"
wait_for '⎿ +Q2-out' 120 || true
wait_idle 120 || true
s=$(screen)
q1=$(grep -n '⎿ *Q1-out' <<<"$s" | head -1 | cut -d: -f1)
q2=$(grep -n '! echo Q2-out' <<<"$s" | tail -1 | cut -d: -f1)
ans=$(awk -v a="${q1:-0}" -v b="${q2:-0}" 'NR>a && NR<b && /^● /' <<<"$s" | wc -l)
[ -n "$q1" ] && [ -n "$q2" ] && [ "$ans" -ge 1 ] && ok "Q1 answered before Q2 ran" || bad "Q1 not answered before Q2 (q1=$q1 q2=$q2 answers=$ans)"
grep -q '⎿ *Q2-out' <<<"$s" && ok "Q2 ran" || bad "Q2 never ran"
fi

if run_step 9; then
say "9. Ctrl+B moves a running ! command to the background"
typeline "!sleep 15; echo BG9-DONE"
wait_for 'Running' 10 && ok "Running row" || bad "no Running row"
wait_for 'ctrl\+b ctrl\+b \(twice\) to run in background' 10 && ok "background hint under the command" || bad "no background hint"
tmux -S "$SOCK" send-keys C-b
sleep 0.3
tmux -S "$SOCK" send-keys C-b
wait_for 'Command was manually backgrounded by user with ID: prc_' 10 && ok "Claude Code's report shown" || bad "no backgrounded report"
sleep 3
busy && bad "a turn answered the backgrounded command at once" || ok "no answer at once"
wait_for 'Background command "sleep 15; echo BG9-DONE" completed' 40 && ok "exit notice row" || bad "no exit notice row"
wait_idle 60 || true
s=$(screen)
awk '/Background command "sleep 15; echo BG9-DONE" completed/{f=1;next} f&&/^● /{print;exit}' <<<"$s" | grep -q . && ok "the model answered the notice" || bad "no answer after the notice"
reset_screen
fi

if run_step 10; then
say "10. ! with a large output is saved to a file"
# One 40000-character line: the preview fits on the screen.
typeline "!head -c 40000 /dev/zero | tr '\\0' x"
wait_for 'Output too large \(39\.1KB\)' 20 || true
# The TUI wraps the row itself: compare without line ends and spaces.
screen | tr -d '\n ' | grep -q 'Outputtoolarge(39\.1KB)\.Fulloutputsavedto:/' && ok "Output too large row with the path" || bad "no Output too large row"
wait_for '^● ' 60 && ok "the model answered" || bad "no answer"
wait_idle 60 || true
f=$(find "$W/state" -name 'shl_*.txt' | head -1)
[ -n "$f" ] && [ "$(wc -c <"$f")" = 40000 ] && screen | tr -d '\n ' | grep -q "$(basename "$f")" && ok "saved file holds the whole output" || bad "saved file missing or short (${f:-none})"
reset_screen
fi

if run_step 11; then
say "11. older saved outputs collapse"
typeline "!seq 1 20000"
wait_for 'Output too large \(106\.3KB\)' 20 || true
wait_idle 60 || true
s=$(tail_screen)
grep -Eq '^ +527 *$' <<<"$s" && ! grep -Eq '… \+[0-9]+ lines' <<<"$s" && ok "the latest saved output is shown whole" || { bad "latest preview not whole"; printf '%s\n' "$s" | tail -15; }
typeline "!echo eleven-latest"
wait_for '⎿ +eleven-latest' 20 || true
wait_idle 60 || true
s=$(tail_screen)
grep -Eq '… \+5[0-9]{2} lines' <<<"$s" && ! grep -q 'Preview (first 2KB):' <<<"$s" && ok "the older saved output collapsed to … +N lines" || bad "older output not collapsed"
tmux -S "$SOCK" send-keys C-o
sleep 2
grep -Eq '… \+5[0-9]{2} lines' <<<"$(screen_all)" && bad "ctrl+o did not expand" || ok "ctrl+o expands every output"
tmux -S "$SOCK" send-keys C-o
sleep 1
reset_screen
fi

if run_step 12; then
say "12. <task-notification> for a backgrounded ! command"
typeline "!sleep 6; echo BG12-DONE"
wait_for 'Running' 10 || true
sleep 2.5
tmux -S "$SOCK" send-keys C-b
sleep 0.3
tmux -S "$SOCK" send-keys C-b
wait_for 'Command was manually backgrounded by user with ID: prc_' 10 && ok "backgrounded" || bad "not backgrounded"
wait_for 'Background command "sleep 6; echo BG12-DONE" completed \(exit code 0\)' 40 && ok "exit notice row" || bad "no exit notice row"
wait_idle 60 || true
if command -v python3 >/dev/null; then
	x=$(python3 -I -c 'import sqlite3,sys
r=sqlite3.connect(sys.argv[1]).execute("select input from turns where input like ? limit 1",("<task-notification>%BG12-DONE%",)).fetchone()
print(r[0] if r else "")' "$W/state/sxh.db" 2>/dev/null || true)
	grep -q '^<task-notification>$' <<<"$x" && grep -q '<status>completed</status>' <<<"$x" &&
		grep -q '<summary>Background command "sleep 6; echo BG12-DONE" completed (exit code 0)</summary>' <<<"$x" &&
		! grep -q '<tool-use-id>' <<<"$x" && ok "turn input is Claude Code's <task-notification>" || bad "notice XML: $x"
	out=$(grep -o '<output-file>[^<]*' <<<"$x" | sed 's/<output-file>//')
	typeline "Read the file $out with your file reading tool and reply with its last line only."
	wait_idle 90 || true
	grep -q 'BG12-DONE' <<<"$(tail_screen)" && ok "the model read the output file" || bad "the model did not read the output file"
else
	echo "  SKIP python3 missing: notice XML not checked"
fi
reset_screen
fi

say "sxh screen after Esc"; printf "%s\n" "${SXH_SCREEN_ESC:-}" | tail -n 20
if [ "$fail" = 0 ]; then say "midturn queue: PASS"; else say "midturn queue: FAIL"; fi
exit "$fail"
