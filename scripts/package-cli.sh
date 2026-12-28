#!/usr/bin/env bash
# Package one native CLI. The release gate has already checked the tag against Core.
set -euo pipefail
cd "$(dirname "$0")/.."
export GOWORK=off CGO_ENABLED=1 GOFLAGS=
tag=${1:?expected vX.Y.Z} platform=${2:?expected os_arch} dest=${3:?expected archive directory}
[[ $tag =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo 'expected a stable Core tag' >&2; exit 1; }
[[ "$(go env GOHOSTOS)_$(go env GOHOSTARCH)" == "$platform" && "$(go env GOOS)_$(go env GOARCH)" == "$platform" ]] ||
  { echo "expected a native $platform builder" >&2; exit 1; }
version=${tag#v}
commit=$(git rev-parse HEAD)
stamp=$(git log -1 --format=%cI)
stage=$(mktemp -d "${TMPDIR:-/tmp}/lcx-package.XXXXXXXX")
trap 'rm -rf -- "$stage"' EXIT
go build -mod=readonly -trimpath -buildvcs=true \
  -ldflags "-s -w -X main.version=$version -X main.commit=$commit -X main.buildTime=$stamp" \
  -o "$stage/lcx" ./cmd/lcx
"$stage/lcx" version --json | jq -e --arg version "$version" --arg commit "$commit" --arg time "$stamp" \
  '.version == $version and .commit == $commit and .commitTime == $time and .modified == false' >/dev/null
"$stage/lcx" --version
mkdir -p "$dest"
COPYFILE_DISABLE=1 tar -czf "$dest/lcx_${version}_${platform}.tar.gz" -C "$stage" lcx
