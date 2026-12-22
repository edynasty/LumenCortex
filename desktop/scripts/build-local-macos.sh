#!/usr/bin/env bash
# Build against the repository root, retaining the caller's original module files.
set -euo pipefail
cd "$(dirname "$0")/.."
exec scripts/with-local-core.sh scripts/build-macos.sh "$@"
