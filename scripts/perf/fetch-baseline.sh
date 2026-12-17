#!/bin/sh
# fetch-baseline.sh <dir> [branch]: downloads the `perf-results` artifact
# of the most recent completed `perf` workflow run on <branch> (default
# main) that has one, into <dir>; its history.json is the trend the next
# report compares with (PERF-GUARD-11). The artifact chain is the
# history: every run's history.json carries the earlier runs forward,
# so no branch is written and the workflow needs only read permissions.
#
# Needs gh with GH_TOKEN (actions: read) and GITHUB_REPOSITORY. Never
# fails: without a baseline the report says so and records a new one.
set -u
dir=${1:?usage: fetch-baseline.sh <dir> [branch]}
branch=${2:-main}
repo=${GITHUB_REPOSITORY:?GITHUB_REPOSITORY is not set}
mkdir -p "$dir"
ids=$(gh run list -R "$repo" --workflow perf.yml --branch "$branch" --status completed \
	--limit 20 --json databaseId --jq '.[].databaseId' 2>/dev/null) || ids=""
for id in $ids; do
	[ "$id" = "${GITHUB_RUN_ID:-}" ] && continue
	rm -rf "$dir.tmp"
	if gh run download "$id" -R "$repo" -n perf-results -D "$dir.tmp" >/dev/null 2>&1 &&
		[ -s "$dir.tmp/history.json" ]; then
		cp "$dir.tmp/history.json" "$dir/history.json"
		[ -f "$dir.tmp/results.json" ] && cp "$dir.tmp/results.json" "$dir/results.json"
		rm -rf "$dir.tmp"
		echo "baseline: run $id on $branch"
		echo "$id" >"$dir/run_id"
		exit 0
	fi
done
rm -rf "$dir.tmp"
echo "no earlier perf-results artifact on $branch: this run starts the history"
exit 0
