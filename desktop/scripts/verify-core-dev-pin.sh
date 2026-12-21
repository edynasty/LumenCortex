#!/usr/bin/env bash
# Assert ordinary Go commands consume the exact source, without a replace or local go.work.
set -euo pipefail
cd "$(dirname "$0")/.."
source .github/core-dev-pin.env
export GOWORK=off
module="github.com/$CORE_DEV_REPO"
resolved=$(go list -m -json "$module")
jq -e --arg version "$CORE_DEV_VERSION" '.Version == $version and .Replace == null' <<< "$resolved" >/dev/null
origin_ref="$CORE_DEV_SHA"
if [[ "$CORE_DEV_VERSION" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]] &&
   [[ ! "$CORE_DEV_VERSION" =~ -[0-9]{14}-[0-9a-f]{12}$ ]]; then
  origin_ref="$CORE_DEV_VERSION"
fi
origin=$(go mod download -json "$module@$origin_ref")
jq -e --arg version "$CORE_DEV_VERSION" --arg sha "$CORE_DEV_SHA" '.Version == $version and .Origin.Hash == $sha and .Error == null' <<< "$origin" >/dev/null
jq '{Path, Version, Sum, GoModSum, Origin}' <<< "$origin"
