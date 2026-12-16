#!/bin/sh
# Builds measurement variants of sxh-daemon for the OWN-070 perf study
# (docs/perf/research/daemon.md) without changing any source file, using
# `go build -overlay`:
#
#   <out>/sxh-daemon        net/http/pprof on $SXH_PERF_PPROF (host:port)
#   <out>/sxh-daemon-count  the same plus SQL statement counters served at
#                           /debug/sqlcount[?reset=1] (count, time and the
#                           first application callers of every statement)
#   <out>/daemonload        the load driver (scripts/perf/daemonload)
#
# usage: scripts/perf/build-daemon.sh <out-dir>
set -eu
out=${1:?usage: build-daemon.sh <out-dir>}
mkdir -p "$out"
out=$(cd "$out" && pwd)
root=$(cd "$(dirname "$0")/../.." && pwd)
ov="$root/scripts/perf/overlay"
cp "$ov/zz_pprof.go.txt" "$out/zz_pprof.go"
cp "$ov/zz_sqlcount.go.txt" "$out/zz_sqlcount.go"
sed 's/sql.Open("sqlite", dsn)/sql.Open("sqlite-count", dsn)/' "$root/internal/storage/sqlite/db.go" > "$out/db.go"
grep -q 'sqlite-count' "$out/db.go" || { echo "db.go: sql.Open call not found" >&2; exit 1; }
printf '{"Replace":{"%s/cmd/sxh-daemon/zz_pprof.go":"%s/zz_pprof.go"}}\n' "$root" "$out" > "$out/overlay.json"
printf '{"Replace":{"%s/cmd/sxh-daemon/zz_pprof.go":"%s/zz_pprof.go","%s/internal/storage/sqlite/zz_sqlcount.go":"%s/zz_sqlcount.go","%s/internal/storage/sqlite/db.go":"%s/db.go"}}\n' \
	"$root" "$out" "$root" "$out" "$root" "$out" > "$out/overlay-count.json"
cd "$root"
export GOFLAGS=-buildvcs=false
go build -overlay "$out/overlay.json" -o "$out/sxh-daemon" ./cmd/sxh-daemon
go build -overlay "$out/overlay-count.json" -o "$out/sxh-daemon-count" ./cmd/sxh-daemon
go build -o "$out/daemonload" ./scripts/perf/daemonload
echo "built in $out"
