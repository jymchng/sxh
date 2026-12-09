#!/bin/sh
# ci-shard.sh N I: prints the Go packages of shard I (1-based) of N, for
# the ci workflow's test job. The terminal end-to-end packages
# (tests/tui) run in their own jobs and are left out. The slowest
# packages are dealt out first, one per shard, so no shard gets two.
set -eu
n=$1
i=$2
heavy="./internal/server ./internal/agents ./internal/tui/app ./internal/permissions ./internal/extensions/module ./internal/application ./cmd/sxh ./internal/history ./internal/workspace ./internal/homestore"
{
	for p in $heavy; do echo "$p"; done
	go list ./... | sed 's#^github.com/sxh-io/sxh#.#' | grep -v '^\./tests/tui' | while read -r p; do
		case " $heavy " in *" $p "*) ;; *) echo "$p" ;; esac
	done
} | awk -v n="$n" -v i="$i" '(NR - 1) % n == i - 1'
