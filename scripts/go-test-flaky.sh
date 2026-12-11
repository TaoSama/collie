#!/bin/sh
# Go test gate with exactly one automatic rerun of only the failed packages.
#
# Usage:
#   scripts/go-test-flaky.sh [go test args, e.g. ./...]
#   GO_TEST_FLAKY_DISABLE=1 scripts/go-test-flaky.sh ./...   # passthrough, no rerun
#
# Known flaky families that motivate the single rerun:
#   - t.TempDir RemoveAll cleanup races ("directory not empty")
#   - Router handover / super-state timing tests
# A package that fails twice is a real failure and exits non-zero. Every rerun
# is recorded with a GO_TEST_FLAKY marker so flakiness stays visible instead of
# being silently swallowed. Phase-2 Go CI sets GO_TEST_FLAKY_DISABLE=1 to keep
# sharded CI runs deterministic.
set -eu

case "${1:-}" in
  -h|--help)
    cat <<'USAGE'
usage: scripts/go-test-flaky.sh [GO_TEST_ARGS...]

Runs `go test -count=1 <args>` once. On failure, reruns only the packages that
failed one time. Exit status is zero only when the rerun passes. Set
GO_TEST_FLAKY_DISABLE=1 to disable the rerun and pass through to go test.
USAGE
    exit 0
    ;;
esac

if [ "${GO_TEST_FLAKY_DISABLE:-0}" = "1" ]; then
  exec go test -count=1 "$@"
fi

# Each invocation owns its log and partial file: release lanes and other checks
# may run concurrently on the same host, so a fixed path would let them delete
# one another's active output.
log=${GO_TEST_FLAKY_LOG:-/tmp/collie-go-test-flaky.$$.log}
: > "$log"
part=${log}.part

# Run and record without a pipe to tee: POSIX sh has no pipefail, so piping
# would hide go test's real exit status behind tee's zero. Callers always use
# this in an if-condition or with `|| true`, so set -e does not abort on failure.
run_and_log() {
  go test -count=1 "$@" > "$part" 2>&1
  rc=$?
  cat "$part" >> "$log"
  cat "$part"
  return "$rc"
}

# Attempt 1: success is decided from the recorded output below, not this
# command's status, so a failure must not abort the script under set -e.
echo "== go test attempt 1: go test $*" | tee -a "$log"
run_and_log "$@" || true

failed=$(awk '$1 == "FAIL" && $2 ~ /^github.com\// { print $2 }' "$log" | sort -u)

if [ -z "$failed" ]; then
  if grep -qE '^FAIL([[:space:]]|$)' "$log"; then
    # Failure without a package line (e.g. a root build error): rerun the
    # original invocation once rather than guessing a package set.
    echo "== go test rerun 1 (no package parsed, full rerun): go test $*" | tee -a "$log"
    if run_and_log "$@"; then
      echo "GO_TEST_FLAKY=rerun-passed scope=full"
      rm -f "$part"
      exit 0
    fi
    echo "GO_TEST_FLAKY=rerun-failed scope=full" >&2
    rm -f "$part"
    exit 1
  fi
  echo "GO_TEST_FLAKY=clean"
  rm -f "$part"
  exit 0
fi

# shellcheck disable=SC2086 # word splitting on the package list is intended
set -- $failed
echo "== go test rerun 1, failed packages only: go test $*" | tee -a "$log"
if run_and_log "$@"; then
  echo "GO_TEST_FLAKY=rerun-passed packages=$(echo "$failed" | tr '\n' ' ')"
  rm -f "$part"
  exit 0
fi

echo "GO_TEST_FLAKY=rerun-failed packages=$(echo "$failed" | tr '\n' ' ')" >&2
rm -f "$part"
exit 1
