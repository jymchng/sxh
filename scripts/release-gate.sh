#!/bin/sh
# release-gate.sh SHA: succeeds only when the ci workflow passed on main
# for commit SHA (owner decision, 2026-12-09: a version is tagged only
# after main's ci passed, so the release does not run ci again).
#
# Every ci.yml run of a push to main at SHA must be completed and
# successful. A run that was re-run passes only when none of its earlier
# attempts failed or timed out, and an earlier cancelled attempt had no
# failed job: a failure cannot be retried away (owner rule: failing tests
# are fixed at their cause). Needs gh with GH_TOKEN and GITHUB_REPOSITORY.
set -eu
sha=${1:?usage: release-gate.sh SHA}
repo=${GITHUB_REPOSITORY:?}

fail() {
	echo "release gate: $*" >&2
	exit 1
}

runs=$(gh api --paginate \
	"repos/$repo/actions/workflows/ci.yml/runs?head_sha=$sha&event=push&branch=main&per_page=100" \
	--jq '.workflow_runs[] | "\(.id) \(.run_attempt) \(.status) \(.conclusion)"')
[ -n "$runs" ] || fail "no ci run of a push to main for $sha: push main and wait for ci before tagging"

echo "$runs" | while read -r id attempt status conclusion; do
	[ "$status" = completed ] || fail "ci run $id for $sha is still $status"
	[ "$conclusion" = success ] || fail "ci run $id for $sha concluded $conclusion"
	n=1
	while [ "$n" -lt "$attempt" ]; do
		c=$(gh api "repos/$repo/actions/runs/$id/attempts/$n" --jq '.conclusion')
		case "$c" in
		success) ;;
		cancelled)
			bad=$(gh api --paginate "repos/$repo/actions/runs/$id/attempts/$n/jobs?per_page=100" \
				--jq '.jobs[] | select(.conclusion == "failure" or .conclusion == "timed_out") | .name')
			[ -z "$bad" ] || fail "ci run $id attempt $n was cancelled after failing: $bad"
			;;
		*) fail "ci run $id attempt $n concluded $c; the passing attempt $attempt is a re-run" ;;
		esac
		n=$((n + 1))
	done
	echo "ci run $id for $sha passed (attempt $attempt)"
done
