#!/bin/sh
# Run the standard repository checks from any directory.
set -eu
cd "$(dirname "$0")/.."
exec python3 scripts/check.py "$@"
