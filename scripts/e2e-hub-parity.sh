#!/usr/bin/env bash
# Live agent hub parity check: `sxh agents` against `claude agents`.
#
# Drives the real sxh hub in tmux against the live LLM gateway and checks
# the hub behaviour Claude Code 2.1.337 has (docs/cc-parity/
# agents-hub-parity.md, verified 2026-12-04 on 2.1.336 and 2026-12-07 on
# 2.1.337):
#   0. a fresh `sxh agents` lists nothing (`nothing running`): the session
#      that holds the hub is not a row (HUB-27);
#   1. a dispatched task runs and its row lands in the list, with Claude
#      Code's glyphs (spinner · ✢ * ✶ ✻ ✽ or steady ✻ while it works; a
#      finished session holds a steady ✻ and reads its result, ∙ is for
#      ended jobs); the row is labelled with the first three words of the
#      prompt and `…` (HUB-29), then with the title sxh-daemon generates
#      with the model (HUB-31, name_source "auto");
#   2. Ctrl+R edits the selected row's name in place: footer "enter to
#      save · esc to cancel", the activity stays on the row, Esc cancels;
#   3. Enter saves: the row shows the new name at once with no notice,
#      and sxh-daemon has it (session list);
#   4. ? shows the shortcut grid in place of the footer, ? closes it;
#   5. Ctrl+T pins the row into "Pinned", Ctrl+T again unpins;
#   6. Ctrl+X arms the row ("ctrl+x again to remove", footer "ctrl+x to
#      confirm"), a second Ctrl+X deletes it (gone from sxh-daemon, as
#      Claude Code deletes the job; owner decision 2026-12-04);
#   7. Claude Code's words: groups Needs input / Working / Completed, the
#      counts line "N awaiting input · N working · N completed";
#   8. deleting a parent session deletes its subagent sessions too
#      (session.delete removes the tree, feature session_delete_tree, as
#      Claude Code's `claude rm` removes the job with its subagents): a
#      dispatched task starts a background subagent, Ctrl+X twice on the
#      parent row, and neither the parent nor any subagent remains in
#      sxh-daemon (session list, every kind);
#   9. the cursor after a removal (HUB-23): Ctrl+X twice on a row with a
#      row below selects that row below (the row now at the same place),
#      checked with shell jobs (`!`, no model call);
#  10. Claude Code's footer words (HUB-24): a typed task reads "enter to
#      create · esc×2 to clear · ctrl+f to find", the first Esc "esc
#      again to clear", the second clears;
#  11. Ctrl+F turns the input into the name filter "⌕ n:", the footer
#      reads "enter to open · esc to clear", the first match is selected
#      and Esc brings the earlier selection back.
#  12. shell jobs (HUB-25, HUB-26): a `!` job is under Working at once
#      with its last output line, a silent one holds a steady ✻ with no
#      text, a finished one reads its last line, `(no output)`, `exit N —
#      line`; after 35 s the running job is still Working and its command
#      did not come back into the input (no false "not dispatched");
#      Ctrl+X stops a job, which then reads `stopped` under Completed;
#  13. leaving the hub deletes its holder session; the jobs stay;
#  14. a job reads `starting…` until its first output sample (HUB-32);
#  15. the output view of a job (HUB-30): Enter opens the raw output on
#      the whole screen, typed keys are the job's input, Ctrl+C stops it
#      (`That session was stopped`), a stopped job has no output (`Output
#      no longer available — this shell command has exited`), a finished
#      one ends with `— done · Ctrl+Z to return —`, Ctrl+Z returns
#      (`enter to return`);
#  16. replies to a job (HUB-30): the peek is the job's line and `❯
#      reply`; a running job reads the reply as input; an ended one
#      refuses (`That session isn't running — restart it first`, or
#      `Output no longer available …` once its output is gone);
#  17. `Too short. Describe the task` in the footer's row for a task
#      under four characters (HUB-32);
#  18. a hub opened from a session (`←←` in `sxh`): `current session`
#      under Needs input, Claude Code's notice `Your session moved to the
#      background · … · ctrl+c twice exits and ends it`, and leaving ends
#      the session that never got a prompt (HUB-33);
#  19. `sxh session list` does not list the hub's holder session
#      (HUB-34);
#  20. a job that stopped at a prompt (`read -p 'name? '`: an unfinished
#      line, 2 s of quiet) moves to Needs input with a steady ✻ and the
#      prompt as activity; a reply is its input and it works again
#      (HUB-35);
#  21. a cleared task (HUB-36): Esc twice or Ctrl+C on a typed task read
#      `Cleared · ctrl+y to restore` and Ctrl+Y brings the text back;
#  22. Ctrl+C in the peek closes it and the typed reply stays the row's
#      (HUB-36); the peek's key hints stand over an earlier notice.
# With WITH_CLAUDE=1 the rename steps, the removal of step 9 and the shell
# jobs of steps 12, 14 to 17 and 20 to 22 also run in `claude agents` (an isolated
# CLAUDE_CONFIG_DIR in the work dir, `!` shell jobs, no model call): the
# glyph and the activity text of every job row, the output views, the
# peeks and the notices are compared with sxh's, and both screens are
# printed; the isolated sessions and supervisor are removed at the end.
#
# Usage: scripts/e2e-hub-parity.sh            (sxh only)
#        WITH_CLAUDE=1 scripts/e2e-hub-parity.sh   (sxh, then Claude Code)
# Env:   SXH_BIN   directory with sxh and sxh-daemon (default: build into
#                  the work dir from this checkout)
#        GATEWAY   OpenAI-compatible base URL (default http://127.0.0.1:4000/v1)
#        CC_GATEWAY Anthropic-compatible base URL for claude (default
#                  http://127.0.0.1:4000)
#        MODEL     model name (default gpt-6-luna)
#        KEEP=1    keep the work dir and tmux servers for inspection
# tmux uses -S with a short private socket (tmux -L fails on this machine).
set -euo pipefail
export LC_ALL=C.UTF-8

ROOT=$(cd "$(dirname "$0")/.." && pwd)
GATEWAY=${GATEWAY:-http://127.0.0.1:4000/v1}
CC_GATEWAY=${CC_GATEWAY:-http://127.0.0.1:4000}
MODEL=${MODEL:-gpt-6-luna}
W=$(mktemp -d /tmp/hp.XXXXXX)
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
SOCK=$W/t.sock
CSOCK=$W/c.sock
fail=0

cleanup() {
	tmux -S "$SOCK" kill-server 2>/dev/null || true
	tmux -S "$CSOCK" kill-server 2>/dev/null || true
	[ -n "${BIN:-}" ] && SXH_DAEMON_SETTINGS="$W/daemon-settings.json" SXH_TEST_API_KEY=x "$BIN/sxh" daemon stop >/dev/null 2>&1 || true
	# `sxh daemon stop` may not reach a daemon started with -settings (no pid
	# file), so also stop it by its private settings path.
	pkill -f -- "$W/daemon-settings.json" 2>/dev/null || true
	if [ -d "$W/cc-config" ]; then
		for id in $(cc_env claude agents --json --all 2>/dev/null | python3 -c 'import json,sys; [print(j["id"]) for j in json.load(sys.stdin)]' 2>/dev/null); do
			cc_env claude rm "$id" >/dev/null 2>&1 || true
		done
		cc_env claude daemon stop >/dev/null 2>&1 || true
	fi
	if [ "${KEEP:-0}" = 1 ]; then echo "kept: $W"; else rm -rf "$W"; fi
}
trap cleanup EXIT

cc_env() {
	# Nothing of a surrounding Claude Code session may leak in (its
	# messaging socket, pid, entrypoint): drop every CLAUDE*/ANTHROPIC*.
	local u=() v
	for v in $(env | grep -E '^(CLAUDE|ANTHROPIC)[A-Z_]*=' | sed 's/=.*//'); do u+=(-u "$v"); done
	(cd "$W/cc" && env "${u[@]}" \
		CLAUDE_CONFIG_DIR="$W/cc-config" CLAUDE_CODE_TMPDIR="$W/cc-tmp" \
		ANTHROPIC_BASE_URL="$CC_GATEWAY" ANTHROPIC_AUTH_TOKEN=unused ANTHROPIC_SMALL_FAST_MODEL="$MODEL" \
		CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1 CLAUDE_CODE_DISABLE_NONSTREAMING_FALLBACK=1 "$@")
}

say() { printf '\n== %s\n' "$*"; }
ok() { printf '  PASS %s\n' "$*"; }
bad() { printf '  FAIL %s\n' "$*"; fail=1; }
screen() { tmux -S "$1" capture-pane -p -J | sed -e 's/[[:space:]]*$//'; }
selected() { screen "$1" | grep -E '^❯ [^ ]' | grep -v 'start a task\|describe a task' | head -1; }
# below SOCK: the list row under the selected one ("" at the end of the list).
below() { screen "$1" | grep -A1 -E '^❯ [^ ]' | grep -v 'start a task\|describe a task' | sed -n 2p | grep -E '^  [^ ─]' || true; }
# rowname ROW: a row without its marker, glyph and age.
rowname() { sed -E 's/^(❯| ) . //; s/ +[0-9]+[smhd]$//; s/  +.*$//' <<<"$1"; }

# wait_for SOCK REGEX SECONDS: wait until the screen matches.
wait_for() {
	local i
	for ((i = 0; i < $3 * 4; i++)); do
		screen "$1" | grep -Eq -- "$2" && return 0
		sleep 0.25
	done
	return 1
}

# sessions: every session in sxh-daemon (hub holders included).
sessions() { SXH_DAEMON_SETTINGS="$W/daemon-settings.json" SXH_TEST_API_KEY=x "$BIN/sxh" session list --all 2>/dev/null; }
# listed: what `sxh session list` prints.
listed() { SXH_DAEMON_SETTINGS="$W/daemon-settings.json" SXH_TEST_API_KEY=x "$BIN/sxh" session list 2>/dev/null; }

command -v tmux >/dev/null || { echo "tmux is required" >&2; exit 2; }
curl -sf -m 5 "$GATEWAY/models" -H 'Authorization: Bearer x' >/dev/null ||
	{ echo "gateway $GATEWAY is not reachable" >&2; exit 2; }

if [ -n "${SXH_BIN:-}" ]; then
	BIN=$SXH_BIN
else
	say "building sxh into $W/bin"
	BIN=$W/bin
	(cd "$ROOT" && env -u CC GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=safe.directory GIT_CONFIG_VALUE_0='*' \
		make -s build BINARY_DIR="$BIN" >/dev/null)
fi

mkdir -p "$W/ws" "$W/state"
cat >"$W/daemon-settings.json" <<JSON
{"daemon":{"dataDir":"$W/state","database":{"path":"$W/state/sxh.db"},"socket":{"path":"$W/state/s.sock"},
 "artifacts":{"dir":"$W/state/art"},"http":{"enabled":false},"permissions":{"allowBypass":true},"workspace":{"requireTrust":false}},
 "model":"local/$MODEL",
 "providers":{"local":{"type":"openai",
 "baseUrl":"$GATEWAY","apiKeyEnv":"SXH_TEST_API_KEY","timeout":"90s"}}}
JSON

TASK='reply with the single word pong and nothing else'
NEW=hub-renamed-ctrl-r

say "sxh agents: dispatch a task"
tmux -S "$SOCK" new-session -d -x 120 -y 36 \
	"SXH_TEST_API_KEY=x $BIN/sxh --daemon-settings $W/daemon-settings.json --workspace $W/ws agents"
wait_for "$SOCK" 'for shortcuts' 30 || { screen "$SOCK"; echo "sxh agents did not start" >&2; exit 1; }
# Claude Code's agents view has no session of its own: a fresh start lists
# nothing. The session that holds the hub is marked and not a row.
wait_for "$SOCK" 'nothing running' 10 && ok "a fresh hub lists nothing: $(screen "$SOCK" | grep -m1 'nothing running')" || bad "a fresh hub lists a session: $(screen "$SOCK" | sed '/^$/d' | sed -n '3,6p')"
holders() { sessions | python3 -c 'import json,sys; print(sum(1 for s in json.load(sys.stdin) or [] if (s.get("metadata") or {}).get("hub_holder")))'; }
[ "$(holders)" = 1 ] && ok "sxh-daemon has the hub's holder session, marked hub_holder" || bad "holder sessions in sxh-daemon: $(holders)"
listed | python3 -c 'import json,sys; sys.exit(1 if any((s.get("metadata") or {}).get("hub_holder") for s in json.load(sys.stdin) or []) else 0)' &&
	ok "sxh session list does not list the holder (--all does)" || bad "sxh session list lists the hub's holder session"
tmux -S "$SOCK" send-keys -l -- "$TASK"
sleep 0.3
tmux -S "$SOCK" send-keys Enter
# While the row starts and works it shows Claude Code's spinner (· ✢ * ✶ ✻
# ✽) or a steady ✻, never the old braille or ▲ ◐ ◇ ○ glyphs.
SPUN=""
LABEL=""
for ((i = 0; i < 400; i++)); do
	scr=$(screen "$SOCK")
	grep -Eq '^(❯| ) . reply with the… ' <<<"$scr" && LABEL='reply with the…' 
	if grep -q '[⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏▲◐◇○]' <<<"$scr"; then bad "a glyph Claude Code does not use: $(grep -m1 '[⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏▲◐◇○]' <<<"$scr")"; break; fi
	row=$(grep -E '^(❯| ) . reply with the' <<<"$scr" | head -1 || true)
	g=${row:2:1} # characters, not bytes (LC_ALL above)
	case "$g" in ·|✢|\*|✶|✻|✽) SPUN="$SPUN$g" ;; esac
	grep -Eq '^[0-9]+ completed' <<<"$scr" && break
	sleep 0.05
done
if [ -n "$SPUN" ]; then ok "the running row showed Claude Code's glyphs: $(grep -o . <<<"$SPUN" | sort -u | tr -d '\n')"; else ok "the turn finished before a sample (no spinner seen)"; fi
# Claude Code labels the row with the first three words of the prompt.
[ -n "$LABEL" ] && ok "the dispatched row is labelled from its prompt: $LABEL" || bad "no row labelled 'reply with the…'"
# Claude Code moves the selection to the new row.
selected "$SOCK" | grep -Eq '^❯ . ' && ok "the dispatched row is selected" || bad "the selection did not move to the dispatched row"
# The turn ends: the row is idle (a row still starting cannot be renamed,
# as in Claude Code).
# A finished session holds a steady ✻ (Claude Code 2.1.337: its process is
# live; ∙ is for ended jobs) and reads its result.
wait_for "$SOCK" '^1 completed' 120 && ok "the turn finished" || bad "the dispatched turn did not finish"
wait_for "$SOCK" '^❯ ✻ .*  [Pp]ong' 10 && ok "the finished row: steady ✻ and the result: $(selected "$SOCK" | sed -E 's/ +/ /g')" || bad "the finished row: $(selected "$SOCK")"
# The generated title (Claude Code's agent_namer: a 2-4 word lowercase
# label) is typed over the three-word label.
TITLE=""
for ((i = 0; i < 120; i++)); do
	prev=$TITLE
	TITLE=$(rowname "$(selected "$SOCK")")
	# twice the same: not a frame of the retype animation
	[ -n "$TITLE" ] && [ "$TITLE" != 'reply with the…' ] && [ "$TITLE" = "$prev" ] && break
	sleep 0.5
done
if [ -n "$TITLE" ] && [ "$TITLE" != 'reply with the…' ]; then ok "the row got a generated title: $TITLE"; else bad "no generated title: $(selected "$SOCK")"; TITLE='reply with the…'; fi
grep -Eq '^[a-z0-9][^A-Z]*$' <<<"$TITLE" && [ "$(wc -w <<<"$TITLE")" -le 5 ] && ok "the title is a short lowercase label" || bad "the title is not a short lowercase label: $TITLE"
sessions | python3 -c 'import json,sys
t=sys.argv[1]
sys.exit(0 if any(s.get("name")==t and (s.get("metadata") or {}).get("name_source")=="auto" for s in json.load(sys.stdin) or []) else 1)' "$TITLE" &&
	ok "sxh-daemon stored it with name_source auto" || bad "sxh-daemon has no session named '$TITLE' with name_source auto"

say "sxh agents: Claude Code's group and counts words"
scr=$(screen "$SOCK")
grep -q '^  Completed' <<<"$scr" && ok "the finished row is under Completed" || bad "no Completed group"
grep -Eq '[0-9]+ completed' <<<"$scr" && ok "counts line: $(grep -Em1 '[0-9]+ completed' <<<"$scr")" || bad "counts line lacks 'N completed'"
grep -Eq 'Needs you|^  Running$|^  Idle$|^  Failed$|(^|· )[0-9]+ (need you|running|idle)( ·|$)' <<<"$scr" && bad "an old sxh group word shows" || ok "no old sxh group words"

say "sxh agents: Ctrl+Down / Ctrl+Up jump groups"
# Ctrl+Up from a row lands on a group header (Claude Code: agents:previousGroup).
tmux -S "$SOCK" send-keys C-Up
sleep 0.4
selected "$SOCK" | grep -Eq '^❯ (Pinned|Needs input|Working|Completed)' && ok "Ctrl+Up selects a group header: $(selected "$SOCK")" || bad "Ctrl+Up: $(selected "$SOCK")"
tmux -S "$SOCK" send-keys C-Down
sleep 0.4
# Back on the dispatched row for the rename.
for ((i = 0; i < 8; i++)); do
	selected "$SOCK" | grep -qF -- "$TITLE" && break
	tmux -S "$SOCK" send-keys Down
	sleep 0.3
done

say "sxh agents: Ctrl+R, Esc cancels"
tmux -S "$SOCK" send-keys C-r
if wait_for "$SOCK" 'enter to save · esc to cancel' 5; then ok "Ctrl+R opens the name editor"; else bad "Ctrl+R did nothing"; fi
row=$(selected "$SOCK")
[ -n "$row" ] && ! grep -q 'enter to save' <<<"$row" && ok "the row keeps its activity: $row" || bad "the row was replaced: $row"
# Claude Code prefills the job's name (state.name), a generated one
# included; only a row still labelled from its prompt starts empty.
# (The field is the name column wide and scrolls: "…ng response".)
grep -qF -- "${TITLE: -8}" <<<"$row" && ok "the field starts from the generated title: $(cut -c1-40 <<<"$row")" || bad "the field is not prefilled with '$TITLE': $row"
SXH_EDIT=$(screen "$SOCK")
tmux -S "$SOCK" send-keys -l zzz
sleep 0.3
tmux -S "$SOCK" send-keys Escape
sleep 0.5
screen "$SOCK" | grep -q 'zzz' && bad "Esc kept the edit" || ok "Esc cancelled"

say "sxh agents: Ctrl+R, Enter saves"
tmux -S "$SOCK" send-keys C-r
wait_for "$SOCK" 'enter to save' 5 || true
tmux -S "$SOCK" send-keys C-u
tmux -S "$SOCK" send-keys -l -- "$NEW"
sleep 0.3
tmux -S "$SOCK" send-keys Enter
if wait_for "$SOCK" "^❯ . $NEW" 5; then ok "the row shows the new name at once"; else bad "the row does not show the new name"; fi
# The name is the user's now: Ctrl+R starts from it; Esc keeps it.
tmux -S "$SOCK" send-keys C-r
sleep 0.5
# (The field is the name column wide and scrolls: "…b-renamed-ctrl-r".)
selected "$SOCK" | grep -q "renamed-ctrl-r" && ok "Ctrl+R on a renamed row starts from its name: $(selected "$SOCK" | cut -c1-40)" || bad "renamed row not prefilled: $(selected "$SOCK")"
tmux -S "$SOCK" send-keys Escape
sleep 0.3
screen "$SOCK" | grep -Eq '^  (renamed|renaming)' && bad "a rename notice shows (Claude Code shows none)" || ok "no notice"
for ((i = 0; i < 20; i++)); do sessions | grep -q "\"name\": \"$NEW\"" && break; sleep 0.25; done
sessions | grep -q "\"name\": \"$NEW\"" && ok "sxh-daemon has the new name" || bad "the name did not reach sxh-daemon"
SXH_SAVED=$(screen "$SOCK")

say "sxh agents: ? grid, Ctrl+T pin"
tmux -S "$SOCK" send-keys '?'
wait_for "$SOCK" 'ctrl\+r to rename' 5 && ok "? shows the shortcut grid" || bad "no shortcut grid"
SXH_GRID=$(screen "$SOCK")
tmux -S "$SOCK" send-keys '?'
wait_for "$SOCK" 'for shortcuts' 5 && ok "? closes it" || bad "? did not close the grid"
tmux -S "$SOCK" send-keys C-t
wait_for "$SOCK" 'Pinned' 5 && ok "Ctrl+T pins" || bad "Ctrl+T did not pin"
tmux -S "$SOCK" send-keys C-t
sleep 0.5

say "sxh agents: Ctrl+X twice deletes"
for ((i = 0; i < 8; i++)); do
	selected "$SOCK" | grep -q "$NEW" && break
	tmux -S "$SOCK" send-keys Up
	sleep 0.3
done
tmux -S "$SOCK" send-keys C-x
wait_for "$SOCK" 'ctrl\+x again to remove' 3 && ok "the row is armed" || bad "no arm on the row"
screen "$SOCK" | grep -q 'ctrl+x to confirm' && ok "footer: ctrl+x to confirm" || bad "no confirm footer"
SXH_ARM=$(screen "$SOCK")
tmux -S "$SOCK" send-keys C-x
for ((i = 0; i < 20; i++)); do screen "$SOCK" | grep -q "$NEW" || break; sleep 0.25; done
screen "$SOCK" | grep -q "$NEW" && bad "the row stayed" || ok "the row left the list"
gone() { sessions | python3 -c 'import json,sys; sys.exit(0 if not any(s.get("name")==sys.argv[1] for s in json.load(sys.stdin)) else 1)' "$1"; }
for ((i = 0; i < 20; i++)); do gone "$NEW" && break; sleep 0.25; done
gone "$NEW" && ok "sxh-daemon deleted it (session list no longer has it)" || bad "still in sxh-daemon: $(sessions | grep -A3 "$NEW" | head -4)"

say "sxh agents: deleting a parent deletes its subagents"
KNOWN=$(sessions | python3 -c 'import json,sys; print(" ".join(s["id"] for s in json.load(sys.stdin) or []))')
PTASK='use the task tool once with run_in_background true and the prompt "reply with the single word pong", then reply with the single word started'
tmux -S "$SOCK" send-keys -l -- "$PTASK"
sleep 0.3
tmux -S "$SOCK" send-keys Enter
# subs PARENT_ID: the subagent sessions below a session (any depth).
subs() {
	sessions | python3 -c 'import json,sys
rows=json.load(sys.stdin) or []
tree={sys.argv[1]}
changed=True
while changed:
    changed=False
    for s in rows:
        if s.get("parent_session_id") in tree and s["id"] not in tree:
            tree.add(s["id"]); changed=True
tree.discard(sys.argv[1]); print(" ".join(sorted(tree)))' "$1"
}
PID=""
for ((i = 0; i < 120; i++)); do
	PID=$(sessions | python3 -c 'import json,sys
known=set(sys.argv[1].split())
for s in json.load(sys.stdin) or []:
    if s["id"] not in known and not s.get("parent_session_id") and not (s.get("metadata") or {}).get("hub_holder"): print(s["id"]); break' "$KNOWN" 2>/dev/null || true)
	[ -n "$PID" ] && [ -n "$(subs "$PID")" ] && break
	sleep 0.5
done
KIDS=$( [ -n "$PID" ] && subs "$PID" || true)
if [ -n "$KIDS" ]; then ok "the parent $PID started subagents: $KIDS"; else bad "no subagent session under the dispatched parent ($PID)"; fi
# Select the parent row (the model may still be working: the first
# Ctrl+X then stops it, as in Claude Code).
# The row reads `use the task…` or, once named, its generated title.
pname() { sessions | python3 -c 'import json,sys
for s in json.load(sys.stdin) or []:
    if s["id"]==sys.argv[1]: print(s.get("name") or "")' "$PID"; }
prow() { local n; n=$(pname); grep -F -e 'use the task…' ${n:+-e "$n"}; }
# (Up, then Down: the row may change its label while the loop runs.)
for key in Up Down; do
	for ((i = 0; i < 16; i++)); do
		selected "$SOCK" | prow >/dev/null && break 2
		tmux -S "$SOCK" send-keys $key
		sleep 0.3
	done
done
sleep 0.5
selected "$SOCK" | prow >/dev/null && ok "the parent row is selected: $(rowname "$(selected "$SOCK")")" || bad "could not select the parent row: $(selected "$SOCK")"
PROW=$(rowname "$(selected "$SOCK")")
tmux -S "$SOCK" send-keys C-x
wait_for "$SOCK" 'ctrl\+x again to remove' 3 && ok "the parent row is armed" || bad "no arm on the parent row"
tmux -S "$SOCK" send-keys C-x
for ((i = 0; i < 40; i++)); do screen "$SOCK" | grep -qF -- "$PROW" || break; sleep 0.25; done
screen "$SOCK" | grep -qF -- "$PROW" && bad "the parent row stayed: $(screen "$SOCK" | grep -m1 -F -e "$PROW" -e remove)" || ok "the parent row left the list"
left() { # ids still known to sxh-daemon among the arguments (every kind)
	sessions | python3 -c 'import json,sys
have={s["id"] for s in json.load(sys.stdin) or []}
print(" ".join(i for i in sys.argv[1:] if i in have))' "$@"
}
if [ -n "$PID" ]; then
	for ((i = 0; i < 40; i++)); do [ -z "$(left $PID $KIDS | tr -d ' \n')" ] && break; sleep 0.25; done
	rest=$(left $PID $KIDS | tr -s ' \n' ' ')
	[ -z "${rest// /}" ] && ok "sxh-daemon has neither the parent nor its subagents" || bad "still in sxh-daemon: $rest"
fi

say "sxh agents: the cursor after a removal (shell jobs)"
for j in k1 k2 k3; do
	tmux -S "$SOCK" send-keys '!'
	sleep 0.3
	tmux -S "$SOCK" send-keys -l -- "echo $j"
	sleep 0.2
	tmux -S "$SOCK" send-keys Enter
	wait_for "$SOCK" "∙ echo $j" 20 || bad "the shell job echo $j did not finish"
done
# Select the job in the middle (rows above and below it).
pick() { # pick SOCK REGEX
	local i
	for ((i = 0; i < 12; i++)); do selected "$1" | grep -Eq -- "$2" && return 0; tmux -S "$1" send-keys Up; sleep 0.25; done
	for ((i = 0; i < 24; i++)); do selected "$1" | grep -Eq -- "$2" && return 0; tmux -S "$1" send-keys Down; sleep 0.25; done
	return 1
}
pick "$SOCK" 'echo k2' && ok "selected: $(rowname "$(selected "$SOCK")")" || bad "could not select echo k2: $(selected "$SOCK")"
SXH_NEXT=$(rowname "$(below "$SOCK")")
tmux -S "$SOCK" send-keys C-x
wait_for "$SOCK" 'ctrl\+x again to remove' 3 || bad "no arm on echo k2"
tmux -S "$SOCK" send-keys C-x
for ((i = 0; i < 20; i++)); do screen "$SOCK" | grep -q 'echo k2' || break; sleep 0.25; done
sleep 0.5
SXH_AFTER=$(rowname "$(selected "$SOCK")")
SXH_REMOVED=$(screen "$SOCK")
[ -n "$SXH_NEXT" ] && [ "$SXH_AFTER" = "$SXH_NEXT" ] && ok "the row below is selected after the removal: $SXH_AFTER" ||
	bad "after the removal the selection is on '$SXH_AFTER', the row below was '$SXH_NEXT'"

say "sxh agents: footer words while typing, Esc twice"
tmux -S "$SOCK" send-keys -l -- "zz"
wait_for "$SOCK" 'enter to create · esc×2 to clear · ctrl\+f to find' 3 && ok "typed task: enter to create · esc×2 to clear · ctrl+f to find" || bad "footer while typing: $(screen "$SOCK" | tail -1)"
screen "$SOCK" | grep -Eq '^❯ [∙✻·]' && bad "a row is marked while a task is typed" || ok "no row is marked while a task is typed"
tmux -S "$SOCK" send-keys Escape
wait_for "$SOCK" 'esc again to clear' 3 && ok "first Esc: esc again to clear" || bad "no 'esc again to clear'"
tmux -S "$SOCK" send-keys Escape
wait_for "$SOCK" '^❯ start a task' 3 && ok "second Esc cleared the input" || bad "the input was not cleared"

say "sxh agents: Ctrl+F finds"
BEFORE=$(rowname "$(selected "$SOCK")")
tmux -S "$SOCK" send-keys C-f
wait_for "$SOCK" '^⌕ n:' 3 && ok "the input is the name filter: $(screen "$SOCK" | grep -m1 '^⌕')" || bad "no ⌕ n: field"
screen "$SOCK" | grep -q 'enter to open · esc to clear' && ok "footer: enter to open · esc to clear" || bad "find footer: $(screen "$SOCK" | tail -1)"
tmux -S "$SOCK" send-keys -l -- "k1"
sleep 0.5
selected "$SOCK" | grep -q 'echo k1' && ok "the match is selected: $(rowname "$(selected "$SOCK")")" || bad "find did not select echo k1: $(selected "$SOCK")"
screen "$SOCK" | grep -q 'echo k3' && bad "a row that does not match is listed" || ok "only matches are listed"
SXH_FIND=$(screen "$SOCK")
tmux -S "$SOCK" send-keys Escape
wait_for "$SOCK" '^❯ start a task' 3 && ok "Esc clears the filter" || bad "Esc did not leave the filter"
[ "$(rowname "$(selected "$SOCK")")" = "$BEFORE" ] && ok "the earlier selection is back: $BEFORE" || bad "selection after Esc: $(selected "$SOCK") (was $BEFORE)"

# job SOCK COMMAND: dispatch a shell job from the input.
job() {
	tmux -S "$1" send-keys '!'
	sleep 0.3
	tmux -S "$1" send-keys -l -- "$2"
	sleep 0.2
	tmux -S "$1" send-keys Enter
}
# jobrow SOCK TEXT: the first list row with TEXT.
jobrow() { screen "$1" | grep -E '^(❯| ) [^ ] ' | grep -F -- "$2" | head -1 || true; }
# cells ROW: "glyph|activity" of a list row (the name and the age left out).
cells() { python3 -c 'import re,sys
r=sys.argv[1]
if not r: print("(no row)"); sys.exit()
g=r[2]
p=[x for x in re.split(r"  +", r[4:].rstrip()) if x]
if p and re.fullmatch(r"\d+[smhd]", p[-1]): p.pop()
print(g+"|"+(p[1] if len(p)>1 else ""))' "$1"; }
# group SOCK TEXT: the group header above the row with TEXT.
group() { screen "$1" | awk -v t="$2" '/^(❯| ) (Needs input|Working|Completed|Pinned)/ {g=$0; sub(/^(❯| ) /,"",g)} index($0,t) && /^(❯| ) [^ ] / {print g; exit}'; }
LOOP='for i in $(seq 1 600); do echo w1 $i; sleep 1; done'
# shell_jobs SOCK PREFIX WHO: steps 12 and 14 on one hub. PREFIX is what
# the hub puts before the command in the row name (nothing in Claude Code
# and, since HUB-29, in sxh). Sets J_* (glyph|activity per job) for the
# comparison.
shell_jobs() {
	local S=$1 P=$2 who=$3 t0 r i gl
	job "$S" "$LOOP"
	t0=$(date +%s)
	# Claude Code samples a job's output after 2 s: `starting…` until then.
	wait_for "$S" "^❯ . ${P}for i in… +starting…" 2 && ok "$who: the job reads starting… until its first sample" || bad "$who: no starting… on the new job: $(jobrow "$S" "${P}for i in")"
	wait_for "$S" "^❯ . ${P}for i in" 5 && ok "$who: the job row is listed and selected" || bad "$who: no job row: $(screen "$S" | sed '/^$/d' | sed -n '1,8p')"
	[ "$(group "$S" "${P}for i in")" = Working ] && ok "$who: the running job is under Working" || bad "$who: the running job is under '$(group "$S" "${P}for i in")'"
	wait_for "$S" "${P}for i in.* w1 [0-9]+ " 8 && ok "$who: the row reads the job's last output line: $(cells "$(jobrow "$S" "${P}for i in")")" || bad "$who: no last line on the row: $(jobrow "$S" "${P}for i in")"
	gl=""
	for ((i = 0; i < 40; i++)); do r=$(jobrow "$S" "${P}for i in"); gl="$gl${r:2:1}"; sleep 0.1; done
	gl=$(grep -o . <<<"$gl" | sort -u | tr -d '\n')
	grep -q '[^·✢*✶✻✽]' <<<"$gl" && bad "$who: a running job shows a glyph that is not the spinner: $gl" || ok "$who: the running job's glyphs: $gl"
	job "$S" 'sleep 300'
	wait_for "$S" "^❯ . ${P}sleep 300" 5 || bad "$who: no row for sleep 300"
	sleep 4.5 # past the first samples: the spinner has stopped
	J_QUIET=$(cells "$(jobrow "$S" "${P}sleep 300")")
	[ "$J_QUIET" = '✻|' ] && ok "$who: a silent job holds a steady ✻ with no text" || bad "$who: the silent job row: $J_QUIET ($(jobrow "$S" "${P}sleep 300"))"
	job "$S" 'echo a1'
	wait_for "$S" "∙ ${P}echo a1 " 20 || bad "$who: echo a1 did not finish"
	J_DONE=$(cells "$(jobrow "$S" "${P}echo a1")")
	job "$S" 'echo bad; exit 3'
	wait_for "$S" "∙ ${P}echo bad; exit" 20 || bad "$who: echo bad; exit 3 did not finish"
	J_FAIL=$(cells "$(jobrow "$S" "${P}echo bad; exit")")
	job "$S" 'echo oops >&2; exit 1'
	wait_for "$S" "∙ ${P}echo oops" 20 || bad "$who: echo oops did not finish"
	J_ERR=$(cells "$(jobrow "$S" "${P}echo oops")")
	job "$S" 'true'
	wait_for "$S" "∙ ${P}true " 20 || bad "$who: true did not finish"
	J_NONE=$(cells "$(jobrow "$S" "${P}true ")")
	job "$S" 'nosuchcommand_zz'
	wait_for "$S" "∙ ${P}nosuchcommand_zz " 20 || bad "$who: nosuchcommand_zz did not finish"
	J_127=$(cells "$(jobrow "$S" "${P}nosuchcommand_zz")")
	grep -Eq '^∙\|exit 127 — .*: line 1: nosuchcommand_zz: command not found$' <<<"$J_127" && ok "$who: the shell counts the command's lines from 1: $J_127" || bad "$who: a command that does not exist: $J_127"
	[ "$J_DONE" = '∙|a1' ] && ok "$who: a finished job reads its last line: $J_DONE" || bad "$who: finished job: $J_DONE"
	[ "$J_FAIL" = '∙|exit 3 — bad' ] && ok "$who: a failed job reads its exit code and last line: $J_FAIL" || bad "$who: failed job: $J_FAIL"
	[ "$J_ERR" = '∙|exit 1 — oops' ] && ok "$who: stderr counts as output: $J_ERR" || bad "$who: failed job with stderr: $J_ERR"
	[ "$J_NONE" = '∙|(no output)' ] && ok "$who: a job without output: $J_NONE" || bad "$who: job without output: $J_NONE"
	[ "$(group "$S" "${P}echo bad; exit")" = Completed ] && ok "$who: ended jobs are under Completed" || bad "$who: the failed job is under '$(group "$S" "${P}echo bad; exit")'"
	# The job outlives every call deadline (sxh: 15 s per call, and the
	# old synchronous dispatch gave up after ~30 s).
	while (($(date +%s) - t0 < 35)); do sleep 1; done
	r=$(jobrow "$S" "${P}for i in")
	grep -Eq ' w1 [0-9]+ ' <<<"$r" && [ "$(group "$S" "${P}for i in")" = Working ] && ok "$who: after 35 s the job is still Working: $(cells "$r")" || bad "$who: after 35 s: $r"
	screen "$S" | grep -q 'not dispatched' && bad "$who: a dispatch failure shows: $(screen "$S" | grep -m1 'not dispatched')" || ok "$who: no dispatch failure"
	screen "$S" | grep -Eq '^❯ (start a task|describe a task)' && ok "$who: the command did not come back into the input" || bad "$who: the input holds text: $(screen "$S" | grep -B1 -A1 -m1 '^❯ ' | tail -1)"
	J_LIVE=$(screen "$S")
	# Ctrl+X stops a running job: it reads `stopped` under Completed.
	pick "$S" "${P}sleep 300" || bad "$who: could not select sleep 300: $(selected "$S")"
	tmux -S "$S" send-keys C-x
	wait_for "$S" 'stopped · ctrl\+x again to remove' 3 && ok "$who: the stopped job is armed in place: stopped · ctrl+x again to remove" || bad "$who: no armed stopped row: $(jobrow "$S" "${P}sleep 300")"
	sleep 3.5
	J_STOP=$(cells "$(jobrow "$S" "${P}sleep 300")")
	[ "$J_STOP" = '∙|stopped' ] && [ "$(group "$S" "${P}sleep 300")" = Completed ] && ok "$who: the stopped job reads stopped under Completed: $J_STOP" || bad "$who: stopped job: $J_STOP under '$(group "$S" "${P}sleep 300")'"
	pick "$S" "${P}for i in" || bad "$who: could not select the loop: $(selected "$S")"
	tmux -S "$S" send-keys C-x
	wait_for "$S" 'stopped · ctrl\+x again to remove' 3 || bad "$who: no armed row for the loop"
	sleep 3.5
	J_STOP2=$(cells "$(jobrow "$S" "${P}for i in")")
	[ "$J_STOP2" = '∙|stopped' ] && ok "$who: a stopped job with output reads stopped too: $J_STOP2" || bad "$who: stopped loop: $J_STOP2"
	J_END=$(screen "$S")
}

# top SOCK N: the first N non-empty screen rows, joined with "|".
top() { screen "$1" | sed '/^$/d' | head -"$2" | paste -sd'|'; }
# box SOCK: the peek panel's rows without their border, joined with "|".
box() { screen "$1" | grep -E '^│' | sed -E 's/^│ ?//; s/ *│$//' | paste -sd'|'; }
# footer SOCK: the last screen row, without the model name Claude Code
# puts first.
footer() { screen "$1" | tail -1 | sed -E 's/^  [^ ·]+ · (enter|space) /  \1 /'; }
# job_view SOCK WHO: steps 15 to 17 on one hub. Sets V_* for the comparison.
job_view() {
	local S=$1 who=$2
	# 15. the output view of a running job
	job "$S" 'read x; echo got $x; sleep 300'
	wait_for "$S" '^❯ . read x; echo… ' 5 || bad "$who: no row for the reading job"
	sleep 2.5
	tmux -S "$S" send-keys Enter
	for ((i = 0; i < 20; i++)); do screen "$S" | grep -Eq 'for shortcuts|^  (Working|Completed)' || break; sleep 0.25; done
	screen "$S" | grep -Eq 'for shortcuts|^  (Working|Completed)' && bad "$who: Enter on a job did not open its output: $(screen "$S" | tail -1)" || ok "$who: Enter on a job opens its output on the whole screen"
	tmux -S "$S" send-keys -l hello
	tmux -S "$S" send-keys Enter
	wait_for "$S" '^got hello' 6 && ok "$who: the keys typed in the view are the job's input: $(top "$S" 2)" || bad "$who: the job did not read the typed line: $(top "$S" 3)"
	V_RUN=$(top "$S" 2)
	V_RUN_SCREEN=$(screen "$S")
	tmux -S "$S" send-keys C-c
	wait_for "$S" 'That session was stopped' 6 && ok "$who: Ctrl+C in the view stops the job: $(screen "$S" | tail -1 | sed 's/^ *//')" || bad "$who: after Ctrl+C: $(screen "$S" | tail -2 | paste -sd'|')"
	V_STOP="$(screen "$S" | tail -1)/$(cells "$(jobrow "$S" 'read x; echo…')")"
	V_STOP_SCREEN=$(screen "$S")
	# a stopped job has no output
	sleep 0.5
	tmux -S "$S" send-keys Enter
	wait_for "$S" 'Output no longer available — this shell command has exited' 6 && ok "$who: a stopped job's output is gone: $(screen "$S" | tail -1 | sed 's/^ *//')" || bad "$who: Enter on a stopped job: $(screen "$S" | tail -1)"
	V_GONE=$(screen "$S" | tail -1)
	# 16. ... and it answers a reply the same way
	tmux -S "$S" send-keys Space
	wait_for "$S" '^│ ❯ reply' 5 || bad "$who: no peek on the stopped job"
	V_PEEK_STOP=$(box "$S")
	tmux -S "$S" send-keys -l again
	tmux -S "$S" send-keys Enter
	wait_for "$S" '^│ Output no longer available — this shell command has exited' 6 && ok "$who: a reply to a stopped job: $(box "$S")" || bad "$who: reply to a stopped job: $(box "$S")"
	V_REPLY_GONE="$(box "$S")/$(footer "$S")"
	tmux -S "$S" send-keys Escape
	sleep 0.5
	# a finished job: its output and Claude Code's end line
	job "$S" 'echo v1; echo v2'
	wait_for "$S" '^❯ ∙ echo v1; echo… ' 20 || bad "$who: echo v1; echo v2 did not finish"
	tmux -S "$S" send-keys Enter
	wait_for "$S" '^— done · Ctrl\+Z to return —' 6 && ok "$who: a finished job's output ends with: $(top "$S" 3)" || bad "$who: a finished job's view: $(top "$S" 4)"
	V_DONE=$(top "$S" 3)
	V_DONE_SCREEN=$(screen "$S")
	tmux -S "$S" send-keys C-z
	wait_for "$S" 'enter to return' 6 && ok "$who: Ctrl+Z returns to the list: $(footer "$S" | sed 's/^ *//')" || bad "$who: after Ctrl+Z: $(screen "$S" | tail -1)"
	V_BACK="$(footer "$S")/$(rowname "$(selected "$S")")"
	# 16. a reply to an ended job is refused, the text stays
	tmux -S "$S" send-keys Space
	wait_for "$S" '^│ ❯ reply' 5 || bad "$who: no peek on the finished job"
	V_PEEK_DONE=$(box "$S")
	tmux -S "$S" send-keys -l 'what did this print'
	tmux -S "$S" send-keys Enter
	wait_for "$S" "^│ That session isn't running — restart it first" 6 && ok "$who: an ended job refuses a reply: $(box "$S")" || bad "$who: reply to an ended job: $(box "$S")"
	V_REFUSED="$(box "$S")/$(footer "$S")"
	V_REFUSED_SCREEN=$(screen "$S")
	tmux -S "$S" send-keys Escape
	sleep 0.5
	# a running job reads a reply as its input
	job "$S" 'read y; echo twice $y $y; sleep 300'
	wait_for "$S" '^❯ . read y; echo… ' 5 || bad "$who: no row for the second reading job"
	sleep 2.5
	tmux -S "$S" send-keys Space
	wait_for "$S" '^│ ❯ reply' 5 || bad "$who: no peek on the running job"
	tmux -S "$S" send-keys -l abc
	tmux -S "$S" send-keys Enter
	wait_for "$S" 'read y; echo… +twice abc abc ' 8 && ok "$who: a reply to a running job is its input: $(cells "$(jobrow "$S" 'read y; echo…')")" || bad "$who: the job did not read the reply: $(jobrow "$S" 'read y; echo…')"
	V_REPLY=$(cells "$(jobrow "$S" 'read y; echo…')" | sed 's/^.|//')
	tmux -S "$S" send-keys Escape
	sleep 0.5
	tmux -S "$S" send-keys C-x
	sleep 3.5
	# 20. a job that stops at a prompt needs input
	job "$S" "read -p 'name? ' z; echo got \$z; sleep 300"
	wait_for "$S" "^❯ . read -p 'name\?… " 5 || bad "$who: no row for the prompting job"
	for ((i = 0; i < 40; i++)); do [ "$(group "$S" "read -p 'name?…")" = 'Needs input' ] && break; sleep 0.25; done
	V_WAIT="$(group "$S" "read -p 'name?…")/$(cells "$(jobrow "$S" "read -p 'name?…")")/$(screen "$S" | grep -o '[0-9]* awaiting input' | head -1)"
	[ "$V_WAIT" = 'Needs input/✻|name?/1 awaiting input' ] && ok "$who: a job at a prompt needs input: $V_WAIT" || bad "$who: a job at a prompt: $V_WAIT"
	V_WAIT_SCREEN=$(screen "$S")
	tmux -S "$S" send-keys Space
	wait_for "$S" '^│ ❯ reply' 5 || bad "$who: no peek on the waiting job"
	V_WAIT_PEEK="$(box "$S")/$(screen "$S" | grep -E '^  enter to open' | head -1)"
	tmux -S "$S" send-keys -l bob
	tmux -S "$S" send-keys Enter
	wait_for "$S" "read -p 'name\?… +got bob " 8 || bad "$who: the waiting job did not read the reply: $(jobrow "$S" "read -p 'name?…")"
	V_WAIT_REPLY="$(group "$S" "read -p 'name?…")/$(cells "$(jobrow "$S" "read -p 'name?…")" | sed 's/^.|//')/$(screen "$S" | grep -o '[0-9]* working' | head -1)"
	[ "$V_WAIT_REPLY" = 'Working/got bob/1 working' ] && ok "$who: the reply is its input and it works again: $V_WAIT_REPLY" || bad "$who: after the reply to a waiting job: $V_WAIT_REPLY"
	tmux -S "$S" send-keys Escape
	sleep 0.5
	tmux -S "$S" send-keys C-x
	sleep 3.5
	# 17. too short
	tmux -S "$S" send-keys -l abc
	tmux -S "$S" send-keys Enter
	wait_for "$S" '^  Too short\. Describe the task$' 5 && ok "$who: a 3 character task: $(screen "$S" | tail -1 | sed 's/^ *//') (in the footer's row)" || bad "$who: a 3 character task: $(screen "$S" | tail -2 | paste -sd'|')"
	V_SHORT=$(screen "$S" | tail -1)
	# 21. a cleared task: Esc twice, then Ctrl+C
	# (The second Esc counts for 800 ms: tried again on a loaded machine.)
	# Only while the text is there: Esc on an empty task leaves a root hub.
	for ((i = 0; i < 4; i++)); do
		screen "$S" | grep -q '^❯ abc$' || break
		tmux -S "$S" send-keys Escape
		sleep 0.2
		tmux -S "$S" send-keys Escape
		wait_for "$S" '^  Cleared · ctrl\+y to restore$' 3 && break
	done
	wait_for "$S" '^  Cleared · ctrl\+y to restore$' 1 && ok "$who: Esc twice clears the task: $(screen "$S" | tail -1 | sed 's/^ *//')" || bad "$who: after Esc twice: $(screen "$S" | tail -1)"
	V_ESC=$(screen "$S" | tail -1)
	tmux -S "$S" send-keys C-y
	wait_for "$S" '^❯ abc$' 4 && ok "$who: Ctrl+Y brings the text back" || bad "$who: Ctrl+Y after the clear: $(screen "$S" | grep -E '^❯ ' | tail -1)"
	tmux -S "$S" send-keys -l ' and more'
	sleep 0.4
	tmux -S "$S" send-keys C-c
	wait_for "$S" '^  Cleared · ctrl\+y to restore$' 4 && ok "$who: Ctrl+C clears a typed task: $(screen "$S" | tail -1 | sed 's/^ *//')" || bad "$who: after Ctrl+C on a typed task: $(screen "$S" | tail -1)"
	V_CTRLC="$(screen "$S" | tail -1)/$(screen "$S" | grep -cE '^❯ abc and more$' || true)"
	sleep 1.2
	tmux -S "$S" send-keys C-y
	wait_for "$S" '^❯ abc and more$' 4 && ok "$who: Ctrl+Y brings it back after Ctrl+C too" || bad "$who: Ctrl+Y after Ctrl+C: $(screen "$S" | grep -E '^❯ ' | tail -1)"
	V_YANK=$(screen "$S" | grep -cE '^❯ abc and more$' || true)
	for ((i = 0; i < 4; i++)); do
		screen "$S" | grep -q '^❯ abc and more$' || break
		tmux -S "$S" send-keys Escape
		sleep 0.2
		tmux -S "$S" send-keys Escape
		wait_for "$S" '^  Cleared · ctrl\+y to restore$' 3 && break
	done
	sleep 5.8
	# 22. Ctrl+C in the peek closes it; the typed reply stays the row's
	tmux -S "$S" send-keys Space
	wait_for "$S" '^│ ❯ reply' 5 || bad "$who: no peek for the Ctrl+C step"
	tmux -S "$S" send-keys -l zz
	sleep 0.4
	tmux -S "$S" send-keys C-c
	for ((i = 0; i < 20; i++)); do screen "$S" | grep -q '^│' || break; sleep 0.1; done
	V_PEEKC="peek rows $(screen "$S" | grep -c '^│' || true)"
	sleep 1.5
	tmux -S "$S" send-keys Space
	wait_for "$S" '^│ ❯ zz' 5 && ok "$who: Ctrl+C closed the peek and the reply stayed the row's ($V_PEEKC)" || bad "$who: after Ctrl+C in the peek ($V_PEEKC): $(box "$S")"
	V_PEEKC="$V_PEEKC/$(box "$S" | sed 's/^.*|❯/❯/')"
	tmux -S "$S" send-keys Escape
	sleep 0.5
}

say "sxh agents: shell jobs"
shell_jobs "$SOCK" '' sxh
SXH_J="$J_QUIET $J_DONE $J_FAIL $J_ERR $J_NONE $J_127 $J_STOP $J_STOP2"
SXH_LIVE=$J_LIVE
SXH_END=$J_END

say "sxh agents: a job's output view, replies to a job, too short"
job_view "$SOCK" sxh
SXH_V=("$V_RUN" "$V_STOP" "$V_GONE" "$V_PEEK_STOP" "$V_REPLY_GONE" "$V_DONE" "$V_BACK" "$V_PEEK_DONE" "$V_REFUSED" "$V_REPLY" "$V_SHORT" "$V_WAIT" "$V_WAIT_PEEK" "$V_WAIT_REPLY" "$V_ESC" "$V_CTRLC" "$V_YANK" "$V_PEEKC")
SXH_VRUN=$V_RUN_SCREEN SXH_VSTOP=$V_STOP_SCREEN SXH_VDONE=$V_DONE_SCREEN SXH_VREF=$V_REFUSED_SCREEN SXH_VWAIT=$V_WAIT_SCREEN

say "sxh agents: leaving the hub deletes its holder session"
BEFORE_N=$(sessions | python3 -c 'import json,sys; print(len(json.load(sys.stdin) or []))')
# (One call: on a loaded machine two calls can miss the 800 ms window.)
tmux -S "$SOCK" send-keys C-c C-c
for ((i = 0; i < 40; i++)); do [ "$(holders)" = 0 ] && break; sleep 0.25; done
[ "$(holders)" = 0 ] && ok "no holder session is left in sxh-daemon" || bad "holder sessions left: $(holders)"
AFTER_N=$(sessions | python3 -c 'import json,sys; print(len(json.load(sys.stdin) or []))')
[ "$AFTER_N" = $((BEFORE_N - 1)) ] && ok "the jobs stay: $AFTER_N sessions" || bad "sessions before $BEFORE_N, after $AFTER_N"

say "sxh: the hub opened from a session"
# Claude Code 2.1.337 (captures 337c-cc-14 … 337c-cc-18): the session is
# `current session` under Needs input until its first prompt, with the
# notice below; leaving from there ends it.
tmux -S "$SOCK" kill-server 2>/dev/null || true
sleep 0.5
tmux -S "$SOCK" new-session -d -x 120 -y 36 \
	"SXH_TEST_API_KEY=x $BIN/sxh --daemon-settings $W/daemon-settings.json --workspace $W/ws; echo exit=\$?; sleep 30"
wait_for "$SOCK" '← for agents|\? for shortcuts' 30 || { screen "$SOCK"; echo "sxh did not start" >&2; exit 1; }
sleep 1
FROM_N=$(sessions | python3 -c 'import json,sys; print(len(json.load(sys.stdin) or []))')
tmux -S "$SOCK" send-keys Left
sleep 0.2
tmux -S "$SOCK" send-keys Left
wait_for "$SOCK" '^❯ ✻ current session ' 10 && ok "the session the hub came from: $(selected "$SOCK" | sed -E 's/ +/ /g')" || bad "no 'current session' row: $(screen "$SOCK" | sed '/^$/d' | sed -n '3,8p')"
[ "$(group "$SOCK" 'current session')" = 'Needs input' ] && ok "it is under Needs input before its first prompt" || bad "it is under '$(group "$SOCK" 'current session')'"
NOTICE='Your session moved to the background · enter opens it · esc returns to it · ctrl+c twice exits and ends it'
screen "$SOCK" | grep -qF "  $NOTICE" && ok "Claude Code's notice: $NOTICE" || bad "no notice: $(screen "$SOCK" | sed '/^$/d' | sed -n '3,5p')"
selected "$SOCK" | grep -Eq "current session +$(basename "$W/ws") " && ok "selected, it reads its directory: $(basename "$W/ws")" || bad "selected row: $(selected "$SOCK")"
screen "$SOCK" | tail -1 | grep -q '^  enter to return · space to reply' && ok "footer: $(screen "$SOCK" | tail -1 | sed 's/^ *//')" || bad "footer: $(screen "$SOCK" | tail -1)"
tmux -S "$SOCK" send-keys Down
sleep 0.5
jobrow "$SOCK" 'current session' | grep -q 'send a prompt to start' && ok "not selected, it reads: send a prompt to start" || bad "unselected row: $(jobrow "$SOCK" 'current session')"
SXH_FROM=$(screen "$SOCK")
tmux -S "$SOCK" send-keys C-c C-c
wait_for "$SOCK" '^exit=' 10 || bad "sxh did not exit"
screen "$SOCK" | grep -q 'Resume this session' && bad "a resume line for the ended session: $(screen "$SOCK" | grep -m1 Resume)" || ok "no resume line for the ended session"
for ((i = 0; i < 40; i++)); do [ "$(sessions | python3 -c 'import json,sys; print(len(json.load(sys.stdin) or []))')" = $((FROM_N - 1)) ] && break; sleep 0.25; done
[ "$(sessions | python3 -c 'import json,sys; print(len(json.load(sys.stdin) or []))')" = $((FROM_N - 1)) ] && ok "leaving ended the session that never got a prompt" || bad "sessions before $FROM_N, after $(sessions | python3 -c 'import json,sys; print(len(json.load(sys.stdin) or []))')"

if [ "${WITH_CLAUDE:-0}" = 1 ]; then
	command -v claude >/dev/null || { echo "WITH_CLAUDE=1 needs claude on PATH" >&2; exit 2; }
	say "claude agents (isolated config): Ctrl+R on a shell job"
	mkdir -p "$W/cc" "$W/cc-config" "$W/cc-tmp"
	(cd "$W/cc" && git init -q && git -c user.email=a@b -c user.name=x commit -q --allow-empty -m init)
	tmux -S "$CSOCK" new-session -d -x 120 -y 30 "$(declare -f cc_env); W=$W CC_GATEWAY=$CC_GATEWAY MODEL=$MODEL cc_env claude agents --model $MODEL"
	if wait_for "$CSOCK" 'trust this folder' 20; then
		# Enter on the default answer ("No, exit") quits: move first and
		# check, the dialog may not take keys yet.
		for ((i = 0; i < 20; i++)); do
			screen "$CSOCK" | grep -q '❯ Yes, I trust' && break
			tmux -S "$CSOCK" send-keys Down
			sleep 0.3
		done
		tmux -S "$CSOCK" send-keys Enter
	fi
	wait_for "$CSOCK" 'for shortcuts' 30 || { screen "$CSOCK"; echo "claude agents did not start" >&2; exit 1; }
	screen "$CSOCK" | grep -q 'nothing running' && ok "Claude Code starts on: $(screen "$CSOCK" | grep -m1 'nothing running')" || bad "Claude Code does not start on 'nothing running': sxh differs"
	tmux -S "$CSOCK" send-keys '!'
	sleep 0.3
	tmux -S "$CSOCK" send-keys -l 'echo cc-job'
	tmux -S "$CSOCK" send-keys Enter
	wait_for "$CSOCK" '∙ echo cc-job' 20 || true
	tmux -S "$CSOCK" send-keys C-r
	sleep 0.5
	CC_EDIT=$(screen "$CSOCK")
	tmux -S "$CSOCK" send-keys -l -- "$NEW"
	tmux -S "$CSOCK" send-keys Enter
	sleep 0.8
	CC_SAVED=$(screen "$CSOCK")
	tmux -S "$CSOCK" send-keys '?'
	sleep 0.5
	CC_GRID=$(screen "$CSOCK")
	tmux -S "$CSOCK" send-keys '?'
	sleep 0.4
	say "claude agents: the cursor after a removal (shell jobs)"
	for j in k1 k2 k3; do
		tmux -S "$CSOCK" send-keys '!'
		sleep 0.3
		tmux -S "$CSOCK" send-keys -l -- "echo $j"
		sleep 0.2
		tmux -S "$CSOCK" send-keys Enter
		wait_for "$CSOCK" "∙ echo $j" 20 || bad "claude: the shell job echo $j did not finish"
	done
	pick "$CSOCK" 'echo k2' || bad "claude: could not select echo k2: $(selected "$CSOCK")"
	CC_NEXT=$(rowname "$(below "$CSOCK")")
	tmux -S "$CSOCK" send-keys C-x
	sleep 0.5
	tmux -S "$CSOCK" send-keys C-x
	for ((i = 0; i < 20; i++)); do screen "$CSOCK" | grep -q 'echo k2' || break; sleep 0.25; done
	sleep 0.5
	CC_AFTER=$(rowname "$(selected "$CSOCK")")
	[ -n "$CC_NEXT" ] && [ "$CC_AFTER" = "$CC_NEXT" ] && ok "Claude Code selects the row below too: $CC_AFTER" ||
		bad "Claude Code selected '$CC_AFTER' after the removal (the row below was '$CC_NEXT'): sxh differs"
	CC_REMOVED=$(screen "$CSOCK")
	say "claude agents: shell jobs"
	shell_jobs "$CSOCK" '' claude
	CC_J="$J_QUIET $J_DONE $J_FAIL $J_ERR $J_NONE $J_127 $J_STOP $J_STOP2"
	[ "$CC_J" = "$SXH_J" ] && ok "sxh and Claude Code agree on the glyph and text of every job row: $SXH_J" ||
		bad "job rows differ: sxh '$SXH_J', Claude Code '$CC_J'"
	CC_LIVE=$J_LIVE CC_END=$J_END
	say "claude agents: a job's output view, replies to a job, too short"
	job_view "$CSOCK" claude
	CC_V=("$V_RUN" "$V_STOP" "$V_GONE" "$V_PEEK_STOP" "$V_REPLY_GONE" "$V_DONE" "$V_BACK" "$V_PEEK_DONE" "$V_REFUSED" "$V_REPLY" "$V_SHORT" "$V_WAIT" "$V_WAIT_PEEK" "$V_WAIT_REPLY" "$V_ESC" "$V_CTRLC" "$V_YANK" "$V_PEEKC")
	VNAMES=("the running job's view" "the notice and the row after Ctrl+C" "Enter on a stopped job" "the peek of a stopped job" "a reply to a stopped job" "a finished job's view" "the footer and the row after Ctrl+Z" "the peek of a finished job" "a reply to a finished job" "a reply to a running job" "a 3 character task" "a job that waits at a prompt" "the peek of a waiting job" "a reply to a waiting job" "Esc twice on a typed task" "Ctrl+C on a typed task" "Ctrl+Y after the clear" "Ctrl+C in the peek")
	for i in "${!VNAMES[@]}"; do
		[ "${CC_V[$i]}" = "${SXH_V[$i]}" ] && ok "sxh and Claude Code agree on ${VNAMES[$i]}: ${SXH_V[$i]}" ||
			bad "${VNAMES[$i]} differs: sxh '${SXH_V[$i]}', Claude Code '${CC_V[$i]}'"
	done
	say "Claude Code: a running job's output view"; printf '%s\n' "$V_RUN_SCREEN" | sed '/^$/d' | head -4
	say "Claude Code: after Ctrl+C in the view"; printf '%s\n' "$V_STOP_SCREEN" | sed '/^$/d' | head -9; printf '%s\n' "$V_STOP_SCREEN" | tail -1
	say "Claude Code: a finished job's output view"; printf '%s\n' "$V_DONE_SCREEN" | sed '/^$/d' | head -4
	say "Claude Code: a refused reply"; printf '%s\n' "$V_REFUSED_SCREEN" | tail -7
	say "Claude Code: a job at a prompt"; printf '%s\n' "$V_WAIT_SCREEN" | sed '/^$/d' | head -9
	J_LIVE=$CC_LIVE J_END=$CC_END
	say "Claude Code with live shell jobs"; printf '%s\n' "$J_LIVE" | sed '/^$/d' | head -14
	say "Claude Code after the stops"; printf '%s\n' "$J_END" | sed '/^$/d' | head -14
	say "Claude Code after the removal"; printf '%s\n' "$CC_REMOVED" | sed '/^$/d' | head -9; printf '%s\n' "$CC_REMOVED" | tail -1
	say "Claude Code while renaming"; printf '%s\n' "$CC_EDIT" | sed '/^$/d' | head -12; printf '%s\n' "$CC_EDIT" | tail -1
	say "Claude Code after Enter"; printf '%s\n' "$CC_SAVED" | sed '/^$/d' | head -8; printf '%s\n' "$CC_SAVED" | tail -1
	say "Claude Code ? grid"; printf '%s\n' "$CC_GRID" | tail -3
fi

say "sxh while renaming"; printf '%s\n' "$SXH_EDIT" | sed '/^$/d' | head -12; printf '%s\n' "$SXH_EDIT" | tail -1
say "sxh after Enter"; printf '%s\n' "$SXH_SAVED" | sed '/^$/d' | head -10; printf '%s\n' "$SXH_SAVED" | tail -1
say "sxh ? grid"; printf '%s\n' "$SXH_GRID" | tail -3
say "sxh armed row"; printf '%s\n' "$SXH_ARM" | grep -E 'again to remove|to confirm'
say "sxh after the removal"; printf '%s\n' "$SXH_REMOVED" | sed '/^$/d' | head -10; printf '%s\n' "$SXH_REMOVED" | tail -1
say "sxh while finding"; printf '%s\n' "$SXH_FIND" | sed '/^$/d' | tail -6
say "sxh: a running job's output view"; printf '%s\n' "$SXH_VRUN" | sed '/^$/d' | head -4
say "sxh: after Ctrl+C in the view"; printf '%s\n' "$SXH_VSTOP" | sed '/^$/d' | head -9; printf '%s\n' "$SXH_VSTOP" | tail -1
say "sxh: a finished job's output view"; printf '%s\n' "$SXH_VDONE" | sed '/^$/d' | head -4
say "sxh: a refused reply"; printf '%s\n' "$SXH_VREF" | tail -7
say "sxh: a job at a prompt"; printf '%s\n' "$SXH_VWAIT" | sed '/^$/d' | head -9
say "sxh: the hub opened from a session"; printf '%s\n' "$SXH_FROM" | sed '/^$/d' | head -9
say "sxh with live shell jobs"; printf '%s\n' "$SXH_LIVE" | sed '/^$/d' | head -16
say "sxh after the stops"; printf '%s\n' "$SXH_END" | sed '/^$/d' | head -16

if [ "$fail" = 0 ]; then say "hub parity: PASS"; else say "hub parity: FAIL"; fi
exit "$fail"
