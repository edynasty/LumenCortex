#!/usr/bin/env bash
# Two valid Core pins: the development replace to this checkout (never another clone or a workspace),
# or a release pin (no replace) on the stable tag vX.Y.Z that matches wails.json and exists here.
set -euo pipefail
cd "$(dirname "$0")/.."
export GOWORK=off
module=github.com/edynasty/LumenCortex
root=$(git rev-parse --show-toplevel)
[[ "$(cd .. && pwd -P)" == "$root" && -f ../go.mod ]]
[[ "$(go -C .. list -m)" == "$module" ]]
pin=$(go list -m -json "$module")

if jq -e '.Replace == null' <<<"$pin" >/dev/null; then
  version=$(jq -r .Version <<<"$pin")
  product=$(jq -r .info.productVersion wails.json)
  [[ "$version" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ && "$version" == "v$product" ]] || {
    echo "release pin $version must be the stable tag v$product (wails.json productVersion)" >&2
    exit 1
  }
  git rev-parse --verify --quiet "refs/tags/$version^{commit}" >/dev/null || {
    echo "release pin $version has no tag in this repository (fetch tags)" >&2
    exit 1
  }
  exit 0
fi

jq -e --arg root "$root" '
  (.Replace.Path == "../" or .Replace.Path == "..") and
  .Replace.Version == null and .Replace.Dir == $root and .Dir == $root' <<<"$pin"
