#!/usr/bin/env sh
# Coverage gate: fails when the union statement coverage (merged across
# all test suites) does not exceed COVERAGE_THRESHOLD (default 90, per
# the PRD).
set -e
THRESHOLD="${COVERAGE_THRESHOLD:-90}"
PROFILE_RAW="coverage.out"
PROFILE="coverage.merged.out"

# Re-merge from the raw multi-binary profile.
python3 scripts/merge-coverage.py "$PROFILE_RAW" "$PROFILE" | tee /dev/stderr | \
  awk -v t="$THRESHOLD" -F'total=' '{ if ($2+0 <= t) { print "coverage gate FAILED: " $2 "% <= " t "%"; exit 1 } else { print "coverage gate OK: " $2 "% > " t "%" } }'
