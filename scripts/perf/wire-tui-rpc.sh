#!/usr/bin/env bash
# Wire study (docs/perf/research/wire.md): run the real sxh TUI against
# a real sxh-daemon (fake provider) through scripts/perf/rpcproxy, drive
# it in tmux, and summarise every RPC and event per phase: idle, typing,
# one streamed turn, the slash menu, the @ mention menu.
#
#   scripts/perf/wire-tui-rpc.sh [bin dir]   (default: builds into $TMPDIR)
#
# Env: CHUNKS (streamed chunks, default 1500), CHUNK_MS (delay per chunk,
# default 2), COLS/ROWS (default 120x40). Needs tmux; uses a private
# `tmux -S` socket and stops everything it started.
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
BIN=${1:-}
CHUNKS=${CHUNKS:-1500}
CHUNK_MS=${CHUNK_MS:-2}
COLS=${COLS:-120}
ROWS=${ROWS:-40}
D=$(mktemp -d /tmp/swr.XXXXXX)
if [ -z "$BIN" ]; then
	BIN=$D/bin
	(cd "$ROOT" && GOFLAGS=-buildvcs=false go build -o "$BIN/" ./cmd/sxh ./cmd/sxh-daemon ./scripts/perf/rpcproxy)
fi
HOME_D=$D/home
mkdir -p "$HOME_D/.sxh" "$D/data" "$D/ws" "$HOME_D/.run"
chmod 700 "$HOME_D/.run"
echo '{"hasCompletedOnboarding":true}' >"$HOME_D/.sxh.json"
python3 - "$D" "$CHUNKS" "$CHUNK_MS" <<'EOF'
import json, sys
d, n, ms = sys.argv[1], int(sys.argv[2]), int(sys.argv[3])
words = "The quick brown fox jumps over the lazy dog and writes code".split()
text = [(" " + words[i % len(words)]) + ("\n" if i % 17 == 16 else "") for i in range(n)]
script = {"fallback": {"steps": [{"text": text, "chunk_delay_ms": ms}], "then": "repeat_last"}}
json.dump(script, open(d + "/script.json", "w"))
cfg = {
  "daemon": {"dataDir": d + "/data", "database": {"path": d + "/data/sxh.db"},
    "socket": {"path": d + "/s.sock"}, "http": {"enabled": False},
    "artifacts": {"dir": d + "/data/artifacts"}, "log": {"level": "info", "format": "text"},
    "permissions": {"defaultEffect": "allow", "rules": []},
    "workspace": {"requireTrust": False}, "agents": {"autoName": False}},
  "model": "fake/", "providers": {"fake": {"type": "fake", "model": "fake-model"}},
  "permissions": {"defaultMode": "default"},
  "promptSuggestionEnabled": False, "awaySummaryEnabled": False,
  "skipAutoPermissionPrompt": True,
}
json.dump(cfg, open(d + "/cfg.json", "w"))
EOF
ENVV=(env -i PATH="$PATH" LANG=C.UTF-8 LC_ALL=C.UTF-8 HOME="$HOME_D" TERM=xterm-256color
	XDG_CONFIG_HOME="$HOME_D/.config" XDG_STATE_HOME="$HOME_D/.local/state" XDG_CACHE_HOME="$HOME_D/.cache"
	XDG_DATA_HOME="$HOME_D/.local/share" XDG_RUNTIME_DIR="$HOME_D/.run" TMPDIR="${TMPDIR:-/tmp}")
cleanup() {
	tmux -S "$D/t" kill-server 2>/dev/null || true
	[ -n "${DPID:-}" ] && kill "$DPID" 2>/dev/null || true
	[ -n "${PPID_:-}" ] && kill "$PPID_" 2>/dev/null || true
	wait 2>/dev/null || true
}
trap cleanup EXIT
"${ENVV[@]}" SXH_NO_SESSION_SOCKETS=1 SXH_FAKE_SCRIPT="$D/script.json" "$BIN/sxh-daemon" -settings "$D/cfg.json" >"$D/daemon.log" 2>&1 &
DPID=$!
for _ in $(seq 100); do [ -S "$D/s.sock" ] && break; sleep 0.1; done
"$BIN/rpcproxy" -listen "$D/p.sock" -target "$D/s.sock" -log "$D/frames.log" &
PPID_=$!
sleep 0.3
mark() { echo "$(date +%s%N) $1" >>"$D/phases"; }
T="tmux -S $D/t"
mark start
$T new-session -d -x "$COLS" -y "$ROWS" -c "$D/ws" "${ENVV[*]} SXH_SOCKET_PATH=$D/p.sock $BIN/sxh --no-autostart"
sleep 6
mark idle
sleep 10
mark typing
for c in w r i t e ' ' a ' ' l o n g ' ' a n s w e r ' ' p l e a s e; do $T send-keys -l -- "$c"; sleep 0.08; done
mark turn
$T send-keys Enter
# Wait for the turn: the fake stream ends after about CHUNKS*CHUNK_MS.
for _ in $(seq 600); do
	sleep 0.25
	if grep -q ' turn.completed ' "$D/frames.log" 2>/dev/null; then break; fi
done
sleep 2
mark slash
$T send-keys -l -- "/"
sleep 0.5
for c in c o m; do $T send-keys -l -- "$c"; sleep 0.1; done
sleep 1
$T send-keys Escape
sleep 0.7 # one read of both bytes parses as Alt+C-u (phase1-wire.md)
$T send-keys C-u
sleep 0.5
mark mention
$T send-keys -l -- "@"
sleep 0.5
for c in s c r; do $T send-keys -l -- "$c"; sleep 0.1; done
sleep 1
$T send-keys Escape
sleep 0.7 # one read of both bytes parses as Alt+C-u (phase1-wire.md)
$T send-keys C-u
sleep 0.5
mark idle2
sleep 10
mark end
$T capture-pane -p >"$D/screen.txt" || true
sleep 0.6
python3 - "$D" <<'EOF'
import sys, collections
d = sys.argv[1]
phases = [l.split() for l in open(d + "/phases")]
frames = [l.split() for l in open(d + "/frames.log")]
for i in range(len(phases) - 1):
    t0, name = int(phases[i][0]), phases[i][1]
    t1 = int(phases[i + 1][0])
    sec = (t1 - t0) / 1e9
    reqs, evs = collections.Counter(), collections.Counter()
    lat = collections.defaultdict(list)
    bin_, bout = 0, 0
    for f in frames:
        t = int(f[0])
        if not (t0 <= t < t1):
            continue
        _, conn, dr, kind, nm, n, us = f
        if dr == ">":
            bout += int(n)
        else:
            bin_ += int(n)
        if kind == "req":
            reqs[nm] += 1
        elif kind == "resp":
            lat[nm].append(int(us))
        elif kind in ("event", "notify"):
            evs[nm] += 1
    print(f"== {name}: {sec:.1f}s, client->daemon {bout} B, daemon->client {bin_} B")
    for m, c in reqs.most_common():
        l = sorted(lat[m]) or [0]
        print(f"   req  {m:34s} {c:5d}  p50 {l[len(l)//2]/1000:8.2f} ms  max {l[-1]/1000:8.2f} ms")
    for m, c in evs.most_common(12):
        print(f"   evt  {m:34s} {c:5d}")
EOF
echo "raw data in $D (frames.log, phases, screen.txt, daemon.log)"
