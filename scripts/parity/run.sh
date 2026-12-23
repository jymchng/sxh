#!/usr/bin/env bash
# Side-by-side parity harness (wave 5): runs the scenarios of
# tests/parity/scenarios against Claude Code and against sxh built from
# this tree, both talking to the recording Messages API stub
# (tests/parity/stub), and writes docs/cc-parity/harness-report.md and
# its JSON twin.
#
#   scripts/parity/run.sh                    # every scenario
#   scripts/parity/run.sh --run 'errors/'    # the runs whose id matches
#   scripts/parity/run.sh --golden           # also record Claude Code's captures
#                                            # for the CI test (tests/parity/testdata/golden)
#   scripts/parity/run.sh --compare-only     # rebuild the report from the last runs
#   scripts/parity/run.sh --told             # what the models are told, whole texts:
#                                            # tests/parity/told, and record Claude Code's
#                                            # for the CI test (tests/parity/testdata/told)
#
# Environment: CLAUDE_BIN (default ~/.local/share/claude/versions/2.1.354,
# else ~/.local/share/claude-versions/2.1.354),
# PARITY_OUT (default ~/.cache/sxh-parity: on disk, /tmp may be a small
# tmpfs), PARITY_PARALLEL (default 3), PARITY_PATH (a directory put before
# the system's in the runs' PATH: Claude Code's sandbox needs socat).
#
# Isolation: each run has its own HOME and CLAUDE_CONFIG_DIR, a dummy
# ANTHROPIC_API_KEY, CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1, and
# HTTPS_PROXY on a dead local port (or the stub itself in the "proxy"
# runs, which look at what is sent to api.anthropic.com); sxh runs with
# its own --socket and starts its own sxh-daemon. Nothing leaves the
# machine and the user's daemon and settings are never touched.
set -euo pipefail

root=$(cd "$(dirname "$0")/../.." && pwd)
cd "$root"
export GOFLAGS=${GOFLAGS:--buildvcs=false}
# Builds go to disk too.
export GOTMPDIR=${GOTMPDIR:-$HOME/.cache/sxh-gotmp}
mkdir -p "$GOTMPDIR"

claude=${CLAUDE_BIN:-}
if [ -z "$claude" ]; then
	claude=$HOME/.local/share/claude/versions/2.1.354
	[ -x "$claude" ] || [ ! -x "$HOME/.local/share/claude-versions/2.1.354" ] || claude=$HOME/.local/share/claude-versions/2.1.354
fi
out=${PARITY_OUT:-$HOME/.cache/sxh-parity}
parallel=${PARITY_PARALLEL:-3}
args=()
golden=0
told=0
while [ $# -gt 0 ]; do
	case "$1" in
	--run) args+=(-run "$2"); shift 2 ;;
	--golden) golden=1; shift ;;
	--compare-only) args+=(-compare-only); shift ;;
	--told) told=1; shift ;;
	*) echo "usage: $0 [--run REGEXP] [--golden] [--compare-only] [--told]" >&2; exit 2 ;;
	esac
done

if [ ! -x "$claude" ]; then
	echo "parity: Claude Code not found at $claude (set CLAUDE_BIN)" >&2
	exit 1
fi
command -v tmux >/dev/null || echo "parity: tmux is missing: the interactive runs will fail" >&2

bin="$out/bin"
mkdir -p "$bin"
echo "parity: building sxh, sxh-daemon and parity-run into $bin" >&2
go build -o "$bin/" ./cmd/sxh ./cmd/sxh-daemon ./tests/parity/cmd/parity-run

if [ "$golden" = 1 ]; then
	args+=(-golden tests/parity/testdata/golden)
fi
if [ "$told" = 1 ]; then
	exec "$bin/parity-run" -cc "$claude" -sxh "$bin/sxh" -out "$out/told" -parallel "$parallel" \
		-scenarios tests/parity/told -told tests/parity/testdata/told "${args[@]}"
fi
"$bin/parity-run" -cc "$claude" -sxh "$bin/sxh" -out "$out/runs" -parallel "$parallel" \
	-report docs/cc-parity/harness-report.md -json docs/cc-parity/harness-report.json -diffs "$out/diffs.jsonl" "${args[@]}"
