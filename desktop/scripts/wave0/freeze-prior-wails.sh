#!/usr/bin/env bash
# Reconstruct the historical Desktop/Wails client, independently of the current tree.
set -euo pipefail
cd "$(dirname "$0")/../.."
export GOWORK=off NODE_OPTIONS=--max-old-space-size=4096
# Imported equivalent of Desktop 5b6d7995c5831752c2a55bfd34fddecd71d4c311.
base=504f2c8864eade73dad69475cf30a9a7e899b4b5
prior_core=9ccc20075de0f07d472e2d250348a4cb66df616c
module=github.com/edynasty/LumenCortex
mkdir -p build/wave0
src=$(mktemp -d "$PWD/build/wave0/prior-wails.XXXXXX")
git -C .. archive "$base:desktop" | tar -x -C "$src"
export GIT_CEILING_DIRECTORIES="$(dirname "$src")"
cd "$src"
resolved=$(go mod download -json "$module@$prior_core")
jq -e --arg sha "$prior_core" '.Origin.Hash == $sha' <<<"$resolved" >/dev/null
go mod edit -require="$module@$(jq -er .Version <<<"$resolved")"
go mod tidy
LCX_APP_COMMIT="$base" LCX_APP_BUILT_AT=2026-12-06T13:00:00Z LCX_BUILD_ARCH=arm64 bash scripts/build-macos.sh
binary='build/local/LumenCortex Desktop.app/Contents/MacOS/LumenCortex'
go version -m "$binary"
shasum -a 256 "$binary"
printf 'Historical Wails bundle: %s/build/local/LumenCortex Desktop.app\n' "$src"
