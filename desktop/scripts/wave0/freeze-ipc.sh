#!/usr/bin/env bash
# Freeze the supported SDK consumer, plus an earlier actual IPC SDK client for compatibility.
set -euo pipefail
cd "$(dirname "$0")/../.."
# Frozen clients stay independent of the current daemon and its development replace.
module=github.com/edynasty/LumenCortex
export GOWORK=off
root="$PWD/build/wave0"
mkdir -p "$root/bin"
build_client() (
  local name=$1 sha=$2
  local src
  src=$(mktemp -d "$root/ipc-src.XXXXXX")
  cp scripts/wave0/ipc-client.go.txt "$src/main.go"
  cd "$src"
  go mod init example.invalid/lumencortex-compat
  local resolved
  resolved=$(go mod download -json "$module@$sha")
  jq -e --arg sha "$sha" '.Origin.Hash == $sha' <<<"$resolved" >/dev/null
  go mod edit -require="$module@$(jq -er .Version <<<"$resolved")"
  go mod tidy
  go build -trimpath -buildvcs=false -o "$root/bin/$name" .
  go version -m "$root/bin/$name"
)
build_client supported-ipc 64fe2241d67f8f0f99fa4c51544649b64f48f4ce
build_client prior-ipc 1ea03c0015af7c5dfd9a745c55759052361226cd
