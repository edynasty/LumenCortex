#!/usr/bin/env bash
# Development must resolve Core from this checkout, not another clone or a workspace.
set -euo pipefail
cd "$(dirname "$0")/.."
export GOWORK=off
module=github.com/edynasty/LumenCortex
root=$(git rev-parse --show-toplevel)
[[ "$(cd .. && pwd -P)" == "$root" && -f ../go.mod ]]
[[ "$(go -C .. list -m)" == "$module" ]]
go list -m -json "$module" | jq -e --arg root "$root" '
  (.Replace.Path == "../" or .Replace.Path == "..") and
  .Replace.Version == null and .Replace.Dir == $root and .Dir == $root'
