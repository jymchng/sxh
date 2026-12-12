#!/bin/sh
# Acceptance checks; run from the worktree root.
gofmt -l $(git ls-files '*.go') > .ccq/fmt.log 2>&1
echo "gofmt bytes=$(wc -c < .ccq/fmt.log)"
go build ./... > .ccq/build.log 2>&1; echo build=$?
go vet ./... > .ccq/vet.log 2>&1; echo vet=$?
go test -count=1 ./... > .ccq/full.log 2>&1; echo test=$?
make tui-e2e > .ccq/make.log 2>&1; echo e2e=$?
grep -- "--- FAIL\|^FAIL\|panic:" .ccq/full.log .ccq/make.log | head -20
