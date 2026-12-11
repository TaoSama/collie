#!/bin/sh
# Run the standard repository checks from any directory.
set -eu
cd "$(dirname "$0")/.."

go build ./...
go vet ./...
# One automatic rerun of only the failed packages covers known flaky families
# (TempDir cleanup, handover/super-state timing); see go-test-flaky.sh.
# Phase-2 Go CI sets GO_TEST_FLAKY_DISABLE=1 for deterministic sharded runs.
sh scripts/go-test-flaky.sh ./...

for source in web/*.js; do
  node --check "$source"
done
node scripts/check-design-system.mjs
node --test scripts/test/*.test.mjs
